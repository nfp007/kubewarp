// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/shell"
	"github.com/nfp007/kubewarp/internal/teamsync"
)

func syncCmd(env Env) *cobra.Command {
	var dryRun bool
	c := &cobra.Command{
		Use:   "sync",
		Short: "Keep clusters up to date with shared cluster lists",
		Long: `Apply the shared cluster lists you follow, and show what changed. A list is a file that
someone writes with kubewarp export. It can be in a folder, behind https, in a Git repository
or in S3 (see kubewarp sync add --help).

  new in the list           added, with a kubeconfig without credentials
  renamed                   renamed, the login stays; not if you gave it another name
  other server              the old login is removed, a copy of the kubeconfig archived
  CA, insecure, type, ...   applied; a colour you chose stays
  how to log in             set up, changed, removed; a login of your own stays
  retired or gone           removed, its kubeconfig goes to the archive (90 days)

Clusters of your own are never changed. Where you and the list disagree, your side stays and
a line starting with ! says so. A list that cannot be read, or is not valid, changes nothing,
and the other lists are applied all the same.

If git needs a password or does not know a host, it asks in the terminal. Without a terminal
nothing asks. Ctrl-C while the lists are read changes nothing.

Follow only lists of people you trust: whoever can change one decides which servers you log
in to, and whether their certificates are checked. A cluster that is new, or has another server
or login, gets no login before you switch or log in to it. Then a program such as aws or
gcloud may give it a token without asking you.`,
		Args: cobra.NoArgs,
		RunE: following(env, func(ctx context.Context, p paths.Paths, cfg *config.Config, _ []string) error {
			if len(cfg.Sources) == 0 {
				fmt.Fprintf(env.Stderr, "You follow no shared list. To follow one: %s sync add <address>\n", fnName(env))
				return nil
			}
			return runSync(ctx, env, newSyncer(env, p), dryRun)
		}),
	}
	c.Flags().BoolVar(&dryRun, "dry-run", false, "only show what would change")
	c.AddCommand(syncAddCmd(env), syncRemoveCmd(env), syncListCmd(env), syncRestoreCmd(env))
	for _, mode := range config.SyncModes {
		c.AddCommand(syncModeCmd(env, mode))
	}
	return c
}

// newSyncer returns a Syncer that reads lists like this command: only in a terminal may git
// ask for a login.
func newSyncer(env Env, p paths.Paths) teamsync.Syncer {
	a := teamsync.Access{HTTP: env.HTTP, Environ: env.Environ, CacheDir: p.ListCacheDir()}
	if env.Interactive {
		a.Prompt = env.Stderr
	}
	return teamsync.New(newStore(p), a)
}

var errStopped = errors.New("interrupted; nothing was changed")

// interruptible runs read so that Ctrl-C ends it with all programs it started. A sync that
// has begun to write is not interrupted.
func interruptible[T any](ctx context.Context, read func(context.Context) (T, error)) (T, error) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	out, err := read(ctx)
	if errors.Is(err, context.Canceled) {
		err = errStopped
	}
	return out, err
}

// following wraps a command that can rename, remove or replace the selected cluster. The kw
// function follows it (see shellFollow); without the function kubewarp can only say so.
func following(env Env, run func(ctx context.Context, p paths.Paths, cfg *config.Config, args []string) error) func(*cobra.Command, []string) error {
	return func(c *cobra.Command, args []string) error {
		p, cfg, err := load(env)
		if err != nil {
			return err
		}
		was, _ := cfg.Find(current(env, p, cfg))
		err = run(c.Context(), p, cfg, args)
		tellMoved(env, p, was)
		return err
	}
}

// tellMoved says that the selected cluster has another name or is gone. The kw function
// does more, see shellFollow.
func tellMoved(env Env, p paths.Paths, was config.Cluster) {
	if env.Getenv("KUBEWARP_FN") != "" {
		return
	}
	switch now, change := followed(p, was); {
	case change && now == "":
		fmt.Fprintf(env.Stderr, "! %s, selected in this terminal, was removed: run %s none\n", was.Name, fnName(env))
	case change:
		fmt.Fprintf(env.Stderr, "! %s, selected in this terminal, is now %s: run %s %s\n", was.Name, now, fnName(env), now)
	}
}

