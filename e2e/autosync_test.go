// SPDX-License-Identifier: GPL-3.0-or-later

//go:build e2e && linux

package e2e

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/testutil"
)

// auto runs a command that syncs by itself, and checks what always holds and the clusters.
func (m *member) auto(clusters string, args ...string) {
	m.t.Helper()
	m.run(args...)
	out := m.out
	m.check()
	if clusters = strings.TrimSpace(clusters); m.state() != clusters {
		m.t.Errorf("%v: clusters:\n%s\nwant:\n%s\n\n%s", args, m.state(), clusters, out)
	}
	m.out = out
}

// up lets the clusters answer; the network of one that does not is looked at, which takes time.
func (m *member) up(names ...string) {
	m.t.Helper()
	for _, n := range append(names, "mine") {
		testutil.SetState(m.t, m.h.Getenv("FAKE_DIR"), n, "valid")
	}
}

func (m *member) silent(text string) {
	m.t.Helper()
	if strings.Contains(m.out, text) {
		m.t.Errorf("says %q:\n%s", text, m.out)
	}
}

func TestAutosync(t *testing.T) {
	t.Parallel()
	m := follow(t, c("prod", "prod")+c("dev", "dev"))
	m.up("prod", "dev", "stage", "live", "lab")
	m.login("prod")
	const lines = "prod kubernetes red prod.example.com login\n"

	m.publish(head + c("prod", "prod") + c("dev", "stage"))
	m.auto(mine+lines+"stage kubernetes red dev.example.com", "list")
	m.silent("Example team") // applied without a word
	m.publish(head + c("prod", "live") + c("dev", "stage"))
	m.auto(mine+"live kubernetes red prod.example.com login\nstage kubernetes red dev.example.com", "shell", "bash", "prod")
	m.printed("~ live: renamed from prod", "KUBEWARP_CLUSTER='live'")
	m.publish(head + c("prod", "live", "server: https://new.example.com") + c("dev", "stage") + c("lab", "lab"))
	m.auto(mine+"live kubernetes red new.example.com\nstage kubernetes red dev.example.com\nlab kubernetes red lab.example.com", "shell", "bash", "lab")
	m.printed("→ lab")
	m.auto(m.state(), "login", "live")

	// Names that move on wait for an explicit sync, in each command.
	m.publish(head + c("prod", "stage", "server: https://new.example.com") + c("dev", "live") + c("lab", "lab"))
	for _, args := range [][]string{{"list"}, {"shell", "bash", "live"}, {"login", "live"}} {
		m.auto(mine+"live kubernetes red new.example.com\nstage kubernetes red dev.example.com\nlab kubernetes red lab.example.com", args...)
		m.printed("! Example team not synced: ", "to apply it: kw sync")
	}
	m.sync(mine + "stage kubernetes red new.example.com\nlive kubernetes red dev.example.com\nlab kubernetes red lab.example.com")

	// notify and off.
	m.must([]string{"sync", "notify"})
	m.publish(head + c("prod", "stage", "server: https://new.example.com") + c("lab", "lab"))
	m.run("shell", "bash", "live", "--no-sync") // its first use since the server changed is noted
	before := m.snapshot()
	for _, args := range [][]string{{"list"}, {"shell", "bash", "live"}, {"login", "live"}} {
		m.run(args...)
		m.printed("1 change of Example team waiting; to apply: kw sync")
	}
	m.must([]string{"sync", "off"})
	m.run("list")
	m.silent("Example team")
	m.must([]string{"sync", "notify"})
	if after := m.snapshot(); after != before {
		t.Errorf("notify and off changed something:\n%s\nwas\n%s", after, before)
	}
	m.must([]string{"sync", "on"})
	m.auto(mine+"stage kubernetes red new.example.com\nlab kubernetes red lab.example.com", "list")

	// Bad answers: one line, nothing changes, the command goes on.
	for _, mode := range []string{"401", "404", "500", "http"} {
		m.mode(mode)
		before := m.snapshot()
		m.run("list")
		if strings.Count(m.out, "! Example team not synced: ") != 1 || !strings.Contains(m.out, "stage") || m.snapshot() != before {
			t.Errorf("%s:\n%s", mode, m.out)
		}
	}
	m.mode("")
	m.run("list")
	m.silent("Example team")
}

