// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/testutil"
)

// cluster returns the entry of name in the config.
func (f *fixture) cluster(t *testing.T, name string) config.Cluster {
	t.Helper()
	cfg, err := newStore(mustPaths(t, f)).Load()
	if err != nil {
		t.Fatal(err)
	}
	cl, ok := cfg.Find(name)
	if !ok {
		t.Fatalf("no cluster %s in %v", name, names(t, f))
	}
	return cl
}

const loggedIn = `# the token was s3cret-comment
apiVersion: v1
kind: Config
current-context: shop
x-old: {token: s3cret-key}
clusters:
  - name: stage
    cluster: {server: "https://api.stage.example.com:6443", insecure-skip-tls-verify: true, proxy-url: "https://proxy.example.com"}
  - name: other
    cluster: {server: "https://other.example.com"}
contexts:
  - name: shop
    context: {cluster: stage, user: me, namespace: shop}
  - name: other
    context: {cluster: other, user: bot, namespace: tools}
users:
  - name: me # s3cret-me
    user: {token: s3cret-token, client-certificate-data: czNjcmV0, client-key-data: czNjcmV0, client-key: /s3cret.key}
  - name: bot
    user: {exec: {apiVersion: client.authentication.k8s.io/v1, command: /opt/s3cret-helper, args: [x]}}
`

