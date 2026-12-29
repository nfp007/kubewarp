// SPDX-License-Identifier: GPL-3.0-or-later

// Package check finds out whether a cluster's login is valid, and logs in to OpenShift
// clusters through the browser. It calls the external `oc` and `kubectl` programs, so
// every authentication method they support (tokens, exec plugins) works unchanged.
//
// Every result is written to the status cache. A per-cluster file lock keeps parallel
// processes (menus, shells, MCP hooks) from checking or logging in to the same cluster at
// the same time.
package check

import (
	"bytes"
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
	"syscall"
	"time"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/diagnose"
	"github.com/nfp007/kubewarp/internal/flock"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/status"
	"github.com/nfp007/kubewarp/internal/tools"
)

// AuthRE matches client output that means "credentials rejected" or "no credentials": with
// none in the kubeconfig, kubectl asks for a user name, and servers name the anonymous user.
var AuthRE = regexp.MustCompile(`(?i)unauthorized|must be logged in|provide credentials|token.*(expired|invalid)|\b401\b|system:anonymous|please enter username`)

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

func (e *MissingToolError) Error() string { return clean.Line(e.Tool) + " not found in PATH" }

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
	return c.Paths.LockFile(kind, name)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return clean.Short(strings.TrimSpace(s), 200)
}

func (c *Checker) save(name string, e status.Entry) status.Entry {
	e.Checked, e.Detail = c.Now(), clean.Line(e.Detail)
	_ = status.Write(c.Paths.StatusDir(), name, e) // the cache is best effort
	return e
}

// Check runs the status check of cl and stores the result. When another process finishes
// a check of the same cluster while this one waits for the lock, its result is used.
func (c *Checker) Check(ctx context.Context, cl config.Cluster) (status.Entry, error) {
	e, _, err := c.check(ctx, cl, false)
	return e, err
}

// check is Check; output is all that the client printed. afterLogin: a check of another
// process counts only if it also started after this call. One that started before may have
// seen the time before the login.
func (c *Checker) check(ctx context.Context, cl config.Cluster, afterLogin bool) (e status.Entry, output string, err error) {
	info, err := kubeconfig.Read(c.Paths.KubeConfig(cl.Name))
	if err != nil {
		return c.save(cl.Name, status.Entry{State: status.Broken, Detail: firstLine(err.Error())}), "", nil
	}
	if c.NeedsConsent(cl, info) {
		e, err = c.checkProbe(ctx, cl, info, ProgramNotAllowed)
		return e, "", err
	}
	m, known := method(cl, info)
	if m.Self || info.Exec != "" && c.unused(cl) {
		e, err = c.checkProbe(ctx, cl, info, LoginNotChecked)
		return e, "", err
	}
	timeout, request := c.Timeout, "5s"
	if info.Exec != "" { // login programs take seconds of their own
		timeout, request = c.Timeout+9*time.Second, "14s"
	}
	bin, err := c.find(Tool(cl.Type))
	if err != nil {
		return status.Entry{}, "", err
	}
	if known {
		if err := c.findPrograms(m.Programs[:1]); err != nil { // the others are for the login
			return status.Entry{}, "", err
		}
	}
	start := c.Now()
	lctx, cancel := context.WithTimeout(ctx, 2*timeout)
	defer cancel()
	unlock, err := flock.Lock(lctx, c.lockFile("check", cl.Name))
	if err != nil {
		return status.Entry{}, "", fmt.Errorf("%s: %w", cl.Name, err)
	}
	defer unlock()
	if e, ok := status.Read(c.Paths.StatusDir(), cl.Name); ok && e.Checked.After(start) && e.Detail != LoginNotChecked && (!afterLogin || !e.Started.Before(start)) {
		return e, e.Detail, nil
	}
	// A sync may have changed the cluster while this waited. It marks a cluster as unused
	// before it changes the kubeconfig, so the mark is read after it.
	if now, err := kubeconfig.Read(c.Paths.KubeConfig(cl.Name)); err != nil || now.Server != info.Server || now.ProgramID() != info.ProgramID() {
		return status.Entry{}, "", errChanged
	}
	if info.Exec != "" && c.unused(cl) {
		e, err = c.checkProbe(ctx, cl, info, LoginNotChecked)
		return e, "", err
	}
	began := c.Now()
	save := func(e status.Entry) status.Entry {
		e.Started = began
		if now, err := kubeconfig.Read(c.Paths.KubeConfig(cl.Name)); err != nil || now.Server != info.Server || now.ProgramID() != info.ProgramID() {
			// A sync or the user has changed the file meanwhile: this is not its state.
			e.Checked, e.Detail = c.Now(), clean.Line(e.Detail)
			return e
		}
		return c.save(cl.Name, e)
	}

	args := []string{"get", "--raw", "/version", "--request-timeout=" + request}
	if cl.Type == config.TypeOpenShift {
		args = []string{"whoami", "--request-timeout=5s"}
	}
	cctx, ccancel := context.WithTimeout(ctx, timeout)
	defer ccancel()
	cmd := exec.CommandContext(cctx, bin, args...) //nolint:gosec // oc/kubectl found in PATH, fixed arguments
	cmd.Env = c.env(cl.Name)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	stopChildren(cmd, "")
	runErr := run(cmd)
	out := buf.Bytes()
	line := firstLine(string(out))
	switch {
	case runErr == nil && cl.Type == config.TypeOpenShift && line == "system:anonymous":
		// A server that lets anonymous users ask who they are: nobody is logged in.
		return save(status.Entry{State: status.Expired, Detail: "not logged in"}), string(out), nil
	case runErr == nil && (info.Insecure || len(cl.Trusted) > 0):
		if cl.Type != config.TypeOpenShift {
			line = ""
		}
		return save(status.Entry{State: okState(cl, info, ""), Detail: line}), string(out), nil
	case runErr == nil && known:
		// The server took the program's token; one it does not accept gets a 401.
		return save(status.Entry{State: status.Valid, Detail: "logged in with " + m.Provider}), string(out), nil
	case runErr == nil && cl.Type == config.TypeOpenShift:
		return save(status.Entry{State: status.Valid, Detail: line}), string(out), nil
	case runErr == nil:
		return save(status.Entry{State: status.Reachable}), string(out), nil
	case AuthRE.MatchString(string(out)):
		return save(status.Entry{State: status.Expired, Detail: line}), string(out), nil
	case TLSRE.MatchString(string(out)):
		// The server answered; the client rejected its certificate. No network diagnosis.
		return save(status.Entry{State: status.Untrusted, Detail: line}), string(out), nil
	}
	if known && strings.Contains(string(out), "getting credentials: ") && c.networkUp(ctx, info) {
		// The login program failed, and not for lack of a network. Programs kubewarp does not
		// know (such as tsh) keep the diagnosis below.
		return save(status.Entry{State: status.Expired, Detail: line}), string(out), nil
	}
	if ctx.Err() != nil {
		return status.Entry{}, "", ctx.Err()
	}
	if line == "" {
		line = runErr.Error()
	}
	if c.Diag != nil {
		line = c.Diag.Diagnose(ctx, info.Server, line)
	}
	return save(status.Entry{State: status.Unreachable, Detail: line}), string(out), nil
}

