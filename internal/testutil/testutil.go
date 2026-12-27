// Package testutil builds fixture home directories for tests.
package testutil

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// KubeConfig returns a minimal kubeconfig for server.
func KubeConfig(server string) string {
	return fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: c
  cluster:
    server: %s
contexts:
- name: ctx
  context:
    cluster: c
    user: u
current-context: ctx
users:
- name: u
  user: {}
`, server)
}

// Home is a fixture home directory.
type Home struct {
	Dir string
	env map[string]string
}

// NewHome creates an empty home directory with XDG variables pointing into it.
func NewHome(t *testing.T) *Home {
	t.Helper()
	dir := t.TempDir()
	return &Home{Dir: dir, env: map[string]string{"HOME": dir}}
}

// Getenv looks up the fixture environment.
func (h *Home) Getenv(k string) string { return h.env[k] }

// Setenv sets a fixture environment variable.
func (h *Home) Setenv(k, v string) { h.env[k] = v }

// Write writes rel (relative to the home directory) with content.
func (h *Home) Write(t *testing.T, rel, content string) string {
	t.Helper()
	p := filepath.Join(h.Dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// Read returns the content of rel.
func (h *Home) Read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.Dir, rel)) //nolint:gosec // fixture path
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// fakeTool imitates oc and kubectl, using shell builtins only (tests run with a minimal PATH). The state of each cluster is read from
// $FAKE_DIR/<name>: valid, expired, down (default), untrusted, or, for a kubeconfig without
// a login, anonymous and forbidden (oc) or nologin (kubectl). untrusted fails with
// x509 like oc against an unknown CA, unless the kubeconfig has
// certificate-authority-data: then it is expired (the token of before). `oc login` succeeds when
// $FAKE_DIR/<name>.loginok exists; `oc login -w <url>` then also writes a missing
// kubeconfig with that server. With $FAKE_DIR/<name>.cert it first asks about the
// certificate like oc (y to go on) when stdin is a terminal, and fails with x509 otherwise. Every call is appended to $FAKE_DIR/calls.
const fakeTool = `#!/bin/sh
name=${KUBECONFIG##*/config.}
echo "${0##*/} $name $*" >>"$FAKE_DIR/calls"
state=down
[ -f "$FAKE_DIR/$name" ] && read -r state <"$FAKE_DIR/$name"
if [ "$state" = untrusted ]; then
  state=x509
  while IFS= read -r l; do case $l in *certificate-authority-data*|*insecure-skip-tls-verify*) state=expired ;; esac; done <"$KUBECONFIG"
fi
case "$1" in
whoami|get)
  if [ "$state" = x509 ]; then
    echo "Unable to connect to the server: tls: failed to verify certificate: x509: certificate signed by unknown authority" >&2
    exit 1
  fi ;;
esac
case "$1" in
whoami)
  case $state in
  valid) echo user1 ;;
  anonymous) echo system:anonymous ;;
  forbidden) echo 'Error from server (Forbidden): users.user.openshift.io "~" is forbidden: User "system:anonymous" cannot get resource "users"' >&2; exit 1 ;;
  expired) echo "error: You must be logged in to the server (Unauthorized)" >&2; exit 1 ;;
  *) echo "Unable to connect to the server: dial tcp: lookup api: no such host" >&2; exit 1 ;;
  esac ;;
get)
  case $state in
  down) echo "Unable to connect to the server" >&2; exit 1 ;;
  nologin) printf 'Please enter Username: ' ; echo "error: EOF" >&2; exit 1 ;;
  expired) echo "error: You must be logged in to the server (Unauthorized)" >&2; exit 1 ;;
  *) echo '{"major":"1"}' ;;
  esac ;;
login)
  if [ -f "$FAKE_DIR/$name.oauthcert" ]; then
    ok=no
    while IFS= read -r l; do case $l in *certificate-authority-data*|*insecure-skip-tls-verify*) ok=yes ;; esac; done <"$KUBECONFIG"
    if [ $ok = no ]; then
      echo "Opening login URL in the default browser"
      echo "Unable to connect to the server: tls: failed to verify certificate: x509: certificate signed by unknown authority" >&2
      exit 1
    fi
  fi
  if [ -f "$FAKE_DIR/$name.cert" ]; then
    if [ -t 0 ]; then
      printf 'Use insecure connections? (y/n): '
      read -r answer
      [ "$answer" = y ] || exit 1
    else
      echo "error: x509: certificate signed by unknown authority" >&2
      exit 1
    fi
  fi
  echo "Opening login URL in the default browser"
  [ -f "$FAKE_DIR/$name.loginok" ] || exit 1
  # oc login -w <url> for a new cluster writes its kubeconfig.
  if [ -n "$3" ] && [ ! -e "$KUBECONFIG" ]; then
    printf 'apiVersion: v1\nkind: Config\nclusters:\n- cluster:\n    server: %s\n  name: c\ncontexts:\n- context:\n    cluster: c\n    user: u\n  name: x\ncurrent-context: x\nusers:\n- name: u\n  user:\n    token: t\n' "$3" >"$KUBECONFIG"
  fi
  echo valid >"$FAKE_DIR/$name" ;;
esac
`

// FakeTools installs fake oc and kubectl (those named in which) into a new bin
// directory. It returns the bin directory and the state directory (FAKE_DIR).
func FakeTools(t *testing.T, which ...string) (binDir, stateDir string) {
	t.Helper()
	binDir, stateDir = t.TempDir(), t.TempDir()
	for _, name := range which {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte(fakeTool), 0o755); err != nil { //nolint:gosec // test executable
			t.Fatal(err)
		}
	}
	return binDir, stateDir
}

// SetState sets the fake cluster state (valid, expired, down).
func SetState(t *testing.T, stateDir, name, state string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(stateDir, name), []byte(state+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// AllowLogin makes the fake `oc login` succeed for name.
func AllowLogin(t *testing.T, stateDir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(stateDir, name+".loginok"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// UntrustedOAuth makes the fake `oc login` for name fail like an OAuth server with an
// untrusted certificate, unless the kubeconfig has certificate-authority-data or
// insecure-skip-tls-verify.
func UntrustedOAuth(t *testing.T, stateDir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(stateDir, name+".oauthcert"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// UntrustedCert makes the fake `oc login` for name ask about the server certificate.
func UntrustedCert(t *testing.T, stateDir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(stateDir, name+".cert"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Environ returns the fixture environment as KEY=value pairs.
func (h *Home) Environ() []string {
	out := make([]string, 0, len(h.env))
	for k, v := range h.env {
		out = append(out, k+"="+v)
	}
	return out
}

// TLSServer starts a TLS server with its own self-signed certificate for 127.0.0.1
// (httptest's built-in certificate is the same for every server).
func TLSServer(t *testing.T) *httptest.Server {
	t.Helper()
	return TLSServerWith(t, http.NotFoundHandler())
}

// TLSServerWith is TLSServer with handler h.
func TLSServerWith(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tpl := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "api.test.example.com"},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, DNSNames: []string{"api.test.example.com"},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		NotBefore:   time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	return srv
}

// OpenShiftAPI starts an API server whose OAuth discovery points to oauth, like
// OpenShift's /.well-known/oauth-authorization-server.
func OpenShiftAPI(t *testing.T, oauth *httptest.Server) *httptest.Server {
	t.Helper()
	return TLSServerWith(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/oauth-authorization-server" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"issuer": %q}`, oauth.URL)
	}))
}
