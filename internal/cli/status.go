// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/spf13/cobra"

	"github.com/nfp007/kubewarp/internal/check"
	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/setup"
	"github.com/nfp007/kubewarp/internal/status"
	"github.com/nfp007/kubewarp/internal/tools"
	"github.com/nfp007/kubewarp/internal/version"
)

func printHints(env Env, missing []string) {
	for _, t := range missing {
		fmt.Fprintf(env.Stderr, "kubewarp: %s not found in PATH.\n%s", t, tools.InstallHint(t, env.GOOS, env.GOARCH))
	}
}

func listCmd(env Env) *cobra.Command {
	var names, noSync bool
	c := &cobra.Command{
		Use:     "list [name]...",
		Aliases: []string{"ls"},
		Short:   "Check all (or the named) clusters now and list them",
		Long: `Ask every cluster (or the named ones) for its status now and list them. It never logs in.
Instead of a name you can give the number from the # column.

If you follow shared lists, it first applies their changes (see kubewarp sync on --help).
It waits at most five seconds for them; what goes wrong is said on stderr and does not
change the exit code.

--names prints only the names, without asking the clusters or syncing.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, cfg, err := load(env)
			if err != nil {
				return err
			}
			if names {
				only, err := clusterNames(env, cfg, args)
				if err != nil {
					return err
				}
				for _, cl := range cfg.Clusters {
					if len(only) == 0 || slices.Contains(only, cl.Name) {
						fmt.Fprintln(env.Stdout, cl.Name)
					}
				}
				return nil
			}
			env := env
			if noSync {
				env = withoutSync(env)
			}
			was, _ := cfg.Find(current(env, p, cfg))
			err = syncAndList(cmd.Context(), env, p, cfg, was, args)
			tellMoved(env, p, was)
			return err
		},
	}
	c.Flags().BoolVar(&noSync, "no-sync", false, noSyncUsage)
	c.Flags().BoolVar(&names, "names", false, "print only the names")
	return c
}

// syncAndList lists the clusters in args, or all. Changes of shared lists come first; if they
// are only to be shown, that happens beside the checks. selected is the cluster of the
// terminal.
func syncAndList(ctx context.Context, env Env, p paths.Paths, cfg *config.Config, selected config.Cluster, args []string) error {
	// What a number means is decided before anything changes.
	var targets []target
	var unknown []string
	var unknownErr error
	for _, arg := range args {
		cl, err := findCluster(env, cfg, arg)
		switch {
		case err == nil:
			targets = append(targets, aim(p, cl))
		case strings.Trim(arg, "0123456789") == "":
			return err
		default:
			if unknown = append(unknown, arg); unknownErr == nil {
				unknownErr = err
			}
		}
	}
	a := beginSync(env, p, cfg, syncList, true)
	defer a.stop()
	sel := aim(p, selected)
	var only []string
	if a == nil || !a.applies && len(unknown) == 0 {
		if len(unknown) > 0 {
			return unknownErr
		}
		for _, t := range targets {
			only = append(only, t.cl.Name)
		}
	} else {
		if err := a.finish(); err != nil {
			return err
		}
		var err error
		if cfg, err = newStore(p).Load(); err != nil {
			return err
		}
		for _, t := range targets {
			if cl, ok := t.find(p, cfg); ok {
				only = append(only, cl.Name)
			} else if t.cl.Name != selected.Name { // else said below
				a.told = append(a.told, t.cl.ID)
				fmt.Fprintf(env.Stderr, "! %s was removed: %s\n", t.cl.Name, a.why(t.cl))
			}
		}
		for _, arg := range unknown {
			if _, ok := cfg.Find(arg); !ok {
				a.print()
				return a.unknown(arg, unknownErr)
			}
			only = append(only, arg)
		}
	}
	if len(args) == 0 || len(only) > 0 {
		if err := runList(ctx, env, p, cfg, func(name string) bool { return len(args) == 0 || slices.Contains(only, name) }); err != nil {
			return err
		}
	}
	if a == nil {
		return nil
	}
	if err := a.finish(); err != nil {
		return err
	}
	if selected.Name != "" {
		if l := a.about(sel, cfg, true); l != "" {
			fmt.Fprintln(env.Stderr, l)
		}
	}
	a.print()
	if len(args) > 0 && len(only) == 0 {
		return exitError{ExitUsage} // all that were named are gone, which was said
	}
	return nil
}

func runList(ctx context.Context, env Env, p paths.Paths, cfg *config.Config, wanted func(string) bool) error {
	chk := newChecker(env, p, cfg)
	rows := buildRows(p, cfg)
	results := make([]status.Entry, len(rows))
	errs := make([]error, len(rows))
	n := 0
	var wg sync.WaitGroup
	for i, cl := range cfg.Clusters {
		if wanted(cl.Name) {
			n++
			wg.Go(func() { results[i], errs[i] = chk.Check(ctx, cl) })
		}
	}
	if env.Interactive && n > 0 { // an unreachable cluster takes some seconds
		fmt.Fprintf(env.Stderr, "checking %s …", plural(n, "cluster"))
	}
	wg.Wait()
	if env.Interactive && n > 0 {
		fmt.Fprint(env.Stderr, "\r\x1b[K")
	}

	cur := current(env, p, cfg)
	var missing []string
	tw := tabwriter.NewWriter(env.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "\t#\tNAME\tSTATUS\tTYPE\tSERVER\tDETAIL")
	for i, r := range rows {
		if !wanted(r.Name) {
			continue
		}
		st, detail := results[i].State, results[i].Detail
		if t, ok := check.IsMissingTool(errs[i]); ok {
			detail = t + " not installed"
			if !slices.Contains(missing, t) {
				missing = append(missing, t)
			}
		} else if errs[i] != nil {
			detail = errs[i].Error()
		}
		if st == "" {
			st = "-"
		}
		mark := ""
		if r.Name == cur {
			mark = "*"
		}
		fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%s\t%s\t%s\n", mark, i+1, r.Name, st, menu.TypeText(r.Type, r.Login), r.Server, clean.Line(detail))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	printHints(env, missing)
	return nil
}

func loginCmd(env Env) *cobra.Command {
	var nodes, noSync bool
	var timeout time.Duration
	c := &cobra.Command{
		Use:   "login [name]",
		Short: "Check a cluster (default: the selected one) and log in if the session expired",
		Long: `Check a cluster and, if its session expired, run the login and check again.
Instead of a name you can give its number from kubewarp list.

  OpenShift          the browser login, oc login -w
  AWS, Google, Azure the login of the provider's program (aws, gcloud, az, azd, kubelogin)
  OIDC               kubectl oidc-login

For other Kubernetes clusters it only checks: their login is in the kubeconfig.

If you follow shared lists, their changes are applied beside the check, before a login (see
kubewarp sync on --help). It waits at most three seconds for them.

Exit codes: 0 ok, 1 authentication failed, 2 cluster unreachable or its certificate not
trusted, 3 wrong usage or unknown cluster.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			p, cfg, err := load(env)
			if err != nil {
				return err
			}
			name := current(env, p, cfg)
			if len(args) == 1 {
				name = args[0]
			}
			if name == "" {
				return usagef("no cluster selected; run %s or pass a name", fnName(env))
			}
			env := env
			if noSync {
				env = withoutSync(env)
			}
			was, _ := cfg.Find(current(env, p, cfg))
			defer func() { tellMoved(env, p, was) }()
			cl, synced, err := known(env, p, cfg, name)
			if err != nil {
				return err
			}
			if cl, err = choose(p, cl); err != nil {
				return err
			}
			ctx := context.Background()
			if timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			var a *autosync
			if !synced {
				limit := syncSwitch
				if timeout > 0 {
					limit = min(limit, timeout)
				}
				a = beginSync(env, p, cfg, limit, true)
			}
			cl, seen, err := a.beside(ctx, newChecker(env, p, cfg), cl, true)
			if err != nil {
				return err
			}
			code := runLogin(ctx, env, p, cfg, cl, seen)
			if code == check.CodeOK && nodes {
				showNodes(env, p, cl)
			}
			if code != check.CodeOK {
				return exitError{code}
			}
			return nil
		},
	}
	c.Flags().BoolVar(&nodes, "nodes", false, "list the cluster's nodes after a successful check")
	c.Flags().BoolVar(&noSync, "no-sync", false, noSyncUsage)
	c.Flags().DurationVar(&timeout, "timeout", 0, "give up after this long (e.g. 280s); 0 = no limit")
	return c
}

