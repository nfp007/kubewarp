// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/testutil"
)

func TestExport(t *testing.T) {
	f := newFixture(t)
	f.h.Write(t, ".kube/config.prod", strings.Replace(testutil.KubeConfig("https://api.prod.example.com:6443"), "user: {}", "user: {token: s3cret}", 1))
	f.h.Write(t, ".kube/config.dev", testutil.KubeConfig("https://api.dev.example.com:6443"))
	f.h.Write(t, ".kube/config.kind", testutil.KubeConfig("https://127.0.0.1:6443"))
	f.h.Write(t, ".kube/config.proxy", testutil.KubeConfig("http://proxy.example.com"))
	f.run("import")
	file := filepath.Join(f.h.Dir, "team.yaml")

	if code := f.run("export", file); code != ExitError {
		t.Errorf("no terminal: %d", code)
	}
	if code := f.run("export", file, "nope"); code == 0 {
		t.Error("unknown cluster accepted")
	}
	if code := f.run("export", file, "proxy"); code == 0 {
		t.Error("http server exported")
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("a refused export wrote the file")
	}
	if code := f.run("export", "--yes", file); code != 0 {
		t.Fatal(f.stderr.String())
	}
	data, _ := os.ReadFile(file)
	for s, want := range map[string]bool{"name: prod": true, "name: dev": true, "kind": false, "proxy": false, "s3cret": false, "token": false} {
		if strings.Contains(string(data), s) != want {
			t.Errorf("%q in the file: %v\n%s", s, !want, data)
		}
	}
	if code := f.run("export", "--yes", file); code == 0 {
		t.Error("the file was replaced without --force")
	}
	if code := f.run("export", "--force", "--drop", file, "dev"); code != 0 {
		t.Error(f.stderr.String())
	}
	if data, _ := os.ReadFile(file); strings.Contains(string(data), "name: prod") || !strings.Contains(string(data), "name: dev") {
		t.Errorf("named cluster:\n%s", data)
	}

	// Pick one, give it another name; a colleague imports the file.
	f.interactive = true
	f.menuKeys = []string{"a", "a", "space", "e", "ctrl+u", "t", "1", "enter", "enter"}
	if code := f.run("export", "--force", file); code != 0 {
		t.Fatal(f.stderr.String())
	}
	data, _ = os.ReadFile(file)
	f2 := newFixture(t)
	if code := f2.run("import", "--yes", f2.h.Write(t, "team.yaml", string(data))); code != 0 {
		t.Fatal(f2.stderr.String())
	}
	if got := names(t, f2); !slices.Equal(got, []string{"t1"}) {
		t.Errorf("colleague got %v from\n%s", got, data)
	}
}
