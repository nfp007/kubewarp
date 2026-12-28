package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/spf13/cobra"

	"github.com/nfp007/kubewarp/internal/check"
	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/keymap"
	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/shell"
	"github.com/nfp007/kubewarp/internal/status"
	"github.com/nfp007/kubewarp/internal/version"
)

// shellCmd is what the kw function calls. Its stdout is evaluated by the shell, so only
// selection code is written there; everything else goes to stderr.
func shellCmd(env Env) *cobra.Command {
	return &cobra.Command{
		Use:                "shell fish|bash|zsh [name | number | none | subcommand ...]",
		Short:              "Backend of the kw shell function",
		Hidden:             true,
		DisableFlagParsing: true,
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 && args[0] == "complete" {
				return complete(env, args[1:])
			}
			if len(args) == 0 || !shell.Supported(args[0]) {
				return usagef("usage: kubewarp shell fish|bash|zsh [args]")
			}
			sh, args := args[0], args[1:]
			quiet := env
			quiet.Stdout = env.Stderr
			switch {
			case len(args) == 0:
				return shellMenu(env, sh, openSwitch, "")
			case slices.Contains([]string{"none", "manage", "new"}, args[0]) && len(args) > 1 &&
				slices.Contains([]string{"-h", "--help"}, args[1]): // no cobra commands, so no help of their own
				fmt.Fprint(env.Stderr, shellHelp(fnName(env)))
				return nil
			case args[0] == "none":
				return shellUnselect(env, sh)
			case slices.Contains([]string{"-h", "--help", "help"}, args[0]):
				fmt.Fprint(env.Stderr, shellHelp(fnName(env)))
				return nil
			case args[0] == "--version":
				fmt.Fprintln(env.Stderr, version.String())
				return nil
			case args[0] == "manage" || args[0] == "new":
				mode, name, ok := manageArgs(args)
				if !ok {
					return usagef("usage: %s manage | %s new [name]", fnName(env), fnName(env))
				}
				return shellMenu(env, sh, mode, name)
			case slices.Contains(ksSubcommands, args[0]):
				root := newRoot(quiet)
				root.SetArgs(args)
				return root.Execute()
			case len(args) > 1:
				return usagef("usage: %s [name | number | none | manage | new | %s]", fnName(env), joinBar(ksSubcommands))
			}
			return shellSelect(env, sh, args[0], false)
		},
	}
}

// ksHelp is what kw help prints. A test compares it with the commands that exist: the first
// column starts with the command, or with several separated by commas.
var ksHelp = [][2]string{
	{"", "menu"},
	{"<name>", "switch to a cluster (and log in if its session expired)"},
	{"<number>", "the same, with its number from the list"},
	{"none", "select no cluster"},
	{"login [name] [--nodes]", "check the selected (or named) cluster, log in if needed; --nodes lists its nodes"},
	{"list, ls [name]...", "check all (or the named) clusters now and list them"},
	{"import [source]", "add new ~/.kube/config.<name> files, a kubeconfig with one or many clusters, or a shared list"},
	{"export <file> [name]...", "write a cluster list for your team, without logins"},
	{"doctor", "check the setup (config, oc, kubectl)"},
	{"setup", "set up your shell, the prompt and the clusters"},
	{"manage", "add, rename, recolour, reorder, delete clusters"},
	{"new [name]", "create a cluster (browser login for OpenShift)"},
	{"update [--check]", "update kubewarp to the latest release; --check only looks"},
	{"uninstall", "remove kubewarp and its shell setup"},
	{"version", "show the version"},
	{"help", "show this help"},
}

func shellHelp(fn string) string {
	var b strings.Builder
	w := 0
	for _, h := range ksHelp {
		w = max(w, len(strings.TrimSpace(fn+" "+h[0])))
	}
	for _, h := range ksHelp {
		fmt.Fprintf(&b, "%-*s  %s\n", w, strings.TrimSpace(fn+" "+h[0]), h[1])
	}
	fmt.Fprintf(&b, "\n%s <command> --help shows all options.\n", fn)
	b.WriteString("Only as kubewarp <command>: config check, init, prompt.\n")
	return b.String()
}

// fnName is the name of the user's switch function, passed in by the function as
// KUBEWARP_FN; the default outside the function.
func fnName(env Env) string {
	if n := env.Getenv("KUBEWARP_FN"); validFnName(n) {
		return n
	}
	return shell.DefaultFn
}

var ksSubcommands = []string{"list", "ls", "import", "export", "login", "doctor", "setup", "version", "update", "uninstall"}

func joinBar(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += " | "
		}
		out += v
	}
	return out
}

// shellSelect switches to name, or to the cluster with that number. certAnswered: the user decided about its certificate in the
// menu, so the switch does not ask again.
func shellSelect(env Env, sh, name string, certAnswered bool) error {
	p, cfg, err := load(env)
	if err != nil {
		return err
	}
	cl, err := findCluster(env, cfg, name)
	if err != nil {
		return err
	}
	path := p.KubeConfig(cl.Name)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("cluster %q: %w", cl.Name, err)
	}
	// Before the switch: once selected, any oc or kubectl command would run the program.
	cl, ok := allowProgram(env, p, newChecker(env, p, cfg), cl)
	if !ok {
		return exitError{check.CodeAuth}
	}
	env.Interactive = env.Interactive && !certAnswered
	if _, err := io.WriteString(env.Stdout, shell.Select(sh, path, cl.Name)); err != nil {
		return err
	}
	_, _ = lipgloss.Fprintln(env.Stderr, "→ "+menu.ColorStyle(cl.ColorOf()).Render(cl.Name))

	// Trust a fresh valid result; otherwise check and log in if needed.
	if e, ok := status.Read(p.StatusDir(), cl.Name); ok && !check.Stale(e, ok, timeNow()) && e.Detail != check.LoginNotChecked {
		return nil
	}
	if code := runLogin(context.Background(), env, p, cfg, cl); code != check.CodeOK {
		return exitError{code}
	}
	return nil
}

