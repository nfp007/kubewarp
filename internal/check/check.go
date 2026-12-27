// Package check finds out whether a cluster's login is valid, and logs in to OpenShift
// clusters through the browser. It calls the external `oc` and `kubectl` programs, so
// every authentication method they support (tokens, exec plugins) works unchanged.
//
// Every result is written to the status cache. A per-cluster file lock keeps parallel
// processes (menus, shells, MCP hooks) from checking or logging in to the same cluster at
// the same time.
package check

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/diagnose"
	"github.com/nfp007/kubewarp/internal/flock"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/status"
	"github.com/nfp007/kubewarp/internal/tools"
)

// AuthRE matches client output that means "credentials rejected".
var AuthRE = regexp.MustCompile(`(?i)unauthorized|must be logged in|provide credentials|token.*(expired|invalid)|\b401\b`)

// CertRE matches oc output about a server certificate it does not trust. oc asks
// "Use insecure connections? (y/n)" only when its stdin is a terminal; otherwise it fails.
var CertRE = regexp.MustCompile(`(?i)x509|certificate|unknown authority`)

// TLSRE matches client output about a server certificate that failed verification
// (unknown CA, expired, wrong host). Narrower than CertRE: client-certificate and
// exec-plugin errors stay with the network diagnosis.
var TLSRE = regexp.MustCompile(`(?i)x509:|failed to verify certificate|unknown authority`)

// TTL is how long a valid or reachable result is trusted. Other states are always stale.
const TTL = 60 * time.Second

// Stale reports whether a cached entry needs a new check.
func Stale(e status.Entry, ok bool, now time.Time) bool {
	if !ok {
		return true
	}
	switch e.State {
	case status.Valid, status.Reachable, status.Trusted, status.Insecure:
		return now.Sub(e.Checked) > TTL
	}
	return true
}

// MissingToolError means oc or kubectl is not installed.
type MissingToolError struct{ Tool string }

func (e *MissingToolError) Error() string { return e.Tool + " not found in PATH" }

// Exit codes of Login (ADR 0001).
const (
	CodeOK          = 0
	CodeAuth        = 1
	CodeUnreachable = 2
)

// Checker runs checks and logins.
type Checker struct {
	Paths   paths.Paths
	Environ []string // environment for child processes; KUBECONFIG is replaced per cluster
	Diag    *diagnose.Diagnoser
	Now     func() time.Time
	Timeout time.Duration // per check
	// SystemRoots replaces the system's CAs when checking server certificates (tests);
	// nil means the system's.
	SystemRoots *x509.CertPool
}

// New returns a Checker. environ is the process environment (os.Environ()).
func New(p paths.Paths, environ []string, diag *diagnose.Diagnoser) *Checker {
	return &Checker{Paths: p, Environ: environ, Diag: diag, Now: time.Now, Timeout: 6 * time.Second}
}

func (c *Checker) env(name string) []string {
	out := make([]string, 0, len(c.Environ)+1)
	for _, kv := range c.Environ {
		if !strings.HasPrefix(kv, "KUBECONFIG=") {
			out = append(out, kv)
		}
	}
	return append(out, "KUBECONFIG="+c.Paths.KubeConfig(name))
}

func (c *Checker) pathEnv() string {
	for _, kv := range c.Environ {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			return v
		}
	}
	return ""
}

// Tool returns the program used for clusters of type t.
func Tool(t string) string {
	if t == config.TypeOpenShift {
		return tools.OC
	}
	return tools.Kubectl
}

func (c *Checker) find(tool string) (string, error) {
	if p, ok := tools.LookPath(tool, c.pathEnv()); ok {
		return p, nil
	}
	return "", &MissingToolError{Tool: tool}
}

