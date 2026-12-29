// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/status"
)

// choose is what a switch or login does first.
func (tm *team) choose(name string) {
	tm.t.Helper()
	if cl, err := tm.s.Store.Choose(tm.get(name)); err != nil || cl.Unused || tm.get(name).Unused {
		tm.t.Fatalf("choose %s: %+v %v", name, cl, err)
	}
}

// What a list sets up is not used before the user chooses it, and again after the list has
// changed where the login goes. Nothing else brings the mark back.
func TestUnused(t *testing.T) {
	tm := newTeam(t, c("shop", "shop", gke)+c("plain", "plain"))
	for _, n := range []string{"shop", "plain"} {
		if !tm.get(n).Unused {
			t.Errorf("%s: added as used", n)
		}
		tm.choose(n)
	}
	if tm.get("mine").Unused {
		t.Error("the user's own cluster is marked")
	}
	for _, tt := range []struct {
		name, list string
		before     func()
		want       bool
	}{
		{"nothing", c("shop", "shop", gke), nil, false},
		{"colour and name", c("shop", "shop2", gke, "color: red"), nil, false},
		{"name back", c("shop", "shop", gke, "color: red"), nil, false},
		{"login", c("shop", "shop", eks, "color: red"), nil, true},
		{"server", c("shop", "shop", eks, "server: https://new.example.com"), nil, true},
		{"no login", c("shop", "shop", "server: https://new.example.com"), nil, true},
		{"missing file", c("shop", "shop", eks, "server: https://new.example.com"), func() {
			if err := os.Remove(tm.p.KubeConfig("shop")); err != nil {
				t.Fatal(err)
			}
		}, true},
	} {
		if tt.before != nil {
			tt.before()
		}
		tm.list(tt.list + c("plain", "plain"))
		tm.ok()
		name := "shop"
		if _, ok := tm.cfg().Find(name); !ok {
			name = "shop2"
		}
		if got := tm.get(name).Unused; got != tt.want {
			t.Errorf("%s: unused %v", tt.name, got)
		}
		if tt.want {
			if err := tm.s.Store.Clone(name, "copy", false); err != nil {
				t.Fatal(err)
			}
			if !tm.get("copy").Unused {
				t.Errorf("%s: the clone is used", tt.name)
			}
			if err := tm.s.Store.Delete("copy"); err != nil {
				t.Fatal(err)
			}
			tm.choose(name)
		}
	}
	// The archive keeps it.
	tm.list(c("plain", "plain", "server: https://new.example.com") + c("shop", "shop", eks, "server: https://third.example.com"))
	tm.ok()
	tm.list(c("plain", "plain", "server: https://new.example.com"))
	tm.ok()
	if _, err := tm.s.Restore("shop", ""); err != nil || !tm.get("shop").Unused {
		t.Errorf("restored: %+v %v", tm.get("shop"), err)
	}
	// It is another cluster now: choosing the old one says nothing about it.
	old := tm.get("plain")
	old.ID = "other-222222"
	if _, err := tm.s.Store.Choose(old); err == nil || !tm.get("plain").Unused {
		t.Errorf("chosen by name only: %v", err)
	}
}

// The mark is on disk before the kubeconfig has the new server.
func TestMarkComesFirst(t *testing.T) {
	tm := newTeam(t, c("shop", "shop", gke)+c("log", "log", gke))
	tm.choose("shop")
	tm.choose("log")
	tm.list(c("shop", "shop", gke, "server: https://new.example.com") + c("log", "log", eks))
	tm.s.written = func(step string) error {
		for _, n := range []string{"shop", "log"} {
			info := tm.info(n)
			if changed := info.Server != "https://"+n+".example.com" || !strings.HasPrefix(info.Program(), "gke"); (changed || step == "mark") && !tm.get(n).Unused {
				t.Errorf("%s: %s is not marked", step, n)
			}
		}
		return nil
	}
	tm.ok()
}

// A config that cannot be written: no kubeconfig changes, however often it is tried.
func TestConfigReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write everywhere")
	}
	tm := newTeam(t, c("gone", "gone")+c("srv", "srv")+c("log", "log", gke)+c("ren", "ren"))
	for _, n := range []string{"gone", "srv", "ren"} {
		tm.login(n)
	}
	before := kube(t, tm)
	tm.list(c("srv", "srv", "server: https://new.example.com") + c("log", "log", eks) + c("ren", "ren2") + c("add", "add"))
	dir := filepath.Dir(tm.p.ConfigFile())
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o700) }()
	for range 3 {
		if res := tm.sync(); res.Err == nil {
			t.Fatal("no error")
		}
	}
	if kube(t, tm) != before || Count(tm.p) != 0 {
		t.Errorf("%d archived; kubeconfigs:\n%s", Count(tm.p), kube(t, tm))
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	tm.ok()
	if tm.names() != "mine,srv,log,ren2,add" || Count(tm.p) != 2 {
		t.Errorf("afterwards: %s, %d archived", tm.names(), Count(tm.p))
	}
}

