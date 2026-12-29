// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/teamsync"
)

// probeLimit is how long kubewarp doctor waits for a shared list.
const probeLimit = 15 * time.Second

// doctorLists reads every shared list without changing anything, and shows what the last
// sync left open. false: one cannot be read.
func doctorLists(ctx context.Context, env Env, p paths.Paths, cfg *config.Config) bool {
	// No cache, and nothing asks for a password.
	s := teamsync.New(newStore(p), teamsync.Access{HTTP: env.HTTP, Environ: env.Environ})
	got := make([]teamsync.Probed, len(cfg.Sources))
	var wg sync.WaitGroup
	for i, src := range cfg.Sources {
		wg.Go(func() { got[i] = s.Probe(ctx, src, probeLimit) })
	}
	wg.Wait()
	w, ok := env.Stdout, true
	line := func(mark, format string, a ...any) {
		fmt.Fprintf(w, "%s %-8s %s\n", mark, "list", clean.Line(fmt.Sprintf(format, a...)))
	}
	more := func(format string, a ...any) { fmt.Fprintf(w, "%11s%s\n", "", clean.Line(fmt.Sprintf(format, a...))) }
	for i, src := range cfg.Sources {
		r, mem := got[i], teamsync.Recall(p, src.ID)
		mode := "autosync " + cfg.ModeOf(src)
		if r.Err != nil {
			ok = false
			line("✗", "%s, %s", title(src.ID, mem.Name), mode)
			more("%s", tilde(env, teamsync.Shown(src)))
			more("%s", clean.Short(r.Err.Error(), 400))
			if h := listHint(env, p, r.Err); h != "" {
				more("%s", h)
			}
		} else {
			line("✓", "%s, %s, %s", title(src.ID, r.Title), plural(r.Clusters, "cluster"), mode)
			more("%s", tilde(env, teamsync.Shown(src)))
			if mem.Error != "" {
				more("the last sync failed: %s; try again with: %s sync", clean.Short(mem.Error, 300), fnName(env))
			}
		}
		for _, c := range mem.Clashes {
			more("! %s", c)
		}
	}
	if len(cfg.Sources) > 0 && env.Getenv(syncEnv) == config.SyncOff {
		fmt.Fprintf(w, "- %-8s %s=off is set in this shell: autosync is off for all lists\n", "sync", syncEnv)
	}
	return ok
}

var (
	deniedRE  = regexp.MustCompile(`the server answered (401|403|404)`)
	otherIDRE = regexp.MustCompile(`has another list now`)
)

// listHint says what to do about a list that cannot be read, "" if the reason says it.
func listHint(env Env, p paths.Paths, err error) string {
	var unknown x509.UnknownAuthorityError
	switch {
	case teamsync.NeedsLogin(err):
		return fmt.Sprintf("git needs your login: run %s sync in a terminal, where it can ask, or set up a credential helper or ssh key", fnName(env))
	case errors.As(err, &unknown):
		return "add the certificate authority to those of your system, or on Linux set SSL_CERT_FILE to a file with it"
	case deniedRE.MatchString(err.Error()):
		return "ask who looks after the list; if its address or token is another one now, change it in " + tilde(env, p.ConfigFile())
	case otherIDRE.MatchString(err.Error()):
		return fmt.Sprintf("if your team made a new list: %[1]s sync remove, then %[1]s sync add", fnName(env))
	}
	return ""
}