// followed finds the cluster that was selected before a sync: its name now ("" if it is
// gone), and whether that is another one. By ID: after a swap of names, the old name is
// another cluster.
func followed(p paths.Paths, was config.Cluster) (now string, change bool) {
	if was.Name == "" {
		return "", false
	}
	cfg, _, err := config.Load(p.ConfigFile())
	if err != nil {
		return was.Name, false
	}
	same := func(cl config.Cluster) bool { return cl.Name == was.Name }
	if was.ID != "" && was.Source != "" {
		same = func(cl config.Cluster) bool {
			return cl.ID == was.ID && (cl.Source == was.Source || cl.Source == "" && cl.Name == was.Name)
		}
	}
	i := slices.IndexFunc(cfg.Clusters, same)
	if i < 0 {
		return "", true
	}
	return cfg.Clusters[i].Name, cfg.Clusters[i].Name != was.Name
}

// shellFollow runs a command of the kw function. If the selected cluster got another name
// or is gone afterwards, and run has selected nothing, it writes the code that lets the
// shell follow.
func shellFollow(env Env, sh string, run func(Env) error) error {
	p, cfg, err := load(env)
	if err != nil {
		return run(env) // it says so
	}
	was, _ := cfg.Find(current(env, p, cfg))
	out := &counting{w: env.Stdout}
	env.Stdout = out
	runErr := run(env)
	if out.used {
		return runErr
	}
	switch now, change := followed(p, was); {
	case change && now == "":
		fmt.Fprintln(env.Stderr, "The selected cluster was removed.")
		err = shellUnselect(env, sh)
	case change:
		_, err = io.WriteString(env.Stdout, shell.Select(sh, p.KubeConfig(now), now))
		fmt.Fprintf(env.Stderr, "The selected cluster is now %s.\n", now)
	}
	if runErr != nil {
		return runErr
	}
	return err
}

func runSync(ctx context.Context, env Env, s teamsync.Syncer, dryRun bool) error {
	results, err := interruptible(ctx, func(ctx context.Context) ([]teamsync.Result, error) { return s.Sync(ctx, dryRun) })
	if err != nil {
		return err
	}
	failed := false
	var took []string
	for _, r := range results {
		printResult(env, r, dryRun)
		failed = failed || r.Err != nil
		for _, c := range r.Changes {
			if c.Took {
				took = append(took, clean.Line(c.Name))
			}
		}
	}
	if len(took) > 0 {
		does := "now stands"
		if len(took) > 1 {
			does = "now stand"
		}
		if dryRun {
			does = "would stand"
		}
		fmt.Fprintf(env.Stderr, "! %s %s for another cluster: in every other terminal that uses it, select the cluster again\n", strings.Join(took, ", "), does)
	}
	if !dryRun {
		if err := offerLinks(ctx, env, s, results); err != nil {
			return err
		}
	}
	if failed {
		return exitError{ExitError}
	}
	return nil
}

// title names a list for the user.
func title(id, name string) string {
	if name == "" {
		return id
	}
	return clean.Line(name) + " (" + id + ")"
}

func printResult(env Env, r teamsync.Result, dryRun bool) {
	w := env.Stderr
	fmt.Fprintln(w, title(r.Source.ID, r.Title))
	for _, n := range r.Notes {
		fmt.Fprintf(w, "  note: %s\n", clean.Line(n))
	}
	if r.Err != nil {
		fmt.Fprintf(w, "  ✗ %s\n", strings.ReplaceAll(clean.Text(r.Err.Error()), "\n", "\n    "))
		return
	}
	printChanges(w, r)
	switch {
	case len(r.Changes) == 0 && len(r.Clashes) == 0:
		fmt.Fprintln(w, "  ✓ up to date")
	case len(r.Changes) == 0:
		fmt.Fprintln(w, "  ✓ the rest is up to date")
	case dryRun:
		fmt.Fprintf(w, "  would change %s\n", plural(len(r.Changes), "cluster"))
	default:
		fmt.Fprintf(w, "  ✓ %s changed\n", plural(len(r.Changes), "cluster"))
	}
}

func printChanges(w io.Writer, r teamsync.Result) {
	mark := map[teamsync.Kind]string{teamsync.Added: "+", teamsync.Changed: "~", teamsync.Removed: "-"}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, c := range r.Changes {
		what := strings.Join(c.What, ", ")
		if c.Kind == teamsync.Added {
			what = strings.TrimSuffix(c.Server+"  "+what, "  ")
		}
		fmt.Fprintf(tw, "  %s %s\t%s\n", mark[c.Kind], clean.Line(c.Name), clean.Line(what))
	}
	_ = tw.Flush()
	for _, c := range r.Clashes {
		fmt.Fprintf(w, "  ! %s: %s\n", clean.Line(c.Name), clean.Line(c.Text))
	}
}

