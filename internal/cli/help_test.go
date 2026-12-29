// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"slices"
	"strings"
	"testing"
)

// kw help and the completion are written by hand: both must name every command of the kw
// function, and no other.
func TestHelpNamesEveryCommand(t *testing.T) {
	f := newFixture(t)
	for _, c := range ksSubcommands {
		if code := f.run(c, "--help"); code != ExitOK {
			t.Errorf("%s is no command: %d %s", c, code, f.stderr.String())
		}
	}
	want := append([]string{"none", "manage", "new", "help"}, ksSubcommands...)

	var help, completion []string
	for _, h := range ksHelp {
		for _, w := range strings.Fields(h[0]) {
			if strings.ContainsAny(w[:1], "<[") {
				break // arguments and options follow
			}
			help = append(help, strings.TrimSuffix(w, ","))
		}
	}
	f.run("import")
	f.run("shell", "complete", "1")
	for line := range strings.Lines(f.stdout.String()) {
		if w, _, _ := strings.Cut(line, "\t"); w != "dev" && w != "prod" { // the clusters
			completion = append(completion, w)
		}
	}
	for name, got := range map[string][]string{"kw help": help, "the completion": completion} {
		for _, c := range want {
			if !slices.Contains(got, c) {
				t.Errorf("%s lacks %q", name, c)
			}
		}
		for _, c := range got {
			if !slices.Contains(want, c) {
				t.Errorf("%s names %q, which is no command", name, c)
			}
		}
	}
}

// kw help promises --help for every command. The shell evaluates stdout, so it stays empty.
func TestCommandHelp(t *testing.T) {
	f := newFixture(t)
	for _, c := range append([]string{"none", "manage", "new", "help"}, ksSubcommands...) {
		if code := f.run("shell", "bash", c, "--help"); code != ExitOK || f.stdout.Len() != 0 || f.stderr.Len() == 0 || f.menuShown {
			t.Errorf("%s --help: %d stdout %q stderr %q", c, code, f.stdout.String(), f.stderr.String())
		}
	}
}
