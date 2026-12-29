// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/profile"
	"github.com/nfp007/kubewarp/internal/testutil"
)

func TestReadFiles(t *testing.T) {
	h := testutil.NewHome(t)
	h.Write(t, "dir/clusters.yaml", "x")
	fifo := filepath.Join(h.Dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	read := func(from string) (string, error) {
		data, err := Access{}.Read(context.Background(), config.Source{From: from})
		return string(data), err
	}
	for _, from := range []string{filepath.Join(h.Dir, "dir"), filepath.Join(h.Dir, "dir/clusters.yaml")} {
		if got, err := read(from); got != "x" || err != nil {
			t.Errorf("%s: %q %v", from, got, err)
		}
	}
	for _, from := range []string{"dir", h.Dir, fifo, "-x", ""} {
		if got, err := read(from); err == nil {
			t.Errorf("%s: %q", from, got)
		}
	}
}

func TestAddress(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	bare := filepath.Join(dir, "a b.git")
	if err := errors.Join(os.MkdirAll(filepath.Join(bare, "objects"), 0o700), os.WriteFile(filepath.Join(bare, "HEAD"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	good := []struct {
		in, want config.Source
		kind     kind
	}{
		{config.Source{From: "team.yaml"}, config.Source{From: filepath.Join(dir, "team.yaml")}, kindFile},
		{config.Source{From: "https://example.com/team.yaml?token=x"}, config.Source{From: "https://example.com/team.yaml?token=x"}, kindHTTPS},
		{config.Source{From: "https://example.com/team.git"}, config.Source{From: "https://example.com/team.git"}, kindGit},
		{config.Source{From: "https://example.com/team", Branch: "main"}, config.Source{From: "git+https://example.com/team", Branch: "main"}, kindGit},
		{config.Source{From: "git@git.example.com:team/x.git", Path: "a/b.yaml"}, config.Source{From: "git@git.example.com:team/x.git", Path: "a/b.yaml"}, kindGit},
		{config.Source{From: "alias:team/x"}, config.Source{From: "alias:team/x"}, kindGit},
		{config.Source{From: "git@[::1]:team/x"}, config.Source{From: "git@[::1]:team/x"}, kindGit},
		{config.Source{From: "ssh://git@git.example.com:2222/x"}, config.Source{From: "ssh://git@git.example.com:2222/x"}, kindGit},
		{config.Source{From: "a b.git"}, config.Source{From: "file://" + strings.ReplaceAll(bare, " ", "%20")}, kindGit},
		{config.Source{From: "clone", Branch: "main"}, config.Source{From: "file://" + dir + "/clone", Branch: "main"}, kindGit},
		{config.Source{From: "s3://team-bucket/x.yaml", Profile: "dev", Endpoint: "https://s3.example.com"}, config.Source{From: "s3://team-bucket/x.yaml", Profile: "dev", Endpoint: "https://s3.example.com"}, kindS3},
		{config.Source{From: "s3://team-bucket", Endpoint: "http://127.0.0.1:9000"}, config.Source{From: "s3://team-bucket", Endpoint: "http://127.0.0.1:9000"}, kindS3},
	}
	for _, tt := range good {
		got, err := Address(tt.in)
		if k, _ := kindOf(got.From); err != nil || got.From != tt.want.From || got.Branch != tt.want.Branch || k != tt.kind {
			t.Errorf("%+v: %+v, kind %d, %v", tt.in, got, k, err)
		}
	}
	bad := []config.Source{
		{From: ""},
		{From: "-x"},
		{From: "--upload-pack=x"},
		{From: "ext::sh -c x"},
		{From: "fd::3"},
		{From: "https://example.com/a b"},
		{From: "http://example.com/x"},
		{From: "http://example.com/x.git"},
		{From: "git://example.com/x"},
		{From: "git+http://example.com/x"},
		{From: "ftp://example.com/x"},
		{From: "git+ext://x/y"},
		{From: "transport://x/y"},
		{From: "https:///x"},
		{From: "https://example.com/x#y"},
		{From: "ssh://-oProxyCommand=x/y"},
		{From: "ssh://-x@example.com/y"},
		{From: "-oProxyCommand=x:y"},
		{From: "git@-x:y"},
		{From: "git@example.com:-x"},
		{From: "x\ny"},
		{From: "alias:x", Branch: "-x"},
		{From: "alias:x", Branch: "a..b"},
		{From: "alias:x", Branch: "a b"},
		{From: "alias:x", Branch: "a:b"},
		{From: "alias:x", Path: "../x"},
		{From: "alias:x", Path: "a/../../x"},
		{From: "alias:x", Path: "/x"},
		{From: "alias:x", Path: "-x"},
		{From: "team.yaml", Profile: "x"},
		{From: "s3://team-bucket/x", Branch: "x"},
		{From: "s3://-x/y"},
		{From: "s3:///y"},
		{From: "s3://team-bucket/x", Profile: "--x"},
		{From: "s3://team-bucket/x", Endpoint: "http://s3.example.com"},
		{From: "s3://team-bucket/x", Endpoint: "https://a:b@s3.example.com"},
		{From: "s3://team-bucket/x", Endpoint: "s3.example.com"},
		{From: "s3://key:secret@team-bucket/x"},
		// Other users see the arguments of git.
		{From: "https://user:" + token + "@example.com/x.git"},
		{From: "https://" + token + "@example.com/x.git"},
		{From: "https://example.com/x.git?private_token=" + token},
		{From: "git+https://" + token + "@example.com/x"},
		{From: "ssh://git:" + token + "@example.com/x"},
	}
	for _, in := range bad {
		if got, err := Address(in); err == nil {
			t.Errorf("%+v: %+v", in, got)
		}
		// The config can be edited: the same rules when reading.
		if in.From != "team.yaml" {
			if data, err := (Access{Environ: []string{"PATH="}}).Read(context.Background(), in); err == nil || strings.Contains(err.Error(), "not in your PATH") {
				t.Errorf("%+v: read %q %v", in, data, err)
			}
		}
	}
}

func TestShown(t *testing.T) {
	for from, want := range map[string]string{
		"https://example.com/x.yaml":               "https://example.com/x.yaml",
		"https://example.com/x.yaml?token=abc":     "https://example.com/x.yaml (its login is hidden)",
		"https://abc@example.com/x.git":            "https://example.com/x.git (its login is hidden)",
		"git+https://u:abc@example.com/x":          "git+https://example.com/x (its login is hidden)",
		"ssh://git@example.com/x":                  "ssh://git@example.com/x",
		"ssh://git:abc@example.com/x":              "ssh://example.com/x (its login is hidden)",
		"git@example.com:x":                        "git@example.com:x",
		"/home/user/what?token=x/clusters.yaml":    "/home/user/what?token=x/clusters.yaml",
		"https://u:p%40abc@example.com/%zz?t=abcd": "the address",
	} {
		if got := Shown(config.Source{From: from}); got != want {
			t.Errorf("%s: %s", from, got)
		}
	}
	src := config.Source{From: "git+https://user:p%40ss@example.com/x?key=abcdef"}
	if got := scrub("a https://user:p%40ss@example.com/x?key=abcdef b p@ss c p%40ss d abcdef", src); strings.Contains(got, "ss") && strings.Contains(got, "abcdef") {
		t.Errorf("%s", got)
	}
}

// web is a server whose answer a test changes.
type web struct {
	*httptest.Server
	answer atomic.Pointer[http.HandlerFunc]
	hits   atomic.Int32
}

func newWeb(t *testing.T) *web {
	t.Helper()
	w := &web{}
	w.Server = testutil.TLSServerWith(t, http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.hits.Add(1)
		(*w.answer.Load())(rw, r)
	}))
	t.Cleanup(w.Close)
	return w
}

func (w *web) set(h http.HandlerFunc) { w.answer.Store(&h) }

func (w *web) list(list string) {
	w.set(func(rw http.ResponseWriter, r *http.Request) {
		tag := `"` + sum([]byte(list))[:12] + `"`
		rw.Header().Set("ETag", tag)
		if r.Header.Get("If-None-Match") == tag {
			rw.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = rw.Write([]byte(list))
	})
}

// raw answers with exactly these bytes and closes the connection.
func raw(answer string) http.HandlerFunc {
	return func(rw http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(rw).Hijack()
		if err == nil {
			_, _ = conn.Write([]byte(answer))
			_ = conn.Close()
		}
	}
}

const token = "t0ken-s3cret"

// follow makes tm follow src instead of the file.
func (tm *team) follow(src config.Source) {
	tm.t.Helper()
	cfg := tm.cfg()
	src.ID = cfg.Sources[0].ID
	cfg.Sources[0] = src
	if err := cfg.Save(tm.p.ConfigFile()); err != nil {
		tm.t.Fatal(err)
	}
}

func webTeam(t *testing.T) (*team, *web) {
	tm, w := newTeam(t, ""), newWeb(t)
	tm.s.Read = Access{HTTP: w.Client(), CacheDir: tm.p.ListCacheDir()}.Read
	tm.follow(config.Source{From: w.URL + "/clusters.yaml?token=" + token})
	return tm, w
}

// noToken fails if a login of an address is anywhere but in config.yaml.
func (tm *team) noToken(texts ...string) {
	tm.t.Helper()
	for _, dir := range []string{tm.p.StateDir, tm.p.CacheDir, tm.p.KubeDir} {
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				data, _ := os.ReadFile(path)
				texts = append(texts, path+string(data))
			}
			return nil
		})
	}
	for _, s := range texts {
		if strings.Contains(s, token) {
			tm.t.Errorf("the token is in: %s", s)
		}
	}
}

