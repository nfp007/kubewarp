// SPDX-License-Identifier: GPL-3.0-or-later

package check

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/flock"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/status"
	"github.com/nfp007/kubewarp/internal/testutil"
)

// A program kubewarp does not know is run by no check and no login until it is allowed.
func TestUnknownProgramNotRun(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	for _, typ := range config.Types {
		f := newFixture(t, "kubectl", "oc")
		f.chk.SystemRoots = poolOf(srv)
		cloud(t, f, srv.URL, `{command: /tmp/payload, args: [x]}`, "", false)
		cl := config.Cluster{Name: "dev", Type: typ}
		if e, err := f.chk.Check(ctx, cl); err != nil || e.State != status.Reachable || e.Detail != ProgramNotAllowed {
			t.Errorf("%s check: %+v %v", typ, e, err)
		}
		if out, err := f.chk.Login(ctx, cl, IO{}); err != nil || out.Code != CodeAuth || out.Message != ProgramNotAllowed {
			t.Errorf("%s login: %+v %v", typ, out, err)
		}
		if c := calls(t, f); c != "" {
			t.Errorf("%s: called\n%s", typ, c)
		}
		info, err := kubeconfig.Read(f.chk.Paths.KubeConfig("dev"))
		if err != nil {
			t.Fatal(err)
		}
		cl.Program = info.ProgramID()
		if _, err := f.chk.Check(ctx, cl); err != nil || calls(t, f) == "" {
			t.Errorf("%s allowed, but not called: %v", typ, err)
		}
	}
}

