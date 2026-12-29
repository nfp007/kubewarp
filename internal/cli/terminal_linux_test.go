// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/nfp007/kubewarp/internal/testutil"
)

// openPTY returns both ends of a new pseudo-terminal.
func openPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: 30, Col: 100}); err != nil {
		t.Fatal(err)
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	return master, slave
}

// TestMenuInTerminal runs the program itself in a terminal: search, paste a name, switch.
func TestMenuInTerminal(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "kubewarp")
	if out, err := exec.Command("go", "build", "-o", exe, "../../cmd/kubewarp").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	f := newFixture(t)
	f.run("import")
	for _, n := range []string{"dev", "prod"} {
		testutil.SetState(t, f.state, n, "valid")
	}
	master, slave := openPTY(t)
	cmd := exec.Command(exe, "shell", "bash")
	cmd.Env = append(f.h.Environ(), "TERM=xterm-256color")
	var stdout bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, &stdout, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = slave.Close()
	timer := time.AfterFunc(20*time.Second, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()

	var mu sync.Mutex
	var screen bytes.Buffer
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			mu.Lock()
			screen.Write(buf[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	shown := func() string {
		mu.Lock()
		defer mu.Unlock()
		return screen.String()
	}
	for end := time.Now().Add(10 * time.Second); !strings.Contains(shown(), "prod") && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	for _, keys := range []string{"/", "\x1b[200~prod\n\x1b[201~", "\r", "\r"} {
		if _, err := master.WriteString(keys); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := cmd.Wait(); err != nil || !strings.Contains(stdout.String(), "KUBEWARP_CLUSTER='prod'") {
		t.Errorf("%v, stdout %q, screen:\n%q", err, stdout.String(), shown())
	}
}

// TestGitAsksInTerminal: git may use the terminal only when it cannot do without, and then
// it can really read the answer. A git in another process group would be stopped.
func TestGitAsksInTerminal(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	exe := filepath.Join(t.TempDir(), "kubewarp")
	if out, err := exec.Command("go", "build", "-o", exe, "../../cmd/kubewarp").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	f := newFixture(t)
	f.h.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	f.h.Write(t, "repo/clusters.yaml", teamList2)
	for _, args := range [][]string{{"init", "--quiet"}, {"add", "."}, {"-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "--quiet", "--message=x"}} {
		cmd := exec.Command(git, append([]string{"-C", filepath.Join(f.h.Dir, "repo")}, args...)...)
		cmd.Env = append(f.h.Environ(), "PATH=/usr/bin:/bin")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	log := filepath.Join(f.h.Dir, "log")
	script := `#!/bin/sh
case " $* " in *" ls-remote "*)
  if [ "$GIT_TERMINAL_PROMPT" = 0 ]; then
    if (: </dev/tty) 2>/dev/null; then echo "quiet git has a terminal" >>'` + log + `'; fi
    echo "fatal: could not read Password: terminal prompts disabled" >&2
    exit 128
  fi
  printf 'Password: ' >/dev/tty
  read -r answer </dev/tty
  echo "answer $answer" >>'` + log + `' ;;
esac
exec '` + git + `' -c 'url.file://` + filepath.Join(f.h.Dir, "repo") + `.insteadOf=https://git.example.com/x.git' "$@"
`
	if err := os.WriteFile(filepath.Join(f.h.Getenv("PATH"), "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	master, slave := openPTY(t)
	cmd := exec.Command(exe, "shell", "bash", "sync", "add", "--yes", "https://git.example.com/x.git")
	cmd.Env = append(f.h.Environ(), "TERM=xterm-256color")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = slave.Close()
	timer := time.AfterFunc(20*time.Second, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()
	var screen bytes.Buffer
	buf := make([]byte, 4096)
	for sent := false; ; {
		n, err := master.Read(buf)
		if screen.Write(buf[:n]); !sent && strings.Contains(screen.String(), "Password: ") {
			sent = true
			_, _ = master.WriteString("pass\n")
		}
		if err != nil {
			break
		}
	}
	err = cmd.Wait()
	said, _ := os.ReadFile(log)
	if err != nil || string(said) != "answer pass\n" || !strings.Contains(screen.String(), "https://git.example.com/x.git needs a login:") || !strings.Contains(screen.String(), "you follow Example team") {
		t.Errorf("%v, log %q, screen:\n%s", err, said, screen.String())
	}
}
