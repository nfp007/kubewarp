// SPDX-License-Identifier: GPL-3.0-or-later

//go:build e2e && linux

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/profile"
)

// The tests without t.Parallel run first: they stop the server or change its certificates.

func TestServerStopped(t *testing.T) {
	m := follow(t, c("prod", "prod"))
	if err := srv.nginx(false); err != nil {
		t.Fatal(err)
	}
	m.fails("cannot load https://" + srv.addr)
	if err := srv.nginx(true); err != nil {
		t.Fatal(err)
	}
	m.publish(head + c("prod", "live"))
	m.sync(mine+"live kubernetes red prod.example.com", "~ live  renamed from prod")
}

func TestCertificates(t *testing.T) {
	cert := func(a *authority, ip string, valid time.Duration) []byte {
		data, err := a.issue(srv.key, ip, valid)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	other, err := newAuthority("Other CA")
	if err != nil {
		t.Fatal(err)
	}
	m := newMember(t)
	m.publish(head + c("prod", "prod"))
	m.must([]string{"sync", "add", "--yes", m.url(srv.alt)})
	const prod = "prod kubernetes red prod.example.com"
	for why, bad := range map[string][]byte{
		"certificate signed by unknown authority": cert(other, "127.0.0.1", time.Hour),
		"certificate has expired":                 cert(srv.ca, "127.0.0.1", -time.Hour),
		"certificate is valid for 192.0.2.1":      cert(srv.ca, "192.0.2.1", time.Hour),
	} {
		srv.setCert(t, bad)
		m.fails(why)
	}
	srv.setCert(t, cert(srv.ca, "127.0.0.1", time.Hour))
	m.sync(prod, "✓ up to date")
}

// Each row of the design's table of changes.
func TestChanges(t *testing.T) {
	t.Parallel()
	ca, err := newAuthority("Cluster CA")
	if err != nil {
		t.Fatal(err)
	}
	m := follow(t, c("prod", "prod")+c("dev", "dev"))
	m.sync(mine+"prod kubernetes red prod.example.com\ndev kubernetes red dev.example.com", "✓ up to date")
	m.login("prod")
	m.login("dev")

	// New, also in a dry run, which changes nothing.
	m.publish(head + c("prod", "prod") + c("dev", "dev") + c("lab", "lab", "color: blue"))
	before := m.snapshot()
	m.must([]string{"sync", "--dry-run"}, "+ lab  https://lab.example.com", "would change 1 cluster")
	if m.snapshot() != before {
		t.Error("the dry run changed something")
	}
	const start = mine + "prod kubernetes red prod.example.com login\ndev kubernetes red dev.example.com login\n"
	m.sync(start+"lab kubernetes blue lab.example.com", "+ lab  https://lab.example.com")

	// Renamed, swapped.
	m.publish(head + c("prod", "live") + c("dev", "dev") + c("lab", "lab", "color: blue"))
	m.sync(mine+"live kubernetes red prod.example.com login\ndev kubernetes red dev.example.com login\nlab kubernetes blue lab.example.com", "~ live  renamed from prod")
	m.publish(head + c("prod", "dev") + c("dev", "live") + c("lab", "lab", "color: blue"))
	m.sync(mine+"dev kubernetes red prod.example.com login\nlive kubernetes red dev.example.com login\nlab kubernetes blue lab.example.com",
		"renamed from live", "renamed from dev", "! dev, live now stand for another cluster")
	m.publish(head + c("prod", "prod") + c("dev", "dev") + c("lab", "lab", "color: blue"))
	m.sync(start + "lab kubernetes blue lab.example.com")

	// Colours, with and without one of the user's own; type and description.
	if err := m.store.SetColor("lab", "green"); err != nil {
		t.Fatal(err)
	}
	m.publish(head + c("prod", "prod", "color: yellow", "description: The shop") + c("dev", "dev") + c("lab", "lab", "color: magenta"))
	m.sync(mine+"prod kubernetes yellow prod.example.com login (The shop)\ndev kubernetes red dev.example.com login\nlab kubernetes green lab.example.com", "~ prod  colour yellow, description")

	// Server: the login must not follow.
	m.publish(head + c("prod", "prod", "server: https://new.example.com") + c("dev", "dev") + c("lab", "lab"))
	m.sync(mine+"prod kubernetes red new.example.com\ndev kubernetes red dev.example.com login\nlab kubernetes green lab.example.com",
		"server https://new.example.com, was https://prod.example.com; the old login is removed")
	m.must([]string{"sync", "restore", "prod", "--as", "old"}, "old is back")
	m.locals["old"] = m.file("old")
	const own = "\nold kubernetes yellow prod.example.com login (The shop)"
	m.sync(mine+"prod kubernetes red new.example.com\ndev kubernetes red dev.example.com login\nlab kubernetes green lab.example.com"+own, "✓ up to date")

	// CA, insecure on and off.
	base := head + c("prod", "prod", "server: https://new.example.com") + c("lab", "lab")
	m.publish(base + c("dev", "dev", caField(ca.pem)))
	m.sync(mine+"prod kubernetes red new.example.com\ndev kubernetes red dev.example.com ca login\nlab kubernetes green lab.example.com"+own, "~ dev  CA certificate")
	m.publish(base + c("dev", "dev", "insecure: true"))
	m.sync(mine+"prod kubernetes red new.example.com\ndev kubernetes red dev.example.com insecure login\nlab kubernetes green lab.example.com"+own, "NO certificate checks from now on (insecure)")
	m.publish(base + c("dev", "dev"))
	m.sync(mine+"prod kubernetes red new.example.com\ndev kubernetes red dev.example.com login\nlab kubernetes green lab.example.com"+own, "certificate checks are on again")

	// Retired, gone, back again.
	m.publish(head + c("prod", "prod", "server: https://new.example.com") + "  - {id: dev-222222, state: retired}\n" + c("lab", "lab"))
	m.sync(mine+"prod kubernetes red new.example.com\nlab kubernetes green lab.example.com"+own, "- dev  retired")
	m.publish(head + c("lab", "lab"))
	m.sync(mine+"lab kubernetes green lab.example.com"+own, "- prod  no longer in the list")
	m.publish(head + c("lab", "lab") + c("dev", "dev"))
	m.sync(mine+"lab kubernetes green lab.example.com"+own+"\ndev kubernetes red dev.example.com", "+ dev  https://dev.example.com")
	m.must([]string{"sync", "restore"}, "dev   archived", "prod  archived")

	// The server was asked with the ETag, and said so.
	m.sync(mine+"lab kubernetes green lab.example.com"+own+"\ndev kubernetes red dev.example.com", "✓ up to date")
	log, err := docker("exec", srv.name, "cat", "/tmp/access.log")
	if err != nil || !strings.Contains(log, "304 /"+m.name+"/") {
		t.Errorf("no 304: %v", err)
	}
}

func TestBadAnswers(t *testing.T) {
	t.Parallel()
	good := head + c("prod", "prod") + c("dev", "dev")
	const want = mine + "prod kubernetes red prod.example.com login\ndev kubernetes red dev.example.com"
	m := follow(t, c("prod", "prod")+c("dev", "dev"))
	m.login("prod")
	for name, tt := range map[string]struct{ list, mode, why string }{
		"broken YAML":     {head + "  - {id: [", "", "not a valid cluster list"},
		"empty":           {"", "", "not a cluster list: it is empty"},
		"no clusters":     {head, "", "the list has no clusters"},
		"web page":        {"<!DOCTYPE html><html><body>Log in</body></html>", "", "this is a web page"},
		"duplicate ID":    {head + c("prod", "prod") + c("prod", "dev"), "", `the id "prod-222222" is used twice`},
		"duplicate name":  {head + c("prod", "prod") + c("dev", "prod"), "", `cluster "prod" is listed twice`},
		"private key":     {good + "note: |\n  -----BEGIN PRIVATE KEY-----\n", "", "the list holds a private key"},
		"token":           {good + "    token: x\n", "", `must not hold "token"`},
		"huge":            {good + strings.Repeat("# x\n", profile.MaxSize/4), "", "too large for a cluster list"},
		"another list":    {strings.Replace(good, listID, "other-team-222222", 1), "", "the address has another list now"},
		"newer format":    {strings.Replace(good, "version: 2", "version: 3", 1), "", "run kubewarp update"},
		"401":             {good, "401", "the server answered 401"},
		"403":             {good, "403", "the server answered 403"},
		"404":             {good, "404", "the server answered 404"},
		"500":             {good, "500", "the server answered 500"},
		"redirect (http)": {good, "http", "redirected to an address without https"},
	} {
		m.publish(tt.list)
		m.mode(tt.mode)
		if m.fails(tt.why); t.Failed() {
			t.Fatalf("%s", name)
		}
		m.must([]string{"sync", "list"}, "✗ error")
		m.mode("")
		m.publish(good)
		m.sync(want, "✓ up to date")
	}
	m.mode("moved")
	m.publish(head + c("prod", "prod"))
	m.sync(mine+"prod kubernetes red prod.example.com login", "- dev")
}

// An answer that ends early between two clusters is a valid, shorter list.
func TestCutOffAnswers(t *testing.T) {
	t.Parallel()
	short := head + c("prod", "prod") + strings.Repeat("# "+strings.Repeat("x", 77)+"\n", 9000)
	if _, err := profile.Parse([]byte(short)); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"slow", "chunked"} { // with Content-Length, and without
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			m := follow(t, c("prod", "prod")+c("dev", "dev"))
			m.login("dev")
			m.mode(mode)
			m.publish(short + c("dev", "dev"))
			file := filepath.Join(srv.dir, "html", m.name, "clusters.yaml")
			timer := time.AfterFunc(2*time.Second, func() { _ = os.Truncate(file, 5000) })
			defer timer.Stop()
			m.fails("unexpected EOF")
			m.mode("")
			m.publish(head + c("prod", "prod") + c("dev", "dev"))
			m.sync(mine+"prod kubernetes red prod.example.com\ndev kubernetes red dev.example.com login", "✓ up to date")
		})
	}
	t.Run("never ends", func(t *testing.T) {
		t.Parallel()
		m := follow(t, c("prod", "prod")+c("dev", "dev"))
		m.mode("slow")
		m.publish(short + strings.Repeat("# y\n", 80000) + c("dev", "dev"))
		start := time.Now()
		m.fails("no complete answer in time")
		if d := time.Since(start); d > 30*time.Second {
			t.Errorf("after %s", d)
		}
	})
	t.Run("killed", func(t *testing.T) { // Ctrl-C while the list is read
		t.Parallel()
		m := follow(t, c("prod", "prod"))
		m.mode("slow")
		m.publish(short + c("dev", "dev"))
		before := m.snapshot()
		cmd := m.cmd("sync")
		time.AfterFunc(time.Second, func() { _ = cmd.Process.Signal(os.Interrupt) })
		out, _ := cmd.CombinedOutput()
		if cmd.ProcessState.ExitCode() != 1 || !strings.Contains(string(out), "interrupted; nothing was changed") || m.snapshot() != before {
			t.Errorf("%v\n%s", cmd.ProcessState, out)
		}
	})
}

