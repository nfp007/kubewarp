// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nfp007/kubewarp/internal/check"
	"github.com/nfp007/kubewarp/internal/status"
	"github.com/nfp007/kubewarp/internal/testutil"
)

const teamList = `version: 1
clusters:
  - {name: prod, type: openshift, server: "https://api.prod.example.com:6443", color: red}
  - {name: dev, server: "https://dev.example.com"}
  - {name: stage, server: "https://api.stage.example.com:6443", color: green}
  - {name: lab, server: "https://lab.example.com"}
  - {name: login, server: "https://login.example.com"}
`

func TestImportProfile(t *testing.T) {
	f := newFixture(t) // has files for prod (same server) and dev (another one)
	f.h.Write(t, "team.yaml", teamList)
	file := filepath.Join(f.h.Dir, "team.yaml")
	cfgFile := filepath.Join(f.h.Dir, ".config/kubewarp/config.yaml")
	dev := f.h.Read(t, ".kube/config.dev")

	if code := f.run("import", file); code != ExitError || !strings.Contains(f.stderr.String(), "use --yes") {
		t.Errorf("no terminal: %d %s", code, f.stderr.String())
	}
	if code := f.run("import", "--dry-run", file); code != ExitOK || !strings.Contains(f.stderr.String(), "would add 4 clusters") {
		t.Errorf("dry run: %d %s", code, f.stderr.String())
	}
	f.interactive, f.stdin = true, "n\n"
	if code := f.run("import", file); code != ExitOK {
		t.Errorf("declined: %d %s", code, f.stderr.String())
	}
	if _, err := os.Stat(cfgFile); err == nil {
		t.Fatal("list written without a yes")
	}
	if _, err := os.Stat(filepath.Join(f.h.Dir, ".kube/config.stage")); err == nil {
		t.Fatal("kubeconfig written without a yes")
	}

	f.stdin = "\n"
	if code := f.run("import", "~/team.yaml"); code != ExitOK {
		t.Fatalf("import: %d %s", code, f.stderr.String())
	}
	for _, want := range []string{
		"with the server https://127.0.0.1:40000", "reserved for a command", "4 clusters added", "no login yet",
	} {
		if !strings.Contains(f.stderr.String(), want) {
			t.Errorf("lacks %q:\n%s", want, f.stderr.String())
		}
	}
	if f.h.Read(t, ".kube/config.dev") != dev {
		t.Error("existing kubeconfig changed")
	}
	st, err := os.Stat(filepath.Join(f.h.Dir, ".kube/config.stage"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("config.stage: %v %v", st, err)
	}
	if code := f.run("config", "check"); code != ExitOK {
		t.Errorf("config check: %s", f.stdout.String())
	}
	if f.run("list"); !strings.Contains(f.stdout.String(), "https://api.stage.example.com:6443") {
		t.Errorf("list:\n%s", f.stdout.String())
	}

	// Again: nothing to add, nothing changed.
	before := f.h.Read(t, ".config/kubewarp/config.yaml")
	if code := f.run("import", "--yes", file); code != ExitOK || !strings.Contains(f.stderr.String(), "nothing to add") ||
		f.h.Read(t, ".config/kubewarp/config.yaml") != before {
		t.Errorf("again: %d %s", code, f.stderr.String())
	}

	// The first switch to a new OpenShift cluster logs in through the browser.
	testutil.SetState(t, f.state, "stage", "expired")
	testutil.AllowLogin(t, f.state, "stage")
	if code := f.run("shell", "bash", "stage"); code != ExitOK || !strings.Contains(f.stderr.String(), "opening browser login") {
		t.Errorf("switch: %d %s", code, f.stderr.String())
	}
}

func TestSetupProfile(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/team.yaml" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(teamList))
	}))
	defer srv.Close()

	f := newFixture(t)
	f.parent, f.http = "zsh", srv.Client()
	f.h.Write(t, ".zshrc", "")
	// A list that cannot be loaded: nothing is changed.
	if code := f.run("setup", "--yes", "--profile", srv.URL+"/nope"); code != ExitError || f.h.Read(t, ".zshrc") != "" {
		t.Errorf("404: %d %s", code, f.stderr.String())
	}
	if code := f.run("setup", "--dry-run", "--profile", srv.URL+"/team.yaml"); code != ExitOK || f.h.Read(t, ".zshrc") != "" ||
		!strings.Contains(f.stderr.String(), "would add 4 clusters") {
		t.Errorf("dry run: %d %s", code, f.stderr.String())
	}
	if _, err := os.Stat(filepath.Join(f.h.Dir, ".local/state/kubewarp")); err == nil {
		t.Error("dry run wrote the state directory")
	}

	// Chosen in the setup: a wrong address is asked again.
	f.interactive = true
	f.stdin = "\n2\nhttp://team.example.com/x\n" + srv.URL + "/team.yaml\ny\n"
	if code := f.run("setup"); code != ExitOK || !strings.Contains(f.stderr.String(), "only https") || !strings.Contains(f.stderr.String(), "4 clusters added") {
		t.Fatalf("setup: %d %s", code, f.stderr.String())
	}
	// Input that ends at the clusters question changes nothing there.
	g := newFixture(t)
	g.parent, g.interactive, g.stdin = "zsh", true, "\n"
	if code := g.run("setup"); code != ExitOK || strings.Contains(g.stderr.String(), "added to") {
		t.Errorf("end of input: %d %s", code, g.stderr.String())
	}
	// No kubeconfigs at all: Enter skips.
	h := newFixture(t)
	if err := os.RemoveAll(filepath.Join(h.h.Dir, ".kube")); err != nil {
		t.Fatal(err)
	}
	h.parent, h.interactive, h.stdin = "zsh", true, "\n\n"
	if code := h.run("setup"); code != ExitOK || !strings.Contains(h.stderr.String(), "kw new") {
		t.Errorf("empty: %d %s", code, h.stderr.String())
	}
}

