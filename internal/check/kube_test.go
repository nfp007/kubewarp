// SPDX-License-Identifier: GPL-3.0-or-later

package check

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/status"
	"github.com/nfp007/kubewarp/internal/testutil"
)

func TestMethodOf(t *testing.T) {
	for _, tt := range []struct {
		exec, args, env string
		provider, cmd   string
		self, terminal  bool
	}{
		{"aws", "--region eu-west-1 eks get-token --cluster-name dev", "AWS_PROFILE=team", "AWS", "aws sso login --profile team", false, false},
		{"/usr/local/bin/aws", "eks get-token --profile=other", "AWS_PROFILE=team", "AWS", "aws sso login --profile other", false, false},
		{"aws-iam-authenticator", "token -i dev", "", "AWS", "aws sso login", false, false},
		{"gke-gcloud-auth-plugin", "", "", "Google Cloud", "gcloud auth login", false, false},
		{"gke-gcloud-auth-plugin", "--use_application_default_credentials", "", "Google Cloud", "gcloud auth application-default login", false, false},
		{"kubelogin", "get-token --login azurecli --server-id x --tenant-id t1", "", "Azure", "az login --tenant t1", false, false},
		{"kubelogin", "get-token -l azd --server-id x", "", "Azure", "azd auth login", false, false},
		{"kubelogin", "get-token --server-id x", "AAD_LOGIN_METHOD=interactive", "Azure", "", true, false},
		{"kubelogin", "get-token --server-id x", "", "Azure", "", true, true},
		{"kubelogin", "get-token --login spn --server-id x", "", "Azure", "", false, false},
		{"kubelogin", "get-token --oidc-issuer-url=https://id.example.com", "", "OIDC", "", true, false},
		{"kubectl", "oidc-login get-token --oidc-issuer-url=https://id.example.com --grant-type=device-code", "", "OIDC", "", true, true},
		{"kubectl-oidc_login", "get-token", "", "OIDC", "", true, false},
		{"kubelogin", "get-token --login azurecli --login interactive", "", "Azure", "", true, false}, // the last one counts
		{"kubectl", "--v=1 oidc-login get-token", "", "OIDC", "", true, false},
		{"aws", "s3 cp x get-token", "", "", "", false, false},
		{"other", "get-token", "", "", "", false, false},
		{"", "", "", "", "", false, false},
	} {
		m, ok := MethodOf(kubeconfig.Info{Exec: tt.exec, ExecArgs: strings.Fields(tt.args), ExecEnv: strings.Fields(tt.env)})
		if ok != (tt.provider != "") || m.Provider != tt.provider || strings.Join(m.Command, " ") != tt.cmd || m.Self != tt.self || m.Terminal != tt.terminal {
			t.Errorf("%s %s %s: %+v", tt.exec, tt.args, tt.env, m)
		}
	}
}

// cloud writes a kubeconfig with a login program and fake programs: kubectl fails with the
// text in $FAKE_DIR/err until one of the others (or, for self, kubectl itself) logged in.
func cloud(t *testing.T, f *fixture, server, exec, errText string, self bool, programs ...string) {
	t.Helper()
	cfg := strings.Replace(testutil.KubeConfig(server), "user: {}", "user: {exec: "+exec+"}", 1)
	write := func(path, data string, mode os.FileMode) {
		if err := os.WriteFile(path, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(f.chk.Paths.KubeConfig("dev"), cfg, 0o600)
	write(filepath.Join(f.state, "err"), errText, 0o600)
	bin := strings.TrimPrefix(f.chk.Environ[0], "PATH=")
	kubectl := `#!/bin/sh
echo "kubectl $*" >>"$FAKE_DIR/calls"
[ -f "$FAKE_DIR/in" ] && { echo '{"major":"1"}'; exit 0; }
`
	if self {
		kubectl += `echo "sign in at https://id.example.com" >&2; [ -f "$FAKE_DIR/refuse" ] && exit 1; : >"$FAKE_DIR/in"; exit 0` + "\n"
	} else {
		kubectl += `while IFS= read -r l; do echo "$l" >&2; done <"$FAKE_DIR/err"; exit 1` + "\n"
	}
	write(filepath.Join(bin, "kubectl"), kubectl, 0o700)
	for _, p := range programs {
		write(filepath.Join(bin, p), "#!/bin/sh\necho \"${0##*/} $* profile=$AWS_PROFILE\" >>\"$FAKE_DIR/calls\"\n[ -f \"$FAKE_DIR/refuse\" ] && { echo no >&2; exit 1; }\n: >\"$FAKE_DIR/in\"\n", 0o700)
	}
}

func calls(t *testing.T, f *fixture) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(f.state, "calls"))
	return string(b)
}