// A server that takes the connection and never answers.
func TestAutosyncHangs(t *testing.T) {
	t.Parallel()
	m := follow(t, c("prod", "prod"))
	m.up("prod")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := m.store.Update(func(cfg *config.Config) error {
		cfg.Sources[0].From = "https://" + l.Addr().String() + "/clusters.yaml"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Ctrl-C while a command waits for it.
	cmd := m.cmd("list")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	start := time.Now()
	_ = cmd.Process.Signal(os.Interrupt)
	_ = cmd.Wait()
	if code := cmd.ProcessState.ExitCode(); code != 130 || time.Since(start) > time.Second {
		t.Errorf("Ctrl-C: exit %d after %v", code, time.Since(start))
	}
	for _, limit := range []time.Duration{6 * time.Second, 2500 * time.Millisecond} { // the second knows
		start = time.Now()
		m.run("list")
		m.printed("! Example team not synced: ", "no complete answer within", "prod")
		took := time.Since(start)
		t.Logf("list with a hanging server: %v", took)
		if took > limit {
			t.Errorf("took %v", took)
		}
	}
	if err := m.store.Update(func(cfg *config.Config) error { cfg.Sources[0].From = m.url(srv.addr); return nil }); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"list", "--no-sync"}, {"list"}} {
		start = time.Now()
		m.must(args, "prod")
		t.Logf("%v with a server that answers: %v", args, time.Since(start))
	}
	if err := m.store.Update(func(cfg *config.Config) error { cfg.Sources[0].From = "https://" + l.Addr().String(); return nil }); err != nil {
		t.Fatal(err)
	}
	menu := m.menu("shell", "bash")
	menu.wait("syncing")
	start = time.Now()
	menu.keys("q")
	if code := menu.end(); code != 0 || time.Since(start) > time.Second {
		t.Errorf("menu: exit %d after %v", code, time.Since(start))
	}
}

// The menu in a terminal: the list changes in place, Enter takes the cluster under the
// cursor.
func TestAutosyncMenu(t *testing.T) {
	t.Parallel()
	m := follow(t, c("prod", "prod")+c("dev", "dev")+c("lab", "lab"))
	m.up("prod", "dev", "stage", "lab")
	m.login("dev")

	// The answer takes a while: the cursor is on dev, which gets another name meanwhile, and
	// the one above is gone.
	m.publish(head + c("dev", "stage") + c("lab", "lab") + strings.Repeat("# never in the list\n", 6000))
	m.mode("slow")
	menu := m.menu("shell", "bash")
	menu.wait("syncing")
	menu.wait("dev")
	menu.keys("\x1b[B\x1b[B")
	menu.wait("removed")
	menu.wait("stage")
	menu.keys("\r")
	if code := menu.end(); !strings.Contains(menu.stdout.String(), "KUBEWARP_CLUSTER='stage'") {
		t.Errorf("exit %d %q\n%s", code, menu.stdout.String(), menu.text())
	}
	m.mode("")
	m.check()
	if got := m.state(); got != mine+"stage kubernetes red dev.example.com login\nlab kubernetes red lab.example.com" {
		t.Errorf("clusters:\n%s", got)
	}

	// notify: one line, nothing changes.
	m.must([]string{"sync", "notify"})
	m.publish(head + c("dev", "dev") + c("lab", "lab"))
	before := m.snapshot()
	menu = m.menu("shell", "bash")
	menu.wait("1 change of Example team waiting; to apply: kw sync")
	menu.keys("q")
	if code := menu.end(); code != 0 || menu.stdout.Len() != 0 || m.snapshot() != before {
		t.Errorf("exit %d %q", code, menu.stdout.String())
	}
}

// screen is the program in a pseudo-terminal of its own.
type screen struct {
	t      *testing.T
	cmd    *exec.Cmd
	master *os.File
	stdout bytes.Buffer
	mu     sync.Mutex
	seen   bytes.Buffer
}

func (m *member) menu(args ...string) *screen {
	m.t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		m.t.Skipf("no pseudo-terminal: %v", err)
	}
	m.t.Cleanup(func() { _ = master.Close() })
	fd := int(master.Fd())
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	for _, err := range []error{err, unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0), unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: 30, Col: 110})} {
		if err != nil {
			m.t.Fatal(err)
		}
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		m.t.Fatal(err)
	}
	s := &screen{t: m.t, cmd: m.cmd(args...), master: master}
	s.cmd.Env = append(s.cmd.Env, "TERM=xterm-256color")
	s.cmd.Stdin, s.cmd.Stdout, s.cmd.Stderr = slave, &s.stdout, slave
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := s.cmd.Start(); err != nil {
		m.t.Fatal(err)
	}
	_ = slave.Close()
	timer := time.AfterFunc(30*time.Second, func() { _ = s.cmd.Process.Kill() })
	m.t.Cleanup(func() { timer.Stop() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			s.mu.Lock()
			s.seen.Write(buf[:n])
			s.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return s
}

func (s *screen) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return ansi.Strip(s.seen.String())
}

// wait waits until text was written. The terminal gets only what changes, so text must be
// new as a whole.
func (s *screen) wait(text string) {
	s.t.Helper()
	for end := time.Now().Add(15 * time.Second); !strings.Contains(s.text(), text); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			s.t.Fatalf("the menu does not show %q:\n%s", text, s.text())
		}
	}
}

func (s *screen) keys(k string) {
	s.t.Helper()
	if _, err := s.master.WriteString(k); err != nil {
		s.t.Fatal(err)
	}
}

func (s *screen) end() int {
	_ = s.cmd.Wait()
	if strings.Contains(s.text(), "panic") || strings.Contains(s.text(), secret) {
		s.t.Errorf("%s", s.text())
	}
	return s.cmd.ProcessState.ExitCode()
}
