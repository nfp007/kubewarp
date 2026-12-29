// SPDX-License-Identifier: GPL-3.0-or-later

package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testEnv(t *testing.T, vars map[string]string, installed ...string) Env {
	t.Helper()
	return Env{
		Getenv:   func(k string) string { return vars[k] },
		LookPath: func(sh string) bool { return strings.Contains(strings.Join(installed, " "), sh) },
		GOOS:     "linux",
	}
}

func TestFileAndDetect(t *testing.T) {
	h := t.TempDir()
	env := testEnv(t, map[string]string{"HOME": h, "SHELL": "/usr/bin/zsh", "ZDOTDIR": h + "/zdot"}, "fish", "zsh")
	if got := File(env, "fish"); got != h+"/.config/fish/conf.d/kubewarp.fish" {
		t.Errorf("fish: %s", got)
	}
	if got := File(env, "zsh"); got != h+"/zdot/.zshrc" {
		t.Errorf("zsh: %s", got)
	}
	env.GOOS = "darwin"
	if got := File(env, "bash"); got != h+"/.bash_profile" {
		t.Errorf("bash on macOS: %s", got)
	}
	env.GOOS = "linux"
	ts := Detect(env)
	if len(ts) != 2 || ts[0].Shell != "zsh" || !ts[0].Login || ts[1].Shell != "fish" {
		t.Fatalf("detect: %+v", ts)
	}
	// An existing rc file counts even if the shell is not in PATH.
	if err := os.WriteFile(h+"/.bashrc", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if ts := Detect(env); len(ts) != 3 {
		t.Errorf("bashrc not detected: %+v", ts)
	}
}

func TestContentKeepsTheRest(t *testing.T) {
	tg := Target{Shell: "bash"}
	o := Options{}
	old := []byte("alias ll='ls -l'\nexport A=1") // no final newline
	added := Content(tg, old, o, false)
	if !strings.HasPrefix(string(added), "alias ll='ls -l'\nexport A=1\n\n"+BeginMarker) {
		t.Fatalf("append:\n%s", added)
	}
	if again := Content(tg, added, o, false); string(again) != string(added) {
		t.Errorf("second run changed the file:\n%s", again)
	}
	other := Content(tg, append(added, "export B=2\n"...), Options{Name: "k", NoGuard: true}, false)
	if !strings.Contains(string(other), "init bash --name k --no-guard") || !strings.HasSuffix(string(other), "export B=2\n") ||
		strings.Count(string(other), BeginMarker) != 1 {
		t.Errorf("replace:\n%s", other)
	}
	removed := Content(tg, other, o, true)
	if string(removed) != "alias ll='ls -l'\nexport A=1\n\nexport B=2\n" {
		t.Errorf("remove: %q", removed)
	}
}

func TestApplyKeepsSymlinkAndMode(t *testing.T) {
	h := t.TempDir()
	real := filepath.Join(h, "dotfiles", "zshrc")
	if err := os.MkdirAll(filepath.Dir(real), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte("setopt prompt_subst\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(h, ".zshrc")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	tg := Target{Shell: "zsh", File: link}
	if st, _ := Status(tg, Options{}); st != Missing {
		t.Errorf("before: %s", st)
	}
	if err := Apply(tg, Options{}, false); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink replaced")
	}
	fi, _ := os.Stat(real)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	data, _ := os.ReadFile(real)
	if !strings.HasPrefix(string(data), "setopt prompt_subst\n\n"+BeginMarker) {
		t.Errorf("content:\n%s", data)
	}
	if st, _ := Status(tg, Options{}); st != Current {
		t.Errorf("after: %s", st)
	}
	if st, _ := Status(tg, Options{NoGuard: true}); st != Outdated {
		t.Errorf("other options: %s", st)
	}
	if err := Apply(tg, Options{}, true); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(real)
	if string(data) != "setopt prompt_subst\n\n" {
		t.Errorf("after remove: %q", data)
	}
}

func TestFishFileAndLegacy(t *testing.T) {
	h := t.TempDir()
	env := testEnv(t, map[string]string{"HOME": h}, "fish")
	tg := Target{Shell: "fish", File: File(env, "fish")}
	if err := Apply(tg, Options{}, false); err != nil {
		t.Fatal(err)
	}
	if st, _ := Status(tg, Options{}); st != Current {
		t.Errorf("status %s", st)
	}
	if err := Apply(tg, Options{}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tg.File); err == nil {
		t.Error("fish file not removed")
	}

	fn := filepath.Join(h, ".config/fish/functions")
	if err := os.MkdirAll(fn, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"ks.fish": "function ks\nend\n", "oc.fish": "function oc\n  __ks_guard oc $argv\nend\n", "kubectl.fish": "function kubectl\nend\n",
	} {
		if err := os.WriteFile(filepath.Join(fn, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := Legacy(env)
	if len(got) != 2 || !strings.HasSuffix(got[0], "ks.fish") || !strings.HasSuffix(got[1], "oc.fish") {
		t.Errorf("legacy: %v", got)
	}
}

func TestInstalled(t *testing.T) {
	h := t.TempDir()
	for _, tc := range []struct {
		o    Options
		want string
	}{
		{Options{}, "function kw, guard on"},
		{Options{Name: "kw", NoGuard: true}, "function kw, guard off"},
	} {
		for _, sh := range []string{"fish", "zsh"} {
			tg := Target{Shell: sh, File: filepath.Join(h, sh+"rc")}
			if _, ok := Installed(tg); ok {
				t.Fatalf("%s: installed before Apply", sh)
			}
			if err := Apply(tg, tc.o, false); err != nil {
				t.Fatal(err)
			}
			o, ok := Installed(tg)
			if !ok || o.Describe() != tc.want {
				t.Errorf("%s %+v: got %q, %v; want %q", sh, tc.o, o.Describe(), ok, tc.want)
			}
			if err := Apply(tg, tc.o, true); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestInstalledPrompt(t *testing.T) {
	dir := t.TempDir()
	for _, o := range []Options{
		{Name: "kw", Prompt: "arrow", PromptRight: true},
		{Name: "k", NoGuard: true, Prompt: "none"},
		{Name: "kw"},
		{Name: "kw", Prompt: "plain", Path: "$HOME/.local/bin"},
	} {
		for _, sh := range []string{"fish", "zsh", "bash"} {
			tg := Target{Shell: sh, File: filepath.Join(dir, sh+"rc")}
			if err := Apply(tg, o, false); err != nil {
				t.Fatal(err)
			}
			if got, ok := Installed(tg); !ok || got != o {
				t.Errorf("%s %+v: got %+v", sh, o, got)
			}
			if st, _ := Status(tg, o); st != Current {
				t.Errorf("%s %+v: status %s", sh, o, st)
			}
		}
	}
	if got := (Options{Name: "kw", Prompt: "arrow", PromptRight: true}).Describe(); got != "function kw, guard on, prompt arrow + context right" {
		t.Errorf("Describe = %q", got)
	}
	if got := (Options{Name: "kw"}).Describe(); got != "function kw, guard on" {
		t.Errorf("Describe = %q", got)
	}
}

func TestPathText(t *testing.T) {
	env := testEnv(t, map[string]string{"HOME": "/home/me"})
	for dir, want := range map[string]string{
		"/home/me/.local/bin": "$HOME/.local/bin",
		"/home/me":            "$HOME",
		"/home/meg/bin":       "/home/meg/bin",
		"/opt/my tools/bin":   "/opt/my tools/bin",
		"/opt/$(id)":          "",
		"/opt/a:b":            "",
		"/opt/a\"b":           "",
		"bin":                 "",
	} {
		if got, ok := PathText(env, dir); got != want || ok != (want != "") {
			t.Errorf("%s: %q %v, want %q", dir, got, ok, want)
		}
	}
}

// A macOS login shell reads only the first of its files that exists: setup uses that one
// and never hides the user's.
func TestBashLoginFile(t *testing.T) {
	home := t.TempDir()
	env := Env{Getenv: func(k string) string { return map[string]string{"HOME": home}[k] }, LookPath: func(sh string) bool { return sh == "bash" }, GOOS: "darwin"}
	name := func() string { return filepath.Base(File(env, "bash")) }
	if name() != ".bash_profile" {
		t.Errorf("no file: %s", name())
	}
	profile := filepath.Join(home, ".profile")
	if err := os.WriteFile(profile, []byte("export A=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if name() != ".profile" {
		t.Errorf(".profile only: %s", name())
	}
	target, o := Target{Shell: "bash", File: profile}, Options{Name: "kw"}
	if err := Apply(target, o, false); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(profile)
	if !strings.Contains(string(data), `[ -n "${BASH_VERSION:-}" ] && command -v kubewarp`) {
		t.Errorf("other shells read .profile too:\n%s", data)
	}
	if st, err := Status(target, o); err != nil || st != Current {
		t.Errorf("status: %s %v", st, err)
	}
	if got, ok := Installed(target); !ok || got.Name != "kw" {
		t.Errorf("installed: %+v %v", got, ok)
	}
	// A .bash_profile made later hides it; both are found to be removed.
	if err := os.WriteFile(filepath.Join(home, ".bash_profile"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, d := range Detect(env) {
		files = append(files, filepath.Base(d.File))
	}
	if got := strings.Join(files, " "); got != ".bash_profile .profile" {
		t.Errorf("detected: %s", got)
	}
}