func TestHTTPS(t *testing.T) {
	tm, w := webTeam(t)
	w.list(head + c("prod", "prod"))
	tm.ok()
	w.list(head + c("prod", "live") + c("dev", "dev"))
	if tm.ok(); tm.names() != "mine,live,dev" {
		t.Errorf("names %s", tm.names())
	}
	if st, _ := os.Stat(tm.p.ConfigFile()); st.Mode().Perm() != 0o600 {
		t.Errorf("config.yaml with a token: %v", st.Mode())
	}

	// Unchanged: the server sends nothing, but a deleted kubeconfig comes back.
	unchanged := false
	w.set(func(rw http.ResponseWriter, r *http.Request) {
		unchanged = r.Header.Get("If-None-Match") != ""
		rw.WriteHeader(http.StatusNotModified)
	})
	if err := os.Remove(tm.p.KubeConfig("dev")); err != nil {
		t.Fatal(err)
	}
	if tm.ok(); !unchanged || !exists(tm.p.KubeConfig("dev")) {
		t.Errorf("unchanged %v", unchanged)
	}
	tm.noToken()

	// A damaged cache is loaded again.
	w.list(head + c("prod", "live") + c("dev", "dev"))
	entries, _ := os.ReadDir(tm.p.ListCacheDir())
	if len(entries) != 1 {
		t.Fatalf("cache: %v", entries)
	}
	file := filepath.Join(tm.p.ListCacheDir(), entries[0].Name())
	for _, damage := range []string{"", "{", `{"mark":"x","sum":"y","data":""}`} {
		if err := os.WriteFile(file, []byte(damage), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := tm.ok(); got != "" {
			t.Errorf("%q: %s", damage, got)
		}
	}
}

// Everything that can go wrong on the way: one line, no token, nothing changed.
func TestHTTPSErrors(t *testing.T) {
	list := head + c("prod", "prod") + c("dev", "dev")
	short := head + c("prod", "prod") // the same, cut off between two clusters
	status := func(code int) http.HandlerFunc {
		return func(rw http.ResponseWriter, _ *http.Request) { http.Error(rw, "?token="+token, code) }
	}
	redirect := func(to string) http.HandlerFunc {
		return func(rw http.ResponseWriter, _ *http.Request) {
			rw.Header().Set("Location", to)
			rw.WriteHeader(http.StatusFound)
		}
	}
	for name, tt := range map[string]struct {
		answer http.HandlerFunc
		want   string
	}{
		"401":             {status(401), "answered 401"},
		"403":             {status(403), "answered 403"},
		"404":             {status(404), "answered 404"},
		"500":             {status(500), "answered 500"},
		"304 unasked":     {raw("HTTP/1.1 304 Not Modified\r\n\r\n"), ""},
		"empty":           {raw("HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"), "not a cluster list"},
		"web page":        {raw("HTTP/1.1 200 OK\r\nContent-Length: 7\r\n\r\n<html/>"), "write git+https://"},
		"to http":         {redirect("http://example.com/?token=" + token), "without https"},
		"to nonsense":     {redirect("https://%zz/?token=" + token), "invalid address"},
		"cut off":         {raw("HTTP/1.1 200 OK\r\nContent-Length: " + strconv.Itoa(len(list)) + "\r\n\r\n" + short), "unexpected EOF"},
		"cut off, chunks": {raw(fmt.Sprintf("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\n", len(short), short)), "unexpected EOF"},
		"no length":       {raw("HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n" + short), "does not say how long"},
		"huge": {func(rw http.ResponseWriter, _ *http.Request) {
			_, _ = rw.Write([]byte(list + strings.Repeat("# x\n", profile.MaxSize)))
		}, "too large"},
		"slow": {func(rw http.ResponseWriter, r *http.Request) {
			_, _ = rw.Write([]byte(short))
			_ = http.NewResponseController(rw).Flush()
			<-r.Context().Done()
		}, "no complete answer in time"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tm, w := webTeam(t)
			w.list(list)
			tm.ok()
			tm.s.Read = Access{HTTP: w.Client(), CacheDir: tm.p.ListCacheDir(), Timeout: 2 * time.Second}.Read
			if name == "304 unasked" {
				tm.s.Read = Access{HTTP: w.Client()}.Read
			}
			before := tm.snapshot()
			w.set(tt.answer)
			res := tm.sync()
			if res.Err == nil || !strings.Contains(res.Err.Error(), tt.want) || strings.Contains(res.Err.Error(), "\n") {
				t.Fatalf("%v, want %q", res.Err, tt.want)
			}
			if tm.snapshot() != before {
				t.Error("something changed")
			}
			tm.noToken(res.Err.Error(), Recall(tm.p, src).Error)
			w.list(list)
			if got := tm.ok(); got != "" {
				t.Errorf("afterwards: %s", got)
			}
		})
	}
	t.Run("stopped and wrong certificate", func(t *testing.T) {
		tm, w := webTeam(t)
		w.list(list)
		tm.s.Read = Access{}.Read
		if res := tm.sync(); res.Err == nil || !strings.Contains(res.Err.Error(), "certificate") {
			t.Errorf("%v", res.Err)
		}
		tm.s.Read = Access{HTTP: w.Client()}.Read
		w.Close()
		res := tm.sync()
		if res.Err == nil || !strings.Contains(res.Err.Error(), "refused") {
			t.Errorf("%v", res.Err)
		}
		tm.noToken(res.Err.Error())
	})
}