func TestClashes(t *testing.T) {
	t.Parallel()
	m := follow(t, c("prod", "prod"))
	m.local("shop", "shop.example.com")
	const own = mine + "prod kubernetes red prod.example.com\nshop kubernetes blue shop.example.com login\n"
	// The name, the server, and a new name of a team cluster belong to the user.
	m.publish(head + c("prod", "prod") + c("x", "shop") + c("y", "y", "server: https://mine.example.com/"))
	m.sync(own, "! shop: not added: the name shop belongs to another of your clusters", "! y: your own cluster mine has this server already", "✓ the rest is up to date")
	m.publish(head + c("prod", "mine") + c("z", "z"))
	m.sync(own+"z kubernetes red z.example.com", "! prod: the list calls it mine now, but the name mine belongs to another of your clusters")

	// Edited by hand: the user's side stays until it is changed back or the list agrees.
	m.h.Write(t, ".kube/config.z", strings.Replace(m.file("z"), "https://z.example.com", "https://edited.example.com", 1))
	m.login("z")
	m.publish(head + c("prod", "prod") + c("z", "z", "server: https://z2.example.com", "color: blue"))
	m.sync(own+"z kubernetes blue edited.example.com login", "! z: you changed its server or certificate settings", "https://z2.example.com")
	m.must([]string{"sync", "list"}, "! z: you changed its server")
	m.publish(head + c("prod", "prod") + c("z", "z", "server: https://edited.example.com", "color: blue"))
	m.sync(own+"z kubernetes blue edited.example.com login", "✓ up to date")

	// A deleted or emptied kubeconfig comes back, without a login.
	m.lost("z")
	if err := os.Remove(m.p.KubeConfig("z")); err != nil {
		t.Fatal(err)
	}
	m.h.Write(t, ".kube/config.prod", "")
	m.sync(own+"z kubernetes blue edited.example.com", "~ z", "~ prod", "its kubeconfig was missing and is created again")

	// One that cannot be read is left alone.
	m.h.Write(t, ".kube/config.z", "{")
	m.publish(head + c("prod", "prod", "color: green") + c("z", "z"))
	m.must([]string{"sync"}, "! z: its kubeconfig cannot be read", "~ prod  colour green")
	if m.file("z") != "{" {
		t.Error("the file changed")
	}
	if err := os.Remove(m.p.KubeConfig("z")); err != nil {
		t.Fatal(err)
	}

	// Deleted by the user: it stays away until it is restored.
	if err := m.store.Delete("z"); err != nil {
		t.Fatal(err)
	}
	const green = mine + "prod kubernetes green prod.example.com\nshop kubernetes blue shop.example.com login"
	m.sync(green, "✓ up to date")
	m.must([]string{"sync", "restore", "z"}, "+ z")
	m.sync(green+"\nz kubernetes red z.example.com", "✓ up to date")

	// Gone while the user's own cluster takes the name, then back.
	m.publish(head + c("prod", "prod", "color: green"))
	m.sync(green, "- z")
	m.local("z", "own-z.example.com")
	m.publish(head + c("prod", "prod", "color: green") + c("z", "z"))
	m.sync(green+"\nz kubernetes blue own-z.example.com login", "! z: not added")
}

