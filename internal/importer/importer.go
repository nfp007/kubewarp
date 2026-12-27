// Package importer adds existing per-cluster kubeconfigs (<kube dir>/config.<name>) to
// the kubewarp config.
//
// It also reads the side files of the shell tool kubewarp replaces, when present:
// .config_meta (name:type), .config_colors (name:colour) and .config_order (one name per
// line). Clusters already in the config are left unchanged.
package importer

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
)

// Result describes what Import changed.
type Result struct {
	Added   []config.Cluster // appended to the config, in order
	Missing []string         // in the config, but their kubeconfig file is gone
}

// Import appends every kubeconfig in kubeDir that cfg does not list yet (see Pending)
// and reports the listed clusters whose kubeconfig file is gone.
func Import(cfg *config.Config, kubeDir string) (Result, error) {
	names, err := kubeconfig.Discover(kubeDir, config.ValidName)
	if err != nil {
		return Result{}, err
	}
	var res Result
	for _, cl := range cfg.Clusters {
		if !slices.Contains(names, cl.Name) {
			res.Missing = append(res.Missing, cl.Name)
		}
	}
	res.Added = pending(cfg, kubeDir, names)
	cfg.Clusters = append(cfg.Clusters, res.Added...)
	return res, nil
}

// Pending returns the kubeconfigs in kubeDir that cfg does not list, as clusters, without
// changing cfg. Order: names in the legacy order file first, then alphabetical. Type:
// legacy meta file, else guessed from the server URL. Colour: legacy colour file, else
// the default.
func Pending(cfg *config.Config, kubeDir string) ([]config.Cluster, error) {
	names, err := kubeconfig.Discover(kubeDir, config.ValidName)
	if err != nil {
		return nil, err
	}
	return pending(cfg, kubeDir, names), nil
}

func pending(cfg *config.Config, kubeDir string, names []string) []config.Cluster {
	types := readKV(filepath.Join(kubeDir, ".config_meta"))
	colors := readKV(filepath.Join(kubeDir, ".config_colors"))
	order := readLines(filepath.Join(kubeDir, ".config_order"))
	var out []config.Cluster
	for _, name := range ordered(names, order) {
		if _, ok := cfg.Find(name); ok {
			continue
		}
		cl := config.Cluster{
			Name:  name,
			Type:  typeOf(types[name], filepath.Join(kubeDir, "config."+name)),
			Color: colors[name],
		}
		if !slices.Contains(config.Colors, cl.Color) {
			cl.Color = config.DefaultColor
		}
		out = append(out, cl)
	}
	return out
}

func typeOf(legacy, path string) string {
	switch legacy {
	case config.TypeOpenShift:
		return config.TypeOpenShift
	case "k8s", config.TypeKubernetes:
		return config.TypeKubernetes
	}
	if info, err := kubeconfig.Read(path); err == nil && kubeconfig.LooksLikeOpenShift(info.Server) {
		return config.TypeOpenShift
	}
	return config.TypeKubernetes
}

// ordered returns names sorted by their position in order; names not in order follow in
// their given (alphabetical) order.
func ordered(names, order []string) []string {
	out := make([]string, 0, len(names))
	for _, n := range order {
		if slices.Contains(names, n) && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	for _, n := range names {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

func readLines(path string) []string {
	f, err := os.Open(path) //nolint:gosec // fixed file name inside the kube dir
	if err != nil {
		return nil
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

func readKV(path string) map[string]string {
	m := map[string]string{}
	for _, l := range readLines(path) {
		if k, v, ok := strings.Cut(l, ":"); ok {
			m[k] = v
		}
	}
	return m
}
