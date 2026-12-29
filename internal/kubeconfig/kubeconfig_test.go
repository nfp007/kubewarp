// SPDX-License-Identifier: GPL-3.0-or-later

package kubeconfig

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/nfp007/kubewarp/internal/testutil"
)

func TestRead(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.dev")
	if err := os.WriteFile(p, []byte(testutil.KubeConfig("https://api.dev.example.com:6443")), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := Read(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Server != "https://api.dev.example.com:6443" || info.Context != "ctx" || info.User != "u" {
		t.Errorf("info = %+v", info)
	}
}

func TestReadNoServer(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.x")
	if err := os.WriteFile(p, []byte("apiVersion: v1\nkind: Config\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(p); err == nil {
		t.Error("expected error")
	}
}

func TestNoneParses(t *testing.T) {
	p := filepath.Join(t.TempDir(), "none")
	if err := os.WriteFile(p, []byte(None), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := Read(p)
	if err != nil || info.Server != "https://no-cluster-selected.invalid" {
		t.Fatalf("info = %+v, err = %v", info, err)
	}
}

func TestDiscover(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"config.prod", "config.dev", "config.bad name", "other", ".config_meta"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "config.dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "config.dev"), filepath.Join(dir, "config.link")); err != nil {
		t.Fatal(err)
	}
	got, err := Discover(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"bad name", "dev", "link", "prod"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestLooksLikeOpenShift(t *testing.T) {
	tests := map[string]bool{
		"https://api.prod.example.com:6443": true,
		"https://api.prod.example.com":      false,
		"https://k8s.example.com:6443":      false,
		"https://127.0.0.1:41234":           false,
		"::not a url":                       false,
	}
	for in, want := range tests {
		if got := LooksLikeOpenShift(in); got != want {
			t.Errorf("%q = %v, want %v", in, got, want)
		}
	}
}

func TestSetServer(t *testing.T) {
	dir := t.TempDir()
	orig := `apiVersion: v1
kind: Config
# a comment
clusters:
- cluster:
    certificate-authority-data: QUJD
    server: https://old.example.com:6443
  name: c1
- cluster:
    server: https://other.example.com
  name: c2
contexts:
- context:
    cluster: c1
    user: u
  name: x
current-context: x
users:
- name: u
  user:
    token: sha256~secret
`
	real := filepath.Join(dir, "real.yaml")
	if err := os.WriteFile(real, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.dev")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := SetServer(link, "https://new.example.com:6443"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("link replaced")
	}
	if fi, _ := os.Stat(real); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	got, _ := os.ReadFile(real)
	var before, after map[string]any
	if err := yaml.Unmarshal([]byte(orig), &before); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(got, &after); err != nil {
		t.Fatal(err)
	}
	before["clusters"].([]any)[0].(map[string]any)["cluster"].(map[string]any)["server"] = "https://new.example.com:6443"
	if !reflect.DeepEqual(before, after) {
		t.Errorf("more than the server changed:\n%s", got)
	}
	if !strings.Contains(string(got), "# a comment") || !strings.Contains(string(got), "\n- cluster:") {
		t.Errorf("comment or list layout lost:\n%s", got)
	}
	if info, err := Read(link); err != nil || info.Server != "https://new.example.com:6443" || info.Contexts != 1 {
		t.Errorf("read back: %+v %v", info, err)
	}
	if err := os.WriteFile(real, []byte("kind: Config\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetServer(link, "https://x.example.com"); err == nil {
		t.Error("no clusters: expected an error")
	}
}

func TestAddRemoveCA(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.yaml")
	if err := os.WriteFile(real, []byte(testutil.KubeConfig("https://api.dev.example.com:6443")), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.dev")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	a, b := testCert(t, "a"), testCert(t, "b")
	if err := AddCA(link, a.pem); err != nil {
		t.Fatal(err)
	}
	if err := AddCA(link, b.pem); err != nil {
		t.Fatal(err)
	}
	info, err := Read(link)
	if err != nil {
		t.Fatal(err)
	}
	if string(info.CAData) != string(a.pem)+string(b.pem) || info.Server != "https://api.dev.example.com:6443" {
		t.Errorf("CA data %q server %q", info.CAData, info.Server)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("link replaced")
	}
	if fi, _ := os.Stat(real); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}

	// Only the named certificate goes; the other stays.
	if removed, err := RemoveCA(link, a.fp); err != nil || !removed {
		t.Fatalf("remove a: %v %v", removed, err)
	}
	if info, _ := Read(link); string(info.CAData) != string(b.pem) {
		t.Errorf("after removing a: %q", info.CAData)
	}
	if removed, err := RemoveCA(link, a.fp); err != nil || removed {
		t.Errorf("second remove: %v %v", removed, err)
	}
	// The last one takes the key with it.
	if removed, err := RemoveCA(link, b.fp); err != nil || !removed {
		t.Fatalf("remove b: %v %v", removed, err)
	}
	data, _ := os.ReadFile(real)
	if strings.Contains(string(data), "certificate-authority-data") {
		t.Errorf("empty key left:\n%s", data)
	}

	// A CA file or invalid data is not touched.
	withFile := strings.Replace(testutil.KubeConfig("https://api.dev.example.com:6443"), "    server:", "    certificate-authority: /etc/ca.pem\n    server:", 1)
	if err := os.WriteFile(real, []byte(withFile), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AddCA(link, a.pem); err == nil || !strings.Contains(err.Error(), "/etc/ca.pem") {
		t.Errorf("CA file: %v", err)
	}
	invalid := strings.Replace(testutil.KubeConfig("https://api.dev.example.com:6443"), "    server:", "    certificate-authority-data: '%%%'\n    server:", 1)
	if err := os.WriteFile(real, []byte(invalid), 0o600); err != nil {
		t.Fatal(err)
	}
	if info, err := Read(link); err != nil || !info.CAInvalid {
		t.Errorf("invalid CA data: %+v %v (must stay readable)", info, err)
	}
	if err := AddCA(link, a.pem); err == nil {
		t.Error("CA added to invalid data")
	}
}

type pemCert struct {
	pem []byte
	fp  string
}

// testCert returns a self-signed certificate as PEM and its SHA-256 (hex).
func testCert(t *testing.T, cn string) pemCert {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(der)
	return pemCert{pem: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), fp: hex.EncodeToString(sum[:])}
}

func TestSetInsecure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.dev")
	if err := os.WriteFile(path, []byte(testutil.KubeConfig("https://api.dev.example.com:6443")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := AddCA(path, testCert(t, "a").pem); err != nil {
		t.Fatal(err)
	}
	if err := SetInsecure(path, true); err != nil {
		t.Fatal(err)
	}
	info, err := Read(path)
	if err != nil || !info.Insecure || len(info.CAData) != 0 || info.Server != "https://api.dev.example.com:6443" {
		t.Fatalf("insecure on: %+v %v", info, err)
	}
	if err := SetInsecure(path, true); err != nil { // again: no duplicate key
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if n := strings.Count(string(data), "insecure-skip-tls-verify"); n != 1 {
		t.Errorf("%d keys:\n%s", n, data)
	}
	if err := SetInsecure(path, false); err != nil {
		t.Fatal(err)
	}
	if info, _ := Read(path); info.Insecure {
		t.Error("insecure still on")
	}
	withFile := strings.Replace(testutil.KubeConfig("https://api.dev.example.com:6443"), "    server:", "    certificate-authority: /etc/ca.pem\n    server:", 1)
	if err := os.WriteFile(path, []byte(withFile), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetInsecure(path, true); err == nil {
		t.Error("insecure set over a CA file")
	}
}

// A kubewarp that was killed leaves its lock file; the next edit takes it over. One that
// still runs is waited for.
func TestLeftLock(t *testing.T) {
	old := lockWait
	t.Cleanup(func() { lockWait = old })
	lockWait = 150 * time.Millisecond
	path := testutil.NewHome(t).Write(t, "config.dev", testutil.KubeConfig("https://a.example.com"))
	unlock, err := lock(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := SetServer(path, "https://b.example.com"); err == nil {
		t.Error("a held lock was ignored")
	}
	unlock()
	if err := os.WriteFile(path+".lock", []byte(lockMark), 0o600); err != nil { // nobody holds it
		t.Fatal(err)
	}
	if err := SetServer(path, "https://b.example.com"); err != nil {
		t.Error(err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("left: %v", entries)
	}
}

// Edits wait for the lock file of oc and kubectl, and remove only their own.
func TestEditLock(t *testing.T) {
	old := lockWait
	t.Cleanup(func() { lockWait = old })
	lockWait = 150 * time.Millisecond
	path := filepath.Join(t.TempDir(), "config.dev")
	if err := os.WriteFile(path, ForServer("dev", "https://a.example.com"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := func() string { i, _ := Read(path); return i.Server }
	if err := os.WriteFile(path+".lock", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetServer(path, "https://b.example.com"); err == nil || !strings.Contains(err.Error(), "config.dev.lock") || server() != "https://a.example.com" {
		t.Errorf("locked: %v %s", err, server())
	}
	if _, err := os.Stat(path + ".lock"); err != nil {
		t.Error("the other program's lock was removed")
	}
	lockWait = 5 * time.Second
	time.AfterFunc(100*time.Millisecond, func() { // the other program writes a token and ends
		data, _ := os.ReadFile(path)
		_ = os.WriteFile(path, []byte(strings.Replace(string(data), "user: {}", "user: {token: new}", 1)), 0o600)
		_ = os.Remove(path + ".lock")
	})
	if err := SetServer(path, "https://b.example.com"); err != nil || server() != "https://b.example.com" {
		t.Errorf("released: %v %s", err, server())
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "token: new") {
		t.Errorf("the token written meanwhile is lost:\n%s", data)
	}
	if _, err := os.Stat(path + ".lock"); err == nil {
		t.Error("lock left behind")
	}
}