// runLogin checks cl, logs in if needed and prints the outcome to stderr. It returns the
// exit code. seen is a check of cl made just now, nil if there was none.
func runLogin(ctx context.Context, env Env, p paths.Paths, cfg *config.Config, cl config.Cluster, seen *check.Seen) int {
	chk := newChecker(env, p, cfg)
	cl, ok := allowProgram(env, p, chk, cl)
	if !ok {
		return check.CodeAuth
	}
	var out check.Outcome
	var err error
	if stdio := (check.IO{Stdin: env.Stdin, Stdout: env.Stderr, Stderr: env.Stderr}); seen != nil {
		out, err = chk.LoginSeen(ctx, cl, *seen, stdio)
	} else {
		out, err = chk.Login(ctx, cl, stdio)
	}
	if t, ok := check.IsMissingTool(err); ok {
		printHints(env, []string{t})
		return ExitError
	}
	if err != nil {
		fmt.Fprintln(env.Stderr, "kubewarp:", err)
		return ExitError
	}
	printOutcome(env, cl, out)
	// Untrusted: ask what to do. Certificate checks off: offer to switch them on again
	// once the system trusts the servers; otherwise say nothing.
	insecure := out.Entry.State == status.Insecure
	if (out.Entry.State == status.Untrusted || insecure) && env.Interactive {
		next, changed := resolveCert(ctx, env, newStore(p), chk, cl, insecure)
		if !changed {
			return out.Code
		}
		out, err = chk.Login(ctx, next, check.IO{Stdin: env.Stdin, Stdout: env.Stderr, Stderr: env.Stderr})
		if err != nil {
			fmt.Fprintln(env.Stderr, "kubewarp:", err)
			return ExitError
		}
		printOutcome(env, next, out)
	}
	return out.Code
}