func TestClone(t *testing.T) {
	f := newFixture(t)
	real := f.h.Write(t, "work/stage.yaml", loggedIn)
	if err := os.Symlink(real, filepath.Join(f.h.Dir, ".kube/config.stage")); err != nil {
		t.Fatal(err)
	}
	f.run("import")
	p := mustPaths(t, f)
	store := newStore(p)
	if err := store.Update(func(cfg *config.Config) error {
		i := 2
		cfg.Clusters[0], cfg.Clusters[i] = cfg.Clusters[i], cfg.Clusters[0] // stage first
		cl := &cfg.Clusters[0]
		cl.Color, cl.Description, cl.Labels, cl.Insecure, cl.Trusted = "red", "The shop", map[string]string{"env": "stage"}, true, []string{strings.Repeat("ab", 32)}
		cl.Program = "allowed"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	first := f.cluster(t, "stage")

	f.must(t, "✓ copy is a copy of stage and your own cluster", "clone", "1", "copy", "--with-login")
	f.must(t, "It has no login", "clone", "stage", "bare")
	if got := strings.Join(names(t, f), ","); got != "stage,bare,copy,prod,dev" {
		t.Errorf("order %s", got)
	}
	if readFile(t, real) != loggedIn || f.cluster(t, "stage").ID != first.ID || f.cluster(t, "stage").Program != "allowed" {
		t.Error("the first cluster changed")
	}
	for _, name := range []string{"copy", "bare"} {
		cl := f.cluster(t, name)
		if !strings.HasPrefix(cl.ID, name+"-") || cl.Source != "" || !cl.Clone || cl.Type != first.Type || cl.Color != "red" || cl.Description != "The shop" ||
			cl.Labels["env"] != "stage" || !cl.Insecure || len(cl.Trusted) != 1 || (cl.Program == "allowed") != (name == "copy") {
			t.Errorf("%+v", cl)
		}
		st, err := os.Lstat(p.KubeConfig(name))
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", name, st, err)
		}
	}
	if f.h.Read(t, ".kube/config.copy") != loggedIn {
		t.Error("the copy with the login differs")
	}
	bare := f.h.Read(t, ".kube/config.bare")
	for _, bad := range []string{"s3cret", "czNjcmV0", "exec", "token", "client-"} {
		if strings.Contains(bare, bad) {
			t.Errorf("without a login, but it has %q:\n%s", bad, bare)
		}
	}
	info, err := kubeconfig.Read(p.KubeConfig("bare"))
	if err != nil || info.Server != "https://api.stage.example.com:6443" || !info.Insecure || info.ProxyURL == "" || info.Contexts != 2 || info.User != "me" ||
		!strings.Contains(bare, "namespace: shop") || !strings.Contains(bare, "namespace: tools") {
		t.Errorf("%v %+v\n%s", err, info, bare)
	}

	// The ID is the one that export writes.
	file := filepath.Join(f.h.Dir, "clusters.yaml")
	f.must(t, "", "export", file, "bare", "stage")
	if list := readFile(t, file); !strings.Contains(list, "id: "+f.cluster(t, "bare").ID) || !strings.Contains(list, "name: stage") {
		t.Errorf("%s", list)
	}
	f.must(t, "✓", "config", "check")
}

// A login that a list could name holds no secret and stays; anything more does not.
func TestCloneKeepsPlainLogin(t *testing.T) {
	f := newFixture(t)
	const exec = "user: {exec: {apiVersion: client.authentication.k8s.io/v1beta1, command: aws, installHint: s3cret-hint, args: [eks, get-token, --cluster-name, shop"
	f.h.Write(t, ".kube/config.plain", strings.Replace(testutil.KubeConfig("https://shop.example.com"), "user: {}", exec+"]}}", 1))
	f.h.Write(t, ".kube/config.role", strings.Replace(testutil.KubeConfig("https://role.example.com"), "user: {}", exec+", --role-arn, s3cret]}}", 1))
	f.run("import")
	f.must(t, "It logs in with the same program as plain", "clone", "plain", "plain2")
	f.must(t, "It has no login", "clone", "role", "role2")
	if got := f.h.Read(t, ".kube/config.plain2"); !strings.Contains(got, "command: aws") || strings.Contains(got, "s3cret") {
		t.Errorf("%s", got)
	}
	if got := f.h.Read(t, ".kube/config.role2"); strings.Contains(got, "aws") || strings.Contains(got, "s3cret") {
		t.Errorf("%s", got)
	}
}

func TestCloneRefused(t *testing.T) {
	f := newFixture(t)
	kube := filepath.Join(f.h.Dir, ".kube")
	f.h.Write(t, ".kube/config.broken", testutil.KubeConfig("https://broken.example.com"))
	f.h.Write(t, ".kube/config.alias", strings.Replace(testutil.KubeConfig("https://alias.example.com"), "user: {}", "user: &u {token: s3cret}", 1)+"x-same: *u\n")
	f.run("import")
	f.h.Write(t, ".kube/config.broken", "clusters: [")
	f.h.Write(t, ".kube/config.unlisted", "mine")
	if err := os.Symlink("/nowhere", filepath.Join(kube, "config.link")); err != nil {
		t.Fatal(err)
	}
	before, files := f.h.Read(t, ".config/kubewarp/config.yaml"), len(entries(t, kube))
	for _, tt := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"prod", "dev"}, ExitError, "already exists"},
		{[]string{"prod", "prod"}, ExitError, "already exists"},
		{[]string{"prod", "unlisted"}, ExitError, "already exists"},
		{[]string{"prod", "link"}, ExitError, "already exists"},
		{[]string{"prod", "clone"}, ExitError, "reserved for a command"},
		{[]string{"prod", "../x"}, ExitError, "name"},
		{[]string{"nope", "x"}, ExitUsage, "unknown cluster"},
		{[]string{"9", "x"}, ExitUsage, "unknown cluster"},
		{[]string{"prod"}, ExitUsage, "arg"},
		{[]string{"broken", "x"}, ExitError, "config.broken"},
		{[]string{"broken", "x", "--with-login"}, ExitError, "config.broken"},
		{[]string{"alias", "x"}, ExitError, "YAML aliases"},
	} {
		if code := f.run(append([]string{"clone"}, tt.args...)...); code != tt.code || !strings.Contains(f.stderr.String(), tt.want) {
			t.Errorf("%v: %d %s", tt.args, code, f.stderr.String())
		}
	}
	if f.h.Read(t, ".config/kubewarp/config.yaml") != before || len(entries(t, kube)) != files || f.h.Read(t, ".kube/config.unlisted") != "mine" {
		t.Error("a refused clone changed something")
	}
	f.must(t, "", "clone", "alias", "x", "--with-login")
}

