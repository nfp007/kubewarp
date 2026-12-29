// SPDX-License-Identifier: GPL-3.0-or-later

// Command docimages draws the pictures of the documentation except the menu into a folder
// (`mise run screenshot`). They show what kubewarp's own code prints for made-up clusters, in
// a home directory made for it: no real kubeconfig, config or cluster is touched.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: docimages <folder>")
		os.Exit(2)
	}
	if err := draw(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "docimages:", err)
		os.Exit(1)
	}
}

// tempName is in the name of every temporary folder.
const tempName = "docimages"

func draw(dir string) error {
	pictures := []struct {
		name string
		make func() (string, error)
	}{
		{"prompt", inWindow(promptLines)},
		{"team", func() (string, error) { return teamDiagram(), nil }},
		{"import", inWindow(importPicker)},
		{"manage", inWindow(manageScreen)},
		{"setup", inWindow(setupSteps)},
		{"certificate", inWindow(certificateDialog)},
		{"sync", inWindow(syncOutput)},
	}
	for _, p := range pictures {
		svg, err := p.make()
		if err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		if strings.Contains(svg, tempName) {
			return fmt.Errorf("%s: it would show a temporary folder", p.name)
		}
		if err := os.WriteFile(filepath.Join(dir, p.name+".svg"), []byte(svg), 0o644); err != nil { //nolint:gosec // a picture for everyone
			return err
		}
	}
	return nil
}

func inWindow(text func() (string, error)) func() (string, error) {
	return func() (string, error) {
		s, err := text()
		if err != nil {
			return "", err
		}
		return window(s), nil
	}
}
