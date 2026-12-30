// SPDX-License-Identifier: GPL-3.0-or-later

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
	"github.com/nfp007/kubewarp/internal/config"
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
			env, args := env, args
			if i := slices.Index(args, "--no-sync"); i >= 0 && syncs(args) {
				env, args = withoutSync(env), slices.Delete(slices.Clone(args), i, i+1)
			}
			command := func(env Env) error {
				env.Stdout = env.Stderr
				root := newRoot(env)
				root.SetArgs(args)
				return root.Execute()
			}
			switch {
			case len(args) == 0:
				return shellFollow(env, sh, func(env Env) error { return shellMenu(env, sh, openSwitch, "") })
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
				return shellFollow(env, sh, func(env Env) error { return shellMenu(env, sh, mode, name) })
			case (args[0] == "list" || args[0] == "ls") && !slices.ContainsFunc(args, func(a string) bool {
				return a == "-h" || strings.HasPrefix(a, "--help") || strings.HasPrefix(a, "--names")
			}):
				return withNews(env, true, func() error { return shellFollow(env, sh, command) })
			case args[0] == "sync" || slices.Contains(autoCommands, args[0]):
				return shellFollow(env, sh, command)
			case slices.Contains(ksSubcommands, args[0]):
				return command(env)
			case len(args) > 1:
				return usagef("usage: %s [name | number | none | manage | new | %s]", fnName(env), joinBar(ksSubcommands))
			}
			return withNews(env, false, func() error {
				return shellFollow(env, sh, func(env Env) error { return shellSelect(env, sh, args[0]) })
			})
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
	{"export <file> [name]...", "write a cluster list for your team, without credentials"},
	{"sync [--dry-run]", "apply the changes of the shared lists you follow; --dry-run only shows them"},
	{"sync [add|remove|list|restore]", "follow a shared list, stop following it, show the lists, bring back a cluster"},
	{"sync [on|notify|off] [list]", "set what the menu, a name, list and login do with changes: apply, only say so, nothing"},
	{"clone <name> <new name>", "copy a cluster as one of your own; --with-login copies its login too"},
	{"doctor", "check the setup: config, programs, shared lists, shell"},
	{"setup", "set up your shell, the prompt and the clusters"},
	{"manage", "add, clone, rename, recolour, reorder, delete clusters"},
	{"new [name]", "create a cluster (browser login for OpenShift)"},
	{"update [--check]", "update kubewarp to the latest release; --check only looks"},
	{"update [notify|auto|off]", "set what happens once a day when there is a new version: say so, install it, never look"},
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
	fmt.Fprintf(&b, "--no-sync with the menu, a name, list or login: %s.\n", noSyncUsage)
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

var ksSubcommands = []string{"list", "ls", "import", "export", "sync", "clone", "login", "doctor", "setup", "version", "update", "uninstall"}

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

// autoCommands are the commands that sync first. The others that do are the menu and a name.
var autoCommands = []string{"list", "ls", "login"}

// syncs reports whether kw with args syncs the lists, so that --no-sync has a meaning.
func syncs(args []string) bool {
	i := slices.IndexFunc(args, func(a string) bool { return a != "--no-sync" })
	return i < 0 || !slices.Contains(ksSubcommands, args[i]) || slices.Contains(autoCommands, args[i])
}

// shellSelect switches to name, or to the cluster with that number.
func shellSelect(env Env, sh, name string) error {
	p, cfg, err := load(env)
	if err != nil {
		return err
	}
	cl, synced, err := known(env, p, cfg, name)
	if err != nil {
		return err
	}
	var a *autosync
	if !synced {
		a = beginSync(env, p, cfg, syncSwitch, true)
	}
	return switchTo(env, sh, p, cfg, cl, a, false)
}

// switchTo switches to cl. a is the sync that runs meanwhile, nil if there is none.
// certAnswered: the user decided about its certificate in the menu, so the switch does not
// ask again.
func switchTo(env Env, sh string, p paths.Paths, cfg *config.Config, cl config.Cluster, a *autosync, certAnswered bool) error {
	defer a.stop()
	chk := newChecker(env, p, cfg)
	fresh := func() bool {
		e, ok := status.Read(p.StatusDir(), cl.Name)
		return ok && !check.Stale(e, ok, timeNow()) && e.Detail != check.LoginNotChecked
	}
	cl, err := choose(p, cl)
	if err != nil {
		return err
	}
	was := cl
	cl, seen, err := a.beside(context.Background(), chk, cl, !fresh())
	if err != nil {
		return err
	}
	path := p.KubeConfig(cl.Name)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("cluster %q: %w", cl.Name, err)
	}
	// Before the switch: once selected, any oc or kubectl command would run the program.
	cl, ok := allowProgram(env, p, chk, cl)
	if !ok {
		return exitError{check.CodeAuth}
	}
	env.Interactive = env.Interactive && (!certAnswered || cl.Name != was.Name)
	if _, err := io.WriteString(env.Stdout, shell.Select(sh, path, cl.Name)); err != nil {
		return err
	}
	_, _ = lipgloss.Fprintln(env.Stderr, "→ "+menu.ColorStyle(cl.ColorOf()).Render(cl.Name))

	// Trust a fresh valid result; otherwise check and log in if needed.
	if seen == nil && fresh() {
		return nil
	}
	if code := runLogin(context.Background(), env, p, cfg, cl, seen); code != check.CodeOK {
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
		if a := beginSync(env, p, cfg, syncList, true); a != nil {
			if err := a.finish(); err != nil {
				return err
			}
			a.print()
			if cfg, err = newStore(p).Load(); err != nil {
				return err
			}
			env = withoutSync(env)
		}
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
	if mode == openSwitch {
		warnings = append(warnings, lookForUpdate(env).lines(true)...)
	}
	rowsOf := func(cfg *config.Config) []menu.Row {
		missing = missingTools(env, cfg)
		rows := buildRows(p, cfg)
		for i, r := range rows {
			if t := check.Tool(r.Type); slices.Contains(missing, t) && r.State != status.Broken {
				rows[i].State, rows[i].Detail = "", (&check.MissingToolError{Tool: t}).Error()
			}
		}
		return rows
	}
	rows := rowsOf(cfg)
	selected, _ := cfg.Find(current(env, p, cfg))
	var auto *autosync
	if mode != openCreate { // nothing but a dialog, during which nothing may change
		auto = beginSync(env, p, cfg, syncMenu, false)
	}
	defer auto.stop()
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
	ops.Sync = auto.inMenu(selected, rowsOf)
	m := menu.New(rows, selected.Name, keys, ops).WithWarnings(warnings).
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
	if res.Kind == menu.Selected {
		cfg, err := newStore(p).Load()
		if err != nil {
			return err
		}
		i := slices.IndexFunc(buildRows(p, cfg), func(r menu.Row) bool { return r.ID == res.ID && (res.ID != "" || r.Name == res.Name) })
		if i < 0 {
			return fmt.Errorf("%s was changed or removed while the menu was open; nothing was selected", res.Name)
		}
		if auto != nil {
			auto.r.Within(syncSwitch)
		}
		return switchTo(env, sh, p, cfg, cfg.Clusters[i], auto, res.CertAnswered)
	}
	if auto != nil && auto.done {
		auto.print() // what the menu showed is gone with it
	}
	auto.stop()
	switch {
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
		fmt.Fprintln(env.Stderr, "The selected cluster was deleted.")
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
