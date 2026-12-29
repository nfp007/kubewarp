// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/testutil"
)

func TestClusterByNumber(t *testing.T) {
	f := newFixture(t)
	f.run("import") // 1 dev, 2 prod
	testutil.SetState(t, f.state, "dev", "valid")
	testutil.SetState(t, f.state, "prod", "valid")

	kc := filepath.Join(f.h.Dir, ".kube/config.prod")
	want := "set -gx KUBECONFIG '" + kc + "'; set -gx KUBEWARP_CLUSTER 'prod'\n"
	if code := f.run("shell", "fish", "2"); code != ExitOK || f.stdout.String() != want {
		t.Errorf("switch: %d %q, want %q", code, f.stdout.String(), want)
	}
	if !strings.Contains(f.stderr.String(), "→ prod") {
		t.Errorf("the switch does not say which cluster: %q", f.stderr.String())
	}
	saved, _ := os.ReadDir(filepath.Join(f.h.Dir, ".cache/kubewarp/status"))
	for _, e := range saved { // prod.json and its lock files
		if !strings.Contains(e.Name(), "prod") {
			t.Errorf("status saved as %s", e.Name())
		}
	}
	if len(saved) == 0 {
		t.Error("no status saved")
	}

	if code := f.run("login", "2"); code != ExitOK || !strings.Contains(f.stderr.String(), "prod: ") {
		t.Errorf("login: %d %q", code, f.stderr.String())
	}
	if code := f.run("list", "2"); code != ExitOK || !strings.Contains(f.stdout.String(), "2  prod") || strings.Contains(f.stdout.String(), "dev") {
		t.Errorf("list: %d\n%s", code, f.stdout.String())
	}
	if code := f.run("list", "--names", "2"); code != ExitOK || f.stdout.String() != "prod\n" {
		t.Errorf("list --names: %d %q", code, f.stdout.String())
	}
	file := filepath.Join(f.h.Dir, "team.yaml")
	if code := f.run("export", file, "2"); code != ExitOK {
		t.Fatalf("export: %d %s", code, f.stderr.String())
	}
	if data := readFile(t, file); !strings.Contains(data, "name: prod") || strings.Contains(data, "name: dev") {
		t.Errorf("exported:\n%s", data)
	}
}

// A cluster named like a number is found by its name, not by the position.
func TestClusterNameWinsOverNumber(t *testing.T) {
	f := newFixture(t)
	f.h.Write(t, ".kube/config.2", testutil.KubeConfig("https://api.stage.example.com:6443"))
	f.run("import")
	if f.run("list", "--names"); f.stdout.String() != "2\ndev\nprod\n" {
		t.Fatalf("the cluster 2 must not be at position 2: %q", f.stdout.String())
	}
	testutil.SetState(t, f.state, "2", "valid")
	if code := f.run("shell", "bash", "2"); code != ExitOK || !strings.Contains(f.stdout.String(), "KUBEWARP_CLUSTER='2'") {
		t.Errorf("switch: %d %q", code, f.stdout.String())
	}
	if f.run("list", "--names", "2", "3"); f.stdout.String() != "2\nprod\n" {
		t.Errorf("list 2 3: %q", f.stdout.String())
	}
}

func TestClusterNumberUnknown(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	file := filepath.Join(f.h.Dir, "team.yaml")
	for _, n := range []string{"0", "3", "99", "007", "01", strings.Repeat("9", 30)} {
		for _, args := range [][]string{{"shell", "zsh", n}, {"login", n}, {"list", n}, {"list", "--names", n}, {"export", file, n}} {
			if code := f.run(args...); code != ExitUsage || f.stdout.Len() != 0 || !strings.Contains(f.stderr.String(), "you have 2 clusters") {
				t.Errorf("%v: %d %q %q", args, code, f.stdout.String(), f.stderr.String())
			}
		}
	}
	// Not digits only: a name.
	for _, n := range []string{"", "+1", "-", "1x", "١"} {
		if code := f.run("shell", "zsh", n); code != ExitUsage || f.stdout.Len() != 0 || strings.Contains(f.stderr.String(), "you have") {
			t.Errorf("%q: %d %q %q", n, code, f.stdout.String(), f.stderr.String())
		}
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("a refused export wrote the file")
	}
}
