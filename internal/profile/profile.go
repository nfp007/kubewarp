// SPDX-License-Identifier: GPL-3.0-or-later

// Package profile reads and writes a shared cluster list: a YAML file, local or behind
// https, with a team's clusters. It never holds credentials. Version 1 has names, types,
// API servers and colours; version 2 (see list.go) adds IDs and connection settings.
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

// CurrentVersion is the newest file format version this build reads, and the one it writes.
const CurrentVersion = 2

// MaxSize is the most a list may hold, in bytes.
const MaxSize = 1 << 20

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

// read returns the content of src and its name for messages.
func read(ctx context.Context, client *http.Client, src string) (data []byte, name string, err error) {
	if !strings.Contains(src, "://") {
		data, err = ReadFile(src)
		return data, src, err
	}
	a, err := Fetch(ctx, client, src, "")
	return a.Data, ShownAddress(src), err
}

// ShownAddress returns an https address without user info and query, which may hold a token.
func ShownAddress(src string) string {
	u, err := url.Parse(src)
	if err != nil || u.Host == "" {
		return "the address"
	}
	return u.Scheme + "://" + u.Host + u.Path
}

// Answer is what a web server sent for a list.
type Answer struct {
	Data []byte
	ETag string
	// Unchanged: the server has nothing newer than the ETag of the request; no Data.
	Unchanged bool
	// Unsized: nothing in the answer tells its length, so one that was cut off cannot be
	// told from a complete one.
	Unsized bool
}

// Fetch loads the list at the https address src. etag is that of an earlier answer, or "".
// Errors never hold user info or the query of an address.
func Fetch(ctx context.Context, client *http.Client, src, etag string) (Answer, error) {
	u, err := url.Parse(src)
	if err != nil || u.Host == "" {
		return Answer{}, errors.New("not a valid address")
	}
	name := ShownAddress(src)
	if u.Scheme != "https" {
		return Answer{}, fmt.Errorf("%s: only https addresses are allowed", name)
	}
	c := *client
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		r.Header.Del("Referer") // would hand the query to the other server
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
		return Answer{}, fmt.Errorf("%s: not a valid address", name)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := c.Do(req)
	if err != nil {
		var ue *url.Error // its text holds the whole address
		if errors.As(err, &ue) {
			err = ue.Err
		}
		if strings.Contains(err.Error(), "Location header") { // holds the other address
			err = errors.New("redirected to an invalid address")
		}
		return Answer{}, fmt.Errorf("cannot load %s: %w", name, err)
	}
	defer resp.Body.Close()
	if etag != "" && resp.StatusCode == http.StatusNotModified {
		return Answer{ETag: etag, Unchanged: true}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return Answer{}, fmt.Errorf("cannot load %s: the server answered %s", name, clean.Short(resp.Status, 100))
	}
	data, err := limited(resp.Body, name)
	if err != nil {
		return Answer{}, err
	}
	return Answer{
		Data: data, ETag: resp.Header.Get("ETag"),
		Unsized: resp.ProtoMajor < 2 && resp.ContentLength < 0 && len(resp.TransferEncoding) == 0 && !resp.Uncompressed,
	}, nil
}

// ReadFile reads a list on disk.
func ReadFile(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // a file the user chose
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return limited(f, path)
}

func limited(r io.Reader, name string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxSize+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", name, err)
	}
	if len(data) > MaxSize {
		return nil, fmt.Errorf("%s is too large for a cluster list", name)
	}
	return data, nil
}

// Parse checks data strictly and fills in missing types and colours.
func Parse(data []byte) (*Profile, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("not a cluster list: it is empty")
	}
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
	if head.Version == 2 {
		return parseList(data)
	}
	if head.Version == 1 {
		docs, err := documents(data)
		if err == nil {
			err = oneDocument(docs)
		}
		if err != nil {
			return nil, err
		}
	}
	var v1 struct {
		Version  int `yaml:"version"`
		Clusters []struct {
			Name   string `yaml:"name"`
			Type   string `yaml:"type"` // empty: guessed from the server URL
			Server string `yaml:"server"`
			Color  string `yaml:"color,omitempty"`
		} `yaml:"clusters"`
	}
	if err := yaml.Load(data, &v1, yaml.WithKnownFields()); err != nil {
		return nil, fmt.Errorf("not a valid cluster list: %s", clean.Text(err.Error()))
	}
	p := &Profile{Version: v1.Version}
	for _, c := range v1.Clusters {
		p.Clusters = append(p.Clusters, Cluster{Name: c.Name, Type: c.Type, Server: c.Server, Color: c.Color})
	}
	switch {
	case p.Version == 0:
		return nil, errors.New("not a cluster list: version: 1 is missing")
	case p.Version != 1:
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
		errs = append(errs, c.check()...)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return p, nil
}

// check checks what every cluster has and fills in a missing type and colour.
func (c *Cluster) check() (errs []error) {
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
	return errs
}

func versionError(v int) error {
	return fmt.Errorf("version %d is not supported by this kubewarp (it reads up to version %d); run kubewarp update", v, CurrentVersion)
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
