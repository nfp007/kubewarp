// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/nfp007/kubewarp/internal/check"
	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/teamsync"
)

// How long an automatic sync may take to read the lists. In the menu nobody waits for it.
const (
	syncSwitch = 3 * time.Second // kw <name>, kw login: beside the check
	syncList   = 5 * time.Second // kw list, and a name that is not known
	syncMenu   = 20 * time.Second
)

// syncEnv switches the automatic sync off with the value off, as --no-sync does.
const syncEnv = "KUBEWARP_SYNC"

const noSyncUsage = "do not sync the shared lists this time (also: " + syncEnv + "=off)"

func withoutSync(env Env) Env {
	env.Environ = append([]string{syncEnv + "=" + config.SyncOff}, env.Environ...) // Getenv takes the first
	return env
}

// autosync is the sync of a menu or command that the user did not ask for. The lists are
// read in the background; nothing changes before finish. nil: there is nothing to sync.
type autosync struct {
	env     Env
	p       paths.Paths
	s       teamsync.Syncer
	r       *teamsync.Reading
	applies bool // a list has the mode on
	done    bool
	results []teamsync.Result
	err     error
	note    string   // about the selected cluster, shown in the menu
	told    []string // IDs of removed clusters that another line names
}

// beginSync starts to read the lists whose mode is not off. The caller must call finish or
// stop.
func beginSync(env Env, p paths.Paths, cfg *config.Config, limit time.Duration, brief bool) *autosync {
	if len(cfg.Sources) == 0 || env.Getenv(syncEnv) == config.SyncOff {
		return nil
	}
	a := &autosync{env: env, p: p}
	var lists []config.Source
	for _, src := range cfg.Sources {
		switch cfg.ModeOf(src) {
		case config.SyncOff:
			continue
		case config.SyncOn:
			a.applies = true
		}
		lists = append(lists, src)
	}
	if len(lists) == 0 {
		return nil
	}
	// Without Prompt: nothing asks for a password.
	a.s = teamsync.New(newStore(p), teamsync.Access{HTTP: env.HTTP, Environ: env.Environ, CacheDir: p.ListCacheDir()})
	a.r = a.s.Begin(context.Background(), lists, limit, brief)
	return a
}

// errInterrupted ends a command like the Ctrl-C it was.
var errInterrupted = exitError{130}

// finish waits for the lists and applies them. Ctrl-C ends the programs that read them,
// and the command. A sync that writes already is not interrupted.
func (a *autosync) finish() error {
	if a.done {
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	defer context.AfterFunc(ctx, a.r.Stop)()
	if f, ok := a.env.Stderr.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		select {
		case <-a.r.Done():
		case <-time.After(300 * time.Millisecond): // most are read by then
			fmt.Fprint(a.env.Stderr, "syncing …")
			<-a.r.Done()
			fmt.Fprint(a.env.Stderr, "\r\x1b[K")
		}
	}
	a.apply()
	if ctx.Err() != nil {
		return errInterrupted
	}
	return nil
}

func (a *autosync) apply() {
	if !a.done {
		a.results, a.err = a.s.Finish(a.r)
		a.done = true
	}
}

// stop gives the lists up, if they are not applied yet.
func (a *autosync) stop() {
	if a != nil && !a.done {
		a.r.Stop()
		a.done = true
	}
}

// lines is what the user has to know, one line each: lists that failed, those held back,
// clashes that are new, removed clusters (the numbers of others change with them), and how
// much waits. Everything else happens silently.
func (a *autosync) lines() []string {
	var out, failed, held, waiting []string
	var why error
	n := 0
	for _, r := range a.results {
		name := listName(r)
		switch {
		case r.Err != nil:
			if failed = append(failed, name); why == nil {
				why = r.Err
			}
		case r.Held:
			var names []string
			for _, c := range r.Clashes {
				names = append(names, c.Name)
			}
			held = append(held, fmt.Sprintf("! %s not synced: %s would become another cluster, also in other terminals; to apply it: %s sync",
				name, shortList(names), fnName(a.env)))
		case r.Waiting:
			if len(r.Changes) > 0 {
				n += len(r.Changes)
				waiting = append(waiting, name)
			}
		default:
			for _, c := range r.Clashes {
				if !c.Known {
					out = append(out, clean.Line(fmt.Sprintf("! %s: %s: %s", name, c.Name, c.Text)))
				}
			}
			var gone []string
			for _, c := range r.Changes {
				if c.Kind == teamsync.Removed && !slices.Contains(a.told, c.ID) {
					gone = append(gone, clean.Line(c.Name))
				}
			}
			if len(gone) > 0 {
				out = append(out, fmt.Sprintf("- removed by %s: %s (numbers may have changed)", name, shortList(gone)))
			}
		}
	}
	if a.err != nil {
		failed, why = append(failed, "shared lists"), a.err
	}
	if len(failed) > 0 {
		out = append(out, fmt.Sprintf("! %s not synced: %s", shortList(failed), clean.Short(why.Error(), 500))) // paths in it must be whole
	}
	out = append(out, held...)
	if n > 0 {
		out = append(out, fmt.Sprintf("%s of %s waiting; to apply: %s sync", plural(n, "change"), shortList(waiting), fnName(a.env)))
	}
	return out
}

