// SPDX-License-Identifier: GPL-3.0-or-later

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

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
)

// Result describes what Import changed.
type Result struct {
	Added   []config.Cluster  // appended to the config, in order
	Missing []string          // in the config, but their kubeconfig file is gone
	Skipped []Found           // not added, see Problem and Backup
	Program map[string]string // the login programs of the added ones, by name
}

// Found is a config.<name> file that the cluster list does not have.
type Found struct {
	config.Cluster
	Server  string
	Program string // the login program its kubeconfig runs
	Problem string // why it cannot be added
	Backup  bool   // named like a backup copy: added only when the user picks it
}

// Reason says why Import leaves the file out, "" if it does not.
func (f Found) Reason() string {
	if f.Problem == "" && f.Backup {
		return "looks like a backup copy; to add it anyway, use the manage menu"
	}
	return f.Problem
}

// Import appends the kubeconfigs in kubeDir that cfg does not list yet (see Scan) and
// reports those it left out and the listed clusters whose kubeconfig file is gone.
func Import(cfg *config.Config, kubeDir string, reserved []string) (Result, error) {
	found, names, err := scan(cfg, kubeDir, reserved)
	if err != nil {
		return Result{}, err
	}
	var res Result
	for _, cl := range cfg.Clusters {
		if !slices.Contains(names, cl.Name) && !slices.ContainsFunc(names, func(n string) bool { return SameFile(kubeDir, n, cl.Name) }) {
			res.Missing = append(res.Missing, cl.Name)
		}
	}
	for _, f := range found {
		if f.Reason() != "" {
			res.Skipped = append(res.Skipped, f)
			continue
		}
		res.Added = append(res.Added, f.Cluster)
		if f.Program != "" {
			if res.Program == nil {
				res.Program = map[string]string{}
			}
			res.Program[f.Name] = f.Program
		}
	}
	cfg.Clusters = append(cfg.Clusters, res.Added...)
	return res, nil
}

// Scan returns the config.<name> files in kubeDir that cfg does not list, without
// changing cfg. reserved are the names no cluster can have. Order: names in the legacy
// order file first, then alphabetical. Type: legacy meta file, else guessed from the
// server URL. Colour: legacy colour file, else the default.
func Scan(cfg *config.Config, kubeDir string, reserved []string) ([]Found, error) {
	found, _, err := scan(cfg, kubeDir, reserved)
	return found, err
}

// backup reports whether name is that of a copy: config.bak, config.prod.old, …
func backup(name string) bool {
	switch name[strings.LastIndexByte(name, '.')+1:] {
	case "bak", "backup", "old", "orig", "save", "swp", "tmp":
		return true
	}
	return false
}

// scan also returns the names of all files, listed ones included.
func scan(cfg *config.Config, kubeDir string, reserved []string) (found []Found, names []string, err error) {
	names, err = kubeconfig.Discover(kubeDir)
	if err != nil {
		return nil, nil, err
	}
	types := readKV(filepath.Join(kubeDir, ".config_meta"))
	colors := readKV(filepath.Join(kubeDir, ".config_colors"))
	order := readLines(filepath.Join(kubeDir, ".config_order"))
	for _, name := range ordered(names, order) {
		if slices.ContainsFunc(cfg.Clusters, func(cl config.Cluster) bool { return cl.Name == name || SameFile(kubeDir, name, cl.Name) }) {
			continue
		}
		file := filepath.Join(kubeDir, "config."+name)
		info, readErr := kubeconfig.Read(file)
		f := Found{
			Cluster: config.Cluster{Name: name, Type: typeOf(types[name], info.Server), Color: colors[name]},
			Server:  info.Server,
			Program: info.Program(),
			Backup:  backup(name),
		}
		if !slices.Contains(config.Colors, f.Color) {
			f.Color = config.DefaultColor
		}
		switch nameErr := config.CheckNewName(name); {
		case nameErr != nil:
			f.Name, f.Problem = clean.Line(name), nameErr.Error()
		case config.Reserved(reserved, name):
			f.Problem = "the name is reserved for a command (rename the file)"
		case readErr != nil:
			f.Problem = clean.Line(strings.TrimPrefix(readErr.Error(), file+": "))
		}
		found = append(found, f)
	}
	return found, names, nil
}

// SameFile reports whether two names that differ only in case mean one kubeconfig, as on the
// usual file system of macOS.
func SameFile(kubeDir, a, b string) bool {
	if !strings.EqualFold(a, b) {
		return false
	}
	fa, err := os.Lstat(filepath.Join(kubeDir, "config."+a))
	if err != nil {
		return false
	}
	fb, err := os.Lstat(filepath.Join(kubeDir, "config."+b))
	return err == nil && os.SameFile(fa, fb)
}

func typeOf(legacy, server string) string {
	switch legacy {
	case config.TypeOpenShift:
		return config.TypeOpenShift
	case "k8s", config.TypeKubernetes:
		return config.TypeKubernetes
	}
	if kubeconfig.LooksLikeOpenShift(server) {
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