func TestLoginPrograms(t *testing.T) {
	f := newFixture(t)
	cfg := strings.Replace(testutil.KubeConfig("https://k8s.example.com"), "user: {}", "user: {exec: {command: cloud-login}}", 1)
	f.h.Write(t, ".kube/config.cloud", cfg)
	f.run("import")
	if code := f.run("doctor"); code != ExitError || !strings.Contains(f.stdout.String(), "✗ cloud-login not found; login program of cloud") {
		t.Errorf("doctor: %d %s", code, f.stdout.String())
	}
	f.parent = "zsh"
	if f.run("setup", "--yes"); !strings.Contains(f.stderr.String(), "cloud-login is the login program of a cluster") {
		t.Errorf("setup: %s", f.stderr.String())
	}
	// A path relative to the kubeconfig.
	f.h.Write(t, ".kube/config.cloud", strings.Replace(cfg, "cloud-login", "./bin/cloud-login", 1))
	if err := os.Chmod(f.h.Write(t, ".kube/bin/cloud-login", ""), 0o700); err != nil {
		t.Fatal(err)
	}
	if f.run("doctor"); strings.Contains(f.stdout.String(), "login program of") {
		t.Errorf("relative path: %s", f.stdout.String())
	}
}

func TestSetupSymbols(t *testing.T) {
	f := newFixture(t)
	f.parent, f.interactive = "zsh", true
	bin, _, _ := strings.Cut(f.h.Getenv("PATH"), ":")
	fc := filepath.Join(bin, "fc-list")
	run := func(script, want string) {
		t.Helper()
		if err := os.WriteFile(fc, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		f.stdin = "\n4\n"
		if code := f.run("setup"); code != ExitOK || !strings.Contains(f.stderr.String(), want) {
			t.Errorf("lacks %q: %d\n%s", want, code, f.stderr.String())
		}
	}
	run("echo Example Nerd Font", "✓ a font with the arrow")
	run("exit 0", "✗ no installed font has the arrow")
	f.h.Setenv("LANG", "C")
	run("exit 1", "LANG=C is not a UTF-8 setting")
	f.h.Setenv("LC_ALL", "en_US.UTF-8")
	f.h.Setenv("SSH_CONNECTION", "x")
	run("exit 0", "connected through SSH")
	if strings.Contains(f.stderr.String(), "not a UTF-8") || strings.Contains(f.stderr.String(), "no installed font") {
		t.Errorf("wrong notes:\n%s", f.stderr.String())
	}
}

// A cluster whose login program is not called by checks is logged in to on every switch,
// however fresh the menu's result is.
func TestSwitchChecksSelfLogin(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	f.h.Write(t, ".kube/config.dev", strings.Replace(testutil.KubeConfig("https://127.0.0.1:1"), "user: {}",
		"user: {exec: {command: kubectl, args: [oidc-login, get-token]}}", 1))
	f.h.Write(t, ".cache/kubewarp/status/dev.json", `{"checked":"`+time.Now().Format(time.RFC3339)+`","state":"reachable","detail":"`+check.LoginNotChecked+`"}`)
	if e, ok := status.Read(filepath.Join(f.h.Dir, ".cache/kubewarp/status"), "dev"); !ok || e.State != status.Reachable {
		t.Fatalf("fixture: %+v %v", e, ok)
	}
	if code := f.run("shell", "bash", "dev"); code != ExitUnreachable {
		t.Errorf("not checked: %d %s", code, f.stderr.String())
	}
}

// The login shows behind the type in the menu, the manage details and kw list.
func TestLoginLabel(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	f.h.Write(t, ".kube/config.dev", strings.Replace(testutil.KubeConfig("https://dev.example.com"), "user: {}",
		"user: {exec: {command: aws, args: [eks, get-token]}}", 1))
	if f.run("list"); !strings.Contains(f.stdout.String(), "kubernetes · eks") {
		t.Errorf("list:\n%s", f.stdout.String())
	}
	if f.run("shell", "bash"); !strings.Contains(f.menuView, "k8s · eks") || strings.Contains(f.menuView, "openshift ·") {
		t.Errorf("menu:\n%s", f.menuView)
	}
	f.menuKeys = []string{}
	if f.run("shell", "bash", "manage"); !strings.Contains(f.menuView, "k8s · eks") {
		t.Errorf("manage:\n%s", f.menuView)
	}
}