// offerLinks asks for each of the user's own clusters that a list has too, whether the list
// shall keep it up to date.
func offerLinks(ctx context.Context, env Env, s teamsync.Syncer, results []teamsync.Result) error {
	a := &asker{env: env, in: bufio.NewReader(env.Stdin)}
	linked, open := map[string]bool{}, false
	for _, r := range results {
		for _, c := range r.Clashes {
			if c.Link == nil {
				continue
			}
			if !env.Interactive {
				open = true
				continue
			}
			yes := a.askNo(fmt.Sprintf("Shall the list %s keep your cluster %s up to date, and remove it when the list does? Its login, name and colour stay.",
				clean.Line(r.Title), c.Link.Local))
			if !yes {
				continue
			}
			if err := s.Link(r.Source.ID, c.ID, *c.Link); err != nil {
				return err
			}
			linked[r.Source.ID] = true
		}
	}
	if open {
		fmt.Fprintf(env.Stderr, "To let the list keep such a cluster up to date, run %s sync in a terminal.\n", fnName(env))
	}
	if len(linked) == 0 {
		return nil
	}
	again, err := interruptible(ctx, func(ctx context.Context) ([]teamsync.Result, error) { return s.Sync(ctx, false) })
	for _, r := range again {
		if linked[r.Source.ID] {
			printResult(env, r, false)
		}
	}
	return err
}

func syncAddCmd(env Env) *cobra.Command {
	var yes bool
	var src config.Source
	c := &cobra.Command{
		Use:   "add <address>",
		Short: "Follow a shared list",
		Long: `Follow a shared cluster list. It shows what the list has and asks once. From then on
kubewarp sync adds, changes and removes the clusters of this list.

  ~/team, ~/team/clusters.yaml          a folder with a clusters.yaml, or the file
  https://example.com/clusters.yaml     a file behind https
  git@git.example.com:team/lists.git    a Git repository, also ssh://... and https://....git;
                                        git+https://... if the address does not end in .git
  s3://bucket/team/clusters.yaml        an object in S3; --endpoint for other servers

Git needs the installed git, S3 the AWS CLI (aws), each with your own login for it. In a
repository the list is clusters.yaml in the main branch, unless --branch or --path say
something else. Addresses that are not encrypted (http, git) are refused.

An address with a token (https://example.com/clusters.yaml?token=...) is kept in config.yaml,
which then only you can read, and is shown without it. In the address of a Git repository a
login is refused: use a credential helper of git, or ssh.

The list must be of version 2, as kubewarp export writes it. To add the clusters of a list
only once, as your own, use kubewarp import.`,
		Args: cobra.ExactArgs(1),
		RunE: following(env, func(ctx context.Context, p paths.Paths, _ *config.Config, args []string) error {
			return runSyncAdd(ctx, env, &asker{env: env, yes: yes, in: bufio.NewReader(env.Stdin)}, newSyncer(env, p), args[0], src)
		}),
	}
	c.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask")
	c.Flags().StringVar(&src.Branch, "branch", "", "branch of a Git repository (default: its main branch)")
	c.Flags().StringVar(&src.Path, "path", "", "file or folder of the list in a Git repository (default: "+teamsync.FileName+")")
	c.Flags().StringVar(&src.Profile, "profile", "", "AWS profile for an s3:// address")
	c.Flags().StringVar(&src.Endpoint, "endpoint", "", "https address of an S3 server other than AWS")
	return c
}