func shellUnselect(env Env, sh string) error {
	p, err := paths.FromEnv(env.Getenv)
	if err != nil {
		return err
	}
	if err := ensureNone(p); err != nil {
		return err
	}
	if _, err := io.WriteString(env.Stdout, shell.Unselect(sh, p.NoneFile())); err != nil {
		return err
	}
	fmt.Fprintln(env.Stderr, "no cluster selected")
	return nil
}

func shellMenu(env Env, sh string, mode manageMode, newName string) error {
	p, cfg, err := load(env)
	if err != nil {
		return err
	}
	if len(cfg.Clusters) == 0 && mode == openSwitch {
		fmt.Fprintf(env.Stderr, "No clusters yet; let's create one (or: %s import).\n", fnName(env))
		mode = openCreate
	}
	keys, errs := keymap.Build(keymap.MenuSwitch, cfg.Keys[keymap.MenuSwitch])
	for _, e := range errs {
		fmt.Fprintln(env.Stderr, "kubewarp: warning:", e)
	}

	missing := missingTools(env, cfg)
	var warnings []string
	for _, t := range missing {
		warnings = append(warnings, fmt.Sprintf("%s not found: those clusters are not checked (%s doctor)", t, fnName(env)))
	}
	for _, t := range checkTools(env, p, cfg) {
		if t.missing() && len(t.Clusters) > 0 {
			names := t.Clusters
			if len(names) > 3 {
				names = append(slices.Clone(names[:3]), "…")
			}
			warnings = append(warnings, fmt.Sprintf("%s not found: login program of %s (%s doctor)", clean.Short(t.Name, 60), strings.Join(names, ", "), fnName(env)))
		}
	}
	rows := buildRows(p, cfg)
	for i, r := range rows {
		if t := check.Tool(r.Type); slices.Contains(missing, t) && r.State != status.Broken {
			rows[i].State, rows[i].Detail = "", (&check.MissingToolError{Tool: t}).Error()
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	chk := newChecker(env, p, cfg)
	store := newStore(p)
	ops := &menu.Ops{
		Ctx: ctx,
		Check: func(ctx context.Context, name string) (string, string) {
			cl, ok := liveCluster(store, name)
			if !ok {
				return "", ""
			}
			e, err := chk.Check(ctx, cl)
			if err != nil {
				return "", err.Error()
			}
			return e.State, e.Detail
		},
		// Logins started with r run in parallel without a terminal. One that needs input,
		// such as a device code, is rerun by the menu with the terminal.
		Login: func(ctx context.Context, name string) (string, string, bool) {
			cl, ok := liveCluster(store, name)
			if !ok {
				return "", "", false
			}
			out, err := chk.Login(ctx, cl, check.IO{Stdout: io.Discard, Stderr: io.Discard})
			if err != nil {
				return "", err.Error(), false
			}
			state, detail := outcomeRow(out)
			return state, detail, out.NeedsTerminal
		},
		LoginTerminal: func(ctx context.Context, name string, in io.Reader, w io.Writer) (string, string) {
			cl, ok := liveCluster(store, name)
			if !ok {
				return "", ""
			}
			out, err := chk.Login(ctx, cl, check.IO{Stdin: in, Stdout: w, Stderr: w})
			if err != nil {
				return "", err.Error()
			}
			return outcomeRow(out)
		},
		Skip: func(r menu.Row) bool { return slices.Contains(missing, check.Tool(r.Type)) },
	}
	ops.Cert, ops.ResolveCert = certOps(store, chk)
	m := menu.New(rows, current(env, p, cfg), keys, ops).WithWarnings(warnings).
		WithTitle(fnName(env) + " — switch kube config")
	m = withManage(env, p, cfg, chk, m, mode, newName)
	res, err := env.RunMenu(m)
	cancel() // stop checks and logins still running
	if err != nil {
		return err
	}
	if res.Message != "" {
		fmt.Fprintln(env.Stderr, "✓", res.Message)
	}
	switch {
	case res.Kind == menu.Selected:
		return shellSelect(env, sh, res.Name, res.CertAnswered)
	case res.Kind == menu.Unselect:
		return shellUnselect(env, sh)
	case res.CurrentChanged && res.Current != "":
		// The selected cluster was renamed: follow it (no check; nothing else changed).
		if _, err := io.WriteString(env.Stdout, shell.Select(sh, p.KubeConfig(res.Current), res.Current)); err != nil {
			return err
		}
		fmt.Fprintf(env.Stderr, "The selected cluster is now %s.\n", res.Current)
		return nil
	case res.CurrentChanged:
		fmt.Fprintln(env.Stderr, "The selected cluster was deleted; no cluster selected.")
		return shellUnselect(env, sh)
	}
	return nil
}

// outcomeRow is the menu state and detail for a login outcome: the reason it failed, or
// the entry detail (the user name) when it worked.
func outcomeRow(out check.Outcome) (state, detail string) {
	if out.Code != check.CodeOK {
		return out.Entry.State, out.Message
	}
	return out.Entry.State, out.Entry.Detail
}