func TestLabel(t *testing.T) {
	for exec, want := range map[string]string{"aws-iam-authenticator": "eks", "gke-gcloud-auth-plugin": "gke", "kubelogin": "aks", "kubectl-oidc_login": "oidc", "tsh": "", "": ""} {
		if got := Label("kubernetes", kubeconfig.Info{Exec: exec}); got != want {
			t.Errorf("%q: %q, want %q", exec, got, want)
		}
	}
	if got := Label("openshift", kubeconfig.Info{Exec: "kubelogin"}); got != "" {
		t.Errorf("openshift: %q", got)
	}
}

const execFailed = "\nUnable to connect to the server: getting credentials: exec: executable x failed with exit code 1\n"

func TestCloudLogin(t *testing.T) {
	ctx := context.Background()
	aws := `{command: aws, args: [eks, get-token, --cluster-name, dev], env: [{name: AWS_PROFILE, value: team}]}`
	for name, tt := range map[string]struct {
		exec, err string
		programs  []string
		want      string // "" = no login command is run
	}{
		"aws sso":     {aws, "Error loading SSO Token: Token for x does not exist" + execFailed, []string{"aws"}, "aws sso login --profile team profile=team"},
		"aws console": {aws, "Your session has expired. Please reauthenticate using 'aws login'." + execFailed, []string{"aws"}, "aws login --profile team profile=team"},
		"aws keys":    {aws, "An error occurred (InvalidClientTokenId)" + execFailed, []string{"aws"}, ""},
		"google":      {`{command: gke-gcloud-auth-plugin}`, "failed to retrieve access token" + execFailed, []string{"gke-gcloud-auth-plugin", "gcloud"}, "gcloud auth login"},
		"azure":       {`{command: kubelogin, args: [get-token, --login, azurecli, --server-id, 6dae42f8-4368-4678-94ff-3960e28e3630]}`, "Please run 'az login'" + execFailed, []string{"kubelogin", "az"}, "az login"},
	} {
		f := newFixture(t, "oc", "kubectl")
		cloud(t, f, "https://dev.example.com", tt.exec, tt.err, false, tt.programs...)
		if e, err := f.chk.Check(ctx, dev); err != nil || e.State != status.Expired {
			t.Errorf("%s: check %+v %v", name, e, err)
		}
		if tt.want != "" {
			// A login that fails.
			testutil.SetState(t, f.state, "refuse", "")
			if out, err := f.chk.Login(ctx, dev, IO{}); err != nil || out.Code != CodeAuth || !strings.Contains(out.Message, "failed: no") {
				t.Errorf("%s: refused login %+v %v", name, out, err)
			}
			_ = os.Remove(filepath.Join(f.state, "refuse"))
		}
		out, err := f.chk.Login(ctx, dev, IO{})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if tt.want == "" {
			if out.Code != CodeAuth || strings.Contains(calls(t, f), "login") || !strings.Contains(out.Message, "no aws login renews them") {
				t.Errorf("%s: %+v\n%s", name, out, calls(t, f))
			}
			continue
		}
		if out.Code != CodeOK || out.Entry.State != status.Valid || !strings.Contains(calls(t, f), tt.want) {
			t.Errorf("%s: %+v\n%s", name, out, calls(t, f))
		}
	}
}

func TestCloudMissingProgramAndOffline(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, "kubectl")
	cloud(t, f, "https://dev.example.com", `{command: gke-gcloud-auth-plugin}`, "x"+execFailed, false, "gke-gcloud-auth-plugin")
	if e, err := f.chk.Check(ctx, dev); err != nil || e.State != status.Expired {
		t.Errorf("a check does not need gcloud: %+v %v", e, err)
	}
	if _, err := f.chk.Login(ctx, dev, IO{}); err == nil || !strings.Contains(err.Error(), "gcloud not found") {
		t.Errorf("missing gcloud: %v", err)
	}
	// An unknown program keeps the network and Teleport diagnosis.
	u := newFixture(t, "kubectl")
	cloud(t, u, "https://dev.example.com", `{command: tsh}`, "x"+execFailed, false, "tsh")
	allowed := dev
	allowed.Program = kubeconfig.Info{Exec: "tsh"}.ProgramID()
	if e, err := u.chk.Check(ctx, allowed); err != nil || e.State != status.Unreachable {
		t.Errorf("unknown program: %+v %v", e, err)
	}
	g := newFixture(t, "kubectl")
	cloud(t, g, "https://dev.example.com", `{command: aws, args: [eks, get-token]}`, "Could not connect to SSO"+execFailed, false, "aws")
	g.online = false
	if e, err := g.chk.Check(ctx, dev); err != nil || e.State != status.Unreachable {
		t.Errorf("offline: %+v %v", e, err)
	}
}