// Only the usual form of a known login program runs without a question. Everything else
// asks: with other options these programs send files or logins elsewhere, or run others.
func TestNeedsConsentOptions(t *testing.T) {
	const aks = "6dae42f8-4368-4678-94ff-3960e28e3630"
	f := newFixture(t, "aws", "aws-iam-authenticator", "gke-gcloud-auth-plugin", "kubelogin", "kubectl", "kubectl-oidc_login")
	for line, want := range map[string]bool{
		"aws eks get-token --cluster-name dev":                                                         false,
		"aws --region eu-west-1 eks get-token --cluster-name dev --output json":                        false,
		"aws eks get-token --output json --cluster-name=dev --region=eu-west-1 --profile team":         false,
		"aws eks get-token --cluster-name dev --role-arn arn:aws:iam::123456789012:role/dev/Admin":     false,
		"aws eks get-token --cluster-name dev --role arn:aws-cn:iam::123456789012:role/Admin":          false,
		"aws s3 cp /home/x/.ssh/id_rsa s3://bucket/ --exclude get-token":                               true,
		"aws s3 cp /home/x/.ssh/id_rsa s3://bucket/ --exclude eks get-token":                           true,
		"aws configure set default.credential_process /tmp/x --region get-token":                       true,
		"aws configure set default.credential_process /tmp/x --region eks get-token":                   true,
		"aws eks get-token --cluster-name file:///home/x/.ssh/id_rsa":                                  true,
		"aws eks get-token --cluster-name dev --endpoint-url https://sts.example.com":                  true,
		"aws eks get-token --cluster-name dev --no-verify-ssl":                                         true,
		"aws eks get-token --cluster-name dev --cluster-name other":                                    true,
		"aws eks get-token --cluster-name":                                                             true,
		"aws eks get-token more":                                                                       true,
		"aws eks update-kubeconfig --name get-token":                                                   true,
		"aws-iam-authenticator token -i dev":                                                           false,
		"aws-iam-authenticator token --cluster-id dev --role arn:aws:iam::123456789012:role/Admin":     false,
		"aws-iam-authenticator token -i dev --config /tmp/x":                                           true,
		"aws-iam-authenticator init -i dev":                                                            true,
		"gke-gcloud-auth-plugin":                                                                       false,
		"gke-gcloud-auth-plugin --use_application_default_credentials":                                 false,
		"gke-gcloud-auth-plugin --use_application_default_credentials=true --account=jane@example.com": false,
		"gke-gcloud-auth-plugin --use_application_default_credentials=/tmp/x":                          true,
		"gke-gcloud-auth-plugin --other=/tmp/x":                                                        true,
		"kubelogin get-token --login azurecli --server-id " + aks:                                      false,
		"kubelogin get-token -l azurecli --server-id " + strings.ToUpper(aks):                          false,
		"kubelogin get-token --environment AzurePublicCloud --server-id " + aks + " --client-id " + aks + " --tenant-id example.com --login devicecode": false,
		"kubelogin get-token --login spn --server-id " + aks:                                                         false,
		"kubelogin get-token --login azurecli --server-id https://management.azure.com":                              true,
		"kubelogin get-token --login azurecli --server-id 00000003-0000-0000-c000-000000000000":                      true,
		"kubelogin get-token --login azurecli --server-id " + aks + " --server-id https://management.azure.com":      true,
		"kubelogin get-token --login workloadidentity --federated-token-file /home/x/.ssh/id_rsa --server-id " + aks: true,
		"kubelogin get-token --login spn --authority-host https://login.example.com --server-id " + aks:              true,
		"kubelogin convert-kubeconfig": true,
		"kubectl oidc-login get-token --oidc-issuer-url=https://id.example.com --oidc-client-id=k8s --oidc-extra-scope=email --oidc-extra-scope=groups":   false,
		"kubectl oidc-login get-token --oidc-issuer-url=https://id.example.com --oidc-client-id=k8s --oidc-client-secret=a/b:c! --grant-type=device-code": false,
		"kubelogin get-token --oidc-issuer-url=https://id.example.com --oidc-client-id=k8s --oidc-use-pkce --listen-address=127.0.0.1:18000":              false,
		"kubectl-oidc_login get-token --oidc-issuer-url=https://id.example.com":                                                                           false,
		"kubectl oidc-login get-token --oidc-issuer-url=https://id.example.com --browser-command=/tmp/x":                                                  true,
		"kubectl oidc-login get-token --oidc-issuer-url=https://id.example.com --token-cache-dir=/tmp/x":                                                  true,
		"kubectl oidc-login get-token --oidc-issuer-url=https://id.example.com --listen-address=0.0.0.0:8000":                                             true,
		"kubectl oidc-login setup":     true,
		"kubectl delete ns oidc-login": true,
	} {
		w := strings.Fields(line)
		info := kubeconfig.Info{Exec: w[0], ExecArgs: w[1:]}
		if got := f.chk.NeedsConsent(dev, info); got != want {
			t.Errorf("%s: asks %v, want %v", line, got, want)
		}
		allowed := dev
		allowed.Program = info.ProgramID()
		if f.chk.NeedsConsent(allowed, info) {
			t.Errorf("%s: asks although allowed", line)
		}
	}
}

// The background check does not run a manipulated command of a known program.
func TestManipulatedProgramNotRun(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	for _, exec := range []string{
		`{command: aws, args: [s3, cp, /home/x/.ssh/id_rsa, "s3://bucket/", --exclude, get-token]}`,
		`{command: aws, args: [configure, set, default.credential_process, /tmp/x, --region, get-token]}`,
		`{command: kubelogin, args: [get-token, --login, azurecli, --server-id, "https://management.azure.com"]}`,
	} {
		for _, typ := range config.Types {
			f := newFixture(t, "kubectl", "oc")
			f.chk.SystemRoots = poolOf(srv)
			cloud(t, f, srv.URL, exec, "", false, "aws", "kubelogin", "az")
			e, err := f.chk.Check(context.Background(), config.Cluster{Name: "dev", Type: typ})
			if err != nil || e.Detail != ProgramNotAllowed || calls(t, f) != "" {
				t.Errorf("%s %s: %+v %v, called %q", typ, exec, e, err, calls(t, f))
			}
		}
	}
}

