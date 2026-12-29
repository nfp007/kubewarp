// SPDX-License-Identifier: GPL-3.0-or-later

// Command licenses writes the licences of everything that is compiled into kubewarp:
// THIRD_PARTY_LICENSES with the full texts, for the release archives, and docs/licenses.md
// with a table (`mise run licenses`). It reads the module cache and the Go installation.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	textFile  = "THIRD_PARTY_LICENSES"
	tableFile = "docs/licenses.md"
)

// platforms of the releases (.goreleaser.yaml): they do not use the same modules.
var platforms = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"}

var fileRE = regexp.MustCompile(`(?i)^(licen[sc]e|copying|notice|patents)([.-].*)?$`)

type part struct {
	name, version string
	dir           string
	files         []string // relative to dir
	license       string
}

func main() {
	text, table, err := generate(".")
	if err == nil {
		err = errors.Join(os.WriteFile(textFile, text, 0o644), os.WriteFile(tableFile, table, 0o644)) //nolint:gosec // public files
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "licenses:", err)
		os.Exit(1)
	}
}

// generate returns the content of both files for the module in root.
func generate(root string) (text, table []byte, err error) {
	parts, err := parts(root)
	if err != nil {
		return nil, nil, err
	}
	var b, t bytes.Buffer
	fmt.Fprint(&b, "Licences of the software that is compiled into kubewarp. kubewarp itself is under the\n"+
		"GNU General Public License, version 3 or later: see LICENSE.\n\n"+
		"Made by `mise run licenses`, do not edit.\n\n")
	fmt.Fprint(&t, "# Licences\n\n"+
		"kubewarp is free software: Copyright (C) 2026 Radovan Makovsky, under the\n"+
		"[GNU General Public License](../LICENSE), version 3 or later (GPL-3.0-or-later). It comes without\n"+
		"any warranty.\n\n"+
		"It contains the software below, each part under its own licence. The full texts are in\n"+
		"[THIRD_PARTY_LICENSES](../THIRD_PARTY_LICENSES), which is also in every release archive.\n\n"+
		"| Software | Version | Licence |\n|---|---|---|\n")
	for _, p := range parts {
		fmt.Fprintf(&b, "  %s %s: %s\n", p.name, p.version, p.license)
		fmt.Fprintf(&t, "| %s | %s | %s |\n", p.name, p.version, p.license)
	}
	fmt.Fprint(&t, "\nPrograms such as `oc`, `kubectl`, `git` and `aws` are not part of kubewarp: it only starts those\n"+
		"you have installed.\n\n"+
		"This page is made by `mise run licenses`; do not edit it.\n")
	for _, p := range parts {
		for _, f := range p.files {
			data, err := os.ReadFile(filepath.Join(p.dir, f)) //nolint:gosec // a licence file of a module in use
			if err != nil {
				return nil, nil, err
			}
			line := strings.Repeat("=", 80)
			fmt.Fprintf(&b, "\n%s\n%s %s: %s\n%s\n\n%s\n", line, p.name, p.version, filepath.ToSlash(f), line,
				strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n")))
		}
	}
	return b.Bytes(), t.Bytes(), nil
}

// parts lists the Go standard library and the modules in use, sorted by name.
func parts(root string) ([]part, error) {
	env, err := goOutput(root, nil, "env", "GOROOT", "GOVERSION")
	if err != nil {
		return nil, err
	}
	goroot, version, _ := strings.Cut(strings.TrimSpace(string(env)), "\n")
	std := part{name: "Go standard library", version: version, dir: goroot}
	if err := std.read(map[string]bool{goroot: true}); err != nil {
		return nil, err
	}
	mods, dirs := map[string]part{}, map[string]map[string]bool{}
	for _, pl := range platforms {
		goos, goarch, _ := strings.Cut(pl, "/")
		out, err := goOutput(root, []string{"GOOS=" + goos, "GOARCH=" + goarch, "CGO_ENABLED=0"}, "list", "-deps", "-json=Dir,Module", "./cmd/kubewarp")
		if err != nil {
			return nil, err
		}
		for dec := json.NewDecoder(bytes.NewReader(out)); ; {
			var pkg struct {
				Dir    string
				Module *struct {
					Path, Version, Dir string
					Main               bool
				}
			}
			if err := dec.Decode(&pkg); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return nil, err
			}
			m := pkg.Module
			if m == nil || m.Main {
				continue
			}
			mods[m.Path] = part{name: m.Path, version: m.Version, dir: m.Dir}
			if dirs[m.Path] == nil {
				dirs[m.Path] = map[string]bool{}
			}
			// A package may have a licence of its own, in its directory or one above it.
			for d := pkg.Dir; ; d = filepath.Dir(d) {
				dirs[m.Path][d] = true
				if d == m.Dir || len(d) <= len(m.Dir) {
					break
				}
			}
		}
	}
	list := []part{}
	for name, p := range mods {
		if err := p.read(dirs[name]); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	slices.SortFunc(list, func(a, b part) int { return strings.Compare(a.name, b.name) })
	return append([]part{std}, list...), nil
}

// read finds the licence files of p in dirs and says which licence they are.
func (p *part) read(dirs map[string]bool) error {
	var kinds []string
	for d := range dirs {
		entries, err := os.ReadDir(d)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.IsDir() || !fileRE.MatchString(e.Name()) || strings.HasSuffix(e.Name(), ".go") {
				continue
			}
			rel, err := filepath.Rel(p.dir, filepath.Join(d, e.Name()))
			if err != nil {
				return err
			}
			p.files = append(p.files, rel)
			data, err := os.ReadFile(filepath.Join(d, e.Name())) //nolint:gosec // a licence file of a module in use
			if err != nil {
				return err
			}
			if k := kind(string(data)); k != "" && !slices.Contains(kinds, k) {
				kinds = append(kinds, k)
			} else if low := strings.ToLower(e.Name()); k == "" && !strings.HasPrefix(low, "notice") && !strings.HasPrefix(low, "patents") {
				return fmt.Errorf("%s: unknown licence in %s: check that it fits the GPL and add it to kind()", p.name, rel)
			}
		}
	}
	if len(kinds) == 0 {
		return fmt.Errorf("%s: no licence found", p.name)
	}
	slices.Sort(p.files)
	slices.Sort(kinds)
	p.license = strings.Join(kinds, ", ")
	return nil
}

// kind returns the SPDX name of a licence text, "" if it is none of those known to fit
// GPL-3.0-or-later.
func kind(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	switch {
	case strings.Contains(text, "Apache License Version 2.0"):
		return "Apache-2.0"
	case strings.Contains(text, "Permission is hereby granted, free of charge, to any person obtaining a copy"):
		return "MIT"
	case strings.Contains(text, "Redistribution and use in source and binary forms"):
		if strings.Contains(text, "advertising materials") {
			return "" // BSD-4-Clause does not fit
		}
		if strings.Contains(text, "endorse or promote products") {
			return "BSD-3-Clause"
		}
		return "BSD-2-Clause"
	}
	return ""
}

func goOutput(dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...) //nolint:gosec // fixed arguments
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w\n%s", args[0], err, stderr.String())
	}
	return out, nil
}