// A clone of a team cluster is the user's own: check compares it with what it was.
func TestClone(t *testing.T) {
	t.Parallel()
	m := follow(t, c("prod", "prod"))
	m.login("prod")
	m.must([]string{"clone", "prod", "copy", "--with-login"}, "your own cluster")
	m.must([]string{"clone", "2", "bare"}, "It has no login")
	m.locals["copy"], m.locals["bare"] = m.file("copy"), m.file("bare")
	const own = "\nbare kubernetes red prod.example.com\ncopy kubernetes red prod.example.com login"
	quiet := func() {
		t.Helper()
		m.silent("! ")
		m.silent("bare")
		m.silent("copy")
	}
	m.sync(mine+"prod kubernetes red prod.example.com login"+own, "✓ up to date")
	quiet()
	m.publish(head + c("prod", "prod", "server: https://new.example.com"))
	m.sync(mine+"prod kubernetes red new.example.com"+own, "the old login is removed")
	quiet()
	m.publish(head + "  - {id: prod-222222, state: retired}\n" + c("lab", "lab"))
	m.sync(mine[:len(mine)-1]+own+"\nlab kubernetes red lab.example.com", "- prod  retired")
	quiet()
	m.publish(head + c("again", "again", "server: https://prod.example.com") + c("lab", "lab"))
	m.sync(mine[:len(mine)-1]+own+"\nlab kubernetes red lab.example.com\nagain kubernetes red prod.example.com", "+ again")
	quiet()
}

