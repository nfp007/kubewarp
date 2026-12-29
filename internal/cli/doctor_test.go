// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/testutil"
)

// tree is every file below the home directory with its content.
func tree(t *testing.T, dir string) string {
	t.Helper()
	out := ""
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		out += path + "\n"
		if d.Type().IsRegular() {
			data, err := os.ReadFile(path)
			out += string(data)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDoctorLists(t *testing.T) {
	const token = "t0ken-s3cret"
	f := newFixture(t)
	f.run("import")
	list, code := teamList2, http.StatusOK
	srv := testutil.TLSServerWith(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		_, _ = w.Write([]byte(list))
	}))
	defer srv.Close()
	f.http = srv.Client()
	f.must(t, "", "sync", "add", "--yes", srv.URL+"/clusters.yaml?token="+token)
	f.must(t, "", "sync", "notify", "example-team-4m2x8c")

	// It reads the lists and changes nothing, whatever it finds.
	doctor := func(wantCode int, want ...string) {
		t.Helper()
		before := tree(t, f.h.Dir)
		got := f.run("doctor")
		out := f.stdout.String() + f.stderr.String()
		if got != wantCode {
			t.Errorf("exit %d\n%s", got, out)
		}
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("lacks %q:\n%s", w, out)
			}
		}
		if strings.Contains(out, token) {
			t.Errorf("the token is shown:\n%s", out)
		}
		if tree(t, f.h.Dir) != before {
			t.Error("doctor changed something")
		}
	}
	doctor(ExitOK, "✓ list     Example team (example-team-4m2x8c), 2 clusters, autosync notify", srv.URL+"/clusters.yaml (its login is hidden)")
	list = strings.Replace(teamList2, "name: lab", "name: prod", 1)
	doctor(ExitOK, "✓ list") // the change waits, which is no problem
	f.must(t, "! ", "sync")
	doctor(ExitOK, "! lab: the list calls it prod now")
	code = http.StatusForbidden
	doctor(ExitError, "✗ list     Example team (example-team-4m2x8c), autosync notify", "the server answered 403", "change it in ~/.config/kubewarp/config.yaml")
	code, list = http.StatusOK, "oops"
	doctor(ExitError, "✗ list")
	list = strings.Replace(teamList2, "example-team-4m2x8c", "other-team-4m2x8c", 1)
	doctor(ExitError, "the address has another list now", "kw sync remove")
	list, f.http = teamList2, nil
	doctor(ExitError, "certificate", "or set SSL_CERT_FILE")
	f.h.Setenv("KUBEWARP_SYNC", "off")
	f.http = srv.Client()
	doctor(ExitOK, "KUBEWARP_SYNC=off is set")
}

// git repeats the address it was given in its messages, with the login in it.
func TestDoctorGit(t *testing.T) {
	const token, login = "t0ken-s3cret", "https://me:t0ken-s3cret@git.example.com/lists.git"
	f := newFixture(t)
	f.run("import")
	cfg := f.h.Read(t, ".config/kubewarp/config.yaml")
	f.h.Write(t, ".config/kubewarp/config.yaml", cfg+"sources:\n  - {id: git-222222, from: \"https://git.example.com/lists.git\"}\n  - {id: aws-222222, from: \"s3://team-bucket/clusters.yaml\"}\n")
	run := func(want ...string) {
		t.Helper()
		if code := f.run("doctor"); code != ExitError {
			t.Errorf("exit %d", code)
		}
		out := f.stdout.String() + f.stderr.String()
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("lacks %q:\n%s", w, out)
			}
		}
		if strings.Contains(out, token) {
			t.Errorf("the token is shown:\n%s", out)
		}
	}
	run("needs git, which is not in your PATH", "a list in S3 needs aws, which is not in your PATH")
	bin, _, _ := strings.Cut(f.h.Getenv("PATH"), ":")
	script := "#!/bin/sh\ncase \"$*\" in *ls-remote*) echo \"fatal: Authentication failed for '$*'\" >&2; exit 128;; esac\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	run("git needs your login: run kw sync in a terminal", "https://git.example.com/lists.git\n")
	// Somebody has edited the config: git is not run with such an address.
	f.h.Write(t, ".config/kubewarp/config.yaml", cfg+"sources:\n  - {id: git-222222, from: \""+login+"\"}\n")
	run("a login must not be in the address of a Git repository", "https://git.example.com/lists.git (its login is hidden)")
}

// Setup can follow a team list; who has clusters already is asked nothing new.
func TestSetupFollowsList(t *testing.T) {
	f := newFixture(t)
	if err := os.RemoveAll(filepath.Join(f.h.Dir, ".kube")); err != nil {
		t.Fatal(err)
	}
	team := f.h.Write(t, "team/clusters.yaml", teamList2)
	f.parent, f.interactive = "zsh", true
	f.stdin = "\n2\nhttp://example.com/x\n~/nothing\n~/team\ny\n" // prompt, follow, two wrong addresses
	if code := f.run("setup"); code != ExitOK {
		t.Fatalf("%d %s", code, f.stderr.String())
	}
	for _, w := range []string{"2) follow a team list", "use https or ssh", "✗ ", "Follow it?", "✓ you follow Example team", "2 clusters added"} {
		if !strings.Contains(f.stderr.String(), w) {
			t.Errorf("lacks %q:\n%s", w, f.stderr.String())
		}
	}
	if cl := f.cluster(t, "stage"); cl.Source != "example-team-4m2x8c" {
		t.Errorf("%+v", cl)
	}
	f.stdin = ""
	if code := f.run("setup"); code != ExitOK || strings.Contains(f.stderr.String(), "follow a team list") {
		t.Errorf("asked again: %d %s", code, f.stderr.String())
	}

	// Without a terminal it only says how; a dry run changes nothing.
	g := newFixture(t)
	if err := os.RemoveAll(filepath.Join(g.h.Dir, ".kube")); err != nil {
		t.Fatal(err)
	}
	g.parent = "zsh"
	g.run("setup")
	g.run("setup", "--yes")
	g.interactive, g.stdin = true, "\n2\n"+team+"\n"
	before := tree(t, g.h.Dir)
	if code := g.run("setup", "--dry-run"); code != ExitOK || tree(t, g.h.Dir) != before {
		t.Errorf("dry run: %d %s", code, g.stderr.String())
	}
}
