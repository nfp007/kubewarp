// SPDX-License-Identifier: GPL-3.0-or-later

package kubeconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.prod")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const several = `# my file
apiVersion: v1
kind: Config
clusters:
- name: prod
  cluster: {server: "https://old.example.com:6443", certificate-authority-data: b2xk, insecure-skip-tls-verify: false, tls-server-name: old, proxy-url: "http://proxy.example.com"}
- name: api-old
  cluster: {server: "https://OLD.example.com:6443/", certificate-authority: /old.crt, insecure-skip-tls-verify: true}
- name: other
  cluster: {server: "https://other.example.com"}
contexts:
- {name: now, context: {cluster: prod, user: me, namespace: shop}}
- {name: second, context: {cluster: api-old, user: admin}}
- {name: elsewhere, context: {cluster: other, user: them}}
current-context: now
users:
- name: me
  user: {token: s3cret1, client-certificate-data: s3cret2, client-key-data: s3cret3}
- name: admin
  user: {exec: {command: s3cret4}}
- name: them
  user: {token: keep}
`

func TestMoveServer(t *testing.T) {
	p := writeFile(t, several)
	if err := MoveServer(p, "https://old.example.com:6443", Connection{Server: "https://new.example.com", CA: []byte("new")}, keepNone); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(p)
	s := string(data)
	for _, gone := range []string{"s3cret", "old.example.com", "OLD", "b2xk", "/old.crt", "insecure", "tls-server-name", "exec"} {
		if strings.Contains(s, gone) {
			t.Errorf("%q is still there:\n%s", gone, s)
		}
	}
	for _, stays := range []string{"# my file", "token: keep", "https://other.example.com", "namespace: shop", "proxy-url", "current-context: now"} {
		if !strings.Contains(s, stays) {
			t.Errorf("%q is gone:\n%s", stays, s)
		}
	}
	info, err := Read(p)
	if err != nil || info.Server != "https://new.example.com" || string(info.CAData) != "new" || info.Insecure || info.User != "me" {
		t.Errorf("%+v %v", info, err)
	}
	if err := MoveServer(p, "https://new.example.com", Connection{Server: "https://third.example.com", Insecure: true}, keepNone); err != nil {
		t.Fatal(err)
	}
	if info, _ := Read(p); !info.Insecure || len(info.CAData) != 0 || info.Server != "https://third.example.com" {
		t.Errorf("insecure: %+v", info)
	}
}

func TestMoveServerRefuses(t *testing.T) {
	for name, tc := range map[string]struct{ data, want string }{
		"shared login": {strings.Replace(several, "user: them}", "user: me}", 1), "another cluster"},
		"other server": {strings.Replace(several, "https://old", "https://mine", 1), "another server"},
		"aliases":      {strings.Replace(several, "{token: keep}", "&a {token: keep}\n- name: x\n  user: *a", 1), "aliases"},
		"same name":    {strings.Replace(several, "- name: them", "- name: me", 1), "same name"},
		"broken":       {"clusters: [", "yaml"},
	} {
		p := writeFile(t, tc.data)
		err := MoveServer(p, "https://old.example.com:6443", Connection{Server: "https://new.example.com"}, keepNone)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
		if data, _ := os.ReadFile(p); string(data) != tc.data {
			t.Errorf("%s: the file changed", name)
		}
	}
}

func TestSetTLS(t *testing.T) {
	p := writeFile(t, several)
	add := func(have []byte) []byte { return append(have, "+new"...) }
	if err := SetTLS(p, "https://old.example.com:6443", add, false); err != nil {
		t.Fatal(err)
	}
	info, _ := Read(p)
	if string(info.CAData) != "old+new" || info.Insecure {
		t.Errorf("%+v", info)
	}
	if err := SetTLS(p, "https://old.example.com:6443", add, true); err != nil {
		t.Fatal(err)
	}
	if info, _ = Read(p); len(info.CAData) != 0 || !info.Insecure {
		t.Errorf("%+v", info)
	}
	if data, _ := os.ReadFile(p); strings.Count(string(data), "s3cret") != 4 {
		t.Errorf("login changed:\n%s", data)
	}
	if err := SetTLS(p, "https://new.example.com", add, false); err == nil {
		t.Error("settings for another server accepted")
	}
}

func keepNone([]byte) error { return nil }

func TestSameServer(t *testing.T) {
	a := "https://api.example.com"
	for b, want := range map[string]bool{
		a: true, a + "/": true, a + ":443": true, "https://API.example.com": true,
		a + ":6443": false, "http://api.example.com": false, a + "/k8s": false, "https://api.example.org": false, "": false, "x": false,
	} {
		if SameServer(a, b) != want || SameServer(b, a) != want {
			t.Errorf("%q: want %v", b, want)
		}
	}
	if SameServer("", "") {
		t.Error("nothing is a server")
	}
}

func TestForCluster(t *testing.T) {
	p := writeFile(t, string(ForCluster("a", Connection{Server: "https://a.example.com", CA: []byte("ca")})))
	if info, err := Read(p); err != nil || string(info.CAData) != "ca" || info.Insecure || info.Context != "a" {
		t.Errorf("%+v %v", info, err)
	}
	p = writeFile(t, string(ForCluster("a", Connection{Server: "https://a.example.com", Insecure: true})))
	if info, err := Read(p); err != nil || !info.Insecure {
		t.Errorf("%+v %v", info, err)
	}
}
