// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/testutil"
)

func names(t *testing.T, f *fixture) []string {
	t.Helper()
	cfg, _, err := config.Load(filepath.Join(f.h.Dir, ".config/kubewarp/config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range cfg.Clusters {
		out = append(out, c.Name)
	}
	return out
}

func TestImportMessyKubeconfig(t *testing.T) {
	f := newFixture(t)
	_ = os.Remove(filepath.Join(f.h.Dir, ".kube/config.prod"))
	f.h.Write(t, ".kube/config.stage", strings.Replace(testutil.KubeConfig("https://api.stage.example.com:6443"), "user: {}", "user: {token: mine}", 1))
	if code := f.run("import"); code != 0 {
		t.Fatal(f.stderr.String())
	}
	had := names(t, f)
	big := f.h.Messy(t, "old")
	before, _ := os.ReadFile(big)

	// Neither a dry run nor a run without a terminal changes anything.
	if code := f.run("import", "--dry-run", big); code != 0 || !strings.Contains(f.stderr.String(), "would add or update 6 clusters") {
		t.Errorf("dry run: %d\n%s", code, f.stderr.String())
	}
	if code := f.run("import", big); code != ExitError || !slices.Equal(names(t, f), had) {
		t.Errorf("no terminal: %d %v", code, names(t, f))
	}

	if code := f.run("import", "--yes", big); code != 0 {
		t.Fatal(f.stderr.String())
	}
	added := names(t, f)[len(had):]
	want := []string{"prod-alice", "prod-kube-admin", "web", "data", "kubernetes", "My-Lab-old"}
	if !slices.Equal(added, want) {
		t.Errorf("added %v, want %v\n%s", added, want, f.stderr.String())
	}
	for _, n := range want {
		file := filepath.Join(f.h.Dir, ".kube/config."+n)
		st, err := os.Stat(file)
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", n, st, err)
		}
		if _, err := kubeconfig.Read(file); err != nil {
			t.Error(err)
		}
	}
	for _, s := range []string{"you have this server as stage", "no login", "missing file", "not https", "is not in the file", "3 contexts", "certificate checks off", "runs aws"} {
		if !strings.Contains(f.stderr.String(), s) {
			t.Errorf("%q is not shown:\n%s", s, f.stderr.String())
		}
	}
	for _, s := range []string{"alice-token", "lab-password"} {
		if strings.Contains(f.stderr.String()+f.stdout.String(), s) {
			t.Errorf("%s is shown", s)
		}
	}
	if after, _ := os.ReadFile(big); string(after) != string(before) {
		t.Error("the large file was changed")
	}

	// Again: all of it is there already, nothing is added or changed.
	prod := filepath.Join(f.h.Dir, ".kube/config.prod-alice")
	f.h.Write(t, ".kube/config.prod-alice", strings.Replace(testutil.KubeConfig("https://api.prod.example.com:6443"), "user: {}", "user: {token: newer}", 1))
	all := names(t, f)
	if code := f.run("import", "--yes", big); code != 0 || !slices.Equal(names(t, f), all) || !strings.Contains(f.stderr.String(), "nothing to add") {
		t.Errorf("second import: %d %v\n%s", code, names(t, f), f.stderr.String())
	}
	if data, _ := os.ReadFile(prod); !strings.Contains(string(data), "newer") {
		t.Error("an existing kubeconfig was changed")
	}
}

func TestImportMessyPicker(t *testing.T) {
	f := newFixture(t)
	f.interactive = true
	big := f.h.Messy(t, "old")

	f.menuKeys = []string{"esc"}
	f.run("import", big)
	if got := names(t, f); len(got) != 0 {
		t.Errorf("Esc added %v", got)
	}
	if !strings.Contains(f.menuFirst, "[x] ") || !strings.Contains(f.menuFirst, "[ ] ") || !strings.Contains(f.menuFirst, "stays as it is") {
		t.Errorf("menu:\n%s", f.menuFirst)
	}

	// a: all, a: none, first one ticked and renamed; Esc leaves only the name dialog.
	f.menuKeys = []string{"a", "a", "space", "e", "esc", "e", "ctrl+u", "s", "h", "o", "p", "enter", "enter"}
	if code := f.run("import", big); code != 0 {
		t.Fatal(f.stderr.String())
	}
	if got := names(t, f); !slices.Equal(got, []string{"shop"}) {
		t.Errorf("added %v\n%s\n%s", got, f.menuView, f.stderr.String())
	}

	// Broken lines cannot be ticked, equal names are refused.
	f.menuKeys = []string{"a", "down", "e", "ctrl+u", "x", "enter", "down", "e", "ctrl+u", "x", "enter", "enter"}
	f.run("import", big)
	if got := names(t, f); len(got) != 1 || !strings.Contains(f.menuView, `two picked clusters are named "x"`) {
		t.Errorf("%v\n%s", got, f.menuView)
	}
	f.menuKeys = []string{"down", "down", "down", "down", "down", "down", "down", "space"}
	f.run("import", big)
	if !strings.Contains(f.menuView, "cannot be picked") {
		t.Errorf("a broken line was ticked:\n%s", f.menuView)
	}
}