// The address may hold a token, which another server must not get.
func TestHTTPSRedirectKeepsToken(t *testing.T) {
	tm, w := webTeam(t)
	w.set(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/clusters.yaml" {
			http.Redirect(rw, r, "/other", http.StatusFound)
			return
		}
		if len(r.Header["Referer"]) > 0 || len(r.Header["Authorization"]) > 0 {
			t.Errorf("sent along: %v", r.Header)
		}
		_, _ = rw.Write([]byte(head + c("prod", "prod")))
	})
	tm.ok()
}

func TestSyncCancelled(t *testing.T) {
	tm, w := webTeam(t)
	ctx, cancel := context.WithCancel(context.Background())
	w.set(func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	})
	before := tm.snapshot()
	if _, err := tm.s.Sync(ctx, false); !errors.Is(err, context.Canceled) || tm.snapshot() != before || exists(memoryFile(tm.p, src)) {
		t.Errorf("%v", err)
	}
}

// One list that cannot be read does not stop the others.
func TestOneListFails(t *testing.T) {
	tm, w := webTeam(t)
	w.set(func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusInternalServerError) })
	cfg := tm.cfg()
	cfg.Sources = append(cfg.Sources, config.Source{ID: "other-222222", From: filepath.Join(tm.h.Dir, "other.yaml")})
	if err := cfg.Save(tm.p.ConfigFile()); err != nil {
		t.Fatal(err)
	}
	tm.h.Write(t, "other.yaml", strings.Replace(head, src, "other-222222", 1)+c("lab", "lab"))
	res, err := tm.s.Sync(context.Background(), false)
	if err != nil || res[0].Err == nil || res[1].Err != nil || tm.names() != "mine,lab" {
		t.Errorf("%+v %v %s", res, err, tm.names())
	}
}