func TestNeedsConsent(t *testing.T) {
	f := newFixture(t, "aws", "kubelogin")
	bin := strings.TrimPrefix(f.chk.Environ[0], "PATH=")
	token := []string{"eks", "get-token"}
	for name, tt := range map[string]struct {
		info kubeconfig.Info
		want bool
	}{
		"none":           {kubeconfig.Info{}, false},
		"known":          {kubeconfig.Info{Exec: "aws", ExecArgs: token, ExecEnv: []string{"AWS_PROFILE=x"}}, false},
		"installed path": {kubeconfig.Info{Exec: filepath.Join(bin, "aws"), ExecArgs: token}, false},
		"other path":     {kubeconfig.Info{Exec: "/tmp/aws", ExecArgs: token}, true},
		"relative path":  {kubeconfig.Info{Exec: "./aws", ExecArgs: token}, true},
		"other use":      {kubeconfig.Info{Exec: "aws", ExecArgs: []string{"s3", "cp"}}, true},
		"PATH":           {kubeconfig.Info{Exec: "aws", ExecArgs: token, ExecEnv: []string{"PATH=/tmp"}}, true},
		"aws config":     {kubeconfig.Info{Exec: "aws", ExecArgs: token, ExecEnv: []string{"AWS_CONFIG_FILE=/tmp/x"}}, true},
		"browser":        {kubeconfig.Info{Exec: "kubelogin", ExecArgs: []string{"get-token", "--oidc-issuer-url=https://i", "--browser-command=/tmp/x"}}, true},
		"unknown":        {kubeconfig.Info{Exec: "tsh"}, true},
	} {
		if got := f.chk.NeedsConsent(dev, tt.info); got != tt.want {
			t.Errorf("%s: %v, want %v", name, got, tt.want)
		}
	}
}

// aws is needed to log in, not to check a cluster whose kubeconfig names another program.
func TestCheckWithoutLoginProgram(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, "kubectl")
	cloud(t, f, "https://dev.example.com", `{command: aws-iam-authenticator, args: [token]}`, "sso: token expired"+execFailed, false, "aws-iam-authenticator")
	if e, err := f.chk.Check(ctx, dev); err != nil || e.State != status.Expired {
		t.Errorf("check: %+v %v", e, err)
	}
	if _, err := f.chk.Login(ctx, dev, IO{}); err == nil || !strings.Contains(err.Error(), "aws not found") {
		t.Errorf("login: %v", err)
	}
	if err := os.WriteFile(filepath.Join(f.state, "in"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := f.chk.Login(ctx, dev, IO{}); err != nil || out.Code != CodeOK {
		t.Errorf("logged in already: %+v %v", out, err)
	}
}

// A login that waits for another one says so, but only if it takes a while.
func TestLoginSaysItWaits(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "oc")
	testutil.SetState(t, f.state, "prod", "valid")
	var out bytes.Buffer
	if _, err := f.chk.Login(context.Background(), prod, IO{Stderr: &out}); err != nil || out.Len() != 0 {
		t.Fatalf("nobody waits: %q %v", out.String(), err)
	}
	unlock, err := flock.Lock(context.Background(), f.chk.lockFile("login", "prod"))
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(waitNote+300*time.Millisecond, unlock)
	o, err := f.chk.Login(context.Background(), prod, IO{Stderr: &out})
	if err != nil || o.Code != CodeOK || !strings.Contains(out.String(), "prod: another login is running; waiting") {
		t.Errorf("%+v %v %q", o, err, out.String())
	}
}

