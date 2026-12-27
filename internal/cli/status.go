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

func checkCmd(env Env) *cobra.Command {
	return &cobra.Command{
		Use:   "check [name ...]",
		Short: "Check the login status of all (or the named) clusters now",
		RunE: func(_ *cobra.Command, args []string) error {
			p, cfg, err := load(env)
			if err != nil {
				return err
			}
			targets := cfg.Clusters
			if len(args) > 0 {
				targets = nil
				for _, n := range args {
					cl, ok := cfg.Find(n)
					if !ok {
						return fmt.Errorf("unknown cluster %q", n)
					}
					targets = append(targets, cl)
				}
			}
			chk := newChecker(env, p, cfg)
			results := make([]status.Entry, len(targets))
			errs := make([]error, len(targets))
			var wg sync.WaitGroup
			for i, cl := range targets {
				wg.Go(func() { results[i], errs[i] = chk.Check(context.Background(), cl) })
			}
			wg.Wait()

			var missing []string
			tw := tabwriter.NewWriter(env.Stdout, 0, 0, 2, ' ', 0)
			for i, cl := range targets {
				st, detail := results[i].State, results[i].Detail
				if t, ok := check.IsMissingTool(errs[i]); ok {
					st, detail = "-", t+" not installed"
					if !slices.Contains(missing, t) {
						missing = append(missing, t)
					}
				} else if errs[i] != nil {
					st, detail = "-", errs[i].Error()
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\n", cl.Name, st, detail)
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			printHints(env, missing)
			return nil
		},
	}
}

func loginCmd(env Env) *cobra.Command {
	var nodes bool
	var timeout time.Duration
	c := &cobra.Command{
		Use:   "login [name]",
		Short: "Check a cluster (default: the selected one) and log in to OpenShift if the session expired",
		Long: `Check a cluster and, if its OpenShift session expired, run the browser login
(oc login -w) and check again.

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
			cl, ok := cfg.Find(name)
			if !ok {
				return usagef("unknown cluster %q", name)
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
		mark = menu.StateStyle(out.Entry.State).Render("✗ " + out.Entry.State)
	}
	_, _ = lipgloss.Fprintf(env.Stderr, "%s %s: %s\n", mark, name, out.Message)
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
	cmd.Stdout, cmd.Stderr = env.Stderr, env.Stderr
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
				fmt.Fprintf(w, "✗ config   %v\n", err)
				return exitError{ExitError}
			case !exists || len(cfg.Clusters) == 0:
				fmt.Fprintf(w, "✗ config   no clusters in %s: run kubewarp import\n", p.ConfigFile())
				fail = true
			default:
				fmt.Fprintf(w, "✓ config   %s (%d clusters)\n", p.ConfigFile(), len(cfg.Clusters))
				for _, e := range configProblems(p) {
					fmt.Fprintf(w, "✗ config   %v\n", e)
					fail = true
				}
			}

			count := map[string]int{}
			for _, cl := range cfg.Clusters {
				count[check.Tool(cl.Type)]++
			}
			var missing []string
			for _, t := range []string{tools.OC, tools.Kubectl} {
				path, ok := tools.LookPath(t, env.Getenv("PATH"))
				switch {
				case ok:
					fmt.Fprintf(w, "✓ %-8s %s\n", t, path)
				case count[t] > 0:
					fmt.Fprintf(w, "✗ %-8s not found; needed for %d cluster(s)\n", t, count[t])
					missing = append(missing, t)
					fail = true
				default:
					fmt.Fprintf(w, "- %-8s not found; not needed by your clusters\n", t)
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
					fmt.Fprint(w, tools.InstallHint(t, env.GOOS, env.GOARCH))
				}
			}
			if fail {
				return exitError{ExitError}
			}
			return nil
		},
	}
}
