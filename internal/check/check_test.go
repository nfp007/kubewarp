// SPDX-License-Identifier: GPL-3.0-or-later

package check

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/diagnose"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/status"
	"github.com/nfp007/kubewarp/internal/testutil"
	"github.com/nfp007/kubewarp/internal/tools"
)

type fixture struct {
	onOnline func() // called by the network probe of a failed check
	chk      *Checker
	state    string
	online   bool
}

func newFixture(t *testing.T, tools ...string) *fixture {
	t.Helper()
	h := testutil.NewHome(t)
	for _, n := range []string{"prod", "dev"} {
		h.Write(t, ".kube/config."+n, testutil.KubeConfig("https://api."+n+".example.com:6443"))
	}
	bin, state := testutil.FakeTools(t, tools...)
	p, err := paths.FromEnv(h.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{state: state, online: true}
	diag := &diagnose.Diagnoser{
		ProbeURL: "https://probe.example",
		Online: func(context.Context) bool {
			if f.onOnline != nil {
				f.onOnline()
			}
			return f.online
		},
		LookupHost: func(context.Context, string) ([]string, error) { return nil, nil },
	}
	f.chk = New(p, []string{"PATH=" + bin, "FAKE_DIR=" + state, "KUBECONFIG=/elsewhere"}, diag)
	return f
}

var (
	prod = config.Cluster{Name: "prod", Type: config.TypeOpenShift}
	dev  = config.Cluster{Name: "dev", Type: config.TypeKubernetes}
)

func TestStale(t *testing.T) {
	now := time.Now()
	tests := []struct {
		e    status.Entry
		ok   bool
		want bool
	}{
		{status.Entry{}, false, true},
		{status.Entry{State: status.Valid, Checked: now.Add(-10 * time.Second)}, true, false},
		{status.Entry{State: status.Valid, Checked: now.Add(-2 * time.Minute)}, true, true},
		{status.Entry{State: status.Reachable, Checked: now}, true, false},
		{status.Entry{State: status.Expired, Checked: now}, true, true},
		{status.Entry{State: status.Unreachable, Checked: now}, true, true},
		{status.Entry{State: status.Trusted, Checked: now}, true, false},
		{status.Entry{State: status.Untrusted, Checked: now}, true, true},
	}
	for _, tt := range tests {
		if got := Stale(tt.e, tt.ok, now); got != tt.want {
			t.Errorf("Stale(%+v) = %v", tt.e, got)
		}
	}
}

func TestCheck(t *testing.T) {
	f := newFixture(t, "oc", "kubectl")
	ctx := context.Background()
	tests := []struct {
		cl     config.Cluster
		state  string
		want   string
		detail string
	}{
		{prod, "valid", status.Valid, "user1"},
		{prod, "expired", status.Expired, "Unauthorized"},
		{prod, "down", status.Unreachable, "DNS: api.prod.example.com does not resolve"},
		{dev, "valid", status.Reachable, ""},
		{dev, "expired", status.Expired, "Unauthorized"},
		{prod, "anonymous", status.Expired, "not logged in"},
		{prod, "forbidden", status.Expired, "system:anonymous"},
		{dev, "nologin", status.Expired, "enter Username"},
	}
	for _, tt := range tests {
		testutil.SetState(t, f.state, tt.cl.Name, tt.state)
		e, err := f.chk.Check(ctx, tt.cl)
		if err != nil {
			t.Fatal(err)
		}
		if e.State != tt.want || !strings.Contains(e.Detail, tt.detail) {
			t.Errorf("%s/%s: got %+v, want %s %q", tt.cl.Name, tt.state, e, tt.want, tt.detail)
		}
		cached, ok := status.Read(f.chk.Paths.StatusDir(), tt.cl.Name)
		if !ok || cached.State != e.State {
			t.Errorf("cache = %+v", cached)
		}
	}
	calls, _ := os.ReadFile(filepath.Join(f.state, "calls"))
	if !strings.Contains(string(calls), "oc prod whoami --request-timeout=5s") ||
		!strings.Contains(string(calls), "kubectl dev get --raw /version") {
		t.Errorf("calls:\n%s", calls)
	}
}

func TestCheckBrokenAndMissingTool(t *testing.T) {
	f := newFixture(t, "kubectl") // no oc
	if _, err := f.chk.Check(context.Background(), prod); err == nil {
		t.Fatal("expected missing tool error")
	} else if tool, ok := IsMissingTool(err); !ok || tool != "oc" {
		t.Errorf("err = %v", err)
	}
	e, err := f.chk.Check(context.Background(), config.Cluster{Name: "gone", Type: config.TypeKubernetes})
	if err != nil || e.State != status.Broken {
		t.Errorf("gone: %+v %v", e, err)
	}
}

func TestLogin(t *testing.T) {
	ctx := context.Background()
	quiet := IO{Stdout: io.Discard, Stderr: io.Discard}

	f := newFixture(t, "oc", "kubectl")
	testutil.SetState(t, f.state, "prod", "valid")
	if out, _ := f.chk.Login(ctx, prod, quiet); out.Code != CodeOK || out.Message != "user1" {
		t.Errorf("valid: %+v", out)
	}

	testutil.SetState(t, f.state, "prod", "expired")
	testutil.AllowLogin(t, f.state, "prod")
	if out, _ := f.chk.Login(ctx, prod, quiet); out.Code != CodeOK || out.Entry.State != status.Valid {
		t.Errorf("relogin: %+v", out)
	}

	f = newFixture(t, "oc")
	testutil.SetState(t, f.state, "prod", "expired")
	if out, _ := f.chk.Login(ctx, prod, quiet); out.Code != CodeAuth || !strings.Contains(out.Message, "oc login -w failed") {
		t.Errorf("login refused: %+v", out)
	}

	// The probe address is blocked, but the cluster answered: the login runs.
	f.online = false
	testutil.AllowLogin(t, f.state, "prod")
	if out, _ := f.chk.Login(ctx, prod, quiet); out.Code != CodeOK || out.Entry.State != status.Valid {
		t.Errorf("blocked probe address: %+v", out)
	}

	f = newFixture(t, "oc", "kubectl")
	if out, _ := f.chk.Login(ctx, prod, quiet); out.Code != CodeUnreachable {
		t.Errorf("down: %+v", out)
	}
	testutil.SetState(t, f.state, "dev", "expired")
	if out, _ := f.chk.Login(ctx, dev, quiet); out.Code != CodeAuth || !strings.Contains(out.Message, "no valid login") {
		t.Errorf("kubernetes expired: %+v", out)
	}
}

func TestLoginUntrustedCertificate(t *testing.T) {
	// The API server is trusted (the check passes), but oc login fails on a certificate,
	// in practice the OAuth server's: the cluster becomes untrusted, no retry.
	ctx := context.Background()
	f := newFixture(t, "oc")
	testutil.SetState(t, f.state, "prod", "expired")
	testutil.AllowLogin(t, f.state, "prod")
	testutil.UntrustedCert(t, f.state, "prod")
	out, err := f.chk.Login(ctx, prod, IO{Stdout: io.Discard, Stderr: io.Discard})
	if err != nil || out.Code != CodeUnreachable || out.NeedsTerminal || out.Entry.State != status.Untrusted ||
		!strings.Contains(out.Message, "oc login") {
		t.Errorf("login: %+v %v", out, err)
	}
	if e, ok := status.Read(f.chk.Paths.StatusDir(), "prod"); !ok || e.State != status.Untrusted {
		t.Errorf("cached: %+v", e)
	}
}

func TestEnvReplacesKubeconfig(t *testing.T) {
	f := newFixture(t)
	env := f.chk.env("prod")
	n := 0
	for _, kv := range env {
		if strings.HasPrefix(kv, "KUBECONFIG=") {
			n++
			if !strings.HasSuffix(kv, "/config.prod") {
				t.Errorf("KUBECONFIG = %s", kv)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d KUBECONFIG entries", n)
	}
}

// A login program that leaves a process holding its output (a browser) has still
// succeeded, and nobody waits for that process.
func TestLoginLeavesProcess(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	leave := func(f *fixture, name string) {
		bin, _ := tools.LookPath(name, f.chk.pathEnv())
		data, err := os.ReadFile(bin)
		if err != nil {
			t.Fatal(err)
		}
		script := strings.Replace(string(data), "#!/bin/sh\n", "#!/bin/sh\n/bin/sleep 20 &\n", 1)
		if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f := newFixture(t, "oc")
	leave(f, "oc")
	testutil.SetState(t, f.state, "prod", "expired")
	testutil.AllowLogin(t, f.state, "prod")
	start := time.Now()
	if out, err := f.chk.Login(ctx, prod, IO{Stdout: io.Discard, Stderr: io.Discard}); err != nil || out.Code != CodeOK || out.Entry.State != status.Valid {
		t.Errorf("oc: %+v %v", out, err)
	}
	if d := time.Since(start); d > 12*time.Second {
		t.Errorf("waited %v for the process left behind", d)
	}
	if err := run(exec.Command("/bin/sh", "-c", "/bin/sleep 20 & exit 3")); err == nil {
		t.Error("a failure must stay one")
	}
}
