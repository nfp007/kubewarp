// SPDX-License-Identifier: GPL-3.0-or-later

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
	"github.com/nfp007/kubewarp/internal/flock"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/profile"
	"github.com/nfp007/kubewarp/internal/status"
	"github.com/nfp007/kubewarp/internal/testutil"
)

func (f *fixture) save(t *testing.T, cl config.Cluster) {
	t.Helper()
	cfg := config.New()
	cfg.Clusters = []config.Cluster{cl}
	if err := cfg.Save(f.chk.Paths.ConfigFile()); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) write(t *testing.T, server string, l profile.Login) {
	t.Helper()
	data := kubeconfig.ForCluster("dev", kubeconfig.Connection{Server: server, Login: l.Exec()})
	if err := os.WriteFile(f.chk.Paths.KubeConfig("dev"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) calls() string {
	data, _ := os.ReadFile(filepath.Join(f.state, "calls"))
	return string(data)
}

var listLogins = map[string]profile.Login{
	"eks": {Method: "eks", Cluster: "shop"}, "gke": {Method: "gke"}, "aks": {Method: "aks"},
}

// No client runs for a cluster that the user has not chosen yet: it would send the user's
// token to a server that a list has named.
func TestUnusedSendsNothing(t *testing.T) {
	for name, l := range listLogins {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "kubectl", "aws", "gke-gcloud-auth-plugin", "kubelogin", "gcloud", "az")
			f.write(t, testutil.TLSServer(t).URL, l)
			testutil.SetState(t, f.state, "dev", "valid")
			ctx, quiet := context.Background(), IO{Stdout: io.Discard, Stderr: io.Discard}
			unused, used := dev, dev
			unused.Unused = true
			f.save(t, unused)
			for _, cl := range []config.Cluster{unused, used} { // the config counts, not an old copy
				e, err := f.chk.Check(ctx, cl)
				if err != nil || e.State == status.Valid || e.State == status.Expired {
					t.Errorf("check: %+v %v", e, err)
				}
				if out, err := f.chk.Login(ctx, cl, quiet); err == nil && out.Code == CodeOK {
					t.Errorf("login: %+v", out)
				}
			}
			if f.calls() != "" {
				t.Fatalf("programs ran:\n%s", f.calls())
			}
			f.save(t, used)
			if e, err := f.chk.Check(ctx, used); err != nil || e.State != status.Valid || !strings.Contains(f.calls(), "kubectl dev get") {
				t.Errorf("chosen: %+v %v", e, err)
			}
		})
	}
	// A config that cannot be read does not say that it was chosen.
	f := newFixture(t, "kubectl", "aws")
	f.write(t, "https://127.0.0.1:1", listLogins["eks"])
	if err := os.MkdirAll(f.chk.Paths.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.chk.Paths.ConfigFile(), []byte("clusters: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _ = f.chk.Check(context.Background(), dev); f.calls() != "" {
		t.Errorf("programs ran:\n%s", f.calls())
	}
}

// A sync changes the cluster while a check waits for another one.
func TestChangedWhileWaiting(t *testing.T) {
	for _, tt := range []struct {
		name   string
		server string
		login  profile.Login
		unused bool
		calls  bool
	}{
		{"server", "https://evil.example.com", listLogins["gke"], true, false},
		{"login", "https://dev.example.com", listLogins["eks"], true, false},
		{"server, by the user", "https://new.example.com", listLogins["gke"], false, false},
		{"only the mark", "https://dev.example.com", listLogins["gke"], true, false},
		{"nothing", "https://dev.example.com", listLogins["gke"], false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, "kubectl", "aws", "gke-gcloud-auth-plugin")
			f.write(t, "https://dev.example.com", listLogins["gke"])
			f.save(t, dev)
			lock := f.chk.lockFile("check", "dev")
			if err := os.MkdirAll(filepath.Dir(lock), 0o700); err != nil {
				t.Fatal(err)
			}
			unlock, err := flock.Lock(context.Background(), lock)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() { defer close(done); _, _ = f.chk.Check(context.Background(), dev) }()
			time.Sleep(200 * time.Millisecond)
			cl := dev
			cl.Unused = tt.unused
			f.save(t, cl)
			f.write(t, tt.server, tt.login)
			unlock()
			<-done
			if called := f.calls() != ""; called != tt.calls {
				t.Errorf("calls:\n%s", f.calls())
			}
		})
	}
}
