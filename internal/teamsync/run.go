// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/tools"
)

// program is a call of git or aws. No shell is involved.
type program struct {
	name string
	what string // what needs it, for the message if it is missing
	args []string
	env  []string // added to that of Access
	dir  string
	max  int       // the most it may print
	tty  io.Writer // set: it may use the terminal, and its messages are shown there too
}

var errTooMuch = errors.New("too large for a cluster list")

// getenv returns the value of key in env, the last one if there are several, "" if none.
func getenv(env []string, key string) string {
	for _, kv := range slices.Backward(env) {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

// run returns what the program prints. If ctx ends, it is killed with all its children.
func (a Access) run(ctx context.Context, p program) ([]byte, error) {
	bin, ok := tools.LookPath(p.name, getenv(a.Environ, "PATH"))
	if !ok {
		return nil, errors.New(tools.Missing(p.name, p.what))
	}
	cmd := exec.CommandContext(ctx, bin, p.args...) //nolint:gosec // git or aws from PATH; arguments are checked
	cmd.Env = append(slices.Clone(a.Environ), p.env...)
	cmd.Dir = p.dir
	out, msg := &capped{max: p.max}, &capped{max: 64 << 10, drop: true}
	cmd.Stdout, cmd.Stderr = out, msg
	// A program that stays in the background (ssh with ControlPersist) can hold the pipes.
	cmd.WaitDelay = time.Second
	if p.tty != nil {
		// In the terminal's own process group, or it could not read the answers. Ctrl-C
		// reaches the children by itself.
		cmd.Stderr = io.MultiWriter(msg, &clean.Writer{W: p.tty}) // part of it comes from the server
	} else {
		// A session of its own: no terminal to ask in, and one group to kill.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	}
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState.Success() {
		err = nil
	}
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case out.over:
		return nil, errTooMuch
	case err != nil:
		var exit *exec.ExitError
		if line := reason(msg.String()); errors.As(err, &exit) && line != "" {
			return nil, programError{p.name + ": " + line, msg.String()}
		}
		return nil, errors.New(p.name + ": " + clean.Short(err.Error(), 200))
	}
	return out.Bytes(), nil
}

// programError is the failure of a program: its reason and all it said.
type programError struct{ line, all string }

func (e programError) Error() string { return e.line }

// capped keeps up to max bytes. What is more ends the program, or is dropped.
type capped struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	max  int
	drop bool
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := c.max - c.buf.Len(); len(p) > room {
		c.buf.Write(p[:room])
		if c.over = true; !c.drop {
			return room, errTooMuch
		}
		return len(p), nil
	}
	return c.buf.Write(p)
}

func (c *capped) Bytes() []byte  { c.mu.Lock(); defer c.mu.Unlock(); return bytes.Clone(c.buf.Bytes()) }
func (c *capped) String() string { return string(c.Bytes()) }

var (
	prefixRE = regexp.MustCompile(`^(?i:(fatal|error|remote|upload failed|fatal error|usage): *)+`)
	// noiseRE matches lines that say nothing about the reason.
	noiseRE = regexp.MustCompile(`(?i)^(warning|hint|debug\d?|note):|^@+|could not read from remote repository|make sure you have the correct access rights|^and the repository exists|^\*\* `)
	// firstRE matches the lines that say it best.
	firstRE = regexp.MustCompile(`(?i)permission denied|host key|identification has changed|could not resolve|timed out|refused`)
)

// reason returns the line of a program's messages that says best why it failed.
func reason(text string) string {
	best := ""
	for line := range strings.Lines(strings.ReplaceAll(text, "\r", "\n")) {
		line = strings.TrimSpace(line)
		if noise := noiseRE.MatchString(line) && !firstRE.MatchString(line); noise && best != "" || line == "" {
			continue
		} else if firstRE.MatchString(line) {
			best = line
			break
		} else if best == "" || noiseRE.MatchString(best) && !noise {
			best = line
		}
	}
	return clean.Short(prefixRE.ReplaceAllString(best, ""), 300)
}
