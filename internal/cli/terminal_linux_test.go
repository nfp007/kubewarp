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
