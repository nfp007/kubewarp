package check

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/flock"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/status"
	"github.com/nfp007/kubewarp/internal/tools"
)

// LoginNotChecked is the detail of a cluster that answers, but whose login program would
// open a browser: whether the login is valid shows only when the user switches to it.
const LoginNotChecked = "login is checked when you switch to it"

// method returns the login method of a Kubernetes cluster.
func method(cl config.Cluster, info kubeconfig.Info) (Method, bool) {
	if cl.Type == config.TypeOpenShift {
		return Method{}, false
	}
	return MethodOf(info)
}

// findPrograms reports the first program of m that is not installed.
func (c *Checker) findPrograms(m Method) error {
	for _, p := range m.Programs {
		if _, ok := tools.Find(p, c.pathEnv(), c.Paths.KubeDir); !ok {
			return &MissingToolError{Tool: p}
		}
	}
	return nil
}

// probe asks the API server for its version without credentials and without kubectl, which
// would call the login program. Any HTTP answer means reachable. It returns what failed
// in the words of the clients, so TLSRE matches a certificate that is not trusted.
func (c *Checker) probe(ctx context.Context, info kubeconfig.Info) error {
	conf := &tls.Config{
		MinVersion: tls.VersionTLS12, ServerName: info.TLSServerName, RootCAs: c.SystemRoots,
		InsecureSkipVerify: info.Insecure, //nolint:gosec // the user's own kubeconfig says so
	}
	ca := info.CAData
	if len(ca) == 0 && info.CAFile != "" {
		file := info.CAFile
		if !filepath.IsAbs(file) {
			file = filepath.Join(c.Paths.KubeDir, file)
		}
		data, err := os.ReadFile(file) //nolint:gosec // named by the user's kubeconfig
		if err != nil {
			return err
		}
		ca = data
	}
	if len(ca) > 0 {
		conf.RootCAs = x509.NewCertPool()
		if !conf.RootCAs.AppendCertsFromPEM(ca) {
			return errors.New("the kubeconfig's certificate authority has no certificates")
		}
	}
	tr := &http.Transport{TLSClientConfig: conf, Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true}
	if info.ProxyURL != "" {
		u, err := url.Parse(info.ProxyURL)
		if err != nil {
			return errors.New("invalid proxy-url")
		}
		tr.Proxy = http.ProxyURL(u)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(info.Server, "/")+"/version", nil)
	if err != nil {
		return err
	}
	cl := http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cl.Do(req)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// checkSelf is the background check of a cluster whose program logs in by itself.
func (c *Checker) checkSelf(ctx context.Context, cl config.Cluster, info kubeconfig.Info) (status.Entry, error) {
	pctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	err := c.probe(pctx, info)
	switch {
	case err == nil:
		return c.save(cl.Name, status.Entry{State: okState(cl, info, status.Reachable), Detail: LoginNotChecked}), nil
	case ctx.Err() != nil:
		return status.Entry{}, ctx.Err()
	case TLSRE.MatchString(err.Error()):
		return c.save(cl.Name, status.Entry{State: status.Untrusted, Detail: firstLine(err.Error())}), nil
	}
	line := firstLine(err.Error())
	if c.Diag != nil {
		line = c.Diag.Diagnose(ctx, info.Server, line)
	}
	return c.save(cl.Name, status.Entry{State: status.Unreachable, Detail: line}), nil
}

// okState is the state of a cluster that answered: normal, unless the user accepted its
// certificates or certificate checks are off.
func okState(cl config.Cluster, info kubeconfig.Info, normal string) string {
	switch {
	case info.Insecure:
		return status.Insecure
	case len(cl.Trusted) > 0:
		return status.Trusted
	}
	return normal
}

// loginKube logs in to a Kubernetes cluster with the method m. e and out are the entry
// and the full output of the check before.
func (c *Checker) loginKube(ctx context.Context, cl config.Cluster, info kubeconfig.Info, m Method, e status.Entry, out string, stdio IO) (Outcome, error) {
	if m.Terminal && stdio.Stdin == nil {
		return Outcome{Code: CodeAuth, Entry: e, Message: m.Provider + " login needs a terminal", NeedsTerminal: true}, nil
	}
	if m.Self {
		// kubectl calls the program, which logs in if it has to.
		bin, err := c.find(tools.Kubectl)
		if err != nil {
			return Outcome{}, err
		}
		if err := c.findPrograms(m); err != nil {
			return Outcome{}, err
		}
		fmt.Fprintf(orDiscard(stdio.Stderr), "%s: checking the %s login; a browser may open\n", cl.Name, m.Provider)
		text, err := c.attached(ctx, cl.Name, nil, stdio, true, bin, "get", "--raw", "/version")
		if ctx.Err() != nil {
			return Outcome{Code: CodeAuth, Entry: e, Message: "login cancelled"}, nil
		}
		if err != nil {
			e = c.save(cl.Name, status.Entry{State: status.Expired, Detail: orText(lastLine(text), err.Error())})
			return Outcome{Code: CodeAuth, Entry: e, Message: m.Provider + " login failed: " + e.Detail}, nil
		}
		e = c.save(cl.Name, status.Entry{State: okState(cl, info, status.Valid), Detail: "logged in with " + m.Provider})
		return Outcome{Code: CodeOK, Entry: e, Message: e.Detail}, nil
	}

	command := m.Command
	if m.Provider == "AWS" {
		if command = awsLogin(command, out); command == nil {
			return Outcome{Code: CodeAuth, Entry: e, Message: "AWS credentials rejected, and no aws login renews them (access keys, or no access to this cluster): " + e.Detail}, nil
		}
	}
	bin, ok := tools.Find(command[0], c.pathEnv(), c.Paths.KubeDir)
	if !ok {
		return Outcome{}, &MissingToolError{Tool: command[0]}
	}
	text := strings.Join(command, " ")
	// Clusters often share one login: let the first one do it.
	h := fnv.New64a()
	_, _ = io.WriteString(h, strings.Join(append(command, m.Env...), "\x00"))
	start := time.Now()
	unlock, err := flock.Lock(ctx, c.lockFile("login-command", fmt.Sprintf("%x", h.Sum64())))
	if err != nil {
		return Outcome{}, fmt.Errorf("%s: another login is running: %w", cl.Name, err)
	}
	defer unlock()
	waited := time.Since(start) > 300*time.Millisecond
	if waited {
		if e, _, err = c.check(ctx, cl); err != nil {
			return Outcome{}, err
		}
	}
	if !waited || e.State == status.Expired {
		fmt.Fprintf(orDiscard(stdio.Stderr), "%s: not logged in or session expired, running %s\n", cl.Name, text)
		tail, err := c.attached(ctx, cl.Name, m.Env, stdio, false, bin, command[1:]...)
		if ctx.Err() != nil {
			return Outcome{Code: CodeAuth, Entry: e, Message: "login cancelled"}, nil
		}
		if err != nil {
			return Outcome{Code: CodeAuth, Entry: e, Message: text + " failed: " + orText(lastLine(tail), err.Error())}, nil
		}
		if e, _, err = c.check(ctx, cl); err != nil {
			return Outcome{}, err
		}
	}
	switch e.State {
	case status.Valid, status.Trusted, status.Insecure:
		return Outcome{Code: CodeOK, Entry: e, Message: e.Detail}, nil
	case status.Untrusted:
		return Outcome{Code: CodeUnreachable, Entry: e, Message: untrustedMessage(e)}, nil
	case status.Unreachable:
		return Outcome{Code: CodeUnreachable, Entry: e, Message: e.Detail}, nil
	}
	return Outcome{Code: CodeAuth, Entry: e, Message: "still not logged in after " + text + ": " + e.Detail}, nil
}

func orText(s, other string) string {
	if s == "" {
		return other
	}
	return s
}

// attached runs a program that talks to the user and returns the end of its output.
// quiet: its stdout is data and not shown.
func (c *Checker) attached(ctx context.Context, name string, env []string, stdio IO, quiet bool, bin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, args...) //nolint:gosec // a login program found in PATH, see MethodOf
	cmd.Env = append(c.env(name), env...)
	cmd.WaitDelay = time.Second
	var tail tailBuffer
	var mu sync.Mutex
	cmd.Stdin = stdio.Stdin
	if !quiet {
		cmd.Stdout = lockedWriter{&mu, io.MultiWriter(orDiscard(stdio.Stdout), &tail)}
	}
	cmd.Stderr = lockedWriter{&mu, io.MultiWriter(orDiscard(stdio.Stderr), &tail)}
	err := cmd.Run()
	return tail.String(), err
}