func runSyncAdd(ctx context.Context, env Env, a *asker, s teamsync.Syncer, arg string, src config.Source) error {
	w := env.Stderr
	src.From = expandHome(env, arg)
	src, err := teamsync.Address(src)
	if err != nil {
		return usageError{err}
	}
	o, err := interruptible(ctx, func(ctx context.Context) (teamsync.Offer, error) { return s.Look(ctx, src) })
	if err != nil {
		return err
	}
	fmt.Fprintln(w, title(o.Source.ID, o.Title))
	for _, n := range o.Notes {
		fmt.Fprintf(w, "  note: %s\n", clean.Line(n))
	}
	printChanges(w, o.Result)
	if src.HoldsLogin() {
		fmt.Fprintf(w, "The address holds a login. It is kept in %s, which then only you can read.\n", tilde(env, s.Store.Paths.ConfigFile()))
	}
	fmt.Fprintln(w, "Whoever can change this list decides which servers these clusters are, how you log in to them, and whether their certificates are checked.")
	yes, asked := a.ask("Follow it? A sync then adds, changes and removes its clusters.")
	if !asked {
		fmt.Fprintln(w, "no terminal to ask: nothing changed; use --yes")
		return exitError{ExitError}
	}
	if !yes {
		fmt.Fprintln(w, "nothing changed")
		return nil
	}
	res, err := s.Add(o)
	if err != nil {
		return err
	}
	n := 0
	for _, c := range res.Changes {
		if c.Kind == teamsync.Added {
			n++
		}
	}
	fmt.Fprintf(w, "✓ you follow %s now; %s added\n  Get its changes with: %s sync\n", title(res.Source.ID, res.Title), plural(n, "cluster"), fnName(env))
	env.Stdin = a.in // keep what the reader has buffered
	env.Interactive = env.Interactive && !a.yes
	return offerLinks(ctx, env, s, []teamsync.Result{res})
}

// findSource returns the list the user named: by its ID, also without the random part, or
// by its name.
func findSource(p paths.Paths, cfg *config.Config, arg string) (config.Source, error) {
	var found []config.Source
	for _, s := range cfg.Sources {
		if s.ID == arg {
			return s, nil
		}
		short := s.ID[:max(0, strings.LastIndexByte(s.ID, '-'))]
		if arg != "" && (short == arg || strings.EqualFold(teamsync.Recall(p, s.ID).Name, arg)) {
			found = append(found, s)
		}
	}
	if len(found) == 1 {
		return found[0], nil
	}
	if len(found) > 1 {
		return config.Source{}, usagef("%q is more than one list: use the ID from kubewarp sync list", arg)
	}
	return config.Source{}, usagef("you follow no list %q (kubewarp sync list shows them)", arg)
}

func syncRemoveCmd(env Env) *cobra.Command {
	var keep, toArchive bool
	c := &cobra.Command{
		Use:   "remove <list>",
		Short: "Stop following a shared list",
		Long: `Stop following a list, named by its name or ID (see kubewarp sync list). It asks what
happens to the clusters: keep them as your own, or remove them and put their kubeconfigs
into the archive, from where kubewarp sync restore brings them back.`,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeSync(env, "remove"),
		RunE: following(env, func(_ context.Context, p paths.Paths, cfg *config.Config, args []string) error {
			src, err := findSource(p, cfg, args[0])
			if err != nil {
				return err
			}
			w := env.Stderr
			names := teamsync.Owned(cfg, src.ID)
			name := title(src.ID, teamsync.Recall(p, src.ID).Name)
			if len(names) > 0 && !keep && !toArchive {
				if !env.Interactive {
					fmt.Fprintln(w, "no terminal to ask: nothing changed; use --keep or --archive")
					return exitError{ExitError}
				}
				fmt.Fprintf(w, "%s has %s here: %s\n", name, plural(len(names), "cluster"), strings.Join(names, ", "))
				fmt.Fprintln(w, lineIndent+"1) keep them as your own")
				fmt.Fprintln(w, lineIndent+"2) remove them and archive their kubeconfigs")
				fmt.Fprintln(w, lineIndent+"3) cancel")
				a := &asker{env: env, in: bufio.NewReader(env.Stdin)}
				n := a.choice(3, 1)
				if a.eof || n == 3 {
					fmt.Fprintln(w, "nothing changed")
					return nil
				}
				toArchive = n == 2
			}
			names, err = newSyncer(env, p).Remove(src.ID, toArchive)
			if err != nil {
				return err
			}
			what := "are your own now"
			if len(names) == 1 {
				what = "is your own now"
			}
			if toArchive {
				what = "removed, kubeconfigs in " + tilde(env, p.ArchiveDir())
			}
			fmt.Fprintf(w, "✓ you no longer follow %s", name)
			if len(names) > 0 {
				fmt.Fprintf(w, "; %s %s", plural(len(names), "cluster"), what)
			}
			fmt.Fprintln(w)
			return nil
		}),
	}
	c.Flags().BoolVar(&keep, "keep", false, "do not ask: keep the clusters as your own")
	c.Flags().BoolVar(&toArchive, "archive", false, "do not ask: remove the clusters and archive their kubeconfigs")
	c.MarkFlagsMutuallyExclusive("keep", "archive")
	return c
}