func TestTwoLists(t *testing.T) {
	t.Parallel()
	m := follow(t, c("prod", "prod"))
	other := newMember(t) // only its place on the server
	second := strings.Replace(head, listID, "second-team-222222", 1)
	other.publish(second + c("prod", "prod") + c("p2", "p2", "server: https://prod.example.com") + c("lab", "lab"))
	m.must([]string{"sync", "add", "--yes", other.url(srv.addr)}, "the list "+listID+" has this cluster already", "1 cluster added")
	const both = mine + "prod kubernetes red prod.example.com\nlab kubernetes red lab.example.com"
	m.sync(both)

	// notify and off are for the automatic sync: kw sync always applies.
	for _, mode := range []string{"notify", "off", "on"} {
		m.must([]string{"sync", mode, listID})
		m.publish(head + c("prod", "prod", "description: "+mode))
		m.sync(strings.Replace(both, "prod.example.com", "prod.example.com ("+mode+")", 1), "~ prod  description")
	}
	m.must([]string{"sync", "off"})

	// One fails, the other is applied.
	m.mode("500")
	other.publish(second + c("lab", "lab2"))
	if code := m.run("sync"); code != 1 {
		t.Errorf("exit %d", code)
	}
	m.printed("the server answered 500", "~ lab2  renamed from lab")
	m.mode("")

	// The cluster leaves the first list, and the second one takes it over.
	m.publish(head + c("x", "x"))
	other.publish(second + c("prod", "prod") + c("lab", "lab2"))
	m.sync(mine+"lab2 kubernetes red lab.example.com\nx kubernetes red x.example.com\nprod kubernetes red prod.example.com", "- prod", "+ prod", "! prod now stands for another cluster")

	m.must([]string{"sync", "remove", "second-team", "--archive"})
	m.must([]string{"sync", "remove", listID, "--keep"})
	m.check()
	if want := mine + "x kubernetes red x.example.com"; m.state() != want {
		t.Errorf("%s", m.state())
	}
	if entries, _ := os.ReadDir(m.p.ListCacheDir()); len(entries) != 0 {
		t.Errorf("left in the cache: %v", entries)
	}
}

