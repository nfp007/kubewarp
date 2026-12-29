// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const edited = `# my clusters
version: 1 # schema
clusters:
    # production, be careful
    - name: prod # main
      type: openshift
      note: ask the team first
    # playground
    - {name: dev, type: kubernetes}
    - name: stage
      type: kubernetes
      color: red
keys:
    switch:
        quit: [esc] # not q
diagnostics:
    probeURL: https://probe.example.com
    later: x
future: 1
# the end
`

func save(t *testing.T, in string, change func(c *Config)) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(in), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	change(c)
	if err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	got, _, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := len(got.Clusters), len(c.Clusters); a != b {
		t.Errorf("%d clusters read back, want %d", a, b)
	}
	data, _ := os.ReadFile(p)
	return string(data)
}

func TestSaveKeepsEdits(t *testing.T) {
	for name, tt := range map[string]struct {
		change   func(c *Config)
		old, new string // the only difference
	}{
		"nothing": {func(*Config) {}, "", ""},
		"colour": {
			func(c *Config) { c.Clusters[2].Color = "green" }, "color: red", "color: green",
		},
		"new value": {
			func(c *Config) { c.Clusters[1].Color = "green" }, "type: kubernetes}", "type: kubernetes, color: green}",
		},
		"value gone": {
			func(c *Config) { c.Clusters[2].Color = "" }, "      color: red\n", "",
		},
		"rename": {
			func(c *Config) { c.Clusters[0].Name = "live" }, "name: prod", "name: live",
		},
		"delete": {
			func(c *Config) { c.Clusters = c.Clusters[:2] }, "    - name: stage\n      type: kubernetes\n      color: red\n", "",
		},
		"add": {
			func(c *Config) { c.Clusters = append(c.Clusters, Cluster{Name: "x", Type: "openshift"}) },
			"      color: red\n", "      color: red\n    - name: x\n      type: openshift\n",
		},
		"diagnostics": {
			func(c *Config) { c.Diagnostics.Teleport = true }, "    later: x\n", "    later: x\n    teleport: true\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			want := strings.Replace(edited, tt.old, tt.new, 1)
			if got := save(t, edited, tt.change); got != want {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
	got := save(t, edited, func(c *Config) { c.Clusters[0], c.Clusters[1] = c.Clusters[1], c.Clusters[0] })
	if p, d := strings.Index(got, "# production"), strings.Index(got, "# playground"); p < d || d < 0 {
		t.Errorf("comments did not move with their clusters:\n%s", got)
	}
}

func TestSaveUnusualFiles(t *testing.T) {
	add := func(c *Config) { c.Clusters = append(c.Clusters, Cluster{Name: "x", Type: "openshift"}) }
	for name, in := range map[string]string{
		"empty list": "# note\nversion: 1\nclusters: []\n",
		"no list":    "# note\nversion: 1\n",
		"null list":  "# note\nversion: 1\nclusters:\n",
		"anchor":     "# note\nversion: 1\nclusters:\n- &a {name: a, type: openshift}\n- <<: *a\n  name: b\n",
	} {
		if got := save(t, in, add); !strings.Contains(got, "# note") || !strings.Contains(got, "    - name: x\n") {
			t.Errorf("%s:\n%s", name, got)
		}
	}
	// Deleting what an alias refers to cannot keep the file as it is, but must not break it.
	in := "version: 1\nclusters:\n- &a {name: a, type: openshift}\n- <<: *a\n  name: b\n"
	if got := save(t, in, func(c *Config) { c.Clusters = c.Clusters[1:] }); !strings.Contains(got, "name: b") || strings.Contains(got, "*a") {
		t.Errorf("anchor deleted:\n%s", got)
	}
}

func TestSaveKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "config.yaml")
	if err := os.Symlink("dotfiles/kw.yaml", link); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "dotfiles", "kw.yaml")
	for _, mode := range []os.FileMode{0o600, 0o644} { // first: the target does not exist
		if err := New().Save(link); err != nil {
			t.Fatal(err)
		}
		if l, err := os.Readlink(link); err != nil || l != "dotfiles/kw.yaml" {
			t.Fatalf("link: %q %v", l, err)
		}
		if st, err := os.Stat(target); err != nil || st.Mode().Perm() != mode {
			t.Errorf("target: %v %v, want %v", st, err, mode)
		}
		if err := os.Chmod(target, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const synced = `version: 1
sync:
    mode: on # all lists
    later: x
sources:
    # the team's
    - id: team-222222
      from: /srv/team.yaml
      branch: main
      mode: off
clusters:
    # first
    - {name: a, type: openshift, id: a-222222, source: team-222222, note: one}
    # second
    - {name: b, type: kubernetes, id: b-222222, source: team-222222, note: two, labels: {env: dev}}
    - name: mine
      type: kubernetes
`

func TestSaveSync(t *testing.T) {
	if got := save(t, synced, func(c *Config) {
		if c.Sync.Mode != SyncOn || c.ModeOf(c.Sources[0]) != SyncOff {
			t.Errorf("modes: %q %q", c.Sync.Mode, c.Sources[0].Mode)
		}
	}); got != synced {
		t.Errorf("changed:\n%s", got)
	}
	// Swapped names: comments and unknown keys stay with their cluster.
	got := save(t, synced, func(c *Config) { c.Clusters[0].Name, c.Clusters[1].Name = "b", "a" })
	for _, want := range []string{
		"# first\n    - {name: b, type: openshift, id: a-222222, source: team-222222, note: one}",
		"# second\n    - {name: a, type: kubernetes, id: b-222222, source: team-222222, note: two, labels: {env: dev}}",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	got = save(t, synced, func(c *Config) {
		c.Sync.Mode = SyncOff
		c.Sources[0].Mode = ""
		c.Sources[0].Deleted = []Deleted{{"x-222222", "x"}}
		c.Clusters[1].Source, c.Clusters[1].Labels = "", nil
		c.Sources = append(c.Sources, Source{ID: "two-222222", From: "/x", Mode: SyncOn})
	})
	for _, want := range []string{"# all lists", "later: x", "# the team's", "branch: main", "id: x-222222", "note: two", "# second"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(got), 0o600); err != nil {
		t.Fatal(err)
	}
	c, _, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Sync.Mode != SyncOff || c.ModeOf(c.Sources[0]) != SyncOff || c.ModeOf(c.Sources[1]) != SyncOn || c.Clusters[1].Source != "" || c.Clusters[1].Labels != nil {
		t.Errorf("read back: %+v", c)
	}
}

func TestSyncValidate(t *testing.T) {
	for _, change := range []func(c *Config){
		func(c *Config) { c.Sync.Mode = "sometimes" },
		func(c *Config) { c.Sources = []Source{{ID: "a", From: "/x", Mode: "x"}} },
		func(c *Config) { c.Sources = []Source{{ID: "../a", From: "/x"}} },
		func(c *Config) { c.Sources = []Source{{ID: "a"}} },
		func(c *Config) { c.Sources = []Source{{ID: "a", From: "/x"}, {ID: "a", From: "/y"}} },
	} {
		c := New()
		change(c)
		if c.Validate() == nil {
			t.Errorf("accepted: %+v", c)
		}
	}
}
