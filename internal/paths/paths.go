// Package paths resolves where kubewarp keeps its files. All locations follow the XDG base
// directory variables on every platform, so Linux and macOS behave the same.
package paths

import (
	"errors"
	"path/filepath"
)

// Paths holds the resolved directories.
type Paths struct {
	KubeDir   string // per-cluster kubeconfigs: <KubeDir>/config.<name>
	ConfigDir string // config.yaml
	CacheDir  string // status cache
	StateDir  string // placeholder kubeconfig for "no cluster selected"
}

// FromEnv resolves the paths from environment variables. KUBEWARP_KUBE_DIR overrides the
// kubeconfig directory (default ~/.kube).
func FromEnv(getenv func(string) string) (Paths, error) {
	home := getenv("HOME")
	if home == "" {
		return Paths{}, errors.New("HOME is not set")
	}
	xdg := func(name, fallback string) string {
		if v := getenv(name); filepath.IsAbs(v) {
			return v
		}
		return filepath.Join(home, fallback)
	}
	kube := getenv("KUBEWARP_KUBE_DIR")
	if kube == "" {
		kube = filepath.Join(home, ".kube")
	}
	return Paths{
		KubeDir:   kube,
		ConfigDir: filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "kubewarp"),
		CacheDir:  filepath.Join(xdg("XDG_CACHE_HOME", ".cache"), "kubewarp"),
		StateDir:  filepath.Join(xdg("XDG_STATE_HOME", filepath.Join(".local", "state")), "kubewarp"),
	}, nil
}

// ConfigFile is the user's config.yaml.
func (p Paths) ConfigFile() string { return filepath.Join(p.ConfigDir, "config.yaml") }

// KubeConfig is the kubeconfig file of one cluster.
func (p Paths) KubeConfig(name string) string { return filepath.Join(p.KubeDir, "config."+name) }

// NoneFile is the placeholder kubeconfig used when no cluster is selected.
func (p Paths) NoneFile() string { return filepath.Join(p.StateDir, "none.kubeconfig") }

// StatusDir holds one status file per cluster.
func (p Paths) StatusDir() string { return filepath.Join(p.CacheDir, "status") }