func entries(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	out, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A sync leaves the clone of a team cluster alone, whatever happens to the first one.
func TestCloneSync(t *testing.T) {
	tm := newTeam(t)
	tm.must(t, "", "clone", "stage", "mystage", "--with-login")
	cl, file := tm.cluster(t, "mystage"), tm.h.Read(t, ".kube/config.mystage")
	gone := strings.Replace(teamList2, "  - {id: stage-7k3f9a, name: stage, type: openshift, server: \"https://api.stage.example.com:6443\", color: green}\n", "  - {id: stage-7k3f9a, state: retired}\n", 1)
	for _, tt := range [][2]string{
		{"same", teamList2},
		{"server", strings.Replace(teamList2, "api.stage", "api.stage2", 1)},
		{"server back", teamList2},
		{"retired", gone},
		{"with another ID", strings.Replace(teamList2, "stage-7k3f9a", "stage-8k3f9b", 1)},
	} {
		name, list := tt[0], tt[1]
		tm.publish(list)
		tm.interactive = true // so that a link would be offered
		tm.must(t, "", "sync")
		if s := tm.stdout.String() + tm.stderr.String(); strings.Contains(s, "mystage") || strings.Contains(s, "already") {
			t.Errorf("%s:\n%s", name, s)
		}
		tm.interactive = false
		tm.must(t, "", "list")
		if now := tm.cluster(t, "mystage"); now.ID != cl.ID || now.Source != "" || now.Color != cl.Color || tm.h.Read(t, ".kube/config.mystage") != file {
			t.Errorf("%s: the clone changed: %+v", name, now)
		}
	}

	// A first sync add of a list with that server. An own cluster that is no clone is still
	// offered for linking.
	f := newFixture(t)
	f.run("import")
	f.must(t, "", "clone", "prod", "live")
	list := strings.Replace(teamList2, "https://api.stage.example.com:6443", "https://api.prod.example.com:6443", 1)
	team := f.h.Write(t, "team.yaml", list)
	f.must(t, "! stage: your own cluster prod has this server already", "sync", "add", "--yes", team)
	if strings.Contains(f.stderr.String(), "live") {
		t.Errorf("%s", f.stderr.String())
	}
	f.interactive, f.stdin = true, "y\n"
	f.must(t, "keep your cluster prod up to date", "sync")
	f.must(t, "✓ up to date", "sync")

	f = newFixture(t)
	f.run("import")
	f.must(t, "", "clone", "prod", "live")
	if err := newStore(mustPaths(t, f)).Delete("prod"); err != nil {
		t.Fatal(err)
	}
	f.must(t, "2 clusters added", "sync", "add", "--yes", f.h.Write(t, "team.yaml", list))
	if strings.Contains(f.stderr.String(), "! ") {
		t.Errorf("only a clone: %s", f.stderr.String())
	}

	// The clone itself was put in the list: then it can be linked.
	id := f.cluster(t, "live").ID
	f.h.Write(t, "team.yaml", strings.Replace(list, "clusters:\n", "clusters:\n  - {id: "+id+", name: live, server: \"https://api.prod.example.com:6443\"}\n", 1))
	f.must(t, "! live: your own cluster live has this server already", "sync")
	f.interactive, f.stdin = true, "y\n"
	f.must(t, "", "sync")
	if cl := f.cluster(t, "live"); cl.Source == "" || cl.Clone {
		t.Errorf("not linked: %+v", cl)
	}
}

// p in the manage menu: a name, then the login; nothing else is asked.
func TestCloneInMenu(t *testing.T) {
	tm := newTeam(t)
	tm.h.Write(t, ".kube/config.stage", strings.Replace(tm.h.Read(t, ".kube/config.stage"), "user: {}", "user: {token: s3cret}", 1))
	tm.menuRun = drive("e", "p", "enter", "enter", "p", "enter", "down", "enter", "q", "q")
	tm.must(t, "", "shell", "bash")
	if got := strings.Join(names(t, tm.fixture), ","); got != "stage,stage-2,stage-2-2,lab" {
		t.Fatalf("names %s", got)
	}
	if strings.Contains(tm.h.Read(t, ".kube/config.stage-2"), "s3cret") {
		t.Error("the login was copied unasked")
	}
	tm.menuRun = drive("e", "p", "enter", "down", "enter", "q", "q")
	tm.must(t, "", "shell", "bash")
	if !strings.Contains(tm.h.Read(t, ".kube/config.stage-3"), "s3cret") {
		t.Error("the login was not copied")
	}
	// The clone is edited like any other.
	if err := newStore(mustPaths(t, tm.fixture)).Rename("stage-3", "mine"); err != nil {
		t.Fatal(err)
	}
	if !tm.cluster(t, "mine").Clone {
		t.Error("no clone after a rename")
	}
}

// Who had bound p to another action keeps that, without a complaint, and clone has no key.
func TestCloneKeyGivesWay(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	cfg := f.h.Read(t, ".config/kubewarp/config.yaml")
	f.h.Write(t, ".config/kubewarp/config.yaml", cfg+"keys:\n  manage:\n    rename: [p]\n")
	f.must(t, "✓", "config", "check")
	f.menuKeys = []string{"e"}
	f.run("shell", "bash")
	view := ansi.Strip(f.menuView)
	if !strings.Contains(view, "[p] Rename") || strings.Contains(view, "] Clone") || strings.Contains(view+f.stderr.String(), "bound") {
		t.Errorf("%s\n%s", view, f.stderr.String())
	}
}
