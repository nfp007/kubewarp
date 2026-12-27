package check

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/diagnose"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/status"
	"github.com/nfp007/kubewarp/internal/testutil"
)

type fixture struct {
	chk    *Checker
	state  string
	online bool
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
		ProbeURL:   "https://probe.example",
		Online:     func(context.Context) bool { return f.online },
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

	f.online = false
	if out, _ := f.chk.Login(ctx, prod, quiet); out.Code != CodeUnreachable || !strings.Contains(out.Message, "network down") {
		t.Errorf("offline: %+v", out)
	}
	calls, _ := os.ReadFile(filepath.Join(f.state, "calls"))
	if strings.Count(string(calls), "login -w") != 1 {
		t.Errorf("oc login must not run while offline:\n%s", calls)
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
