// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"context"
	"fmt"
	"slices"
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

// certPrompt is the content of the certificate dialog.
func certPrompt(cert check.Cert) menu.CertPrompt {
	lines := cert.Describe()
	if cert.Problem != "" {
		lines = append(lines, cert.Problem)
	}
	return menu.CertPrompt{Lines: lines, Actions: cert.Actions, ID: cert.ID, Changed: len(cert.Replaced) > 0}
}

// resolveCert opens the certificate dialog of a cluster on the terminal, without the
// menu. It returns the cluster as now configured and whether it changed. When nothing
// can be done it only prints why, or nothing if quiet (a cluster with certificate checks
// off, checked on every switch).
func resolveCert(ctx context.Context, env Env, store manage.Store, chk *check.Checker, cl config.Cluster, quiet bool) (config.Cluster, bool) {
	w := env.Stderr
	cert := chk.Certificate(ctx, cl)
	pr := certPrompt(cert)
	if len(cert.Actions) == 0 {
		if !quiet {
			for _, l := range pr.Lines {
				fmt.Fprintln(w, "  "+l)
			}
		}
		return cl, false
	}
	next, changed := cl, false
	res, err := env.RunMenu(menu.CertOnly(cl.Name, pr, func(action string) error {
		ctx, cancel := context.WithTimeout(ctx, certTimeout)
		defer cancel()
		n, err := applyCert(ctx, store, chk, cl, cert, action)
		if err == nil {
			next, changed = n, true
		}
		return err
	}))
	if err != nil {
		fmt.Fprintln(w, "kubewarp:", err)
	}
	if res.Message != "" {
		fmt.Fprintln(w, "✓", res.Message)
	}
	return next, changed
}

// certTimeout limits a certificate action: the dialog waits for it, so it must not hang
// on a login another shell is running.
const certTimeout = 5 * time.Second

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
		return certPrompt(cert)
	}
	resolve = func(ctx context.Context, name, action, id string) error {
		ctx, cancel := context.WithTimeout(ctx, certTimeout)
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
