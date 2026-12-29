// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"bytes"
	"context"
	"crypto/x509"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nfp007/kubewarp/internal/status"

	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/tlscert"

	"github.com/nfp007/kubewarp/internal/check"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/diagnose"
	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/testutil"
)

// manageEnv returns the fixture's paths and a Manager over them (after import).
func manageEnv(t *testing.T, f *fixture) (paths.Paths, *menu.Manager) {
	t.Helper()
	f.run("import")
	env := Env{
		Environ: f.h.Environ(), Stdin: strings.NewReader(""), Stdout: &f.stdout, Stderr: &f.stderr,
		GOOS: "linux", GOARCH: "amd64",
		Diag: &diagnose.Diagnoser{
			ProbeURL:   "https://probe.example",
			Online:     func(context.Context) bool { return true },
			LookupHost: func(context.Context, string) ([]string, error) { return nil, nil },
		},
	}
	p, err := paths.FromEnv(env.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	return p, newManager(env, p, newStore(p), newChecker(env, p, config.New()))
}

func configNames(t *testing.T, f *fixture) string { return f.h.Read(t, ".config/kubewarp/config.yaml") }

func TestCreateCluster(t *testing.T) {
	f := newFixture(t)
	editor := f.h.Write(t, "bin/editor", "#!/bin/sh\nprintf 'apiVersion: v1\\nkind: Config\\n# filled in\\n' > \"$1\"\n")
	failing := f.h.Write(t, "bin/failing-editor", "#!/bin/sh\nexit 1\n")
	for _, e := range []string{editor, failing} {
		if err := os.Chmod(e, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.h.Setenv("EDITOR", editor)
	p, mgr := manageEnv(t, f)
	ctx := context.Background()
	var out bytes.Buffer

	// OpenShift, login fails: nothing is left behind.
	nc := menu.NewCluster{Name: "lab", Type: config.TypeOpenShift, Color: "cyan", URL: "https://api.lab.example.com:6443"}
	if err := mgr.Create(ctx, nc, nil, &out); err == nil {
		t.Fatal("failed login created a cluster")
	}
	if _, err := os.Lstat(p.KubeConfig("lab")); err == nil || strings.Contains(configNames(t, f), "lab") {
		t.Fatal("failed create left a kubeconfig or an entry")
	}

	// OpenShift, login works: kubeconfig with the server; mode 0600; entry added.
	testutil.AllowLogin(t, f.state, "lab")
	testutil.SetState(t, f.state, "lab", "expired")
	if err := mgr.Create(ctx, nc, nil, &out); err != nil {
		t.Fatalf("create: %v\n%s", err, out.String())
	}
	if fi, err := os.Stat(p.KubeConfig("lab")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("kubeconfig: %v %v", fi, err)
	}
	if !strings.Contains(configNames(t, f), "name: lab") || !strings.Contains(configNames(t, f), "color: cyan") {
		t.Errorf("config:\n%s", configNames(t, f))
	}
	if !strings.Contains(f.h.Read(t, ".kube/config.lab"), `server: "https://api.lab.example.com:6443"`) {
		t.Errorf("kubeconfig:\n%s", f.h.Read(t, ".kube/config.lab"))
	}
	if err := mgr.Create(ctx, nc, nil, &out); err == nil {
		t.Error("second create with the same name succeeded")
	}
	if _, err := os.Stat(p.KubeConfig("lab")); err != nil {
		t.Fatal("a refused create removed the existing kubeconfig")
	}

	// Kubernetes, copied from a file given with ~/.
	cp := menu.NewCluster{Name: "copy", Type: config.TypeKubernetes, Color: "green", CopyFrom: "~/.kube/config.dev"}
	if err := mgr.Create(ctx, cp, nil, &out); err != nil {
		t.Fatal(err)
	}
	if f.h.Read(t, ".kube/config.copy") != f.h.Read(t, ".kube/config.dev") {
		t.Error("copy differs")
	}

	// Kubernetes, template filled in the editor.
	tpl := menu.NewCluster{Name: "tpl", Type: config.TypeKubernetes, Color: "blue"}
	if err := mgr.Create(ctx, tpl, nil, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.h.Read(t, ".kube/config.tpl"), "# filled in") {
		t.Error("editor did not run on the template")
	}

	// Editor fails: the template is removed, nothing added.
	f.h.Setenv("EDITOR", failing)
	p, mgr = manageEnv(t, f)
	if err := mgr.Create(ctx, menu.NewCluster{Name: "bad", Type: config.TypeKubernetes, Color: "blue"}, nil, &out); err == nil {
		t.Fatal("failing editor created a cluster")
	}
	if _, err := os.Lstat(p.KubeConfig("bad")); err == nil || strings.Contains(configNames(t, f), "name: bad") {
		t.Error("failing editor left a file or an entry")
	}
}

func TestManagerTestAndEdit(t *testing.T) {
	f := newFixture(t)
	editor := f.h.Write(t, "bin/editor", "#!/bin/sh\necho '# edited' >> \"$1\"\n")
	if err := os.Chmod(editor, 0o755); err != nil {
		t.Fatal(err)
	}
	f.h.Setenv("EDITOR", editor)
	testutil.SetState(t, f.state, "prod", "valid")
	_, mgr := manageEnv(t, f)
	var out bytes.Buffer
	state, _ := mgr.Test(context.Background(), "prod", strings.NewReader(""), &out)
	if state != "valid" || !strings.Contains(out.String(), "✓") {
		t.Errorf("test: %q\n%s", state, out.String())
	}
	if calls, _ := os.ReadFile(filepath.Join(f.state, "calls")); !strings.Contains(string(calls), "get nodes") {
		t.Errorf("nodes not listed: %s", calls)
	}
	if err := mgr.Edit(context.Background(), "prod", nil, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.h.Read(t, ".kube/config.prod"), "# edited") {
		t.Error("editor did not run")
	}
}

func TestMCPServers(t *testing.T) {
	f := newFixture(t)
	dev := filepath.Join(f.h.Dir, ".kube/config.dev")
	f.h.Write(t, ".claude.json", `{"mcpServers": {
		"openshift": {"env": {"KUBECONFIG": "`+dev+`:/other/config.x"}},
		"openshift-rw": {"env": {"KUBECONFIG": "`+dev+`"}},
		"web": {"command": "x"}}}`)
	p, mgr := manageEnv(t, f)
	d, err := mgr.Details("dev")
	if err != nil || strings.Join(d.MCP, ",") != "openshift,openshift-rw" {
		t.Errorf("dev: %v %v", d.MCP, err)
	}
	if d, _ := mgr.Details("prod"); d.MCP == nil || len(d.MCP) != 0 {
		t.Errorf("prod: %#v", d.MCP)
	}
	if d.File != p.KubeConfig("dev") {
		t.Errorf("file %q", d.File)
	}
}

func TestUnlistedAndAdd(t *testing.T) {
	f := newFixture(t)
	_, mgr := manageEnv(t, f) // imports prod and dev
	if u := mgr.Unlisted(); len(u) != 0 {
		t.Fatalf("after import: %+v", u)
	}
	f.h.Write(t, ".kube/config.test123", testutil.KubeConfig("https://k.example.com:6443"))
	f.h.Write(t, ".kube/config.lab", testutil.KubeConfig("https://api.lab.example.com:6443"))
	f.h.Write(t, ".kube/config.bad", "apiVersion: v1\nkind: Config\n")
	f.h.Write(t, ".kube/config.none", testutil.KubeConfig("https://n.example.com:6443"))
	got := map[string]menu.Unlisted{}
	for _, u := range mgr.Unlisted() {
		got[u.Name] = u
	}
	if u := got["test123"]; u.Server != "https://k.example.com:6443" || u.Type != config.TypeKubernetes || u.Problem != "" {
		t.Errorf("test123: %+v", u)
	}
	if u := got["lab"]; u.Type != config.TypeOpenShift {
		t.Errorf("lab type not guessed: %+v", u)
	}
	if u := got["bad"]; !strings.Contains(u.Problem, "no server") {
		t.Errorf("bad: %+v", u)
	}
	if u := got["none"]; !strings.Contains(u.Problem, "reserved") {
		t.Errorf("none: %+v", u)
	}
	if len(got) != 4 {
		t.Errorf("unlisted %v", got)
	}

	if err := mgr.Add("test123", config.TypeKubernetes, "green"); err != nil {
		t.Fatal(err)
	}
	if c := configNames(t, f); !strings.Contains(c, "name: test123") || !strings.Contains(c, "color: green") {
		t.Errorf("config:\n%s", c)
	}
	if err := mgr.Add("test123", config.TypeKubernetes, "green"); err == nil {
		t.Error("second add succeeded")
	}
	if err := mgr.Add("ghost", config.TypeKubernetes, "green"); err == nil {
		t.Error("add without a file succeeded")
	}
	if n := len(mgr.Unlisted()); n != 3 {
		t.Errorf("unlisted after add: %d", n)
	}
}

// untrustedFixture is an OpenShift cluster prod whose API and OAuth servers present
// certificates the system does not trust; its old token is expired.
func untrustedFixture(t *testing.T) *fixture {
	f, _, _ := untrustedServers(t)
	return f
}

// untrustedServers is untrustedFixture that also returns the API and OAuth servers.
func untrustedServers(t *testing.T) (*fixture, *httptest.Server, *httptest.Server) {
	t.Helper()
	f := newFixture(t)
	oauth := testutil.TLSServer(t)
	t.Cleanup(oauth.Close)
	api := testutil.OpenShiftAPI(t, oauth)
	t.Cleanup(api.Close)
	f.h.Write(t, ".kube/config.prod", testutil.KubeConfig(api.URL))
	f.run("import")
	p, err := paths.FromEnv(f.h.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	if err := newStore(p).SetType("prod", config.TypeOpenShift); err != nil { // 127.0.0.1 looks like k8s
		t.Fatal(err)
	}
	testutil.AllowLogin(t, f.state, "prod")
	return f, api, oauth
}

func TestUntrustedCertificate(t *testing.T) {
	f := untrustedFixture(t)
	testutil.SetState(t, f.state, "prod", "untrusted")

	// No terminal: no question, exit 2, nothing written.
	if code := f.run("login", "prod"); code != ExitUnreachable || !strings.Contains(f.stderr.String(), "untrusted") ||
		f.menuShown {
		t.Fatalf("non-interactive: %d %s", code, f.stderr.String())
	}
	// Decided in the menu: the switch does not ask again, even on a terminal.
	f.interactive = true
	f.menuResult = menu.Result{Kind: menu.Selected, Name: "prod", CertAnswered: true}
	if f.run("shell", "fish"); strings.Contains(f.menuFirst, "not trusted") || strings.Contains(configNames(t, f), "trusted:") {
		t.Fatalf("asked again after the menu:\n%s", f.stderr.String())
	}
	f.menuResult = menu.Result{}

	// Terminal: the menu's dialog; Enter alone changes nothing.
	f.menuKeys = []string{"enter"}
	if code := f.run("login", "prod"); code != ExitUnreachable || !strings.Contains(f.menuFirst, "OAuth server") ||
		!strings.Contains(f.menuFirst, "trust these certificates") || !strings.Contains(f.menuFirst, "allow insecure connections") {
		t.Fatalf("nothing: %d %s\n%s", code, f.stderr.String(), f.menuFirst)
	}
	if strings.Contains(configNames(t, f), "trusted:") || strings.Contains(f.h.Read(t, ".kube/config.prod"), "certificate-authority-data") {
		t.Fatal("nothing chosen, but something written")
	}

	// Trust: both certificates go into the kubeconfig, their fingerprints into the
	// config; the old token is rejected, the browser login runs, the state is trusted.
	f.menuKeys = []string{"down", "enter"}
	code := f.run("login", "prod")
	out := f.stderr.String()
	if code != ExitOK || !strings.Contains(out, "certificates accepted") || !strings.Contains(out, "opening browser login") ||
		!strings.Contains(out, "(accepted certificates)") {
		t.Fatalf("trust: %d\n%s", code, out)
	}
	if !strings.Contains(configNames(t, f), "trusted: [") || strings.Count(configNames(t, f), ", ") < 1 {
		t.Errorf("two fingerprints not recorded:\n%s", configNames(t, f))
	}
}

// TestUntrustedOAuthInsecure: the token is expired and the servers are not trusted.
// kubewarp asks before the browser login (which would fail at the OAuth server after
// the user logged in); the user switches checks off, then one browser login runs.
func TestUntrustedOAuthInsecure(t *testing.T) {
	f := untrustedFixture(t)
	testutil.SetState(t, f.state, "prod", "expired")
	testutil.UntrustedOAuth(t, f.state, "prod")
	f.interactive = true
	f.menuKeys = []string{"up", "enter"}
	code := f.run("login", "prod")
	out := f.stderr.String()
	done := strings.Index(out, "✓ prod: certificate checks switched off")
	if code != ExitOK || done < 0 || strings.Index(out, "opening browser login") < done ||
		strings.Count(out, "opening browser login") != 1 || !strings.Contains(out, "(certificate checks off)") {
		t.Fatalf("insecure: %d\n%s", code, out)
	}
	if kc := f.h.Read(t, ".kube/config.prod"); !strings.Contains(kc, "insecure-skip-tls-verify: true") || strings.Contains(kc, "certificate-authority-data") {
		t.Errorf("kubeconfig:\n%s", kc)
	}
	if c := configNames(t, f); !strings.Contains(c, "insecure: true") || strings.Contains(c, "trusted:") {
		t.Errorf("config:\n%s", c)
	}
	// Later switches say nothing while the system does not trust the servers.
	f.menuShown = false
	if code := f.run("login", "prod"); code != ExitOK || f.menuShown || strings.Contains(f.stderr.String(), "API server") {
		t.Errorf("quiet while insecure: %d %s", code, f.stderr.String())
	}
}

// TestAcceptedAPIOnly is the state an earlier version left: only the API server's
// certificate accepted (trusted: as a single value), the token expired. The next login
// asks about the OAuth server's certificate before opening the browser; trusting
// replaces the old entry with both certificates.
func TestAcceptedAPIOnly(t *testing.T) {
	f, api, _ := untrustedServers(t)
	testutil.SetState(t, f.state, "prod", "untrusted") // expired once a CA is in the kubeconfig
	testutil.UntrustedOAuth(t, f.state, "prod")
	kc := filepath.Join(f.h.Dir, ".kube/config.prod")
	if err := kubeconfig.AddCA(kc, tlscert.PEM(api.Certificate())); err != nil {
		t.Fatal(err)
	}
	cfg := strings.Replace(configNames(t, f), "      type: openshift", "      type: openshift\n      trusted: "+tlscert.Fingerprint(api.Certificate()), 1)
	f.h.Write(t, ".config/kubewarp/config.yaml", cfg)

	// Without a terminal: untrusted, and no browser login.
	if code := f.run("login", "prod"); code != ExitUnreachable || f.menuShown || !strings.Contains(f.stderr.String(), "OAuth server") ||
		strings.Contains(f.stderr.String(), "opening browser login") {
		t.Fatalf("non-interactive: %d %s", code, f.stderr.String())
	}
	calls, _ := os.ReadFile(filepath.Join(f.state, "calls"))
	if strings.Contains(string(calls), " login") {
		t.Errorf("oc login ran:\n%s", calls)
	}
	// With a terminal: trust, then one browser login.
	f.interactive = true
	f.menuKeys = []string{"down", "enter"}
	code := f.run("login", "prod")
	out := f.stderr.String()
	if code != ExitOK || strings.Count(out, "opening browser login") != 1 || !strings.Contains(out, "(accepted certificates)") {
		t.Fatalf("trust: %d\n%s", code, out)
	}
	info, err := kubeconfig.Read(kc)
	if err != nil || strings.Count(string(info.CAData), "BEGIN CERTIFICATE") != 2 {
		t.Errorf("want 2 certificates (API, OAuth), got %d: %v", strings.Count(string(info.CAData), "BEGIN CERTIFICATE"), err)
	}
}

// TestSecureAgain: certificate checks were switched off outside kubewarp (oc's prompt),
// the cached state says insecure, and the servers now have certificates the system
// trusts. Switching the checks on again is offered, and the cached state is dropped so
// the next switch does not show insecure for another minute.
func TestSecureAgain(t *testing.T) {
	f, api, oauth := untrustedServers(t)
	p, err := paths.FromEnv(f.h.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	kc := p.KubeConfig("prod")
	if err := kubeconfig.SetInsecure(kc, true); err != nil {
		t.Fatal(err)
	}
	if err := status.Write(p.StatusDir(), "prod", status.Entry{State: status.Insecure, Checked: time.Now()}); err != nil {
		t.Fatal(err)
	}
	chk := newChecker(Env{Environ: f.h.Environ()}, p, config.New())
	roots := x509.NewCertPool()
	roots.AddCert(api.Certificate())
	roots.AddCert(oauth.Certificate())
	chk.SystemRoots = roots
	read, resolve := certOps(newStore(p), chk)
	ctx := context.Background()
	pr := read(ctx, "prod")
	if !slices.Equal(pr.Actions, []string{check.ActionSecure}) {
		t.Fatalf("prompt %+v", pr)
	}
	if err := resolve(ctx, "prod", check.ActionSecure, pr.ID); err != nil {
		t.Fatal(err)
	}
	if info, err := kubeconfig.Read(kc); err != nil || info.Insecure {
		t.Errorf("still insecure: %+v %v", info, err)
	}
	if e, ok := status.Read(p.StatusDir(), "prod"); ok {
		t.Errorf("cached state kept: %+v", e)
	}
}

func TestCertOpsShownCertificateOnly(t *testing.T) {
	f := untrustedFixture(t)
	p, err := paths.FromEnv(f.h.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	store := newStore(p)
	chk := newChecker(Env{Environ: f.h.Environ()}, p, config.New())
	read, resolve := certOps(store, chk)
	ctx := context.Background()
	if err := resolve(ctx, "prod", check.ActionTrust, "abc"); err == nil {
		t.Error("resolved without a dialog")
	}
	pr := read(ctx, "prod")
	if !slices.Equal(pr.Actions, []string{check.ActionTrust, check.ActionInsecure}) || pr.ID == "" {
		t.Fatalf("prompt %+v", pr)
	}
	if err := resolve(ctx, "prod", check.ActionTrust, "other"); err == nil {
		t.Error("other certificates were accepted")
	}
	if err := resolve(ctx, "prod", check.ActionSecure, pr.ID); err == nil {
		t.Error("an action not offered was carried out")
	}
	if err := resolve(ctx, "prod", check.ActionTrust, pr.ID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(configNames(t, f), "trusted: [") {
		t.Errorf("config:\n%s", configNames(t, f))
	}
}

// A new cluster with an untrusted certificate gets kubewarp's dialog, with fingerprints,
// and never oc's question. Without a yes nothing of it is left.
func TestCreateUntrusted(t *testing.T) {
	f, api, _ := untrustedServers(t)
	p, err := paths.FromEnv(f.h.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	keys, view := []string{"enter"}, ""
	env := Env{
		Environ: f.h.Environ(), Stdin: strings.NewReader(""), Stdout: &f.stdout, Stderr: &f.stderr, Interactive: true,
		RunMenu: func(m menu.Model) (menu.Result, error) {
			view = m.Render()
			for _, k := range keys {
				m = m.Handle(k)
			}
			return m.Result(), nil
		},
	}
	mgr := newManager(env, p, newStore(p), newChecker(env, p, config.New()))
	testutil.SetState(t, f.state, "lab", "untrusted")
	testutil.UntrustedOAuth(t, f.state, "lab")
	testutil.AllowLogin(t, f.state, "lab")
	nc := menu.NewCluster{Name: "lab", Type: config.TypeOpenShift, Color: "cyan", URL: api.URL}
	var out bytes.Buffer
	if err := mgr.Create(context.Background(), nc, strings.NewReader(""), &out); err == nil || !strings.Contains(view, "sha256") {
		t.Fatalf("declined: %v\n%s", err, view)
	}
	if _, err := os.Lstat(p.KubeConfig("lab")); err == nil || strings.Contains(configNames(t, f), "lab") {
		t.Error("declined, but something is left")
	}
	if strings.Contains(readFile(t, filepath.Join(f.state, "calls")), "oc lab login") {
		t.Error("login before the certificates were accepted")
	}
	keys = []string{"down", "enter"}
	if err := mgr.Create(context.Background(), nc, strings.NewReader(""), &out); err != nil {
		t.Fatalf("accepted: %v\n%s", err, out.String())
	}
	if c := configNames(t, f); !strings.Contains(c, "name: lab") || !strings.Contains(c, "trusted: [") {
		t.Errorf("config:\n%s", c)
	}
}

// Exceptions made for one server do not follow the cluster to another host.
func TestSetServerDropsExceptions(t *testing.T) {
	f := untrustedFixture(t)
	p, err := paths.FromEnv(f.h.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	env := Env{Environ: f.h.Environ()}
	store := newStore(p)
	chk := newChecker(env, p, config.New())
	mgr := newManager(env, p, store, chk)
	ctx := context.Background()
	read, resolve := certOps(store, chk)
	for _, action := range []string{check.ActionTrust, check.ActionInsecure} {
		old := mgr.Server("prod")
		if err := resolve(ctx, "prod", action, read(ctx, "prod").ID); err != nil {
			t.Fatal(err)
		}
		has := func() bool {
			kc, cfg := f.h.Read(t, ".kube/config.prod"), configNames(t, f)
			return strings.Contains(kc, "certificate-authority-data") || strings.Contains(kc, "insecure-skip") ||
				strings.Contains(cfg, "trusted:") || strings.Contains(cfg, "insecure:")
		}
		if err := mgr.SetServer("prod", old+"/"); err != nil || !has() {
			t.Fatalf("%s: the same host lost it: %v", action, err)
		}
		if err := status.Write(p.StatusDir(), "prod", status.Entry{State: status.Trusted, Checked: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if err := mgr.SetServer("prod", "https://api.new.example.com:6443"); err != nil || has() {
			t.Errorf("%s: kept for the new host: %v\n%s%s", action, err, f.h.Read(t, ".kube/config.prod"), configNames(t, f))
		}
		if _, ok := status.Read(p.StatusDir(), "prod"); ok {
			t.Errorf("%s: status of the old server kept", action)
		}
		if err := mgr.SetServer("prod", old); err != nil {
			t.Fatal(err)
		}
	}
}

// While the editor is open, an import can find the new file and list it. If the editor
// then fails, the file belongs to that entry and stays.
func TestFailedCreateKeepsImported(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	p, err := paths.FromEnv(f.h.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	store := newStore(p)
	if err := store.CreateFile("lab", []byte(testutil.KubeConfig("https://127.0.0.1:1"))); err != nil {
		t.Fatal(err)
	}
	if err := store.Add(config.Cluster{Name: "lab", Type: config.TypeKubernetes, Color: "blue"}); err != nil {
		t.Fatal(err)
	}
	if err := store.DiscardFile("lab"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.KubeConfig("lab")); err != nil {
		t.Error("the file of a listed cluster was removed")
	}
	if err := store.CreateFile("tmp", nil); err != nil {
		t.Fatal(err)
	}
	if err := store.DiscardFile("tmp"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.KubeConfig("tmp")); err == nil {
		t.Error("an unlisted file stayed")
	}
}
