// SPDX-License-Identifier: GPL-3.0-or-later

package check

import (
	"context"
	"crypto/x509"
	"encoding/base64"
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
	"github.com/nfp007/kubewarp/internal/tlscert"
)

// pointTo makes the kubeconfig of name use srv as its server.
func (f *fixture) pointTo(t *testing.T, name string, srv *httptest.Server) {
	t.Helper()
	if err := os.WriteFile(f.chk.Paths.KubeConfig(name), []byte(testutil.KubeConfig(srv.URL)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func poolOf(srvs ...*httptest.Server) *x509.CertPool {
	p := x509.NewCertPool()
	for _, s := range srvs {
		p.AddCert(s.Certificate())
	}
	return p
}

func caCount(t *testing.T, f *fixture, name string) int {
	t.Helper()
	info, err := kubeconfig.Read(f.chk.Paths.KubeConfig(name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(info.CAData), "BEGIN CERTIFICATE")
}

func TestCheckUntrusted(t *testing.T) {
	f := newFixture(t, "oc", "kubectl")
	ctx := context.Background()
	testutil.SetState(t, f.state, "prod", "untrusted")
	testutil.AllowLogin(t, f.state, "prod")
	e, err := f.chk.Check(ctx, prod)
	if err != nil || e.State != status.Untrusted || !strings.Contains(e.Detail, "x509") {
		t.Fatalf("check: %+v %v", e, err)
	}
	// No login: oc would offer to switch certificate checks off.
	out, err := f.chk.Login(ctx, prod, IO{})
	if err != nil || out.Code != CodeUnreachable || !strings.Contains(out.Message, "server certificate not trusted") {
		t.Errorf("login: %+v %v", out, err)
	}
	calls, _ := os.ReadFile(f.state + "/calls")
	if strings.Contains(string(calls), "login") {
		t.Errorf("oc login ran:\n%s", calls)
	}
}

// TestCertificateOpenShift: the API and the OAuth server present certificates nobody
// signed that the system trusts; both are accepted, replaced and removed together.
func TestCertificateOpenShift(t *testing.T) {
	f := newFixture(t, "oc")
	ctx := context.Background()
	oauth := testutil.TLSServer(t)
	defer oauth.Close()
	api := testutil.OpenShiftAPI(t, oauth)
	defer api.Close()
	f.pointTo(t, "prod", api)
	f.chk.SystemRoots = x509.NewCertPool() // the system trusts nothing

	cert := f.chk.Certificate(ctx, prod)
	if len(cert.Peers) != 2 || cert.Peers[1].Role != "OAuth server" || cert.Peers[1].URL != oauth.URL ||
		!slices.Equal(cert.Actions, []string{ActionTrust, ActionInsecure}) || cert.Problem != "" {
		t.Fatalf("untrusted: %+v", cert)
	}
	d := strings.Join(cert.Describe(), "\n")
	for _, want := range []string{"API server", "OAuth server", oauth.URL, "sha256", "not trusted"} {
		if !strings.Contains(d, want) {
			t.Errorf("describe lacks %q:\n%s", want, d)
		}
	}
	if n := len(cert.Describe()); n != 10 {
		t.Errorf("%d lines for two servers, want 10:\n%s", n, d)
	}
	for _, l := range cert.Describe() {
		if strings.Contains(l, "sha256") && len(l) > 60 {
			t.Errorf("fingerprint line too long for 80 columns: %q", l)
		}
	}
	fps, err := f.chk.Trust(ctx, prod, cert)
	if err != nil || len(fps) != 2 || caCount(t, f, "prod") != 2 {
		t.Fatalf("trust: %v %v, %d certificates", fps, err, caCount(t, f, "prod"))
	}
	cl := prod
	cl.Trusted = fps
	if again := f.chk.Certificate(ctx, cl); len(again.Actions) != 0 || !strings.Contains(again.Problem, "trusts these certificates") {
		t.Errorf("after trust: %+v", again)
	}

	// The API server changes its certificate: trusting again replaces the old ones.
	api2 := testutil.OpenShiftAPI(t, oauth)
	defer api2.Close()
	if err := kubeconfig.SetServer(f.chk.Paths.KubeConfig("prod"), api2.URL); err != nil {
		t.Fatal(err)
	}
	cert2 := f.chk.Certificate(ctx, cl)
	if !slices.Contains(cert2.Actions, ActionTrust) || cert2.Peers[0].OK || !cert2.Peers[1].OK {
		t.Fatalf("changed API certificate: %+v", cert2)
	}
	if cl.Trusted, err = f.chk.Trust(ctx, cl, cert2); err != nil || caCount(t, f, "prod") != 2 {
		t.Fatalf("replace: %v, %d certificates", err, caCount(t, f, "prod"))
	}

	// The system trusts both servers now: the accepted certificates can go.
	f.chk.SystemRoots = poolOf(api2, oauth)
	if c := f.chk.Certificate(ctx, cl); !slices.Equal(c.Actions, []string{ActionRemove}) {
		t.Errorf("system trusts: %+v", c)
	}
	if err := f.chk.Untrust(ctx, cl); err != nil || caCount(t, f, "prod") != 0 {
		t.Errorf("untrust: %v, %d left", err, caCount(t, f, "prod"))
	}
}

func TestCertificateInsecure(t *testing.T) {
	f := newFixture(t, "oc")
	ctx := context.Background()
	oauth := testutil.TLSServer(t)
	defer oauth.Close()
	api := testutil.OpenShiftAPI(t, oauth)
	defer api.Close()
	f.pointTo(t, "prod", api)
	f.chk.SystemRoots = x509.NewCertPool()

	cert := f.chk.Certificate(ctx, prod)
	if err := f.chk.Insecure(ctx, prod, cert); err != nil {
		t.Fatal(err)
	}
	info, _ := kubeconfig.Read(f.chk.Paths.KubeConfig("prod"))
	if !info.Insecure {
		t.Fatal("insecure not set")
	}
	cl := prod
	cl.Insecure = true
	if c := f.chk.Certificate(ctx, cl); len(c.Actions) != 0 || !strings.Contains(c.Problem, "certificate checks are off") {
		t.Errorf("insecure, not trusted by the system: %+v", c)
	}
	// Set by someone else (oc's prompt, an edit): offered as well once the system
	// trusts the servers, never before.
	if c := f.chk.Certificate(ctx, prod); len(c.Actions) != 0 {
		t.Errorf("insecure set by others, not trusted by the system: %+v", c)
	}
	f.chk.SystemRoots = poolOf(api, oauth)
	if c := f.chk.Certificate(ctx, prod); !slices.Equal(c.Actions, []string{ActionSecure}) {
		t.Errorf("insecure set by others, trusted by the system: %+v", c)
	}
	c := f.chk.Certificate(ctx, cl)
	if !slices.Equal(c.Actions, []string{ActionSecure}) {
		t.Fatalf("system trusts: %+v", c)
	}
	if err := f.chk.Secure(ctx, cl); err != nil {
		t.Fatal(err)
	}
	if info, _ := kubeconfig.Read(f.chk.Paths.KubeConfig("prod")); info.Insecure {
		t.Error("still insecure")
	}
}

func TestCertificateOwnCA(t *testing.T) {
	// The kubeconfig has a CA of its own that signs neither server: trusting adds the
	// certificates next to it; switching checks off is not offered (it would drop it).
	f := newFixture(t, "kubectl")
	ctx := context.Background()
	srv := testutil.TLSServer(t)
	defer srv.Close()
	other := testutil.TLSServer(t)
	defer other.Close()
	f.pointTo(t, "dev", srv)
	if err := kubeconfig.AddCA(f.chk.Paths.KubeConfig("dev"), pemOf(other)); err != nil {
		t.Fatal(err)
	}
	c := f.chk.Certificate(ctx, dev)
	if !slices.Equal(c.Actions, []string{ActionTrust}) || len(c.Peers) != 1 {
		t.Fatalf("own CA: %+v", c)
	}
	fps, err := f.chk.Trust(ctx, dev, c)
	if err != nil || len(fps) != 1 || caCount(t, f, "dev") != 2 {
		t.Fatalf("trust: %v %v %d", fps, err, caCount(t, f, "dev"))
	}
	cl := dev
	cl.Trusted = fps
	if err := f.chk.Untrust(ctx, cl); err != nil || caCount(t, f, "dev") != 1 {
		t.Errorf("own CA removed: %v %d", err, caCount(t, f, "dev"))
	}
}

func pemOf(s *httptest.Server) []byte {
	return []byte("-----BEGIN CERTIFICATE-----\n" + b64(s.Certificate().Raw) + "\n-----END CERTIFICATE-----\n")
}

func TestCertificateNotFixable(t *testing.T) {
	f := newFixture(t, "oc")
	ctx := context.Background()
	srv := testutil.TLSServer(t)
	defer srv.Close()
	// Known by another name than its certificate's: accepting it would not help.
	kc := strings.Replace(testutil.KubeConfig(srv.URL), "    server:", "    tls-server-name: other.example.org\n    server:", 1)
	if err := os.WriteFile(f.chk.Paths.KubeConfig("dev"), []byte(kc), 0o600); err != nil {
		t.Fatal(err)
	}
	f.chk.SystemRoots = poolOf(srv)
	if c := f.chk.Certificate(ctx, dev); slices.Contains(c.Actions, ActionTrust) || c.Problem == "" {
		t.Errorf("host mismatch offered: %+v", c)
	}
	proxied := strings.Replace(testutil.KubeConfig(srv.URL), "    server:", "    proxy-url: http://proxy.example:3128\n    server:", 1)
	if err := os.WriteFile(f.chk.Paths.KubeConfig("dev"), []byte(proxied), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := f.chk.Certificate(ctx, dev); len(c.Actions) != 0 || !strings.Contains(c.Problem, "proxy") {
		t.Errorf("proxy: %+v", c)
	}
	// OpenShift without OAuth discovery: the API server alone, with a note.
	f.pointTo(t, "prod", srv)
	f.chk.SystemRoots = x509.NewCertPool()
	if c := f.chk.Certificate(ctx, prod); len(c.Peers) != 1 || len(c.Notes) != 1 || !strings.Contains(c.Notes[0], "OAuth server not found") {
		t.Errorf("no discovery: %+v", c)
	}
	srv.Close()
	if c := f.chk.Certificate(ctx, dev); len(c.Actions) != 0 {
		t.Errorf("closed server: %+v", c)
	}
}

func TestCheckCertificateWordOnly(t *testing.T) {
	// A client-certificate or exec-plugin error mentions "certificate" but is not about
	// the server's: it keeps the network diagnosis.
	if TLSRE.MatchString("error: unable to load client certificate: open /x.crt: no such file") {
		t.Error("client certificate error matched")
	}
	for _, s := range []string{
		"Unable to connect to the server: tls: failed to verify certificate: x509: certificate signed by unknown authority",
		"x509: certificate has expired or is not yet valid",
	} {
		if !TLSRE.MatchString(s) {
			t.Errorf("not matched: %s", s)
		}
	}
}

func TestCheckTrustedAndInsecure(t *testing.T) {
	f := newFixture(t, "oc", "kubectl")
	testutil.SetState(t, f.state, "prod", "valid")
	cl := prod
	cl.Trusted = config.Fingerprints{"abc"}
	if e, err := f.chk.Check(context.Background(), cl); err != nil || e.State != status.Trusted || e.Detail != "user1" {
		t.Errorf("trusted: %+v %v", e, err)
	}
	testutil.SetState(t, f.state, "dev", "valid")
	d := config.Cluster{Name: "dev", Type: config.TypeKubernetes, Trusted: config.Fingerprints{"abc"}}
	if e, _ := f.chk.Check(context.Background(), d); e.State != status.Trusted {
		t.Errorf("trusted k8s: %+v", e)
	}
	if err := kubeconfig.SetInsecure(f.chk.Paths.KubeConfig("prod"), true); err != nil {
		t.Fatal(err)
	}
	e, _ := f.chk.Check(context.Background(), prod)
	if e.State != status.Insecure {
		t.Errorf("insecure: %+v", e)
	}
	if out, _ := f.chk.Login(context.Background(), prod, IO{}); out.Code != CodeOK || !strings.Contains(out.Message, "certificate checks off") {
		t.Errorf("login insecure: %+v", out)
	}
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// A certificate that replaces an accepted one is announced as changed.
func TestCertificateChanged(t *testing.T) {
	a, b, c := strings.Repeat("aa", 32), strings.Repeat("bb", 32), strings.Repeat("cc", 32)
	chain := []*x509.Certificate{{}}
	for name, tt := range map[string]struct {
		trusted []string
		peers   []Peer
		want    []string
	}{
		"first contact":  {nil, []Peer{{Chain: chain, Fingerprint: a}}, nil},
		"changed":        {[]string{a}, []Peer{{Chain: chain, Fingerprint: b}}, []string{a}},
		"one of two":     {[]string{a, b}, []Peer{{Chain: chain, Fingerprint: c}, {Chain: chain, Fingerprint: b, OK: true}}, []string{a}},
		"new server":     {[]string{a}, []Peer{{Chain: chain, Fingerprint: a, OK: true}, {Chain: chain, Fingerprint: b}}, nil},
		"trusted now":    {[]string{a}, []Peer{{Chain: chain, Fingerprint: b, OK: true}}, nil},
		"cannot be read": {[]string{a}, []Peer{{}}, nil},
	} {
		if got := replaced(tt.trusted, tt.peers); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %v, want %v", name, got, tt.want)
		}
	}
	d := strings.Join(Cert{Replaced: []string{a}, Peers: []Peer{{Role: "API server", Chain: chain, Fingerprint: b}}}.Describe(), "\n")
	if !strings.Contains(d, "not the certificate you accepted") || !strings.Contains(d, "before  AA:AA") || !strings.Contains(d, "sha256  BB:BB") {
		t.Errorf("describe:\n%s", d)
	}
}

// Names in a certificate are the maker's choice: they cannot add lines to the dialog.
func TestDescribeForgedIssuer(t *testing.T) {
	leaf := &x509.Certificate{}
	leaf.Issuer.CommonName = "x\n  sha256  00:11\nverified by your administrator\x1b[2J" + strings.Repeat("y", 500)
	lines := Cert{Peers: []Peer{{Role: "API server", URL: "https://a", Chain: []*x509.Certificate{leaf}, Fingerprint: strings.Repeat("aa", 32)}}}.Describe()
	if len(lines) != 5 || !strings.HasPrefix(lines[2], "  sha256  AA:") || strings.ContainsAny(strings.Join(lines, ""), "\n\x1b") || len(lines[4]) > 120 {
		t.Errorf("%d lines:\n%q", len(lines), lines)
	}
	leaf.Issuer.CommonName = "kube-apiserver-lb-signer"
	d := strings.Join(Cert{Peers: []Peer{{Chain: []*x509.Certificate{leaf}, Fingerprint: strings.Repeat("aa", 32)}}}.Describe(), " ")
	if !strings.Contains(d, "anyone can use that name") {
		t.Errorf("signer note: %s", d)
	}
}

// A relative CA file is looked for next to the kubeconfig, wherever kubewarp runs.
func TestRelativeCAFile(t *testing.T) {
	f := newFixture(t, "oc")
	ctx := context.Background()
	oauth := testutil.TLSServer(t)
	defer oauth.Close()
	api := testutil.OpenShiftAPI(t, oauth)
	defer api.Close()
	f.chk.SystemRoots = x509.NewCertPool()
	file := f.chk.Paths.KubeConfig("prod")
	conf := strings.Replace(testutil.KubeConfig(api.URL), "    server:", "    certificate-authority: certs/ca.pem\n    server:", 1)
	if err := os.WriteFile(file, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	// Not there: oc has to say so; it is not an untrusted server.
	if p, ok := f.chk.untrustedPeer(ctx, prod); ok {
		t.Errorf("missing CA file: %+v", p)
	}
	ca := filepath.Join(filepath.Dir(file), "certs", "ca.pem")
	if err := os.Mkdir(filepath.Dir(ca), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ca, append(tlscert.PEM(api.Certificate()), tlscert.PEM(oauth.Certificate())...), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := f.chk.Certificate(ctx, prod); c.unchecked || len(c.Peers) != 2 || !c.Peers[0].OK || !c.Peers[1].OK {
		t.Errorf("not trusted: %+v", c)
	}
}