func listName(r teamsync.Result) string {
	if n := clean.Short(r.Title, 40); n != "" {
		return n
	}
	return r.Source.ID
}

// shortList names at most three.
func shortList(names []string) string {
	if len(names) > 3 {
		return strings.Join(names[:3], ", ") + fmt.Sprintf(" and %d more", len(names)-3)
	}
	return strings.Join(names, ", ")
}

func (a *autosync) print() {
	if a == nil {
		return
	}
	lines := a.lines()
	if a.note != "" {
		lines = append([]string{a.note}, lines...)
	}
	for _, l := range lines {
		fmt.Fprintln(a.env.Stderr, l)
	}
}

// recheck returns the clusters whose earlier check does not count any more.
func (a *autosync) recheck() []string {
	var out []string
	for _, r := range a.results {
		for _, c := range r.Changes {
			if c.Recheck && !r.Waiting {
				out = append(out, c.Name)
			}
		}
	}
	return out
}

// why says why a sync removed cl, "" if it was not this one.
func (a *autosync) why(cl config.Cluster) string {
	for _, r := range a.results {
		for _, c := range r.Changes {
			if c.Kind == teamsync.Removed && c.ID == cl.ID && r.Source.ID == cl.Source && !r.Waiting {
				return clean.Line(fmt.Sprintf("%s, %s", strings.Join(c.What, ", "), listName(r)))
			}
		}
	}
	return "a sync removed it"
}

// target is a cluster as it was before a sync. After it, its name may be another one, or
// that of another cluster.
type target struct {
	cl   config.Cluster
	info kubeconfig.Info
	err  error
}

func aim(p paths.Paths, cl config.Cluster) target {
	info, err := kubeconfig.Read(p.KubeConfig(cl.Name))
	return target{cl, info, err}
}

func ofList(cl config.Cluster) bool { return cl.ID != "" && cl.Source != "" }

// find returns the same cluster as it is now.
func (t target) find(p paths.Paths, cfg *config.Config) (config.Cluster, bool) {
	if ofList(t.cl) {
		i := slices.IndexFunc(cfg.Clusters, func(cl config.Cluster) bool { return cl.Source == t.cl.Source && cl.ID == t.cl.ID })
		if i >= 0 {
			return cfg.Clusters[i], true
		}
	}
	cl, ok := cfg.Find(t.cl.Name)
	if !ok || ofList(cl) == ofList(t.cl) {
		return cl, ok && !ofList(cl)
	}
	// Linked to a list or detached from one meanwhile, or another cluster.
	info, err := kubeconfig.Read(p.KubeConfig(cl.Name))
	return cl, err == nil && t.err == nil && kubeconfig.SameServer(info.Server, t.info.Server)
}

// unseen reports whether cl, which is t now, would send a login of the user to a server that a
// sync has set just now: the user has named the cluster, but could not know that server.
func (t target) unseen(p paths.Paths, cl config.Cluster) bool {
	info, err := kubeconfig.Read(p.KubeConfig(cl.Name))
	return cl.Unused && err == nil && info.Exec != "" &&
		(t.err != nil || !kubeconfig.SameServer(t.info.Server, info.Server) || t.info.ProgramID() != info.ProgramID())
}

// changes says how cl, which is t now, differs in what a check depends on: "" if it does
// not.
func (t target) changes(p paths.Paths, cl config.Cluster) string {
	var out []string
	info, err := kubeconfig.Read(p.KubeConfig(cl.Name))
	if cl.Name != t.cl.Name {
		out = append(out, "renamed from "+t.cl.Name)
	}
	if cl.Type != t.cl.Type {
		out = append(out, "type "+cl.Type)
	}
	switch {
	case t.err != nil && err == nil:
		out = append(out, "its kubeconfig was created again")
	case t.err != nil || err != nil:
	case !kubeconfig.SameServer(t.info.Server, info.Server):
		out = append(out, "server "+clean.Short(info.Server, 120)+", the old login is removed")
	case string(t.info.CAData) != string(info.CAData):
		out = append(out, "CA certificate")
	}
	if t.err == nil && err == nil && t.info.Insecure != info.Insecure {
		if info.Insecure {
			out = append(out, "NO certificate checks from now on (insecure)")
		} else {
			out = append(out, "certificate checks are on again")
		}
	}
	if t.err == nil && err == nil && t.info.ProgramID() != info.ProgramID() {
		if info.Exec == "" {
			out = append(out, "the login "+orUnknown(check.Label(t.cl.Type, t.info))+" is removed")
		} else {
			out = append(out, "with login "+orUnknown(check.Label(cl.Type, info)))
		}
	}
	return strings.Join(out, ", ")
}

func orUnknown(label string) string {
	if label == "" {
		return "program"
	}
	return label
}