func TestProcessesAtOnce(t *testing.T) {
	t.Parallel()
	one := head + c("one", "a") + c("two", "b") + c("srv", "srv") + c("gone", "gone")
	two := head + c("one", "b") + c("two", "a") + c("srv", "srv", "server: https://new.example.com") + c("add", "add")
	m := follow(t, strings.TrimPrefix(one, head))
	for round := range 15 {
		for _, cl := range m.cfg().Clusters {
			m.login(cl.Name)
		}
		m.publish([]string{two, one}[round%2])
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				if out, err := m.cmd("sync").CombinedOutput(); err != nil {
					t.Errorf("%v\n%s", err, out)
				}
			})
		}
		wg.Wait()
		m.must([]string{"sync"}, "✓ up to date")
		if m.check(); t.Failed() {
			t.Fatalf("round %d", round)
		}
	}
}

func TestKilled(t *testing.T) {
	t.Parallel()
	lists := []string{
		head + c("one", "a") + c("two", "b") + c("srv", "srv") + c("gone", "gone"),
		head + c("one", "b") + c("two", "a") + c("srv", "srv", "server: https://new.example.com") + c("add", "add"),
	}
	want := []string{
		"a one b two gone gone mine mine srv srv",
		"a two add add b one mine mine srv new",
	}
	// Many renames take long enough to be killed among them.
	const many = 60
	for i := range many {
		lists[0] += c(fmt.Sprintf("r%d", i), fmt.Sprintf("r%d", i))
		lists[1] += c(fmt.Sprintf("r%d", i), fmt.Sprintf("r%d", (i+1)%many))
	}
	m := follow(t, strings.TrimPrefix(lists[0], head))
	midway, renaming, saved := 0, 0, 0
	for round := 1; midway < 40; round++ {
		if round > 400 {
			t.Fatalf("only %d of %d syncs were killed in the middle of their writes", midway, round)
		}
		for _, cl := range m.cfg().Clusters {
			m.login(cl.Name)
		}
		m.publish(lists[round%2])
		if m.killed(time.Duration(round%31) * 100 * time.Microsecond) {
			midway++
		}
		if m.renaming() {
			renaming++
			// The config names a cluster whose file is not there yet.
			if slices.ContainsFunc(m.cfg().Clusters, func(cl config.Cluster) bool {
				return cl.ID == "r0-222222" && cl.Name == fmt.Sprintf("r%d", round%2)
			}) {
				saved++
			}
		}
		if midway%3 == 1 && m.pending() { // and killed again while repairing
			m.killed(300 * time.Microsecond)
		}
		m.must([]string{"sync"})
		m.check()
		var got []string
		for _, name := range strings.Fields("a add b gone mine srv") {
			if _, ok := m.cfg().Find(name); ok {
				got = append(got, name, strings.Split(strings.TrimPrefix(m.info(name).Server, "https://"), ".")[0])
			}
		}
		for i := range many {
			id := fmt.Sprintf("r%d.", (i+many-round%2)%many)
			if server := m.info(fmt.Sprintf("r%d", i)).Server; !strings.HasPrefix(server, "https://"+id) {
				t.Errorf("r%d is at %s, want %s", i, server, id)
			}
		}
		if s := strings.Join(got, " "); s != want[round%2] {
			t.Errorf("clusters: %s, want %s", s, want[round%2])
		}
		if t.Failed() {
			t.Fatalf("round %d", round)
		}
	}
	t.Logf("%d syncs were killed in the middle of their writes, %d while renaming, %d of these with the new config", midway, renaming, saved)
	if saved == 0 || saved == renaming {
		t.Error("not every part of the renames was interrupted")
	}
}

// Only our own container is there, on localhost only.
func TestContainer(t *testing.T) {
	out, err := exec.Command("docker", "ps", "--filter", "label="+label+"="+srv.name, "--format={{.Names}} {{.Ports}}").Output()
	if err != nil || strings.Count(string(out), "\n") != 1 || strings.Contains(string(out), "0.0.0.0:") {
		t.Errorf("%v %s", err, out)
	}
}