// A program that opens a browser by itself is called by a login only, never by a check.
func TestSelfLogin(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("probe sent credentials")
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	srv.Config.ErrorLog = nil
	f := newFixture(t, "kubectl")
	cloud(t, f, srv.URL, `{command: kubectl, args: [oidc-login, get-token, "--oidc-issuer-url=https://id.example.com"]}`, "", true, "kubectl-oidc_login")

	if e, err := f.chk.Check(ctx, dev); err != nil || e.State != status.Untrusted {
		t.Errorf("unknown CA: %+v %v", e, err)
	}
	if out, err := f.chk.Login(ctx, dev, IO{}); err != nil || out.Code != CodeUnreachable {
		t.Errorf("login with unknown CA: %+v %v", out, err)
	}
	f.chk.SystemRoots = srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	if e, err := f.chk.Check(ctx, dev); err != nil || e.State != status.Reachable || e.Detail != LoginNotChecked {
		t.Errorf("check: %+v %v", e, err)
	}
	if c := calls(t, f); c != "" {
		t.Errorf("a check called the login program: %s", c)
	}
	testutil.SetState(t, f.state, "refuse", "")
	if out, err := f.chk.Login(ctx, dev, IO{Stderr: io.Discard}); err != nil || out.Code != CodeAuth || out.Entry.State != status.Expired {
		t.Errorf("refused: %+v %v", out, err)
	}
	_ = os.Remove(filepath.Join(f.state, "refuse"))
	if out, err := f.chk.Login(ctx, dev, IO{Stderr: io.Discard}); err != nil || out.Code != CodeOK || out.Entry.State != status.Valid {
		t.Errorf("login: %+v %v", out, err)
	}
	srv.Close()
	if e, err := f.chk.Check(ctx, dev); err != nil || e.State != status.Unreachable {
		t.Errorf("down: %+v %v", e, err)
	}

	// A device code has to be shown: not without a terminal.
	g := newFixture(t, "kubectl")
	cfg := kubeconfig.Info{Exec: "kubelogin", ExecArgs: []string{"get-token"}}
	m, _ := MethodOf(cfg)
	if out, err := g.chk.loginKube(ctx, dev, cfg, m, status.Entry{}, "", IO{}); err != nil || !out.NeedsTerminal || slices.Contains(m.Programs, "az") {
		t.Errorf("device code: %+v %v", out, err)
	}
}

// The same for OpenShift: oc would call the program too. A switch calls it, through oc.
func TestSelfLoginOpenShift(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	f := newFixture(t, "kubectl", "oc")
	f.chk.SystemRoots = poolOf(srv)
	cloud(t, f, srv.URL, `{command: kubectl, args: [oidc-login, get-token, "--oidc-issuer-url=https://id.example.com"]}`, "", true, "kubectl-oidc_login")
	bin := strings.TrimPrefix(f.chk.Environ[0], "PATH=")
	oc := "#!/bin/sh\necho \"oc $*\" >>\"$FAKE_DIR/calls\"\n[ -f \"$FAKE_DIR/refuse\" ] && { echo refused >&2; exit 1; }\necho jane\n"
	if err := os.WriteFile(filepath.Join(bin, "oc"), []byte(oc), 0o700); err != nil {
		t.Fatal(err)
	}
	cl := config.Cluster{Name: "dev", Type: config.TypeOpenShift}
	if e, err := f.chk.Check(ctx, cl); err != nil || e.State != status.Reachable || e.Detail != LoginNotChecked || calls(t, f) != "" {
		t.Errorf("check: %+v %v, called %q", e, err, calls(t, f))
	}
	testutil.SetState(t, f.state, "refuse", "")
	if out, err := f.chk.Login(ctx, cl, IO{Stderr: io.Discard}); err != nil || out.Code != CodeAuth || out.Entry.State != status.Expired {
		t.Errorf("refused: %+v %v", out, err)
	}
	_ = os.Remove(filepath.Join(f.state, "refuse"))
	if out, err := f.chk.Login(ctx, cl, IO{Stderr: io.Discard}); err != nil || out.Code != CodeOK || out.Entry.State != status.Valid {
		t.Errorf("login: %+v %v", out, err)
	}
	if c := calls(t, f); c != "oc whoami\noc whoami\n" {
		t.Errorf("called %q", c)
	}
}

// Where the probe address is blocked, an answer of the cluster shows that the network
// works: the failed login program means expired.
func TestCloudBlockedProbeAddress(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	f := newFixture(t, "kubectl")
	cloud(t, f, srv.URL, `{command: aws, args: [eks, get-token]}`, "Error loading SSO Token"+execFailed, false, "aws")
	f.online = false
	f.chk.SystemRoots = poolOf(srv)
	if e, err := f.chk.Check(context.Background(), dev); err != nil || e.State != status.Expired {
		t.Errorf("%+v %v", e, err)
	}
}