func printOutcome(env Env, cl config.Cluster, out check.Outcome) {
	name := menu.ColorStyle(cl.ColorOf()).Render(cl.Name)
	mark := menu.StateStyle(out.Entry.State).Render("✓")
	if out.Code != check.CodeOK {
		switch out.Entry.State {
		case status.Valid, status.Reachable, status.Trusted, status.Insecure:
			mark = "✗" // the cluster is fine, the login is not
		default:
			mark = menu.StateStyle(out.Entry.State).Render("✗ " + out.Entry.State)
		}
	}
	_, _ = lipgloss.Fprintf(env.Stderr, "%s %s: %s\n", mark, name, clean.Line(out.Message))
}

func showNodes(env Env, p paths.Paths, cl config.Cluster) {
	bin, ok := tools.LookPath(tools.Kubectl, env.Getenv("PATH"))
	if !ok {
		bin, ok = tools.LookPath(tools.OC, env.Getenv("PATH"))
	}
	if !ok {
		return
	}
	cmd := exec.Command(bin, "get", "nodes", "--request-timeout=5s")                 //nolint:gosec // kubectl/oc from PATH
	cmd.Env = append(slices.Clone(env.Environ), "KUBECONFIG="+p.KubeConfig(cl.Name)) // last value wins
	out := &clean.Writer{W: env.Stderr}
	cmd.Stdout, cmd.Stderr = out, out // one writer: os/exec then uses one goroutine
	_ = cmd.Run()
}

