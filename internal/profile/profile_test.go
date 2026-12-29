// SPDX-License-Identifier: GPL-3.0-or-later

package profile

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const good = `version: 1
clusters:
  - name: prod
    type: openshift
    server: https://api.prod.example.com:6443
    color: red
  - name: dev
    server: https://dev.example.com
  - name: stage
    server: https://api.stage.example.com:6443
`

func TestParse(t *testing.T) {
	p, err := Parse([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	want := []Cluster{
		{Name: "prod", Type: "openshift", Server: "https://api.prod.example.com:6443", Color: "red"},
		{Name: "dev", Type: "kubernetes", Server: "https://dev.example.com", Color: "blue"},
		{Name: "stage", Type: "openshift", Server: "https://api.stage.example.com:6443", Color: "blue"},
	}
	for i, w := range want {
		if !reflect.DeepEqual(p.Clusters[i], w) {
			t.Errorf("cluster %d = %+v, want %+v", i, p.Clusters[i], w)
		}
	}
}

func TestParseRejects(t *testing.T) {
	one := func(fields string) string {
		return "version: 1\nclusters:\n  - {name: a, server: \"https://a.example.com\"" + fields + "}\n"
	}
	for name, tc := range map[string]struct{ data, want string }{
		"web page":       {"\n<!DOCTYPE html><html></html>", "web page"},
		"kubeconfig":     {"apiVersion: v1\nkind: Config\nclusters: []\n", "kubeconfig"},
		"empty":          {"", "cluster list"},
		"no version":     {"clusters: []\n", "version: 1 is missing"},
		"newer":          {"version: 3\nclusters: []\n", "kubewarp update"},
		"newer, new key": {"version: 3\nteams: []\n", "kubewarp update"},
		"no clusters":    {"version: 1\n", "no clusters"},
		"insecure":       {one(", insecure: true"), "insecure"},
		"trusted":        {one(", trusted: [ab]"), "trusted"},
		"token":          {one(", token: x"), "token"},
		"type":           {one(", type: k3s"), "invalid type"},
		"color":          {one(", color: pink"), "invalid color"},
		"path in name":   {"version: 1\nclusters: [{name: ../x, server: \"https://a\"}]\n", "invalid name"},
		"twice":          {"version: 1\nclusters: [{name: a, server: \"https://a\"}, {name: a, server: \"https://b\"}]\n", "twice"},
		"http server":    {"version: 1\nclusters: [{name: a, server: \"http://a\"}]\n", "invalid server"},
		"no server":      {"version: 1\nclusters: [{name: a}]\n", "invalid server"},
		"credentials":    {"version: 1\nclusters: [{name: a, server: \"https://u:p@a\"}]\n", "invalid server"},
		"escape in URL":  {"version: 1\nclusters: [{name: a, server: \"https://a\\e[2J\"}]\n", "invalid server"},
		"escape in key":  {"version: 1\n\"x\\e[2J\": 1\n", "cluster list"},
		"two documents":  {good + "---\n" + good, "more than one YAML document"},
		"unicode server": {"version: 1\nclusters: [{name: a, server: \"https://\\u202Ea\"}]\n", "invalid server"},
	} {
		_, err := Parse([]byte(tc.data))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		} else if strings.Contains(err.Error(), "\x1b") {
			t.Errorf("%s: escape code in the message", name)
		}
	}
}

func TestLoad(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(good)) }))
	defer plain.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/team.yaml":
			_, _ = w.Write([]byte(good))
		case "/moved":
			http.Redirect(w, r, "/team.yaml", http.StatusFound)
		case "/downgrade":
			http.Redirect(w, r, plain.URL, http.StatusFound)
		case "/login":
			_, _ = w.Write([]byte("<html>Sign in</html>"))
		case "/big":
			_, _ = w.Write(make([]byte, MaxSize+1))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "team.yaml")
	if err := os.WriteFile(file, []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, src := range []string{file, srv.URL + "/team.yaml", srv.URL + "/moved"} {
		if p, err := Load(ctx, srv.Client(), src); err != nil || len(p.Clusters) != 3 {
			t.Errorf("%s: %v", src, err)
		}
	}
	for src, want := range map[string]string{
		plain.URL:                      "only https",
		"ftp://example.com/x":          "only https",
		"https://":                     "not a valid address",
		file + ".nope":                 "no such file",
		filepath.Dir(file):             "directory",
		srv.URL + "/downgrade":         "without https",
		srv.URL + "/login":             "web page",
		srv.URL + "/big":               "too large",
		srv.URL + "/none?token=s3cret": "404",
	} {
		_, err := Load(ctx, srv.Client(), src)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: %v, want %q", src, err, want)
		}
	}
	// A server whose certificate the client does not trust; the token stays out of the message.
	if _, err := Load(ctx, http.DefaultClient, srv.URL+"/team.yaml?token=s3cret"); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("untrusted: %v", err)
	}
}
