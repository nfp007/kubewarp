// SPDX-License-Identifier: GPL-3.0-or-later

package scripts_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

var (
	fenceRE   = regexp.MustCompile("(?ms)^```.*?^```$")
	codeRE    = regexp.MustCompile("`[^`\n]*`")
	mdLinkRE  = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	htmlRE    = regexp.MustCompile(`(?:src|href)="([^"]+)"`)
	headingRE = regexp.MustCompile(`(?m)^#{1,6} +(.+?) *$`)
	linkedRE  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	// Links to the documentation in what kubewarp prints.
	printedRE = regexp.MustCompile(`https://github\.com/nfp007/kubewarp/blob/main/([^"\s)\x60]+)`)
)

// anchors returns the anchors GitHub gives the headings of a page.
func anchors(page string) map[string]bool {
	out, seen := map[string]bool{}, map[string]int{}
	for _, h := range headingRE.FindAllStringSubmatch(fenceRE.ReplaceAllString(page, ""), -1) {
		text := strings.ToLower(linkedRE.ReplaceAllString(h[1], "$1"))
		a := strings.Map(func(r rune) rune {
			switch {
			case r == ' ':
				return '-'
			case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r):
				return r
			}
			return -1
		}, text)
		n := seen[a]
		seen[a]++
		if n > 0 {
			a += "-" + strconv.Itoa(n)
		}
		out[a] = true
	}
	return out
}

// Every link between the pages of the documentation must lead to a file and a heading that
// exist, and so must the links that kubewarp prints. Other sites are not checked.
func TestLinks(t *testing.T) {
	root := ".."
	check := func(from, dir, link string) {
		file, anchor, _ := strings.Cut(link, "#")
		target := from
		if file != "" {
			target = filepath.Join(dir, file)
		}
		if _, err := os.Stat(target); err != nil {
			t.Errorf("%s: %s: no such file", from, link)
			return
		}
		if anchor == "" || filepath.Ext(target) != ".md" {
			return
		}
		page, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		if !anchors(string(page))[anchor] {
			t.Errorf("%s: %s: no such heading", from, link)
		}
	}
	links := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name == ".git" || name == "dist" || name == "bin" {
				return filepath.SkipDir
			}
			return nil
		}
		ext := filepath.Ext(path)
		if ext != ".md" && ext != ".go" && ext != ".sh" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range printedRE.FindAllStringSubmatch(string(data), -1) {
			if strings.HasSuffix(path, "links_test.go") {
				continue
			}
			links++
			check(path, root, m[1])
		}
		if ext != ".md" {
			return nil
		}
		text := codeRE.ReplaceAllString(fenceRE.ReplaceAllString(string(data), ""), "")
		for _, m := range append(mdLinkRE.FindAllStringSubmatch(text, -1), htmlRE.FindAllStringSubmatch(text, -1)...) {
			if strings.Contains(m[1], "://") || strings.HasPrefix(m[1], "mailto:") {
				continue
			}
			links++
			check(path, filepath.Dir(path), m[1])
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if links < 50 {
		t.Errorf("only %d links found: the test no longer sees them", links)
	}
}