func (c *Checker) lockFile(kind, name string) string {
	return filepath.Join(c.Paths.StatusDir(), ".lock."+kind+"."+name)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func (c *Checker) save(name string, e status.Entry) status.Entry {
	e.Checked = c.Now()
	_ = status.Write(c.Paths.StatusDir(), name, e) // the cache is best effort
	return e
}

// Check runs the status check of cl and stores the result. When another process finishes
// a check of the same cluster while this one waits for the lock, its result is used.
func (c *Checker) Check(ctx context.Context, cl config.Cluster) (status.Entry, error) {
	info, err := kubeconfig.Read(c.Paths.KubeConfig(cl.Name))
	if err != nil {
		return c.save(cl.Name, status.Entry{State: status.Broken, Detail: firstLine(err.Error())}), nil
	}
	bin, err := c.find(Tool(cl.Type))
	if err != nil {
		return status.Entry{}, err
	}
	start := c.Now()
	lctx, cancel := context.WithTimeout(ctx, 2*c.Timeout)
	defer cancel()
	unlock, err := flock.Lock(lctx, c.lockFile("check", cl.Name))
	if err != nil {
		return status.Entry{}, fmt.Errorf("%s: %w", cl.Name, err)
	}
	defer unlock()
	if e, ok := status.Read(c.Paths.StatusDir(), cl.Name); ok && e.Checked.After(start) {
		return e, nil
	}

	args := []string{"get", "--raw", "/version", "--request-timeout=5s"}
	if cl.Type == config.TypeOpenShift {
		args = []string{"whoami", "--request-timeout=5s"}
	}
	cctx, ccancel := context.WithTimeout(ctx, c.Timeout)
	defer ccancel()
	cmd := exec.CommandContext(cctx, bin, args...) //nolint:gosec // oc/kubectl found in PATH, fixed arguments
	cmd.Env = c.env(cl.Name)
	out, runErr := cmd.CombinedOutput()
	line := firstLine(string(out))
	switch {
	case runErr == nil && (info.Insecure || len(cl.Trusted) > 0):
		if cl.Type != config.TypeOpenShift {
			line = ""
		}
		state := status.Trusted
		if info.Insecure {
			state = status.Insecure
		}
		return c.save(cl.Name, status.Entry{State: state, Detail: line}), nil
	case runErr == nil && cl.Type == config.TypeOpenShift:
		return c.save(cl.Name, status.Entry{State: status.Valid, Detail: line}), nil
	case runErr == nil:
		return c.save(cl.Name, status.Entry{State: status.Reachable}), nil
	case AuthRE.MatchString(string(out)):
		return c.save(cl.Name, status.Entry{State: status.Expired, Detail: line}), nil
	case TLSRE.MatchString(string(out)):
		// The server answered; the client rejected its certificate. No network diagnosis.
		return c.save(cl.Name, status.Entry{State: status.Untrusted, Detail: line}), nil
	}
	if ctx.Err() != nil {
		return status.Entry{}, ctx.Err()
	}
	if line == "" {
		line = runErr.Error()
	}
	if c.Diag != nil {
		line = c.Diag.Diagnose(ctx, info.Server, line)
	}
	return c.save(cl.Name, status.Entry{State: status.Unreachable, Detail: line}), nil
}

// IO connects the browser login to the user's terminal. A nil Stdin means there is no
// terminal: oc cannot ask questions, and Outcome.NeedsTerminal reports when it wanted to.
type IO struct {
	Stdin  io.Reader
	Stdout io.Writer // oc's output; the kw wrapper passes stderr here
	Stderr io.Writer
}

// Outcome is the result of Login.
type Outcome struct {
	Code    int
	Entry   status.Entry
	Message string
	// NeedsTerminal is set when oc login failed because it had to ask about the server
	// certificate and Stdin was nil. Retry with a terminal to let the user answer.
	NeedsTerminal bool
}

// Login checks cl and, for an OpenShift cluster with rejected credentials, runs the
// browser login (oc login -w) and checks again. It never logs in to anything else.
func (c *Checker) Login(ctx context.Context, cl config.Cluster, stdio IO) (Outcome, error) {
	unlock, err := flock.Lock(ctx, c.lockFile("login", cl.Name))
	if err != nil {
		return Outcome{}, fmt.Errorf("%s: another login is running: %w", cl.Name, err)
	}
	defer unlock()

	e, err := c.Check(ctx, cl)
	if err != nil {
		return Outcome{}, err
	}
	switch e.State {
	case status.Valid:
		return Outcome{Code: CodeOK, Entry: e, Message: e.Detail}, nil
	case status.Reachable:
		return Outcome{Code: CodeOK, Entry: e, Message: "reachable"}, nil
	case status.Trusted, status.Insecure:
		return Outcome{Code: CodeOK, Entry: e, Message: trustedMessage(e)}, nil
	case status.Unreachable:
		return Outcome{Code: CodeUnreachable, Entry: e, Message: e.Detail}, nil
	case status.Untrusted:
		// Never log in: oc would offer to switch certificate checks off.
		return Outcome{Code: CodeUnreachable, Entry: e, Message: untrustedMessage(e)}, nil
	case status.Broken:
		return Outcome{Code: CodeAuth, Entry: e, Message: "kubeconfig unreadable: " + e.Detail}, nil
	}
	if cl.Type != config.TypeOpenShift {
		return Outcome{Code: CodeAuth, Entry: e, Message: "credentials rejected; renew them (kubewarp logs in to OpenShift only)"}, nil
	}
	if c.Diag != nil && !c.Diag.Online(ctx) {
		e = c.save(cl.Name, status.Entry{State: status.Expired, Detail: "network down; login postponed"})
		return Outcome{Code: CodeUnreachable, Entry: e, Message: fmt.Sprintf("network down (%s unreachable)", c.Diag.ProbeURL)}, nil
	}

	bin, err := c.find(tools.OC)
	if err != nil {
		return Outcome{}, err
	}
	// oc login -w checks the API and the OAuth server against the kubeconfig's CA list.
	// If either is not trusted, the browser login would end in an x509 error after the
	// user has logged in: ask about the certificates first.
	if p, ok := c.untrustedPeer(ctx, cl); ok {
		e = c.save(cl.Name, status.Entry{State: status.Untrusted, Detail: p.Role + " " + p.URL + ": certificate not trusted"})
		return Outcome{Code: CodeUnreachable, Entry: e, Message: untrustedMessage(e)}, nil
	}
	fmt.Fprintf(stdio.Stderr, "%s: session expired, opening browser login (oc login -w)\n", cl.Name)
	cmd := exec.CommandContext(ctx, bin, "login", "-w") //nolint:gosec // oc found in PATH, fixed arguments
	cmd.Env = c.env(cl.Name)
	var tail tailBuffer
	// oc's stdout and stderr are copied by two goroutines into the same tail (and
	// often the same terminal writer): one lock for both.
	var mu sync.Mutex
	cmd.Stdin = stdio.Stdin
	cmd.Stdout = lockedWriter{&mu, io.MultiWriter(orDiscard(stdio.Stdout), &tail)}
	cmd.Stderr = lockedWriter{&mu, io.MultiWriter(orDiscard(stdio.Stderr), &tail)}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return Outcome{Code: CodeAuth, Entry: e, Message: "login cancelled"}, nil
		}
		out := tail.String()
		if TLSRE.MatchString(out) {
			// The API server is trusted (the check passed), so this is another server
			// oc talks to, usually the OAuth server: the cluster is untrusted until the
			// user decides about its certificates.
			e = c.save(cl.Name, status.Entry{State: status.Untrusted, Detail: "oc login: " + certLine(out)})
			return Outcome{Code: CodeUnreachable, Entry: e, Message: untrustedMessage(e)}, nil
		}
		msg := "oc login -w failed: " + err.Error()
		if l := lastLine(out); l != "" {
			msg += ": " + l
		}
		return Outcome{Code: CodeAuth, Entry: e, Message: msg}, nil
	}

	e, err = c.Check(ctx, cl)
	if err != nil {
		return Outcome{}, err
	}
	switch e.State {
	case status.Valid:
		return Outcome{Code: CodeOK, Entry: e, Message: e.Detail}, nil
	case status.Trusted, status.Insecure:
		return Outcome{Code: CodeOK, Entry: e, Message: trustedMessage(e)}, nil
	case status.Unreachable:
		return Outcome{Code: CodeUnreachable, Entry: e, Message: e.Detail}, nil
	case status.Untrusted:
		return Outcome{Code: CodeUnreachable, Entry: e, Message: untrustedMessage(e)}, nil
	}
	return Outcome{Code: CodeAuth, Entry: e, Message: "still not authenticated after login: " + e.Detail}, nil
}

