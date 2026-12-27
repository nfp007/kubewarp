package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nfp007/kubewarp/internal/check"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/manage"
	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/status"
)

// applyCert carries out action for cl with the certificates the user was shown and
// records the result in the config. It returns the cluster as now configured.
func applyCert(ctx context.Context, store manage.Store, chk *check.Checker, cl config.Cluster, cert check.Cert, action string) (config.Cluster, error) {
	if !slices.Contains(cert.Actions, action) {
		return cl, fmt.Errorf("%s: %q is not possible for these certificates", cl.Name, action)
	}
	next := cl
	var undo func()
	switch action {
	case check.ActionTrust:
		fps, err := chk.Trust(ctx, cl, cert)
		if err != nil {
			return cl, err
		}
		next.Trusted, next.Insecure = fps, false
		undo = func() { _ = chk.Untrust(ctx, next) }
	case check.ActionInsecure:
		if err := chk.Insecure(ctx, cl, cert); err != nil {
			return cl, err
		}
		next.Trusted, next.Insecure = nil, true
		undo = func() { _ = chk.Secure(ctx, next) }
	case check.ActionRemove:
		if err := chk.Untrust(ctx, cl); err != nil {
			return cl, err
		}
		next.Trusted = nil
	case check.ActionSecure:
		if err := chk.Secure(ctx, cl); err != nil {
			return cl, err
		}
		next.Insecure = false
	}
	if err := store.SetCertState(cl.Name, next.Trusted, next.Insecure); err != nil {
		if undo != nil {
			undo()
		}
		return cl, err
	}
	// The cached state (trusted, insecure, …) describes the old settings and would be
	// shown, and trusted, for up to a minute: the next switch checks again.
	_ = status.Remove(chk.Paths.StatusDir(), cl.Name)
	return next, nil
}

// actionDone is the line printed after action.
func actionDone(name, action string) string {
	switch action {
	case check.ActionTrust:
		return name + ": certificates accepted (added to the kubeconfig)"
	case check.ActionInsecure:
		return name + ": certificate checks switched off (insecure-skip-tls-verify)"
	case check.ActionRemove:
		return name + ": accepted certificates removed"
	}
	return name + ": certificate checks switched on again"
}

// resolveCert shows the certificates of a cluster on the terminal and asks what to do.
// It returns the cluster as now configured and whether it changed. quiet: print nothing
// when nothing can be done (a cluster with certificate checks off, checked on every
// switch).
func resolveCert(ctx context.Context, env Env, store manage.Store, chk *check.Checker, cl config.Cluster, quiet bool) (config.Cluster, bool) {
	w := env.Stderr
	cert := chk.Certificate(ctx, cl)
	if len(cert.Actions) == 0 && quiet {
		return cl, false
	}
	for _, l := range cert.Describe() {
		fmt.Fprintln(w, "  "+l)
	}
	if len(cert.Actions) == 0 {
		fmt.Fprintln(w, "  "+cert.Problem)
		return cl, false
	}
	if cert.Problem != "" {
		fmt.Fprintln(w, "  "+cert.Problem)
	}
	action := ""
	switch {
	case slices.Equal(cert.Actions, []string{check.ActionTrust, check.ActionInsecure}):
		switch askChoice(env.Stdin, w, "What now? [t] trust these certificates  [i] allow insecure connections (no certificate check)  [n] nothing:") {
		case "t":
			action = check.ActionTrust
		case "i":
			action = check.ActionInsecure
		}
	case cert.Actions[0] == check.ActionTrust:
		if askLine(env.Stdin, w, fmt.Sprintf("Trust these certificates for %s?", cl.Name), false) {
			action = check.ActionTrust
		}
	case cert.Actions[0] == check.ActionInsecure:
		if askLine(env.Stdin, w, fmt.Sprintf("Allow insecure connections (no certificate check) for %s?", cl.Name), false) {
			action = check.ActionInsecure
		}
	case cert.Actions[0] == check.ActionRemove:
		if askLine(env.Stdin, w, fmt.Sprintf("%s: the system trusts the servers now. Remove the certificates you accepted earlier?", cl.Name), true) {
			action = check.ActionRemove
		}
	case cert.Actions[0] == check.ActionSecure:
		if askLine(env.Stdin, w, fmt.Sprintf("%s: the system trusts the servers now. Switch certificate checks on again?", cl.Name), true) {
			action = check.ActionSecure
		}
	}
	if action == "" {
		return cl, false
	}
	next, err := applyCert(ctx, store, chk, cl, cert, action)
	if err != nil {
		fmt.Fprintln(w, "kubewarp:", err)
		return cl, false
	}
	fmt.Fprintln(w, actionDone(cl.Name, action))
	return next, true
}

// readAnswer reads one line one byte at a time, so nothing after it is consumed (oc may
// read the terminal next).
func readAnswer(in io.Reader) string {
	if in == nil {
		return ""
	}
	var line []byte
	b := make([]byte, 1)
	for {
		n, err := in.Read(b)
		if n == 1 && b[0] != '\n' {
			line = append(line, b[0])
		}
		if err != nil || (n == 1 && b[0] == '\n') {
			break
		}
	}
	return strings.ToLower(strings.TrimSpace(string(line)))
}

// askLine asks a yes/no question.
func askLine(in io.Reader, w io.Writer, question string, def bool) bool {
	hint := "[y/N]"
	if def {
		hint = "[Y/n]"
	}
	fmt.Fprintf(w, "%s %s ", question, hint)
	switch readAnswer(in) {
	case "y", "yes":
		return true
	case "n", "no":
		return false
	}
	return def
}

// askChoice asks question and returns the first letter of the answer ("" = none).
func askChoice(in io.Reader, w io.Writer, question string) string {
	fmt.Fprintf(w, "%s ", question)
	a := readAnswer(in)
	if a == "" {
		return ""
	}
	return a[:1]
}

// certOps gives the menu the certificate dialog. The certificates read for the dialog
// are kept, so exactly those shown are accepted.
func certOps(store manage.Store, chk *check.Checker) (
	read func(ctx context.Context, name string) menu.CertPrompt,
	resolve func(ctx context.Context, name, action, id string) error,
) {
	var mu sync.Mutex
	shown := map[string]check.Cert{}
	read = func(ctx context.Context, name string) menu.CertPrompt {
		cl, ok := liveCluster(store, name)
		if !ok {
			return menu.CertPrompt{Lines: []string{"cluster " + name + " is gone"}}
		}
		cert := chk.Certificate(ctx, cl)
		mu.Lock()
		shown[name] = cert
		mu.Unlock()
		lines := cert.Describe()
		if cert.Problem != "" {
			lines = append(lines, cert.Problem)
		}
		return menu.CertPrompt{Lines: lines, Actions: cert.Actions, ID: cert.ID}
	}
	resolve = func(ctx context.Context, name, action, id string) error {
		// The menu waits for this: do not hang on a login another shell is running.
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		mu.Lock()
		cert, ok := shown[name]
		mu.Unlock()
		if !ok || cert.ID != id {
			return fmt.Errorf("%s: the certificates changed; open the dialog again", name)
		}
		cl, ok := liveCluster(store, name)
		if !ok {
			return fmt.Errorf("cluster %q is gone", name)
		}
		_, err := applyCert(ctx, store, chk, cl, cert, action)
		return err
	}
	return read, resolve
}