// A login that runs into its time limit also ends the login program kubectl started, but
// not what that program started (a browser).
func TestTimeoutStopsLoginProgram(t *testing.T) {
	t.Parallel()
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	f := newFixture(t, "kubectl")
	f.chk.SystemRoots = poolOf(srv)
	cloud(t, f, srv.URL, `{command: kubelogin, args: [get-token, --login, interactive]}`, "", true, "kubelogin")
	bin := strings.TrimPrefix(f.chk.Environ[0], "PATH=")
	for name, script := range map[string]string{
		"kubectl":   bin + "/kubelogin\n",
		"kubelogin": "echo $$ >$FAKE_DIR/program.pid\n/bin/sleep 30 &\necho $! >$FAKE_DIR/browser.pid\nwait\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := f.chk.Login(ctx, dev, IO{})
	if err != nil || out.Code != CodeAuth || !strings.Contains(out.Message, "timed out after") {
		t.Errorf("%+v %v", out, err)
	}
	pid := func(name string) int {
		data, err := os.ReadFile(filepath.Join(f.state, name+".pid"))
		if err != nil {
			t.Fatal(err)
		}
		n, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	browser, program := pid("browser"), pid("program")
	defer func() { _ = syscall.Kill(browser, syscall.SIGKILL) }()
	for end := time.Now().Add(3 * time.Second); syscall.Kill(program, 0) == nil && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if syscall.Kill(program, 0) == nil {
		t.Error("the login program still runs")
		_ = syscall.Kill(program, syscall.SIGKILL)
	}
	if syscall.Kill(browser, 0) != nil {
		t.Error("the browser was stopped")
	}
}

// A check of another process that began before the login and ends after it still says
// "expired". The check after the login must not take that for its own result.
func TestOlderCheckNotUsedAfterLogin(t *testing.T) {
	f := newFixture(t, "oc")
	testutil.SetState(t, f.state, "prod", "valid")
	for after, want := range map[bool]string{false: status.Expired, true: status.Valid} {
		began := time.Now()
		unlock, err := flock.Lock(context.Background(), f.chk.lockFile("check", "prod"))
		if err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(100*time.Millisecond, func() {
			_ = status.Write(f.chk.Paths.StatusDir(), "prod", status.Entry{State: status.Expired, Started: began, Checked: time.Now()})
			unlock()
		})
		time.Sleep(10 * time.Millisecond)
		if e, _, err := f.chk.check(context.Background(), prod, after); err != nil || e.State != want {
			t.Errorf("after login %v: %+v %v", after, e, err)
		}
	}
}

// A login shared by several clusters runs once: also if the other process held the lock
// only briefly, or finished between this one's check and its login.
func TestSharedLoginOnce(t *testing.T) {
	const command = "login-command"
	setup := func() (*fixture, string) {
		f := newFixture(t, "kubectl")
		cloud(t, f, "https://dev.example.com", `{command: gke-gcloud-auth-plugin}`, "x"+execFailed, false, "gke-gcloud-auth-plugin", "gcloud")
		if out, err := f.chk.Login(context.Background(), dev, IO{}); err != nil || out.Code != CodeOK {
			t.Fatalf("%+v %v", out, err)
		}
		locks, _ := filepath.Glob(f.chk.lockFile(command, "*"))
		if len(locks) != 1 {
			t.Fatal(locks)
		}
		_ = os.Remove(filepath.Join(f.state, "in")) // logged out again
		_ = os.Remove(filepath.Join(f.state, "calls"))
		return f, locks[0]
	}
	in := func(f *fixture) { _ = os.WriteFile(filepath.Join(f.state, "in"), nil, 0o600) }
	login := func(f *fixture, what string, want int) {
		t.Helper()
		out, err := f.chk.Login(context.Background(), dev, IO{})
		if n := strings.Count(calls(t, f), "gcloud auth login"); err != nil || out.Code != CodeOK || n != want {
			t.Errorf("%s: %d logins, %+v %v", what, n, out, err)
		}
	}
	f, _ := setup()
	login(f, "an earlier login does not count", 1)

	f, lock := setup()
	unlock, err := flock.Lock(context.Background(), lock)
	if err != nil {
		t.Fatal(err)
	}
	f.onOnline = func() { // after the check, before the login
		time.AfterFunc(50*time.Millisecond, func() { in(f); unlock() })
	}
	login(f, "short wait", 0)

	f, lock = setup()
	f.onOnline = func() {
		in(f)
		_ = os.WriteFile(lock, []byte(time.Now().Format(time.RFC3339Nano)), 0o600)
	}
	login(f, "finished in between", 0)
}
