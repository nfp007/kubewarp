// Package profile reads a shared cluster list: a YAML file, local or behind https, with
// the names, types, API servers and colours of a team's clusters. It holds no credentials
// and cannot switch certificate checks off: unknown keys are errors.
package profile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
)

// CurrentVersion is the file format version this build reads.
const CurrentVersion = 1

const maxSize = 1 << 20

// Cluster is one shared cluster.
type Cluster struct {
	Name   string `yaml:"name"`
	Type   string `yaml:"type"` // empty: guessed from the server URL
	Server string `yaml:"server"`
	Color  string `yaml:"color,omitempty"`
}

// Profile is the whole file.
type Profile struct {
	Version  int       `yaml:"version"`
	Clusters []Cluster `yaml:"clusters"`
}

// Load reads and checks the profile at src, a file or an https address.
func Load(ctx context.Context, client *http.Client, src string) (*Profile, error) {
	data, name, err := read(ctx, client, src)
	if err != nil {
		return nil, err
	}
	p, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return p, nil
}

// read returns the content of src and its name for messages (an address without user
// info and query, which may hold a token).
func read(ctx context.Context, client *http.Client, src string) (data []byte, name string, err error) {
	if !strings.Contains(src, "://") {
		f, err := os.Open(src) //nolint:gosec // a file the user chose
		if err != nil {
			return nil, src, err
		}
		defer f.Close()
		data, err = limited(f, src)
		return data, src, err
	}
	u, err := url.Parse(src)
	if err != nil || u.Host == "" {
		return nil, "", errors.New("not a valid address")
	}
	name = u.Scheme + "://" + u.Host + u.Path
	if u.Scheme != "https" {
		return nil, name, fmt.Errorf("%s: only https addresses are allowed", name)
	}
	c := *client
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" {
			return errors.New("redirected to an address without https")
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return nil, name, fmt.Errorf("%s: not a valid address", name)
	}
	resp, err := c.Do(req)
	if err != nil {
		var ue *url.Error // its text holds the whole address
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, name, fmt.Errorf("cannot load %s: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, name, fmt.Errorf("cannot load %s: the server answered %s", name, clean.Short(resp.Status, 100))
	}
	data, err = limited(resp.Body, name)
	return data, name, err
}

func limited(r io.Reader, name string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxSize+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", name, err)
	}
	if len(data) > maxSize {
		return nil, fmt.Errorf("%s is too large for a cluster list", name)
	}
	return data, nil
}

// Parse checks data strictly and fills in missing types and colours.
func Parse(data []byte) (*Profile, error) {
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("<")) {
		return nil, errors.New("this is a web page, not a cluster list (does the address need a login? then download the file first)")
	}
	var kind struct {
		Kind string `yaml:"kind"`
	}
	if yaml.Unmarshal(data, &kind) == nil && kind.Kind == "Config" {
		return nil, errors.New("this is a kubeconfig, not a cluster list; add its clusters with kubewarp import <file> (download it first)")
	}
	// Before the strict reading: a newer format has keys this one does not know.
	var head struct {
		Version int `yaml:"version"`
	}
	if yaml.Unmarshal(data, &head) == nil && head.Version > CurrentVersion {
		return nil, versionError(head.Version)
	}
	p := &Profile{}
	if err := yaml.Load(data, p, yaml.WithKnownFields()); err != nil {
		return nil, fmt.Errorf("not a valid cluster list: %s", clean.Text(err.Error()))
	}
	switch {
	case p.Version == 0:
		return nil, errors.New("not a cluster list: version: 1 is missing")
	case p.Version != CurrentVersion:
		return nil, versionError(p.Version)
	case len(p.Clusters) == 0:
		return nil, errors.New("the list has no clusters")
	}
	var errs []error
	seen := map[string]bool{}
	for i := range p.Clusters {
		c := &p.Clusters[i]
		if err := config.CheckNewName(c.Name); err != nil {
			errs = append(errs, fmt.Errorf("clusters[%d]: %w", i, err))
			continue
		}
		if seen[c.Name] {
			errs = append(errs, fmt.Errorf("cluster %q is listed twice", c.Name))
		}
		seen[c.Name] = true
		if err := CheckServer(c.Server); err != nil {
			errs = append(errs, fmt.Errorf("cluster %q: %w", c.Name, err))
		}
		if c.Type == "" {
			c.Type = config.TypeKubernetes
			if kubeconfig.LooksLikeOpenShift(c.Server) {
				c.Type = config.TypeOpenShift
			}
		}
		if !slices.Contains(config.Types, c.Type) {
			errs = append(errs, fmt.Errorf("cluster %q: invalid type %q (one of %s)", c.Name, c.Type, strings.Join(config.Types, ", ")))
		}
		if c.Color == "" {
			c.Color = config.DefaultColor
		}
		if !slices.Contains(config.Colors, c.Color) {
			errs = append(errs, fmt.Errorf("cluster %q: invalid color %q (one of %s)", c.Name, c.Color, strings.Join(config.Colors, ", ")))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return p, nil
}

func versionError(v int) error {
	return fmt.Errorf("version %d is not supported by this kubewarp (it reads version %d); run kubewarp update", v, CurrentVersion)
}

// CheckServer accepts https URLs in printable ASCII without credentials, so what is shown
// before the user confirms is what the clients connect to.
func CheckServer(s string) error {
	u, err := url.Parse(s)
	bad := strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' })
	if err != nil || bad || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("invalid server %q (like https://api.example.com:6443)", s)
	}
	return nil
}

// Encode writes a list that Parse reads.
func Encode(clusters []Cluster) ([]byte, error) {
	body, err := yaml.Marshal(Profile{Version: CurrentVersion, Clusters: clusters})
	if err != nil {
		return nil, err
	}
	data := append([]byte("# Cluster list for kubewarp, without logins. Add it with: kw import <this file>\n"), body...)
	if _, err := Parse(data); err != nil {
		return nil, err
	}
	return data, nil
}
