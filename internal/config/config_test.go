// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestLoadMissing(t *testing.T) {
	cfg, exists, err := Load(filepath.Join(t.TempDir(), "config.yaml"))
	if err != nil || exists || cfg.Version != CurrentVersion || len(cfg.Clusters) != 0 {
		t.Fatalf("got %+v exists=%v err=%v", cfg, exists, err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.yaml")
	in := New()
	in.Clusters = []Cluster{{Name: "prod", Type: TypeOpenShift, Color: "red"}, {Name: "dev", Type: TypeKubernetes}}
	in.Keys = KeyConfigs{"switch": {"quit": {"esc"}}}
	if err := in.Save(path); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, err = %v", st.Mode(), err)
	}
	out, exists, err := Load(path)
	if err != nil || !exists {
		t.Fatal(err)
	}
	if len(out.Clusters) != 2 || !reflect.DeepEqual(out.Clusters[0], in.Clusters[0]) || out.Clusters[1].ColorOf() != DefaultColor {
		t.Errorf("clusters = %+v", out.Clusters)
	}
	if got := out.Keys["switch"]["quit"]; len(got) != 1 || got[0] != "esc" {
		t.Errorf("keys = %v", out.Keys)
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string // substring of the error, "" = valid
	}{
		{"ok", "version: 1\nclusters:\n- {name: a, type: openshift}\n", ""},
		{"no version", "clusters: []\n", "missing version"},
		{"newer", "version: 99\n", "newer"},
		{"bad name", "version: 1\nclusters:\n- {name: 'a b', type: openshift}\n", "invalid name"},
		{"dup", "version: 1\nclusters:\n- {name: a, type: openshift}\n- {name: a, type: openshift}\n", "duplicate"},
		{"bad type", "version: 1\nclusters:\n- {name: a, type: k3s}\n", "invalid type"},
		{"bad color", "version: 1\nclusters:\n- {name: a, type: kubernetes, color: pink}\n", "invalid color"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(tt.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			_, _, err := Load(path)
			switch {
			case tt.want == "" && err != nil:
				t.Errorf("unexpected error %v", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Errorf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestValidName(t *testing.T) {
	for _, n := range []string{"dev", "prod-1", "kind.local", "a_b"} {
		if !ValidName(n) {
			t.Errorf("%q should be valid", n)
		}
	}
	for _, n := range []string{"", ".", "..", "a/b", "a b", "a'b", "a;b"} {
		if ValidName(n) {
			t.Errorf("%q should be invalid", n)
		}
	}
}

func TestStrict(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(p, []byte("version: 1\nclusters:\n- name: prod\n  type: openshift\n  colour: red\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(p); err != nil {
		t.Errorf("Load must ignore unknown keys: %v", err)
	}
	if _, err := Strict(p); err == nil || !strings.Contains(err.Error(), "colour") {
		t.Errorf("Strict: %v", err)
	}
}

func TestTrustedFingerprints(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"trusted: abc", "[abc]"},
		{"trusted: [abc, def]", "[abc def]"},
		{"trusted: ''", "[]"},
	} {
		var cl Cluster
		if err := yaml.Unmarshal([]byte("name: x\ntype: openshift\n"+tt.in+"\n"), &cl); err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprint([]string(cl.Trusted)); got != tt.want {
			t.Errorf("%s: %s, want %s", tt.in, got, tt.want)
		}
	}
	out, err := yaml.Marshal(Cluster{Name: "x", Type: "openshift", Trusted: Fingerprints{"abc", "def"}, Insecure: true})
	if err != nil || !strings.Contains(string(out), "trusted: [abc, def]") || !strings.Contains(string(out), "insecure: true") {
		t.Errorf("marshal: %s %v", out, err)
	}
}

func TestCheckNewName(t *testing.T) {
	for n, want := range map[string]string{
		"dev": "", "lock-1": "", "a-b": "",
		"lock": "lock file", "prod.lock": "lock file", "-x": "option", "a b": "allowed", "": "allowed",
	} {
		if err := CheckNewName(n); (err == nil) != (want == "") || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: %v, want %q", n, err, want)
		}
	}
}
