// SPDX-License-Identifier: GPL-3.0-or-later

// Package config reads and writes ~/.config/kubewarp/config.yaml.
package config

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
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
	case strings.EqualFold(name, "lock") || strings.HasSuffix(strings.ToLower(name), ".lock"): // some file systems do not tell a from A
		return fmt.Errorf("invalid name %q (oc and kubectl use config.%s as a lock file)", name, name)
	}
	return nil
}

// Reserved reports whether name is one of the reserved names, in small or capital letters.
func Reserved(names []string, name string) bool {
	return slices.ContainsFunc(names, func(r string) bool { return strings.EqualFold(r, name) })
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
	// ID identifies the cluster in shared lists, whatever its name is. Source is the ID of
	// the shared list that keeps it up to date; without it the cluster is the user's own
	// and no sync changes it.
	ID     string `yaml:"id,omitempty"`
	Source string `yaml:"source,omitempty"`
	// Clone: made by kw clone. That it has the same server as a cluster of a shared list is
	// meant so: a sync reports nothing about it and does not offer to link it.
	Clone bool `yaml:"clone,omitempty"`
	// Unused: a list has set the server or the login of this cluster, and the user has not
	// switched or logged in to it since. Until then no check calls its login program: that
	// would give the server a token without the user having chosen it.
	Unused bool `yaml:"unused,omitempty"`
	// Description and Labels come from a shared list or the user.
	Description string            `yaml:"description,omitempty"`
	Labels      map[string]string `yaml:"labels,omitempty,flow"`
}

// Sync modes: what an automatic sync does.
const (
	SyncOn     = "on"     // applies the changes
	SyncNotify = "notify" // only says that there are some
	SyncOff    = "off"
)

// SyncModes lists the valid modes.
var SyncModes = []string{SyncOn, SyncNotify, SyncOff}

// Sync holds the settings for shared lists.
type Sync struct {
	Mode string `yaml:"mode,omitempty"` // empty: on
}

// Update modes: what kubewarp does when it finds a newer version of itself.
const (
	UpdateNotify = "notify" // says so
	UpdateAuto   = "auto"   // installs it
	UpdateOff    = "off"    // it does not look for one
)

// UpdateModes lists the valid modes, the default first.
var UpdateModes = []string{UpdateNotify, UpdateAuto, UpdateOff}

// Update holds the setting for new versions of kubewarp.
type Update struct {
	Mode string `yaml:"mode,omitempty"` // empty: notify
}

// Source is a shared cluster list that this setup follows.
type Source struct {
	ID   string `yaml:"id"`             // the ID in the list itself
	From string `yaml:"from"`           // where to read it
	Mode string `yaml:"mode,omitempty"` // overrides Sync.Mode
	// Branch and Path are for Git, Profile and Endpoint for S3.
	Branch   string `yaml:"branch,omitempty"`
	Path     string `yaml:"path,omitempty"`
	Profile  string `yaml:"profile,omitempty"`
	Endpoint string `yaml:"endpoint,omitempty"`
	// Deleted are clusters of the list that the user deleted: they do not come back.
	Deleted []Deleted `yaml:"deleted,omitempty"`
}

// HoldsLogin reports whether the address may hold a token or password: in its user info
// (a user name alone is none for ssh) or its query.
func (s Source) HoldsLogin() bool {
	u, err := url.Parse(s.From)
	if err != nil {
		return strings.Contains(s.From, "://") // to be safe
	}
	if u.Host == "" {
		return false
	}
	_, password := u.User.Password()
	return password || u.RawQuery != "" || u.User != nil && strings.HasSuffix(u.Scheme, "https")
}

// Deleted is a cluster of a shared list that the user does not want.
type Deleted struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
}

// MaxID is the longest ID.
const MaxID = 80

var idRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidID reports whether id can identify a cluster or a list. IDs are used in file names.
func ValidID(id string) bool { return len(id) <= MaxID && idRE.MatchString(id) }

// ModeOf returns what an automatic sync does with the list src.
func (c *Config) ModeOf(src Source) string {
	switch {
	case src.Mode != "":
		return src.Mode
	case c.Sync.Mode != "":
		return c.Sync.Mode
	}
	return SyncOn
}

// UpdateMode returns what kubewarp does about new versions.
func (c *Config) UpdateMode() string { return cmp.Or(c.Update.Mode, UpdateNotify) }

// FindSource returns the index of the list with the ID id, -1 if there is none.
func (c *Config) FindSource(id string) int {
	return slices.IndexFunc(c.Sources, func(s Source) bool { return s.ID == id })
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
	Sync        Sync        `yaml:"sync,omitempty"`
	Sources     []Source    `yaml:"sources,omitempty"`
	Update      Update      `yaml:"update,omitempty"`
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
	if slices.ContainsFunc(c.Sources, Source.HoldsLogin) {
		mode &= 0o600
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
	mode := func(where, m string, modes []string) {
		if m != "" && !slices.Contains(modes, m) {
			errs = append(errs, fmt.Errorf("%s: invalid mode %q (one of %v)", where, m, modes))
		}
	}
	mode("sync", c.Sync.Mode, SyncModes)
	mode("update", c.Update.Mode, UpdateModes)
	for i, s := range c.Sources {
		where := fmt.Sprintf("sources[%d]", i)
		mode(where, s.Mode, SyncModes)
		switch {
		case !ValidID(s.ID):
			errs = append(errs, fmt.Errorf("%s: invalid id %q", where, s.ID))
		case c.FindSource(s.ID) != i:
			errs = append(errs, fmt.Errorf("%s: duplicate id %q", where, s.ID))
		case s.From == "":
			errs = append(errs, fmt.Errorf("%s: from is missing", where))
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