// beside finishes the sync while cl is checked, if check is set. It returns the cluster as
// it is afterwards and the result of the check, nil if that does not count: the sync has
// changed the cluster, which is then said in one line. No login may run meanwhile. It ends
// the command if the sync has changed where a login program would send its token.
func (a *autosync) beside(ctx context.Context, chk *check.Checker, cl config.Cluster, doCheck bool) (config.Cluster, *check.Seen, error) {
	if a == nil {
		return cl, nil, nil
	}
	t := aim(a.p, cl)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	seen := make(chan *check.Seen, 1)
	if doCheck && t.err == nil && !chk.NeedsConsent(cl, t.info) {
		go func() {
			if s, err := chk.Look(ctx, cl); err == nil {
				seen <- &s
			} else {
				seen <- nil // the login says why
			}
		}()
	} else {
		seen <- nil
	}
	if err := a.finish(); err != nil {
		cancel()
		<-seen
		return cl, nil, err
	}
	cfg, err := newStore(a.p).Load()
	if err != nil {
		cancel()
		<-seen
		a.print()
		return cl, nil, err
	}
	now, ok := t.find(a.p, cfg)
	if !ok {
		a.told = append(a.told, cl.ID)
	}
	a.print()
	if !ok {
		cancel()
		<-seen
		return cl, nil, usagef("%s was removed: %s (to bring it back: %s sync restore %s)", cl.Name, a.why(cl), fnName(a.env), cl.Name)
	}
	if what := t.changes(a.p, now); what != "" {
		fmt.Fprintf(a.env.Stderr, "~ %s: %s\n", now.Name, what)
		cancel()
		<-seen
		if t.unseen(a.p, now) {
			fmt.Fprintf(a.env.Stderr, "! %s: no login was sent there, and nothing was selected; to use it: %s %s\n", now.Name, fnName(a.env), now.Name)
			return now, nil, exitError{check.CodeAuth}
		}
		now, err = choose(a.p, now)
		return now, nil, err
	}
	s := <-seen
	now, err = choose(a.p, now)
	return now, s, err
}

// known is findCluster that syncs if there is no cluster arg, and looks again. synced: it
// did, so the caller need not.
func known(env Env, p paths.Paths, cfg *config.Config, arg string) (cl config.Cluster, synced bool, err error) {
	cl, err = findCluster(env, cfg, arg)
	if err == nil || strings.Trim(arg, "0123456789") == "" { // a number means what the user saw last
		return cl, false, err
	}
	a := beginSync(env, p, cfg, syncList, true)
	if a == nil {
		return cl, false, err
	}
	if ferr := a.finish(); ferr != nil {
		return cl, true, ferr
	}
	a.print()
	cfg, lerr := newStore(p).Load()
	if lerr != nil {
		return cl, true, lerr
	}
	if cl, ok := cfg.Find(arg); ok {
		return cl, true, nil
	}
	return cl, true, a.unknown(arg, err)
}

// unknown is err for the name arg, or what a list says about it.
func (a *autosync) unknown(arg string, err error) error {
	for _, r := range a.results {
		for _, c := range r.Changes {
			if r.Waiting && c.Name == arg && c.Kind != teamsync.Removed {
				return usagef("unknown cluster %q: %s has it; to apply its changes: %s sync", arg, title(r.Source.ID, r.Title), fnName(a.env))
			}
		}
		for _, c := range r.Clashes {
			if c.Name == arg {
				return usagef("unknown cluster %q: %s has it, but %s", arg, title(r.Source.ID, r.Title), c.Text)
			}
		}
	}
	return err
}

// inMenu is the sync for the menu. rows builds its rows; current is the selected cluster.
func (a *autosync) inMenu(current config.Cluster, rows func(*config.Config) []menu.Row) *menu.Sync {
	if a == nil {
		return nil
	}
	t := aim(a.p, current)
	return &menu.Sync{
		Read: func() { <-a.r.Done() },
		Apply: func() menu.SyncResult {
			a.apply()
			res := menu.SyncResult{Recheck: a.recheck()}
			cfg, err := newStore(a.p).Load()
			if err != nil {
				res.Notes = a.lines()
				return res // the switch says why
			}
			res.Rows = rows(cfg)
			if current.Name != "" {
				a.note = a.about(t, cfg, true)
				if l := a.about(t, cfg, false); l != "" {
					res.Notes = append(res.Notes, l)
				}
			}
			res.Notes = append(res.Notes, a.lines()...)
			return res
		},
	}
}

// about is the line about the selected cluster t, "" if nothing of interest has changed.
// followed: another line says that it has a new name.
func (a *autosync) about(t target, cfg *config.Config, followed bool) string {
	now, ok := t.find(a.p, cfg)
	if !ok {
		a.told = append(a.told, t.cl.ID)
		return fmt.Sprintf("! %s was removed: %s", t.cl.Name, a.why(t.cl))
	}
	what := t.changes(a.p, now)
	if what == "" || followed && what == "renamed from "+t.cl.Name {
		return ""
	}
	return fmt.Sprintf("~ %s: %s", now.Name, what)
}

// counting notes whether something was written.
type counting struct {
	w    io.Writer
	used bool
}

func (c *counting) Write(p []byte) (int, error) {
	c.used = c.used || len(p) > 0
	return c.w.Write(p)
}
