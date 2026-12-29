// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/testutil"
	"github.com/nfp007/kubewarp/internal/version"
)

// installed puts a stand-in kubewarp binary into the fixture's ~/.local/bin.
func installed(t *testing.T, f *fixture, v string) {
	t.Helper()
	old := version.Version
	version.Version = v
	t.Cleanup(func() { version.Version = old })
	f.h.Write(t, ".local/bin/kubewarp", "old binary")
	f.exe = filepath.Join(f.h.Dir, ".local/bin/kubewarp")
}

func TestUpdate(t *testing.T) {
	f := newFixture(t)
	installed(t, f, "0.9.0")
	rel := testutil.Release(t, "0.10.0", "new binary")
	f.h.Setenv("KUBEWARP_BASE_URL", rel)

	if code := f.run("update", "--check"); code != ExitOK || !strings.Contains(f.stdout.String(), "0.10.0 is available (you have 0.9.0)") || f.h.Read(t, ".local/bin/kubewarp") != "old binary" {
		t.Fatalf("--check: %d %s%s", code, f.stdout.String(), f.stderr.String())
	}

	// A damaged download changes nothing.
	sums := filepath.Join(rel, "checksums.txt")
	good, err := os.ReadFile(sums)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sums, []byte(strings.Repeat("0", 64)+"  kubewarp_0.10.0_linux_amd64.tar.gz\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := f.run("update"); code != ExitError || !strings.Contains(f.stderr.String(), "checksum mismatch") || f.h.Read(t, ".local/bin/kubewarp") != "old binary" {
		t.Errorf("bad checksum: %d %s", code, f.stderr.String())
	}
	if err := os.WriteFile(sums, good, 0o600); err != nil {
		t.Fatal(err)
	}

	// Called through a symlink: the file is replaced, the link stays.
	link := filepath.Join(f.h.Dir, "kubewarp-link")
	if err := os.Symlink(f.exe, link); err != nil {
		t.Fatal(err)
	}
	f.exe = link
	if code := f.run("update"); code != ExitOK || f.h.Read(t, ".local/bin/kubewarp") != "new binary" {
		t.Fatalf("update: %d %s", code, f.stderr.String())
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Error("symlink replaced")
	}
	if st, err := os.Stat(link); err != nil || st.Mode().Perm() != 0o755 {
		t.Errorf("mode: %v", st.Mode())
	}

	// Same or newer than the latest release, and builds from source: nothing to do.
	for v, want := range map[string]string{"0.10.0": "up to date", "1.0.0": "up to date", "dev": "built from source"} {
		installed(t, f, v)
		f.run("update")
		if !strings.Contains(f.stdout.String()+f.stderr.String(), want) || f.h.Read(t, ".local/bin/kubewarp") != "old binary" {
			t.Errorf("%s: %s%s", v, f.stdout.String(), f.stderr.String())
		}
	}
}

func TestUninstall(t *testing.T) {
	f := newFixture(t)
	installed(t, f, "0.9.0")
	f.h.Write(t, ".zshrc", "export A=1\n")
	f.run("import")
	f.run("setup", "--yes", "--shell", "zsh,fish")
	kube := f.h.Read(t, ".kube/config.prod")
	exists := func(rel string) bool { _, err := os.Stat(filepath.Join(f.h.Dir, rel)); return err == nil }
	intact := func() bool {
		return exists(".local/bin/kubewarp") && exists(".config/fish/conf.d/kubewarp.fish") && strings.Contains(f.h.Read(t, ".zshrc"), "kubewarp")
	}

	if code := f.run("uninstall"); code != ExitError || !intact() {
		t.Fatalf("no terminal: %d %s", code, f.stderr.String())
	}
	f.interactive, f.stdin = true, "\n"
	if code := f.run("uninstall"); code != ExitOK || !intact() || !strings.Contains(f.stderr.String(), "Nothing removed") {
		t.Fatalf("Enter must not remove: %d %s", code, f.stderr.String())
	}
	for _, want := range []string{"the kubewarp block in ~/.zshrc", "~/.config/fish/conf.d/kubewarp.fish", "~/.local/bin/kubewarp"} {
		if !strings.Contains(f.stderr.String(), want) {
			t.Errorf("list lacks %q:\n%s", want, f.stderr.String())
		}
	}

	f.stdin = "y\n"
	if code := f.run("uninstall"); code != ExitOK || exists(".local/bin/kubewarp") || exists(".config/fish/conf.d/kubewarp.fish") || f.h.Read(t, ".zshrc") != "export A=1\n\n" {
		t.Fatalf("uninstall: %d %s", code, f.stderr.String())
	}
	if !exists(".config/kubewarp/config.yaml") {
		t.Error("cluster list removed without --purge")
	}
	if code := f.run("uninstall", "--yes", "--purge"); code != ExitOK || exists(".config/kubewarp") || exists(".local/state/kubewarp") || exists(".cache/kubewarp") {
		t.Errorf("--purge: %d %s", code, f.stderr.String())
	}
	if f.h.Read(t, ".kube/config.prod") != kube {
		t.Error("kubeconfig changed")
	}
}