func doctorCmd(env Env) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check kubewarp's setup: config, programs, shared lists, shell integration",
		Long: `Check the setup and say what to do about each problem. It changes nothing.

  config    config.yaml and the kubeconfigs of your clusters
  programs  oc, kubectl, and the login programs that your kubeconfigs name
  list      each shared list you follow: it is read now, for at most 15 seconds. Below it is
            what the last sync could not apply (!). Nothing of the list is applied, and
            nothing asks for a password
  updates   what happens with new versions of kubewarp, the last check, and what prevents
            an automatic update
  shell     PATH, the startup files, and this shell

Exit code 1: something that you need is missing or cannot be read.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w := env.Stdout
			fail := false
			fmt.Fprintln(w, version.String())
			p, err := paths.FromEnv(env.Getenv)
			if err != nil {
				return err
			}
			cfg, exists, err := config.Load(p.ConfigFile())
			switch {
			case err != nil:
				fmt.Fprintf(w, "✗ config   %s\n", clean.Text(err.Error()))
				return exitError{ExitError}
			case !exists || len(cfg.Clusters) == 0:
				fmt.Fprintf(w, "✗ config   no clusters in %s: run kubewarp import\n", p.ConfigFile())
				fail = true
			default:
				fmt.Fprintf(w, "✓ config   %s (%s)\n", p.ConfigFile(), plural(len(cfg.Clusters), "cluster"))
				for _, e := range configProblems(p) {
					fmt.Fprintf(w, "✗ config   %s\n", clean.Text(e.Error()))
					fail = true
				}
			}

			var missing []toolCheck
			for _, t := range checkTools(env, p, cfg) {
				fmt.Fprintln(w, t)
				if t.missing() {
					missing = append(missing, t)
					fail = true
				}
			}
			if cfg.Diagnostics.Teleport {
				if path, ok := tools.LookPath("tsh", env.Getenv("PATH")); ok {
					fmt.Fprintf(w, "✓ %-8s %s\n", "tsh", path)
				} else {
					fmt.Fprintf(w, "- %-8s not found; Teleport diagnosis cannot check the session\n", "tsh")
				}
			}

			if !doctorLists(cmd.Context(), env, p, cfg) {
				fail = true
			}

			doctorUpdates(env, p, cfg)
			if _, ok := tools.LookPath("kubewarp", env.Getenv("PATH")); !ok && env.Exe != "" {
				fmt.Fprintf(w, "✗ PATH     kubewarp is not in PATH: run %s setup\n", tilde(env, env.Exe))
				fail = true
			}
			senv := setupEnv(env)
			for _, t := range setup.Detect(senv) {
				st, err := setup.Status(t, setup.Options{})
				if err != nil {
					fmt.Fprintf(w, "✗ %-8s %s\n", t.Shell, err)
					fail = true
					continue
				}
				mark, how := "✓", ""
				if st == setup.Missing {
					mark = "-"
				} else if o, ok := setup.Installed(t); ok {
					st, how = setup.Current, " ("+o.Describe()+")"
				}
				fmt.Fprintf(w, "%s %-8s %s in %s%s\n", mark, t.Shell, st, tilde(env, t.File), how)
			}
			kc := env.Getenv("KUBECONFIG")
			switch {
			case kc == p.NoneFile():
				fmt.Fprintln(w, "✓ shell    integration loaded, no cluster selected")
			case current(env, p, cfg) != "":
				fmt.Fprintf(w, "✓ shell    integration loaded, %s selected\n", current(env, p, cfg))
			default:
				fmt.Fprintln(w, "- shell    integration not loaded in this shell: run kubewarp setup")
			}
			if len(missing) > 0 {
				fmt.Fprintln(w)
				for _, t := range missing {
					fmt.Fprint(w, tools.InstallHint(t.Name, env.GOOS, env.GOARCH))
				}
			}
			if fail {
				return exitError{ExitError}
			}
			return nil
		},
	}
}