var errChanged = errors.New("its kubeconfig was changed during the check; try again")

// unused reports whether the user has not chosen cl since a list set its server or login,
// see config.Cluster.Unused. The config counts too: cl may be older than the last sync. One
// that cannot be read says nothing, so no login program is called.
func (c *Checker) unused(cl config.Cluster) bool {
	if cl.Unused {
		return true
	}
	cfg, _, err := config.Load(c.Paths.ConfigFile())
	if err != nil {
		return true
	}
	now, _ := cfg.Find(cl.Name)
	return now.Unused
}

// networkUp reports whether the network works: the probe address answers or, where that
// is blocked, the cluster itself does.
func (c *Checker) networkUp(ctx context.Context, info kubeconfig.Info) bool {
	if c.Diag == nil || c.Diag.Online(ctx) {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	return c.probe(ctx, info) == nil
}

// run is cmd.Run for programs that may leave a process of theirs, such as a browser they
// opened, holding their output: it is not waited for, and does not make them fail.
func run(cmd *exec.Cmd) error {
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) { // only returned if the program itself succeeded
		return nil
	}
	return err
}

// stopChildren makes a timeout or cancel of cmd also stop the programs it started itself
// whose name begins with prefix. For oc and kubectl that is the login program, which would
// otherwise go on and keep, say, the port of its browser login. What the login program
// started, such as a browser, is left alone.
func stopChildren(cmd *exec.Cmd, prefix string) {
	cmd.Cancel = func() error {
		kids := children(cmd.Process.Pid, prefix)
		err := cmd.Process.Kill()
		for _, pid := range kids {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
		return err
	}
}

// children returns the running processes that pid started and whose name has prefix.
func children(pid int, prefix string) []int {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-A", "-o", "pid=,ppid=,comm=").Output()
	if err != nil {
		return nil
	}
	var kids []int
	for line := range strings.Lines(string(out)) {
		var p, parent int
		var name string // macOS: with its path
		if n, _ := fmt.Sscan(line, &p, &parent, &name); n == 3 && parent == pid && p > 1 && strings.HasPrefix(filepath.Base(name), prefix) {
			kids = append(kids, p)
		}
	}
	return kids
}

// stopped says why a login that began at start was ended: the time limit or the user.
func stopped(ctx context.Context, start time.Time) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Sprintf("login timed out after %s", max(time.Since(start).Round(time.Second), time.Second))
	}
	return "login cancelled"
}

