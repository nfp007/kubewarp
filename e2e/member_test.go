// SPDX-License-Identifier: GPL-3.0-or-later

//go:build e2e && linux

package e2e

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/manage"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/testutil"
)

const listID = "example-team-222222"

// secret is in the address of every list: it must never be shown.
const secret = "t0ken-s3cret"

// member is a user with an own home directory and an own list on the server.
type member struct {
	t      *testing.T
	name   string // of the list on the server
	h      *testutil.Home
	p      paths.Paths
	store  manage.Store // what the menu does
	locals map[string]string
	logins map[string]bool // those that must still be somewhere
	out    string          // of the last command
	kills  int             // calls of killed
}

var members atomic.Int32

func newMember(t *testing.T) *member {
	t.Helper()
	m := &member{t: t, name: fmt.Sprintf("m%d", members.Add(1)), h: testutil.NewHome(t), locals: map[string]string{}, logins: map[string]bool{}}
	bin, state := testutil.FakeTools(t, "oc", "kubectl")
	m.h.Setenv("PATH", bin)
	m.h.Setenv("FAKE_DIR", state)
	m.h.Setenv("SSL_CERT_FILE", filepath.Join(srv.dir, "ca.pem"))
	var err error
	if m.p, err = paths.FromEnv(m.h.Getenv); err != nil {
		t.Fatal(err)
	}
	m.store = manage.Store{Paths: m.p, Reserved: []string{"list", "sync"}}
	for _, d := range []string{"html/" + m.name, "mode/" + m.name} {
		if err := os.MkdirAll(filepath.Join(srv.dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func (m *member) url(host string) string {
	return "https://" + host + "/" + m.name + "/clusters.yaml?token=" + secret
}

// clock gives every version of a list its own time: nginx makes the ETag from the time in
// seconds and the size.
var clock atomic.Int64

func (m *member) publish(list string) {
	m.t.Helper()
	file := filepath.Join(srv.dir, "html", m.name, "clusters.yaml")
	at := time.Unix(1_700_000_000+clock.Add(1), 0)
	if err := errors.Join(os.WriteFile(file+".new", []byte(list), 0o644), os.Chtimes(file+".new", at, at), os.Rename(file+".new", file)); err != nil {
		m.t.Fatal(err)
	}
}

// mode switches one of the server's bad answers on for this member; "" is none.
func (m *member) mode(name string) {
	m.t.Helper()
	dir := filepath.Join(srv.dir, "mode", m.name)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
	if name != "" {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			m.t.Fatal(err)
		}
	}
}

func (m *member) cmd(args ...string) *exec.Cmd {
	c := exec.Command(exe, args...)
	c.Env, c.Dir = m.h.Environ(), m.h.Dir
	return c
}

// run runs kubewarp and returns its exit code; the output is in m.out.
func (m *member) run(args ...string) int {
	m.t.Helper()
	c := m.cmd(args...)
	out, err := c.CombinedOutput()
	m.out = string(out)
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		m.t.Fatal(err)
	}
	if strings.Contains(m.out, secret) {
		m.t.Errorf("%v shows the token of the address:\n%s", args, m.out)
	}
	if strings.Contains(m.out, "panic") {
		m.t.Fatalf("%v:\n%s", args, m.out)
	}
	return c.ProcessState.ExitCode()
}

// must runs kubewarp, which must succeed and print each of want.
func (m *member) must(args []string, want ...string) {
	m.t.Helper()
	if code := m.run(args...); code != 0 {
		m.t.Fatalf("%v: exit %d\n%s", args, code, m.out)
	}
	m.printed(want...)
}

func (m *member) printed(want ...string) {
	m.t.Helper()
	for _, w := range want {
		if !strings.Contains(m.out, w) {
			m.t.Errorf("lacks %q:\n%s", w, m.out)
		}
	}
}

// sync syncs, checks what always holds, and then the clusters (see state).
func (m *member) sync(clusters string, want ...string) {
	m.t.Helper()
	m.must([]string{"sync"}, want...)
	m.check()
	if clusters = strings.TrimSpace(clusters); m.state() != clusters {
		m.t.Errorf("clusters:\n%s\nwant:\n%s\n\n%s", m.state(), clusters, m.out)
	}
}

// fails syncs a list that cannot be applied: exit 1, one line with why, nothing changed.
func (m *member) fails(why string) {
	m.t.Helper()
	before := m.snapshot()
	if code := m.run("sync"); code != 1 {
		m.t.Errorf("exit %d", code)
	}
	if strings.Count(m.out, "✗ ") != 1 || !strings.Contains(m.out, why) {
		m.t.Errorf("want one error with %q:\n%s", why, m.out)
	}
	if after := m.snapshot(); after != before {
		m.t.Errorf("a failed sync changed something, from\n%s\nto\n%s", before, after)
	}
	m.check()
}

func (m *member) cfg() *config.Config {
	m.t.Helper()
	cfg, err := m.store.Load()
	if err != nil {
		m.t.Fatal(err)
	}
	return cfg
}

func (m *member) info(name string) kubeconfig.Info {
	m.t.Helper()
	info, err := kubeconfig.Read(m.p.KubeConfig(name))
	if err != nil {
		m.t.Fatal(err)
	}
	return info
}

func (m *member) file(name string) string { return m.h.Read(m.t, ".kube/config."+name) }

// state is one line per cluster: name, type, colour, server, then what else is there.
func (m *member) state() string {
	m.t.Helper()
	var out []string
	for _, cl := range m.cfg().Clusters {
		info := m.info(cl.Name)
		line := fmt.Sprintf("%s %s %s %s", cl.Name, cl.Type, cl.ColorOf(), strings.TrimPrefix(info.Server, "https://"))
		for _, x := range []struct {
			on   bool
			name string
		}{
			{len(info.CAData) > 0, "ca"},
			{info.Insecure, "insecure"},
			{strings.Contains(m.file(cl.Name), "login-for-"), "login"},
			{cl.Description != "", "(" + cl.Description + ")"},
		} {
			if x.on {
				line += " " + x.name
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// snapshot is all that a failed sync must leave alone.
func (m *member) snapshot() string {
	m.t.Helper()
	out := m.h.Read(m.t, ".config/kubewarp/config.yaml")
	for _, dir := range []string{m.p.KubeDir, m.p.ArchiveDir()} {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			data, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			out += "\n--- " + e.Name() + "\n" + string(data)
		}
	}
	return out
}

// local adds a cluster of the user's own, with a login.
func (m *member) local(name, server string) {
	m.t.Helper()
	m.h.Write(m.t, ".kube/config."+name, testutil.KubeConfig("https://"+server))
	m.login(name)
	m.must([]string{"import"})
	m.locals[name] = m.file(name)
}

var logins atomic.Int64

// login logs in to a cluster: a token that says for which server it is. false: there is
// a login already.
func (m *member) login(name string) bool {
	m.t.Helper()
	old := m.file(name)
	token := fmt.Sprintf("login-for-%s.%d", base64.RawURLEncoding.EncodeToString([]byte(m.info(name).Server)), logins.Add(1))
	now := strings.Replace(old, "user: {}", "user: {token: "+token+"}", 1)
	if now == old {
		return false
	}
	m.h.Write(m.t, ".kube/config."+name, now)
	m.logins[token] = true
	return true
}

// lost notes that the user is about to delete the kubeconfig, or has changed its server.
func (m *member) lost(name string) {
	m.t.Helper()
	data, _ := os.ReadFile(m.p.KubeConfig(name))
	for _, token := range loginRE.FindAllString(string(data), -1) {
		delete(m.logins, token)
	}
}

var tempRE = regexp.MustCompile(`\.kubewarp-\d+$`)

var loginRE = regexp.MustCompile(`login-for-([A-Za-z0-9_-]+)\.\d+`)

// check checks what must hold after every sync, whatever happened.
func (m *member) check() {
	m.t.Helper()
	cfg := m.cfg()
	for name, was := range m.locals {
		cl, ok := cfg.Find(name)
		if data, _ := os.ReadFile(m.p.KubeConfig(name)); !ok || cl.Source != "" || string(data) != was {
			m.t.Errorf("the user's own cluster %s changed: %+v\n%s\nwas\n%s", name, cl, data, was)
		}
	}
	found := map[string]bool{}
	files := map[string]bool{}
	look := func(file string) {
		data, err := os.ReadFile(file)
		if err != nil {
			m.t.Fatal(err)
		}
		st, _ := os.Stat(file)
		if st.Mode().Perm() != 0o600 {
			m.t.Errorf("%s: mode %v", file, st.Mode())
		}
		for _, l := range loginRE.FindAllStringSubmatch(string(data), -1) {
			found[l[0]] = true
			server, _ := base64.RawURLEncoding.DecodeString(l[1])
			if info, err := kubeconfig.Read(file); err != nil || info.Server != string(server) {
				m.t.Errorf("%s: the login for %s is at the server %s now (%v)", file, server, info.Server, err)
			}
		}
	}
	entries, _ := os.ReadDir(m.p.KubeDir)
	for _, e := range entries {
		name, ok := strings.CutPrefix(e.Name(), "config.")
		if _, listed := cfg.Find(name); !ok || !listed {
			// A killed kubewarp can leave temporary files, which are deleted after an hour.
			if !strings.HasSuffix(e.Name(), ".lock") && !tempRE.MatchString(e.Name()) {
				m.t.Errorf("%s belongs to no cluster\n%s", e.Name(), m.out)
			}
			continue
		}
		files[name] = true
		look(filepath.Join(m.p.KubeDir, e.Name()))
	}
	for _, cl := range cfg.Clusters {
		if !files[cl.Name] {
			m.t.Errorf("%s has no kubeconfig\n%s", cl.Name, m.out)
		}
	}
	archived, _ := filepath.Glob(filepath.Join(m.p.ArchiveDir(), "*.kubeconfig"))
	for _, f := range archived {
		look(f)
	}
	for token := range m.logins {
		if !found[token] {
			m.t.Errorf("the login %s is lost\n%s", token, m.out)
		}
	}
	if st, _ := os.Stat(m.p.ConfigFile()); st.Mode().Perm() != 0o600 {
		m.t.Errorf("config.yaml: mode %v", st.Mode())
	}
	out := m.out
	if code := m.run("config", "check"); code != 0 {
		m.t.Errorf("config check: %d %s", code, m.out)
	}
	m.out = out
	_ = filepath.WalkDir(m.p.StateDir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if data, _ := os.ReadFile(path); bytes.Contains(data, []byte(secret)) {
				m.t.Errorf("%s holds the token of the address", path)
			}
		}
		return nil
	})
}

// killed starts a sync, kills it in the middle of its writes, and tells whether it was
// still there. In turn that is: up to after when it has begun to write, when it has begun
// to rename, and when config.yaml has the new names but some files have not.
func (m *member) killed(after time.Duration) bool {
	m.t.Helper()
	was, err := os.Stat(m.p.ConfigFile())
	if err != nil {
		m.t.Fatal(err)
	}
	c := m.cmd("sync")
	if err := c.Start(); err != nil {
		m.t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = c.Wait()
		close(done)
	}()
	m.kills++
	wait := m.pending
	switch m.kills % 3 {
	case 1:
		wait, after = m.renaming, 0
	case 2:
		after = 0
		moving := false
		wait = func() bool {
			now, err := os.Stat(m.p.ConfigFile())
			if !moving && err == nil && m.renaming() { // before that, config.yaml is only marked
				was, moving = now, true
			}
			return moving && err == nil && !os.SameFile(was, now)
		}
	}
	for !wait() {
		select {
		case <-done:
			return false
		default:
		}
	}
	time.Sleep(after)
	_ = c.Process.Kill()
	<-done
	return m.pending()
}

// renaming reports whether files are on their way to another name.
func (m *member) renaming() bool {
	entries, _ := os.ReadDir(m.p.KubeDir)
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool { return strings.HasPrefix(e.Name(), ".kubewarp-move.") })
}

func (m *member) pending() bool {
	data, err := os.ReadFile(filepath.Join(m.p.SyncDir(), listID+".json"))
	var mem struct {
		Pending map[string]any `json:"pending"`
	}
	return err == nil && json.Unmarshal(data, &mem) == nil && len(mem.Pending) > 0
}

const head = "version: 2\nid: " + listID + "\nname: Example team\nclusters:\n"

// c is a cluster of a list; its server is <id>.example.com unless more has one.
func c(id, name string, more ...string) string {
	out := fmt.Sprintf("  - id: %s-222222\n    name: %s\n    type: kubernetes\n", id, name)
	if !slices.ContainsFunc(more, func(s string) bool { return strings.HasPrefix(s, "server:") }) {
		out += "    server: https://" + id + ".example.com\n"
	}
	if !slices.ContainsFunc(more, func(s string) bool { return strings.HasPrefix(s, "color:") }) {
		out += "    color: red\n"
	}
	for _, l := range more {
		out += "    " + l + "\n"
	}
	return out
}

func caField(pem []byte) string {
	return "ca: |\n      " + strings.ReplaceAll(strings.TrimSpace(string(pem)), "\n", "\n      ")
}

// follow makes a member with a cluster of its own, mine, that follows the list.
func follow(t *testing.T, clusters string) *member {
	t.Helper()
	m := newMember(t)
	m.local("mine", "mine.example.com")
	m.publish(head + clusters)
	m.must([]string{"sync", "add", "--yes", m.url(srv.addr)}, "you follow Example team")
	m.check()
	return m
}

const mine = "mine kubernetes blue mine.example.com login\n"