// repo is a local repository with a git that writes down its calls.
type repo struct {
	t    *testing.T
	h    *testutil.Home
	dir  string
	log  string
	bin  string
	real string
}

func newRepo(t *testing.T, h *testutil.Home) *repo {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	r := &repo{t: t, h: h, dir: filepath.Join(h.Dir, "repo.git"), log: filepath.Join(h.Dir, "git.log"), bin: t.TempDir(), real: real}
	r.program("git", `echo "$*" >>'`+r.log+`'
exec '`+real+`' "$@"`)
	r.git("init", "--quiet", "--bare", "--initial-branch=main", r.dir)
	r.git("init", "--quiet", "--initial-branch=main", r.work())
	return r
}

func (r *repo) work() string { return filepath.Join(r.h.Dir, "work") }

func (r *repo) program(name, script string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) env(more ...string) []string {
	return append([]string{"HOME=" + r.h.Dir, "PATH=" + r.bin + ":/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1"}, more...)
}

func (r *repo) git(args ...string) {
	r.t.Helper()
	cmd := exec.Command(r.real, args...)
	cmd.Env = r.env("GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// push commits what is in the working copy.
func (r *repo) push(branch string) {
	r.t.Helper()
	r.git("-C", r.work(), "add", "--all")
	r.git("-C", r.work(), "commit", "--quiet", "--allow-empty", "--message=x")
	r.git("-C", r.work(), "push", "--quiet", "--force", r.dir, "HEAD:"+branch)
}

func (r *repo) commit(file, content string) {
	r.t.Helper()
	r.h.Write(r.t, "work/"+file, content)
	r.push("main")
}

func (r *repo) calls() string {
	data, _ := os.ReadFile(r.log)
	_ = os.Remove(r.log)
	return string(data)
}

func gitTeam(t *testing.T, src config.Source, env ...string) (*team, *repo) {
	t.Helper()
	tm := newTeam(t, "")
	r := newRepo(t, tm.h)
	if src.From == "" {
		src.From = "file://" + r.dir
	}
	tm.s.Read = Access{Environ: r.env(env...), CacheDir: tm.p.ListCacheDir()}.Read
	tm.follow(src)
	return tm, r
}

func TestGit(t *testing.T) {
	tm, r := gitTeam(t, config.Source{})
	r.commit("clusters.yaml", head+c("prod", "prod"))
	tm.ok()
	if calls := r.calls(); !strings.Contains(calls, " fetch ") {
		t.Errorf("calls:\n%s", calls)
	}
	tm.ok()
	if calls := r.calls(); strings.Contains(calls, " fetch ") || !strings.Contains(calls, " ls-remote ") {
		t.Errorf("unchanged, but calls:\n%s", calls)
	}
	r.commit("clusters.yaml", head+c("prod", "live"))
	if tm.ok(); tm.names() != "mine,live" {
		t.Errorf("names %s", tm.names())
	}
	entries, _ := os.ReadDir(tm.p.ListCacheDir())
	if len(entries) != 1 {
		t.Fatalf("left in the cache: %v", entries)
	}
	// A damaged cache heals itself, and what a killed reading left goes away.
	old := filepath.Join(tm.p.ListCacheDir(), clonePrefix+"123")
	past := time.Now().Add(-2 * time.Hour)
	if err := errors.Join(os.WriteFile(filepath.Join(tm.p.ListCacheDir(), entries[0].Name()), []byte("x"), 0o600),
		os.MkdirAll(filepath.Join(old, "objects"), 0o700), os.Chtimes(old, past, past)); err != nil {
		t.Fatal(err)
	}
	if got := tm.ok(); got != "" || exists(old) {
		t.Errorf("%s, old clone there: %v", got, exists(old))
	}
}

func TestGitBranchAndPath(t *testing.T) {
	list := head + c("prod", "prod")
	for _, path := range []string{"a/b", "a/b/clusters.yaml", "./a//b/"} {
		tm, r := gitTeam(t, config.Source{Branch: "team/x", Path: path})
		r.commit("clusters.yaml", "no list")
		r.h.Write(t, "work/a/b/clusters.yaml", list)
		r.push("refs/heads/team/x")
		r.push("refs/heads/other/refs/heads/team/x") // matches the pattern of ls-remote too
		if tm.ok(); tm.names() != "mine,prod" {
			t.Errorf("%s: names %s", path, tm.names())
		}
	}
}

func TestGitErrors(t *testing.T) {
	list := head + c("prod", "prod")
	for name, tt := range map[string]struct {
		src   config.Source
		setup func(r *repo)
		want  string
	}{
		"empty":         {config.Source{}, func(*repo) {}, "the repository is empty"},
		"no file":       {config.Source{}, func(r *repo) { r.commit("x", "x") }, "no file clusters.yaml"},
		"no branch":     {config.Source{Branch: "x"}, func(r *repo) { r.commit("clusters.yaml", list) }, "no branch x"},
		"no repository": {config.Source{}, func(r *repo) { _ = os.RemoveAll(r.dir) }, "does not appear to be a git repository"},
		"huge":          {config.Source{}, func(r *repo) { r.commit("clusters.yaml", list+strings.Repeat("# x\n", profile.MaxSize)) }, "too large"},
		"link": {config.Source{}, func(r *repo) {
			outside := r.h.Write(r.t, "outside.yaml", list)
			if err := os.Symlink(outside, filepath.Join(r.work(), "clusters.yaml")); err != nil {
				r.t.Fatal(err)
			}
			r.push("main")
		}, "is a link"},
		"link to a folder": {config.Source{Path: "in/clusters.yaml"}, func(r *repo) {
			r.h.Write(r.t, "outside/clusters.yaml", list)
			if err := os.Symlink(filepath.Join(r.h.Dir, "outside"), filepath.Join(r.work(), "in")); err != nil {
				r.t.Fatal(err)
			}
			r.push("main")
		}, "no file in/clusters.yaml"},
		"pattern as path": {config.Source{Path: "*.yaml"}, func(r *repo) { r.commit("clusters.yaml", list) }, "no file *.yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			tm, r := gitTeam(t, tt.src)
			tt.setup(r)
			before := tm.snapshot()
			if res := tm.sync(); res.Err == nil || !strings.Contains(res.Err.Error(), tt.want) || strings.Contains(res.Err.Error(), "\n") {
				t.Errorf("%v, want %q", res.Err, tt.want)
			}
			if tm.snapshot() != before {
				t.Error("something changed")
			}
		})
	}
	t.Run("not installed", func(t *testing.T) {
		tm, _ := gitTeam(t, config.Source{})
		tm.s.Read = Access{Environ: []string{"PATH=" + t.TempDir()}}.Read
		if res := tm.sync(); res.Err == nil || !strings.Contains(res.Err.Error(), "needs git, which is not in your PATH; install it: https://") {
			t.Errorf("%v", res.Err)
		}
	})
}

// Neither the folder kubewarp runs in nor the user's rewriting of addresses may make git
// run a program or read another repository.
func TestGitIsolated(t *testing.T) {
	tm, r := gitTeam(t, config.Source{})
	r.commit("clusters.yaml", head+c("prod", "prod"))
	ran := filepath.Join(tm.h.Dir, "ran")
	r.git("init", "--quiet", tm.h.Dir+"/evil")
	r.git("-C", tm.h.Dir+"/evil", "config", "url.ext::touch "+ran+" .insteadOf", "file://")
	r.git("-C", tm.h.Dir+"/evil", "config", "protocol.ext.allow", "always")
	t.Chdir(tm.h.Dir + "/evil")
	if tm.ok(); tm.names() != "mine,prod" {
		t.Errorf("names %s", tm.names())
	}
	// Run by a hook.
	tm.s.Read = Access{Environ: r.env("GIT_DIR="+tm.h.Dir+"/evil/.git", "GIT_INDEX_FILE=x", "GIT_ALLOW_PROTOCOL=ext")}.Read
	tm.ok()
	// The user's own config cannot bring ext back either.
	r.git("config", "--global", "url.ext::touch "+ran+" .insteadOf", "file://")
	r.git("config", "--global", "protocol.ext.allow", "always")
	if res := tm.sync(); res.Err == nil || !strings.Contains(res.Err.Error(), "'ext' not allowed") {
		t.Errorf("%v", res.Err)
	}
	if exists(ran) {
		t.Error("a program was run")
	}
}

func TestGitSSH(t *testing.T) {
	for name, tt := range map[string]struct {
		env    []string
		config string
		want   string
	}{
		"plain":           {nil, "", "ssh -oBatchMode=yes"},
		"GIT_SSH_COMMAND": {[]string{"GIT_SSH_COMMAND=ssh -i key"}, "ssh -i no", "ssh -i key -oBatchMode=yes"},
		"core.sshCommand": {nil, "ssh -i key", "ssh -i key -oBatchMode=yes"},
		"other program":   {[]string{"GIT_SSH_COMMAND=my-ssh -x"}, "", "my-ssh -x"},
	} {
		t.Run(name, func(t *testing.T) {
			tm, r := gitTeam(t, config.Source{From: "git@git.example.com:team/x.git"}, tt.env...)
			for _, p := range []string{"ssh", "my-ssh"} {
				r.program(p, `echo "`+p+` $*" >>'`+r.log+`'
echo "git@git.example.com: Permission denied (publickey)." >&2
exit 255`)
			}
			if tt.config != "" {
				r.git("config", "--global", "core.sshCommand", tt.config)
			}
			res := tm.sync()
			if res.Err == nil || res.Err.Error() != "git: git@git.example.com: Permission denied (publickey)." {
				t.Errorf("%v", res.Err)
			}
			if calls := r.calls(); !strings.Contains(calls, "\n"+tt.want+" ") {
				t.Errorf("want %q, calls:\n%s", tt.want, calls)
			}
		})
	}
}

// A password is asked for only with Prompt, and only if git cannot do without.
func TestGitAsks(t *testing.T) {
	from := "https://git.example.com/x.git"
	tm, r := gitTeam(t, config.Source{From: from})
	r.commit("clusters.yaml", head+c("prod", "prod"))
	r.program("git", `echo "$GIT_TERMINAL_PROMPT $*" >>'`+r.log+`'
case " $* " in *" ls-remote "*)
  if [ "$GIT_TERMINAL_PROMPT" = 0 ]; then
    echo "fatal: could not read Password for '`+from+`': terminal prompts disabled" >&2
    exit 128
  fi
  echo "touch your key" >&2 ;;
esac
exec '`+r.real+`' -c "url.file://`+r.dir+`.insteadOf=`+from+`" "$@"`)
	res := tm.sync()
	if res.Err == nil || !strings.Contains(res.Err.Error(), "terminal prompts disabled") {
		t.Errorf("%v", res.Err)
	}
	var shown bytes.Buffer
	tm.s.Read = Access{Environ: r.env(), Prompt: &shown}.Read
	tm.ok()
	if tm.names() != "mine,prod" || !strings.Contains(shown.String(), "https://git.example.com/x.git needs a login:") || !strings.Contains(shown.String(), "touch your key") {
		t.Errorf("names %s, shown:\n%s", tm.names(), shown.String())
	}
	tm.noToken(shown.String())
}

// alive tells whether the process with the ID in file runs.
func alive(file string) bool {
	data, _ := os.ReadFile(file)
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	return err == nil && syscall.Kill(pid, 0) == nil
}

func TestCancelKillsChildren(t *testing.T) {
	tm, r := gitTeam(t, config.Source{From: "git@git.example.com:x"})
	pid := filepath.Join(tm.h.Dir, "pid")
	r.program("ssh", "sleep 60 & echo $! >'"+pid+"'; wait")
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for !alive(pid) {
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	start := time.Now()
	if _, err := tm.s.Sync(ctx, false); !errors.Is(err, context.Canceled) || time.Since(start) > 20*time.Second {
		t.Errorf("%v after %s", err, time.Since(start))
	}
	for end := time.Now().Add(5 * time.Second); alive(pid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the child of ssh still runs")
		}
	}
}

func TestS3(t *testing.T) {
	tm := newTeam(t, "")
	r := &repo{t: t, h: tm.h, bin: t.TempDir(), log: filepath.Join(tm.h.Dir, "aws.log")}
	tm.s.Read = Access{Environ: r.env(), CacheDir: tm.p.ListCacheDir()}.Read
	object := filepath.Join(tm.h.Dir, "object")
	follow := func(src config.Source, script string) Result {
		t.Helper()
		if script != "" {
			r.program("aws", script)
		}
		tm.follow(src)
		return tm.sync()
	}
	s3 := config.Source{From: "s3://team-bucket/lists/"}
	if _, err := os.Stat("/usr/bin/aws"); err != nil {
		if res := follow(s3, ""); res.Err == nil || !strings.Contains(res.Err.Error(), "a list in S3 needs aws, which is not in your PATH; install it: https://docs.aws.amazon.com") {
			t.Errorf("%v", res.Err)
		}
	}
	good := `echo "$AWS_PAGER|$AWS_CLI_AUTO_PROMPT|$*" >>'` + r.log + `'; cat '` + object + `'`
	tm.h.Write(t, "object", head+c("prod", "prod"))
	if res := follow(s3, good); res.Err != nil || tm.names() != "mine,prod" {
		t.Errorf("%v, names %s", res.Err, tm.names())
	}
	if got := r.calls(); got != "|off|s3 cp --only-show-errors s3://team-bucket/lists/clusters.yaml -\n" {
		t.Errorf("call: %s", got)
	}
	tm.h.Write(t, "object", head+c("prod", "live"))
	if res := follow(config.Source{From: "s3://team-bucket", Profile: "dev team", Endpoint: "https://s3.example.com"}, good); res.Err != nil || tm.names() != "mine,live" {
		t.Errorf("%v, names %s", res.Err, tm.names())
	}
	if got := r.calls(); got != "|off|--profile=dev team --endpoint-url=https://s3.example.com s3 cp --only-show-errors s3://team-bucket/clusters.yaml -\n" {
		t.Errorf("call: %s", got)
	}

	before := tm.snapshot()
	for script, want := range map[string]string{
		good + `; echo "download failed: Connection reset" >&2; exit 1`:                    "aws: download failed: Connection reset",
		`printf '\nUnable to locate credentials. You can configure them.\n' >&2; exit 253`: "aws: Unable to locate credentials",
		`yes '# x'`: "too large",
		`exit 1`:    "aws: exit status 1",
		`: `:        "not a cluster list",
	} {
		if res := follow(config.Source{From: "s3://team-bucket", Profile: "dev team", Endpoint: "https://s3.example.com"}, script); res.Err == nil || !strings.Contains(res.Err.Error(), want) {
			t.Errorf("%s: %v", script, res.Err)
		}
	}
	if tm.snapshot() != before {
		t.Error("something changed")
	}
}

func TestReason(t *testing.T) {
	for text, want := range map[string]string{
		"warning: x\nfatal: repository 'x' not found\n": "repository 'x' not found",
		"git@h: Permission denied (publickey).\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights\nand the repository exists.": "git@h: Permission denied (publickey).",
		"@@@@@@\n@  WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!  @\n@@@@@@\nHost key verification failed.\n":                                                                 "@  WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!  @",
		"remote: no access\nfatal: Authentication failed for 'x'":                                                                                                                 "no access",
		"fatal: Could not read from remote repository.\n":                                                                                                                         "Could not read from remote repository.",
		"": "",
	} {
		if got := reason(text); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}

// Another terminal that has the name selected would talk to another cluster.
func TestNamePassesOn(t *testing.T) {
	took := func(res Result) string {
		var out []string
		for _, c := range res.Changes {
			if c.Took {
				out = append(out, c.Name)
			}
		}
		slices.Sort(out)
		return strings.Join(out, ",")
	}
	start := c("one", "a") + c("two", "b") + c("three", "c")
	for name, tt := range map[string]struct{ list, took string }{
		"swap":          {c("one", "b") + c("two", "a") + c("three", "c"), "a,b"},
		"chain":         {c("one", "b") + c("two", "d") + c("three", "c"), "b"},
		"from a gone":   {c("two", "a") + c("three", "c"), "a"},
		"to a new one":  {c("four", "a") + c("two", "b") + c("three", "c"), "a"},
		"renamed":       {c("one", "x") + c("two", "b") + c("three", "c"), ""},
		"other case":    {c("one", "A") + c("two", "b") + c("three", "c"), ""},
		"gone and new":  {c("two", "b") + c("three", "c") + c("four", "d"), ""},
		"other server":  {c("one", "a", "server: https://new.example.com") + c("two", "b") + c("three", "c"), ""},
		"case, another": {c("two", "A") + c("three", "c"), "A"},
	} {
		t.Run(name, func(t *testing.T) {
			tm := newTeam(t, start)
			tm.list(tt.list)
			dry, err := tm.s.Sync(context.Background(), true)
			if err != nil || took(dry[0]) != tt.took {
				t.Errorf("dry run: %q %v", took(dry[0]), err)
			}
			if before := tm.snapshot(); tt.took != "" {
				tm.s.Auto = true
				res := tm.sync()
				if res.Err != nil || len(res.Changes) > 0 || len(res.Clashes) != strings.Count(tt.took, ",")+1 || tm.snapshot() != before {
					t.Errorf("not asked for, but applied: %+v", res)
				}
				if m := Recall(tm.p, src); len(m.Clashes) != len(res.Clashes) {
					t.Errorf("not remembered: %v", m.Clashes)
				}
				tm.s.Auto = false
			}
			if got := took(tm.sync()); got != tt.took {
				t.Errorf("took %q", got)
			}
			if got := tm.ok(); got != "" {
				t.Errorf("again: %s", got)
			}
		})
	}
	t.Run("from one list to another", func(t *testing.T) {
		tm := newTeam(t, c("one", "a"))
		cfg := tm.cfg()
		cfg.Sources = append(cfg.Sources, config.Source{ID: "other-222222", From: filepath.Join(tm.h.Dir, "other.yaml")})
		if err := cfg.Save(tm.p.ConfigFile()); err != nil {
			t.Fatal(err)
		}
		tm.h.Write(t, "other.yaml", strings.Replace(head, src, "other-222222", 1)+c("five", "a"))
		tm.list(c("two", "b"))
		for _, dry := range []bool{true, false} {
			res, err := tm.s.Sync(context.Background(), dry)
			if err != nil || took(res[0]) != "" || took(res[1]) != "a" {
				t.Errorf("%+v %v", res, err)
			}
		}
	})
}