// waitLock is flock.Lock for a login that another process may be running for a long time:
// it says so if it has to wait.
func waitLock(ctx context.Context, path, name string, w io.Writer) (unlock func(), waited bool, err error) {
	said := make(chan struct{})
	timer := time.AfterFunc(waitNote, func() {
		defer close(said)
		fmt.Fprintf(orDiscard(w), "%s: another login is running; waiting for it (Ctrl-C to stop)\n", name)
	})
	unlock, waited, err = flock.LockWaited(ctx, path)
	if !timer.Stop() {
		<-said // w is free again
	}
	return unlock, waited, err
}

// waitNote is how long a login waits for another one before it says so.
const waitNote = time.Second

// IO connects the browser login to the user's terminal. A nil Stdin means there is no
// terminal: a login that needs input is not started, see Outcome.NeedsTerminal.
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
	// NeedsTerminal is set when the login needs the user's input (such as a device code)
	// and Stdin was nil; Message says so. Retry with a terminal.
	NeedsTerminal bool
}

// Login checks cl and, if it is not logged in, runs the login and checks again: oc login -w
// for OpenShift, for Kubernetes the one of the login program it knows (see MethodOf).
func (c *Checker) Login(ctx context.Context, cl config.Cluster, stdio IO) (Outcome, error) {
	return c.login(ctx, cl, nil, stdio)
}

// Seen is the result of a check that a login can start from.
type Seen struct {
	Entry  status.Entry
	output string
}

// Look is Check for a LoginSeen that follows at once.
func (c *Checker) Look(ctx context.Context, cl config.Cluster) (Seen, error) {
	e, output, err := c.check(ctx, cl, false)
	return Seen{e, output}, err
}

// LoginSeen is Login without the first check, which was made already. cl must not have
// changed since.
func (c *Checker) LoginSeen(ctx context.Context, cl config.Cluster, seen Seen, stdio IO) (Outcome, error) {
	return c.login(ctx, cl, &seen, stdio)
}

func (c *Checker) login(ctx context.Context, cl config.Cluster, seen *Seen, stdio IO) (Outcome, error) {
	start := time.Now()
	unlock, waited, err := waitLock(ctx, c.lockFile("login", cl.Name), cl.Name, stdio.Stderr)
	if err != nil {
		return Outcome{}, fmt.Errorf("%s: another login is running: %w", cl.Name, err)
	}
	defer unlock()

	var e status.Entry
	var output string
	if seen != nil && !waited {
		e, output = seen.Entry, seen.output
	} else if e, output, err = c.check(ctx, cl, waited); err != nil { // waited: another login has just ended
		return Outcome{}, err
	}
	info, _ := kubeconfig.Read(c.Paths.KubeConfig(cl.Name)) // unreadable: state broken
	if c.NeedsConsent(cl, info) {
		switch e.State {
		case status.Reachable, status.Trusted, status.Insecure:
			return Outcome{Code: CodeAuth, Entry: e, Message: ProgramNotAllowed}, nil
		}
	}
	m, _ := method(cl, info)
	switch e.State {
	case status.Reachable, status.Trusted, status.Insecure:
		if info.Exec != "" && c.unused(cl) {
			return Outcome{Code: CodeAuth, Entry: e, Message: LoginNotChecked}, nil
		}
		if m.Self {
			return c.loginKube(ctx, cl, info, m, e, output, stdio)
		}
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
	if m.CanLogin() {
		return c.loginKube(ctx, cl, info, m, e, output, stdio)
	}
	if cl.Type != config.TypeOpenShift {
		return Outcome{Code: CodeAuth, Entry: e, Message: "no valid login in its kubeconfig; add or renew it there (kubewarp cannot log in to this kind of cluster)"}, nil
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
	fmt.Fprintf(stdio.Stderr, "%s: not logged in or session expired, opening browser login (oc login -w)\n", cl.Name)
	cmd := exec.CommandContext(ctx, bin, "login", "-w") //nolint:gosec // oc found in PATH, fixed arguments
	cmd.Env = c.env(cl.Name)
	var tail tailBuffer
	// oc's stdout and stderr are copied by two goroutines into the same tail (and
	// often the same terminal writer): one lock for both.
	var mu sync.Mutex
	cmd.Stdin = stdio.Stdin
	cmd.Stdout = lockedWriter{&mu, io.MultiWriter(shown(stdio.Stdout), &tail)}
	cmd.Stderr = lockedWriter{&mu, io.MultiWriter(shown(stdio.Stderr), &tail)}
	if err := run(cmd); err != nil {
		if ctx.Err() != nil {
			return Outcome{Code: CodeAuth, Entry: e, Message: stopped(ctx, start)}, nil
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

	e, _, err = c.check(ctx, cl, true)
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

// shown is w for the output of another program: escape sequences other than colours are
// dropped, since part of it can come from a server.
func shown(w io.Writer) io.Writer { return &clean.Writer{W: orDiscard(w)} }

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
	return clean.Short(s, 200)
}

// IsMissingTool reports whether err is a MissingToolError and returns the tool.
func IsMissingTool(err error) (string, bool) {
	var m *MissingToolError
	if errors.As(err, &m) {
		return m.Tool, true
	}
	return "", false
}
