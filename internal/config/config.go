// Package config reads and writes ~/.config/kubewarp/config.yaml.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/nfp007/kubewarp/internal/fsutil"
)

// CurrentVersion is the schema version this build writes. Older versions are migrated on
// load; newer ones are rejected.
const CurrentVersion = 1

// Cluster types.
const (
	TypeOpenShift  = "openshift"
	TypeKubernetes = "kubernetes"
)

// Types lists the valid cluster types.
var Types = []string{TypeOpenShift, TypeKubernetes}

// Colors lists the valid cluster colours.
var Colors = []string{"red", "green", "yellow", "blue", "magenta", "cyan", "orange", "white", "black"}

// DefaultColor is used when a cluster has no colour.
const DefaultColor = "blue"

var nameRE = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// ValidName reports whether name can be used as a cluster name (and file suffix).
func ValidName(name string) bool { return nameRE.MatchString(name) && name != "." && name != ".." }

// CheckNewName reports why name cannot be given to a new cluster. It is stricter than
// ValidName, which also accepts what existing lists may have.
func CheckNewName(name string) error {
	switch {
	case !ValidName(name):
		return fmt.Errorf("invalid name %q (allowed: A-Z a-z 0-9 . _ -)", name)
	case strings.HasPrefix(name, "-"):
		return fmt.Errorf("invalid name %q (it starts with -, like an option)", name)
	case name == "lock" || strings.HasSuffix(name, ".lock"):
		return fmt.Errorf("invalid name %q (oc and kubectl use config.%s as a lock file)", name, name)
	}
	return nil
}

// Cluster is one entry of the cluster list. Its kubeconfig is <kube dir>/config.<Name>.
type Cluster struct {
	Name  string `yaml:"name"`
	Type  string `yaml:"type"`
	Color string `yaml:"color,omitempty"`
	// Trusted lists the SHA-256 (hex) of server certificates the user accepted (API and
	// OAuth server); kubewarp added them to the kubeconfig's certificate-authority-data
	// and removes only those.
	Trusted Fingerprints `yaml:"trusted,omitempty,flow"`
	// Insecure: kubewarp switched certificate checks off in the kubeconfig
	// (insecure-skip-tls-verify) because the user asked for it.
	Insecure bool `yaml:"insecure,omitempty"`
	// Program identifies the login program of the kubeconfig that the user allowed
	// (kubeconfig.Info.ProgramID). Only programs kubewarp does not know need it.
	Program string `yaml:"program,omitempty"`
}

// Fingerprints is a list of certificate fingerprints. A single value (the form of
// earlier versions) is read as a list of one.
type Fingerprints []string

// UnmarshalYAML accepts a list or a single string.
func (f *Fingerprints) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*f = nil
		if n.Value != "" {
			*f = Fingerprints{n.Value}
		}
		return nil
	}
	var list []string
	if err := n.Decode(&list); err != nil {
		return err
	}
	*f = list
	return nil
}

// Config is the whole config file. The order of Clusters is the menu order.
type Config struct {
	Version     int         `yaml:"version"`
	Clusters    []Cluster   `yaml:"clusters"`
	Keys        KeyConfigs  `yaml:"keys,omitempty"`
	Diagnostics Diagnostics `yaml:"diagnostics,omitempty"`
}

// Diagnostics configures how unreachable clusters are explained.
type Diagnostics struct {
	// ProbeURL is fetched to tell "no network" from "cluster unreachable".
	ProbeURL string `yaml:"probeURL,omitempty"`
	// Teleport enables Teleport VNet checks (interface, tsh session) for hosts that do
	// not resolve or resolve to VNet addresses.
	Teleport bool `yaml:"teleport,omitempty"`
}

// KeyConfigs maps menu → action → keys. Listed actions replace their default keys.
type KeyConfigs map[string]map[string][]string

// New returns an empty config at the current schema version.
func New() *Config { return &Config{Version: CurrentVersion} }

// Load reads the config file. A missing file yields an empty config and exists=false.
func Load(path string) (cfg *Config, exists bool, err error) {
	data, err := os.ReadFile(path) //nolint:gosec // path comes from kubewarp's own resolution
	if errors.Is(err, fs.ErrNotExist) {
		return New(), false, nil
	}
	if err != nil {
		return nil, false, err
	}
	cfg = &Config{}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, true, fmt.Errorf("%s: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, true, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, true, nil
}

// Strict reads the config like Load, but unknown keys are errors. Load stays lenient so
// that an older kubewarp still reads a config written by a newer one; `kubewarp config
// check` and `kubewarp doctor` use Strict.
func Strict(path string) (*Config, error) {
	data, err := os.ReadFile(path) //nolint:gosec // path comes from kubewarp's own resolution
	if err != nil {
		return nil, err
	}
	cfg := &Config{}
	if err := yaml.Load(data, cfg, yaml.WithKnownFields()); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// Save validates and writes the config atomically. In an existing file it changes only
// what differs, so comments and keys this version does not know stay; a symlink and the
// file's mode stay too. A new file gets mode 0600.
func (c *Config) Save(path string) error {
	c.Version = CurrentVersion
	if err := c.Validate(); err != nil {
		return err
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	path, mode := fsutil.Target(path), fs.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	if old, err := os.ReadFile(path); err == nil { //nolint:gosec // kubewarp's own config
		if merged, ok := merge(old, data); ok {
			return fsutil.WriteAtomic(path, merged, mode)
		}
	}
	header := []byte("# kubewarp configuration — https://github.com/nfp007/kubewarp\n")
	return fsutil.WriteAtomic(path, append(header, data...), mode)
}

// Validate checks the schema version and every cluster entry.
func (c *Config) Validate() error {
	switch {
	case c.Version == 0:
		return errors.New("missing version")
	case c.Version > CurrentVersion:
		return fmt.Errorf("config version %d is newer than this kubewarp supports (%d); run kubewarp update", c.Version, CurrentVersion)
	}
	seen := map[string]bool{}
	var errs []error
	for i, cl := range c.Clusters {
		switch {
		case !ValidName(cl.Name):
			errs = append(errs, fmt.Errorf("clusters[%d]: invalid name %q (allowed: A-Z a-z 0-9 . _ -)", i, cl.Name))
		case seen[cl.Name]:
			errs = append(errs, fmt.Errorf("clusters[%d]: duplicate name %q", i, cl.Name))
		}
		seen[cl.Name] = true
		if !slices.Contains(Types, cl.Type) {
			errs = append(errs, fmt.Errorf("cluster %q: invalid type %q (one of %v)", cl.Name, cl.Type, Types))
		}
		if cl.Color != "" && !slices.Contains(Colors, cl.Color) {
			errs = append(errs, fmt.Errorf("cluster %q: invalid color %q (one of %v)", cl.Name, cl.Color, Colors))
		}
	}
	return errors.Join(errs...)
}

// Find returns the cluster with the given name.
func (c *Config) Find(name string) (Cluster, bool) {
	for _, cl := range c.Clusters {
		if cl.Name == name {
			return cl, true
		}
	}
	return Cluster{}, false
}

// ColorOf returns the cluster's colour or the default.
func (cl Cluster) ColorOf() string {
	if cl.Color == "" {
		return DefaultColor
	}
	return cl.Color
}