// certLine is the last line of out about a certificate.
func certLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if TLSRE.MatchString(lines[i]) {
			return firstLine(lines[i])
		}
	}
	return lastLine(out)
}

func trustedMessage(e status.Entry) string {
	note := " (accepted certificates)"
	if e.State == status.Insecure {
		note = " (certificate checks off)"
	}
	if e.Detail == "" {
		return "reachable" + note
	}
	return e.Detail + note
}

func untrustedMessage(e status.Entry) string {
	return "server certificate not trusted: " + e.Detail
}

// LoginNew runs the browser login (oc login -w <url>) for a new OpenShift cluster; oc
// writes its kubeconfig (config.<name>). stdio should be the terminal, so oc can ask
// about an untrusted certificate. kubewarp never skips TLS verification itself.
func (c *Checker) LoginNew(ctx context.Context, name, url string, stdio IO) error {
	bin, err := c.find(tools.OC)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, bin, "login", "-w", url) //nolint:gosec // oc found in PATH, URL typed by the user
	cmd.Env = c.env(name)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdio.Stdin, orDiscard(stdio.Stdout), orDiscard(stdio.Stderr)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("oc login -w failed: %w", err)
	}
	return nil
}

// lockedWriter serialises writes that share mu.
type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func orDiscard(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	return w
}

// tailBuffer keeps the last 4 KiB written to it.
type tailBuffer struct{ b []byte }

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if n := len(t.b) - 4096; n > 0 {
		t.b = t.b[n:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string { return string(t.b) }

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// IsMissingTool reports whether err is a MissingToolError and returns the tool.
func IsMissingTool(err error) (string, bool) {
	var m *MissingToolError
	if errors.As(err, &m) {
		return m.Tool, true
	}
	return "", false
}
