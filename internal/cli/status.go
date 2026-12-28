package cli

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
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
	var names bool
	c := &cobra.Command{
		Use:     "list [name]...",
		Aliases: []string{"ls"},
		Short:   "Check all (or the named) clusters now and list them",
		Long: `Ask every cluster (or the named ones) for its status now and list them. It never logs in.
Instead of a name you can give the number from the # column.

--names prints only the names, without asking the clusters.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, cfg, err := load(env)
			if err != nil {
				return err
			}
			only, err := clusterNames(env, cfg, args)
			if err != nil {
				return err
			}
			wanted := func(name string) bool { return len(only) == 0 || slices.Contains(only, name) }
			if names {
				for _, cl := range cfg.Clusters {
					if wanted(cl.Name) {
						fmt.Fprintln(env.Stdout, cl.Name)
					}
				}
				return nil
			}
			return runList(cmd.Context(), env, p, cfg, wanted)
		},
	}
	c.Flags().BoolVar(&names, "names", false, "print only the names")
	return c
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
	var nodes bool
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

Exit codes: 0 ok, 1 authentication failed, 2 cluster unreachable, 3 usage.`,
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
			cl, err := findCluster(env, cfg, name)
			if err != nil {
				return err
			}
			ctx := context.Background()
			if timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
			code := runLogin(ctx, env, p, cfg, cl)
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
	c.Flags().DurationVar(&timeout, "timeout", 0, "give up after this long (e.g. 280s); 0 = no limit")
	return c
}

// runLogin checks cl, logs in if needed and prints the outcome to stderr. It returns the
// exit code.
func runLogin(ctx context.Context, env Env, p paths.Paths, cfg *config.Config, cl config.Cluster) int {
	chk := newChecker(env, p, cfg)
	cl, ok := allowProgram(env, p, chk, cl)
	if !ok {
		return check.CodeAuth
	}
	out, err := chk.Login(ctx, cl, check.IO{Stdin: env.Stdin, Stdout: env.Stderr, Stderr: env.Stderr})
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
		Short: "Check kubewarp's setup: config, oc/kubectl, shell integration",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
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
				fmt.Fprintf(w, "✓ config   %s (%d clusters)\n", p.ConfigFile(), len(cfg.Clusters))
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

			if _, ok := tools.LookPath("kubewarp", env.Getenv("PATH")); !ok && env.Exe != "" {
				fmt.Fprintf(w, "✗ PATH     kubewarp is not in PATH: run %s setup\n", tilde(env, env.Exe))
				fail = true
			}
			senv := setupEnv(env)
			for _, t := range setup.Detect(senv) {
				st, err := setup.Status(t, setup.Options{})
				if err != nil {
					st = err.Error()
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