// kube is all that is in the kube directory.
func kube(t *testing.T, tm *team) string {
	t.Helper()
	entries, err := os.ReadDir(tm.p.KubeDir)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, e := range entries {
		out.WriteString(e.Name() + "\n" + readFile(t, filepath.Join(tm.p.KubeDir, e.Name())) + "\n")
	}
	return out.String()
}

// Another program holds the kubeconfig: no copy goes to the archive, and the message has
// the whole path of the lock.
func TestLockedKubeconfig(t *testing.T) {
	tm := newTeam(t, c("srv", "srv"))
	tm.login("srv")
	lock := tm.p.KubeConfig("srv") + ".lock"
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	tm.list(c("srv", "srv", "server: https://new.example.com"))
	for range 3 {
		if res := tm.sync(); res.Err == nil || !strings.HasSuffix(res.Err.Error(), "delete "+lock) {
			t.Errorf("%v", res.Err)
		}
	}
	if n := Count(tm.p); n != 0 {
		t.Errorf("%d copies", n)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	tm.ok()
	if n := Count(tm.p); n != 1 || tm.info("srv").Server != "https://new.example.com" {
		t.Errorf("%d copies, server %s", n, tm.info("srv").Server)
	}
}

// Where prod and Prod are one file, their locks are too: a sync must not wait for itself.
// The symlink stands for such a file system.
func TestLocksOfOneFile(t *testing.T) {
	tm := newTeam(t, c("a", "prod"))
	for _, n := range []string{"prod", "Prod"} {
		if err := os.MkdirAll(filepath.Dir(tm.p.LockFile("login", n)), 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(tm.p.LockFile("login", n))
	}
	if err := os.WriteFile(tm.p.LockFile("login", "Prod"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(tm.p.LockFile("login", "Prod"), tm.p.LockFile("login", "prod")); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	tm.list(c("a", "Prod"))
	start := time.Now()
	tm.ok()
	if tm.names() != "mine,Prod" || time.Since(start) > 5*time.Second {
		t.Errorf("%s after %s", tm.names(), time.Since(start))
	}
	// And one that is removed while another gets its name in other letters.
	tm.list(c("b", "prod"))
	tm.ok()
	if tm.names() != "mine,prod" || tm.info("prod").Server != "https://b.example.com" || Count(tm.p) != 1 {
		t.Errorf("%s %s", tm.names(), tm.info("prod").Server)
	}
}

// A kubeconfig that a file of the user's points to keeps its place.
func TestLinkedKubeconfigStays(t *testing.T) {
	for _, tt := range []struct{ name, link string }{
		{"config", "config"}, {"unlisted", "config.own"}, {"listed", "config.mine"},
	} {
		for _, removed := range []bool{true, false} {
			t.Run(tt.name, func(t *testing.T) {
				tm := newTeam(t, c("prod", "prod")+c("other", "other"))
				tm.login("prod")
				link := filepath.Join(tm.p.KubeDir, tt.link)
				hop := filepath.Join(tm.h.Dir, "hop") // over another link
				_ = os.Remove(link)
				if err := os.Symlink(filepath.Join(".kube", "config.prod"), hop); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(hop, link); err != nil {
					t.Fatal(err)
				}
				list, text := c("prod", "live")+c("other", "other"), "prod: the list calls it live now, but "+link+" uses its kubeconfig"
				if removed {
					list, text = c("other", "other"), "prod: no longer in the list, but "+link+" uses its kubeconfig"
				}
				tm.list(list)
				for range 2 {
					tm.clashes(text)
					if tm.names() != "mine,prod,other" || !strings.Contains(readFile(t, link), "s3cret-prod") {
						t.Fatalf("%s", tm.names())
					}
				}
				if _, err := tm.s.Remove(src, true); err == nil || !strings.Contains(err.Error(), link) || tm.names() != "mine,prod,other" {
					t.Errorf("remove: %v", err)
				}
				if err := os.Remove(link); err != nil {
					t.Fatal(err)
				}
				if tt.name != "listed" {
					tm.ok()
					if _, ok := tm.cfg().Find("prod"); ok {
						t.Error("stays without the link")
					}
				}
			})
		}
	}
	// Two clusters of the list, one a link to the other: they go together, or none.
	tm := newTeam(t, c("a", "a")+c("b", "b"))
	if err := os.Remove(tm.p.KubeConfig("b")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("config.a", tm.p.KubeConfig("b")); err != nil {
		t.Fatal(err)
	}
	tm.list(c("c", "c"))
	tm.ok()
	if tm.names() != "mine,c" {
		t.Errorf("%s", tm.names())
	}
}

// What matters is still there after 60 later changes.
func TestHistory(t *testing.T) {
	tm := newTeam(t, c("prod", "prod")+c("gone", "gone"))
	tm.list(c("prod", "prod", "insecure: true"))
	tm.ok()
	for i := range 60 {
		tm.list(c("prod", "prod", "insecure: true", "description: "+strings.Repeat("x", i+1)))
		tm.ok()
	}
	mem := Recall(tm.p, src)
	if len(mem.History) != maxHistory || mem.History[0].At.IsZero() {
		t.Errorf("%d changes", len(mem.History))
	}
	var recent []string
	for _, p := range mem.Recent(5) {
		recent = append(recent, p.Text)
	}
	if all := strings.Join(recent, "\n"); len(recent) != 7 || !strings.Contains(all, "NO certificate checks") || !strings.Contains(all, "gone") {
		t.Errorf("%d recent:\n%s", len(recent), all)
	}
	var m Memory
	for i := range 70 {
		m.note([]Change{{Kind: Removed, Name: strings.Repeat("n", i+1)}}, time.Now())
	}
	if len(m.History) != maxHistory || !strings.Contains(m.History[maxHistory-1].Text, strings.Repeat("n", 70)) {
		t.Errorf("%d changes", len(m.History))
	}
}

// The other side of ssh writes what it likes.
func TestPromptEscapes(t *testing.T) {
	r := newRepo(t, newTeam(t, "").h)
	r.program("evilssh", "printf 'git@git.example.com: Permission denied (publickey).\\n\\033]0;owned\\007\\033[2J\\n' >&2\nexit 255\n")
	var out bytes.Buffer
	_, err := Access{Environ: append(r.env(), "GIT_SSH_COMMAND=evilssh"), Prompt: &out}.Read(context.Background(), config.Source{From: "ssh://git@git.example.com/x.git"})
	if err == nil || strings.ContainsAny(out.String()+err.Error(), "\x1b\x07") || !strings.Contains(out.String(), "Permission denied") {
		t.Errorf("%q %v", out.String(), err)
	}
}

func TestCheckedStateGoesWithTheServer(t *testing.T) {
	tm := newTeam(t, c("shop", "shop", gke))
	if err := status.Write(tm.p.StatusDir(), "shop", status.Entry{State: status.Valid}); err != nil {
		t.Fatal(err)
	}
	tm.list(c("shop", "shop", gke, "server: https://new.example.com"))
	tm.ok()
	if _, ok := status.Read(tm.p.StatusDir(), "shop"); ok {
		t.Error("the state of the old server is shown")
	}
	if !kubeconfig.SameServer(tm.info("shop").Server, "https://new.example.com") {
		t.Error(tm.info("shop").Server)
	}
}

// The list takes a change back after a sync of it was interrupted: nothing of it stays.
func TestTakenBackAfterInterruption(t *testing.T) {
	ca, ca2 := pemField(newCA(t)), pemField(newCA(t))
	states := []string{"insecure: false", "insecure: true", ca, ca2, "server: https://new.example.com", "server: https://new.example.com\n    insecure: true"}
	for i, first := range states {
		for j, second := range states {
			if i == j {
				continue
			}
			for n := 0; ; n++ {
				tm := newTeam(t, c("tls", "tls", first))
				tm.login("tls")
				want := tm.info("tls")
				tm.list(c("tls", "tls", second))
				left := n
				tm.s.written = func(string) error {
					if left--; left < 0 {
						return os.ErrDeadlineExceeded
					}
					return nil
				}
				stopped := tm.sync().Err != nil
				tm.s.written = nil
				if !stopped {
					break
				}
				tm.list(c("tls", "tls", first))
				tm.ok()
				got := tm.info("tls")
				if got.Server != want.Server || got.Insecure != want.Insecure || string(got.CAData) != string(want.CAData) || tm.get("tls").Insecure != want.Insecure {
					t.Errorf("%d, then %d interrupted after write %d, then back: %s insecure %v, CA %d bytes; want %s %v %d", i, j, n+1,
						got.Server, got.Insecure, len(got.CAData), want.Server, want.Insecure, len(want.CAData))
				}
				if again := tm.ok(); again != "" {
					t.Errorf("%d, %d, %d: not finished: %s", i, j, n+1, again)
				}
			}
		}
	}
}