// A cluster from a team list gets its login from the large file; a changed login is
// taken over only for the clusters the user ticks.
func TestImportUpdatesLogins(t *testing.T) {
	f := newFixture(t)
	for _, n := range []string{"prod", "dev"} {
		_ = os.Remove(filepath.Join(f.h.Dir, ".kube/config."+n))
	}
	list := f.h.Write(t, "team.yaml", `version: 1
clusters:
- {name: production, server: "https://api.prod.example.com:6443"}
- {name: staging, server: "https://api.stage.example.com:6443"}
`)
	if code := f.run("import", "--yes", list); code != 0 {
		t.Fatal(f.stderr.String())
	}
	big := f.h.Messy(t, "old")
	read := func(n string) string {
		data, err := os.ReadFile(filepath.Join(f.h.Dir, ".kube/config."+n))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	// Accepted certificates belong to the cluster and must survive a new login.
	prod := filepath.Join(f.h.Dir, ".kube/config.production")
	if err := kubeconfig.AddCA(prod, []byte("CERT\n")); err != nil {
		t.Fatal(err)
	}
	if code := f.run("import", "--yes", big); code != 0 || !strings.Contains(f.stderr.String(), "2 logins updated") {
		t.Fatalf("%d\n%s", code, f.stderr.String())
	}
	info, err := kubeconfig.Read(prod)
	if err != nil || info.User != "alice/api-prod-example-com:6443" || string(info.CAData) != "CERT\n" || !strings.Contains(read("production"), "alice-token") {
		t.Errorf("no login added: %+v %v\n%s", info, err, read("production"))
	}
	if !strings.Contains(read("staging"), "lab-password") || slices.Contains(names(t, f), "stage") {
		t.Errorf("stage: %v\n%s", names(t, f), read("staging"))
	}

	// The same again: nothing to do.
	if f.run("import", "--dry-run", big); !strings.Contains(f.stderr.String(), "you have it with this login") || !strings.Contains(f.stderr.String(), "nothing to add") {
		t.Errorf("same login:\n%s", f.stderr.String())
	}

	// New tokens in the large file.
	data, _ := os.ReadFile(big)
	if err := os.WriteFile(big, []byte(strings.NewReplacer("alice-token", "alice-new", "lab-password", "lab-new").Replace(string(data))), 0o600); err != nil {
		t.Fatal(err)
	}
	if f.run("import", "--yes", big); !strings.Contains(read("production"), "alice-token") || !strings.Contains(f.stderr.String(), "replace its login") {
		t.Errorf("--yes replaced a login:\n%s", f.stderr.String())
	}
	f.interactive = true
	f.menuKeys = []string{"e", "space", "enter"} // the name stays; only the first is ticked
	if code := f.run("import", big); code != 0 {
		t.Fatal(f.stderr.String())
	}
	if !strings.Contains(read("production"), "alice-new") || !strings.Contains(read("staging"), "lab-password") {
		t.Errorf("not only the ticked login changed:\n%s\n%s", read("production"), read("staging"))
	}
	if info, _ := kubeconfig.Read(prod); string(info.CAData) != "CERT\n" {
		t.Error("the accepted certificate is gone")
	}
}

func TestSetupSplitsLargeKubeconfig(t *testing.T) {
	setup := func(yes bool) *fixture {
		f := newFixture(t)
		_ = os.Remove(filepath.Join(f.h.Dir, ".kube/config.prod"))
		_ = os.Remove(filepath.Join(f.h.Dir, ".kube/config.dev"))
		f.h.Messy(t, ".kube")
		f.interactive = !yes
		return f
	}
	f := setup(true)
	if f.run("setup", "--yes", "--shell", "bash", "--dry-run"); len(names(t, f)) != 0 || !strings.Contains(f.stderr.String()+f.stdout.String(), "would add or update 7") {
		t.Errorf("dry run: %v\n%s", names(t, f), f.stderr.String())
	}
	if code := f.run("setup", "--yes", "--shell", "bash"); len(names(t, f)) != 7 {
		t.Errorf("setup --yes: %d %v\n%s", code, names(t, f), f.stderr.String())
	}

	f = setup(false)
	f.stdin = strings.Repeat("\n", 8) // the defaults
	f.menuKeys = []string{"a", "a", "space", "enter"}
	if f.run("setup", "--shell", "bash"); !slices.Equal(names(t, f), []string{"prod-alice"}) || !strings.Contains(f.stderr.String()+f.stdout.String(), "pick clusters from ~/.kube/config (7 new") {
		t.Errorf("setup: %v\n%s", names(t, f), f.stderr.String())
	}
	// With clusters in the list it still offers the rest, but Enter skips.
	f.menuShown = false
	f.stdin = strings.Repeat("\n", 8)
	if f.run("setup", "--shell", "bash"); f.menuShown || len(names(t, f)) != 1 || !strings.Contains(f.stderr.String()+f.stdout.String(), "new clusters in ~/.kube/config") {
		t.Errorf("setup again: %v\n%s", names(t, f), f.stderr.String())
	}
}

// A kubeconfig with one cluster: from anywhere it is copied, in the kube dir it is used
// as it is.
func TestImportSingleKubeconfig(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	cfg := testutil.KubeConfig
	for _, tc := range []struct{ file, server, want string }{
		{"dl/config.lab", "https://lab.example.com", "lab"},
		{"dl/some.yaml", "https://some.example.com", ""}, // named after its context
		{".kube/config.own", "https://own.example.com", "own"},
	} {
		had := names(t, f)
		file := f.h.Write(t, tc.file, cfg(tc.server))
		before, _ := os.ReadDir(filepath.Join(f.h.Dir, ".kube"))
		if code := f.run("import", "--yes", file); code != 0 {
			t.Fatalf("%s: %s", tc.file, f.stderr.String())
		}
		got := names(t, f)[len(had):]
		if len(got) != 1 || tc.want != "" && got[0] != tc.want {
			t.Errorf("%s: added %v, want %q", tc.file, got, tc.want)
			continue
		}
		if info, err := kubeconfig.Read(filepath.Join(f.h.Dir, ".kube/config."+got[0])); err != nil || info.Server != tc.server {
			t.Errorf("%s: %+v %v", tc.file, info, err)
		}
		if after, _ := os.ReadDir(filepath.Join(f.h.Dir, ".kube")); tc.want == "own" && len(after) != len(before) {
			t.Error("a file in the kube dir was copied")
		}
		if f.run("import", "--yes", file); len(names(t, f)) != len(had)+1 {
			t.Errorf("%s: added twice: %v", tc.file, names(t, f))
		}
	}
	for file, want := range map[string]string{"/x/k3s.yaml": "k3s", "/x/config": "default", "/x/config.lab": "lab", "/x/config.yaml": "default"} {
		if got := fileName(file, "default"); got != want {
			t.Errorf("%s: %q, want %q", file, got, want)
		}
	}
}

// The new login has the name of an unused old one: both stay, and importing the file
// again changes nothing.
func TestImportLoginNameTaken(t *testing.T) {
	f := newFixture(t)
	f.h.Write(t, ".kube/config.dev", `apiVersion: v1
kind: Config
clusters: [{name: dev, cluster: {server: "https://dev.example.com"}}]
contexts: [{name: dev, context: {cluster: dev, user: me}}]
current-context: dev
users: [{name: me, user: {}}, {name: admin, user: {token: old}}]
`)
	if code := f.run("import"); code != 0 {
		t.Fatal(f.stderr.String())
	}
	had := names(t, f)
	file := func(token string) string {
		return f.h.Write(t, "dl/dev.yaml", `apiVersion: v1
kind: Config
clusters: [{name: dev, cluster: {server: "https://dev.example.com"}}]
contexts: [{name: dev, context: {cluster: dev, user: admin}}]
current-context: dev
users: [{name: admin, user: {token: `+token+`}}]
`)
	}
	if code := f.run("import", "--yes", file("new")); code != 0 || !strings.Contains(f.stderr.String(), "1 login updated") {
		t.Fatalf("%d\n%s", code, f.stderr.String())
	}
	dev := filepath.Join(f.h.Dir, ".kube/config.dev")
	first, _ := os.ReadFile(dev)
	for _, s := range []string{"name: admin", "token: old", "token: new"} {
		if n := strings.Count(string(first), s); n != 1 {
			t.Errorf("%q is there %d times:\n%s", s, n, first)
		}
	}
	// The same file again, then with a new token: --yes neither adds nor replaces.
	for token, want := range map[string]string{"new": "you have it with this login", "newer": "you have this server as dev"} {
		code := f.run("import", "--yes", file(token))
		if out := f.stderr.String(); code != 0 || !strings.Contains(out, want) || !strings.Contains(out, "nothing to add") {
			t.Errorf("%s: %d\n%s", token, code, out)
		}
		if again, _ := os.ReadFile(dev); string(again) != string(first) || !slices.Equal(names(t, f), had) {
			t.Errorf("%s: changed: %v\n%s", token, names(t, f), again)
		}
	}
}