func syncListCmd(env Env) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Show the shared lists you follow, their last sync and clashes",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			p, cfg, err := load(env)
			if err != nil {
				return err
			}
			if len(cfg.Sources) == 0 {
				fmt.Fprintf(env.Stdout, "You follow no shared list. To follow one: %s sync add <address>\n", fnName(env))
				return nil
			}
			for i, src := range cfg.Sources {
				if i > 0 {
					fmt.Fprintln(env.Stdout)
				}
				printSource(env, cfg, src, teamsync.Recall(p, src.ID))
			}
			return nil
		},
	}
}

// recentChanges is how many changes kw sync list shows, besides all of new servers, clusters
// without certificate checks, and removed ones.
const recentChanges = 10

func printSource(env Env, cfg *config.Config, src config.Source, m teamsync.Memory) {
	w := env.Stdout
	name := m.Name
	if name == "" {
		name = src.ID
	}
	when := func(t time.Time) string {
		if t.IsZero() {
			return "never"
		}
		return t.Local().Format("2006-01-02 15:04")
	}
	line := func(label, text string) { fmt.Fprintf(w, "  %-9s %s\n", label, clean.Line(text)) }
	fmt.Fprintln(w, clean.Line(name))
	line("id", src.ID)
	line("from", tilde(env, teamsync.Shown(src)))
	for _, f := range [][2]string{{"branch", src.Branch}, {"path", src.Path}, {"profile", src.Profile}, {"endpoint", src.Endpoint}} {
		if f[1] != "" {
			line(f[0], f[1])
		}
	}
	line("clusters", fmt.Sprint(len(teamsync.Owned(cfg, src.ID))))
	line("autosync", cfg.ModeOf(src))
	line("synced", when(m.Synced))
	if recent := m.Recent(recentChanges); len(recent) > 0 {
		fmt.Fprintln(w, "  changes")
		for _, c := range recent {
			fmt.Fprintf(w, "    %s  %s\n", when(c.At), clean.Line(c.Text))
		}
	}
	if len(src.Deleted) > 0 {
		var names []string
		for _, d := range src.Deleted {
			names = append(names, d.Name)
		}
		line("deleted", strings.Join(names, ", ")+" (by you; "+fnName(env)+" sync restore <name>)")
	}
	for _, c := range m.Clashes {
		fmt.Fprintf(w, "  ! %s\n", clean.Line(c))
	}
	if m.Error != "" {
		line("✗ error", m.Error)
	}
}

func syncModeCmd(env Env, mode string) *cobra.Command {
	short := map[string]string{
		config.SyncOn:     "Set autosync to on: the menu, list, login and a switch apply changes",
		config.SyncNotify: "Set autosync to notify: the menu, list, login and a switch only say that changes wait",
		config.SyncOff:    "Set autosync to off: only kubewarp sync applies changes",
	}[mode]
	return &cobra.Command{
		Use:   mode + " [list]",
		Short: short,
		Long: short + `.

Without a list it is the setting for all lists that have none of their own. kubewarp sync
always applies the changes, whatever is set here.

Autosync runs with the menu, with kubewarp list and login, and when you switch to a
cluster; never on its own in between. You see only errors, clashes, removed clusters, and
what changed in the cluster you use. A name that would become another cluster is reported and waits for
kubewarp sync. To skip it once: --no-sync, or ` + syncEnv + `=off.`,
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completeSync(env, mode),
		RunE: func(_ *cobra.Command, args []string) error {
			p, cfg, err := load(env)
			if err != nil {
				return err
			}
			id := ""
			if len(args) == 1 {
				src, err := findSource(p, cfg, args[0])
				if err != nil {
					return err
				}
				id = src.ID
			}
			var own []string // lists with a setting of their own
			err = newStore(p).Update(func(cfg *config.Config) error {
				if id == "" {
					cfg.Sync.Mode = mode
					for _, s := range cfg.Sources {
						if s.Mode != "" && s.Mode != mode {
							own = append(own, s.ID+" stays "+s.Mode)
						}
					}
					return nil
				}
				i := cfg.FindSource(id)
				if i < 0 {
					return fmt.Errorf("you no longer follow %s", id)
				}
				cfg.Sources[i].Mode = mode
				return nil
			})
			if err != nil {
				return err
			}
			what := "autosync"
			if id != "" {
				what += " of " + id
			}
			fmt.Fprintf(env.Stderr, "✓ %s: %s\n", what, mode)
			for _, o := range own {
				fmt.Fprintf(env.Stderr, "  %s\n", o)
			}
			return nil
		},
	}
}

func syncRestoreCmd(env Env) *cobra.Command {
	var as string
	c := &cobra.Command{
		Use:   "restore [name]",
		Short: "Bring back an archived or deleted cluster",
		Long: `Bring back a cluster by its name. Without a name it lists what can be restored.

  deleted   a cluster of a list that you deleted: it belongs to the list again
  archived  a cluster that a list removed, or its kubeconfig from before its server changed:
            it comes back with its login as one of your own. --as gives it another name

The archive keeps kubeconfigs for 90 days.`,
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completeSync(env, "restore"),
		RunE: following(env, func(ctx context.Context, p paths.Paths, cfg *config.Config, args []string) error {
			if len(args) == 0 {
				return printRestorable(env, p, cfg)
			}
			s := newSyncer(env, p)
			r, err := s.Restore(args[0], as)
			if errors.Is(err, teamsync.ErrNothing) {
				return usagef("%w %q (%s sync restore lists them)", err, args[0], fnName(env))
			}
			if err != nil {
				return err
			}
			if r.List == "" {
				fmt.Fprintf(env.Stderr, "✓ %s is back, as one of your own clusters\n", r.Name)
				return nil
			}
			fmt.Fprintf(env.Stderr, "✓ %s is no longer deleted; syncing its list\n", r.Name)
			return runSync(ctx, env, s, false)
		}),
	}
	c.Flags().StringVar(&as, "as", "", "new name for an archived cluster")
	return c
}

func printRestorable(env Env, p paths.Paths, cfg *config.Config) error {
	tw := tabwriter.NewWriter(env.Stdout, 0, 0, 2, ' ', 0)
	n := 0
	for _, src := range cfg.Sources {
		for _, d := range src.Deleted {
			n++
			fmt.Fprintf(tw, "%s\tdeleted by you\t%s\n", clean.Line(d.Name), src.ID)
		}
	}
	for _, a := range teamsync.Archive(p) {
		n++
		fmt.Fprintf(tw, "%s\tarchived %s\t%s\n", a.Name, a.Archived.Local().Format("2006-01-02 15:04"), clean.Short(a.Reason, 60))
	}
	if n == 0 {
		fmt.Fprintln(env.Stdout, "nothing to restore")
		return nil
	}
	return tw.Flush()
}

// syncWords returns what can follow kw sync <words>: word and description.
func syncWords(p paths.Paths, cfg *config.Config, words []string) [][2]string {
	if len(words) == 0 {
		return [][2]string{
			{"add", "follow a shared list"},
			{"remove", "stop following a list"},
			{"list", "show the lists you follow"},
			{"on", "set autosync to on"},
			{"notify", "set autosync to notify"},
			{"off", "set autosync to off"},
			{"restore", "bring back an archived or deleted cluster"},
			{"--dry-run", "only show what would change"},
		}
	}
	if len(words) > 1 {
		return nil
	}
	var out [][2]string
	switch words[0] {
	case "remove", config.SyncOn, config.SyncNotify, config.SyncOff:
		for _, s := range cfg.Sources {
			out = append(out, [2]string{s.ID, teamsync.Recall(p, s.ID).Name})
		}
	case "restore":
		seen := map[string]bool{}
		add := func(name, desc string) {
			if !seen[name] {
				seen[name] = true
				out = append(out, [2]string{name, desc})
			}
		}
		for _, s := range cfg.Sources {
			for _, d := range s.Deleted {
				add(d.Name, "deleted by you")
			}
		}
		for _, a := range teamsync.Archive(p) {
			add(a.Name, "archived "+a.Archived.Local().Format("2006-01-02"))
		}
	}
	return out
}

// completeSync completes the argument of kubewarp sync <sub>.
func completeSync(env Env, sub string) cobra.CompletionFunc {
	return func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		var out []string
		if p, cfg, err := load(env); err == nil && len(args) == 0 {
			for _, w := range syncWords(p, cfg, []string{sub}) {
				out = append(out, clean.Line(w[0])+"\t"+clean.Line(w[1]))
			}
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}
