// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/profile"
	"github.com/nfp007/kubewarp/internal/setup"
	"github.com/nfp007/kubewarp/internal/shell"
	"github.com/nfp007/kubewarp/internal/tools"
)

func setupEnv(env Env) setup.Env {
	return setup.Env{
		Getenv:   env.Getenv,
		LookPath: func(sh string) bool { _, ok := tools.LookPath(sh, env.Getenv("PATH")); return ok },
		GOOS:     env.GOOS,
	}
}

// tilde shortens paths under the home directory for messages.
func tilde(env Env, path string) string {
	if h := env.Getenv("HOME"); h != "" {
		if rest, ok := strings.CutPrefix(path, h+"/"); ok {
			return "~/" + rest
		}
	}
	return path
}

type setupFlags struct {
	yes, remove, dryRun bool
	shells              []string
	opts                setup.Options
	// nameSet and guardSet: --name / --no-guard were given. Otherwise the installed
	// values are kept, and an interactive setup asks for the name.
	nameSet, guardSet bool
	// promptSet / promptRightSet: --prompt / --prompt-right were given.
	promptSet, promptRightSet bool
	addPath, addPathSet       bool   // --add-path
	firstRun                  bool   // ask first; do nothing if the shell is set up
	profile                   string // --profile: shared cluster list, file or https address
}

func setupCmd(env Env) *cobra.Command {
	var f setupFlags
	c := &cobra.Command{
		Use:   "setup",
		Short: "Set up the shell you run it from (fish, zsh or bash)",
		Long: `Load the kw function from the startup file of the shell you run this in (--shell
picks another one):

  fish  ~/.config/fish/conf.d/kubewarp.fish   (a file of its own)
  zsh   ~/.zshrc                               (a block between kubewarp markers)
  bash  ~/.bashrc (your login profile on macOS)   (a block between kubewarp markers)

Setup goes through seven steps and shows for each what it checked and what it does: shell,
PATH, prompt, startup file, clusters, the programs your clusters need, and updates. It asks
at most four things: whether to add kubewarp's directory to PATH (only if it is missing
there), how to show the selected cluster in your prompt, where your clusters come from (only
if there are new ones or the cluster list is empty): kubeconfigs, a file, or a team list to
follow, and what to do about new versions of kubewarp. Your prompt itself is not edited:
kubewarp init wraps it when the shell starts.

--profile adds the clusters of a shared list once, as your own, from a file or an https
address (see kubewarp import --help). To keep them up to date with the list, follow it
instead: choose that in the clusters step, or run kubewarp sync add.

--remove takes the integration out of every shell that has it.
Without a terminal nothing is changed unless --yes is given.`,
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			ctx := c.Context()
			f.nameSet, f.guardSet = c.Flags().Changed("name"), c.Flags().Changed("no-guard")
			f.promptSet, f.promptRightSet = c.Flags().Changed("prompt"), c.Flags().Changed("prompt-right")
			f.addPathSet = c.Flags().Changed("add-path")
			if f.firstRun {
				return firstRun(ctx, env)
			}
			return runSetup(ctx, env, f)
		},
	}
	c.Flags().BoolVarP(&f.yes, "yes", "y", false, "do not ask; use the defaults")
	c.Flags().BoolVar(&f.remove, "remove", false, "remove the integration")
	c.Flags().BoolVar(&f.dryRun, "dry-run", false, "show what would change")
	c.Flags().StringSliceVar(&f.shells, "shell", nil, "set up these shells instead of the current one (fish, zsh, bash)")
	c.Flags().StringVar(&f.opts.Name, "name", shell.DefaultFn, "name of the shell function")
	c.Flags().BoolVar(&f.opts.NoGuard, "no-guard", false, "do not wrap oc and kubectl")
	c.Flags().StringVar(&f.opts.Prompt, "prompt", "", "show the selected cluster in the prompt: plain, arrow or none")
	c.Flags().BoolVar(&f.opts.PromptRight, "prompt-right", false, "also show the kube context in the right prompt (fish, zsh)")
	c.Flags().BoolVar(&f.addPath, "add-path", false, "add kubewarp's directory to PATH (=false: never)")
	c.Flags().StringVar(&f.profile, "profile", "", "add the clusters of a shared list once: a file or an https address")
	c.Flags().BoolVar(&f.firstRun, "first-run", false, "ask whether to set up, unless done already (install script)")
	_ = c.Flags().MarkHidden("first-run")
	return c
}

// asker reads yes/no answers from stdin; prompts go to stderr (stdout may be evaluated).
type asker struct {
	env Env
	yes bool
	in  *bufio.Reader
	eof bool // the input ended: no more answers
}

// ask returns the answer, or ok=false when there is no terminal to ask on.
func (a *asker) ask(question string) (answer, ok bool) { return a.question(question, true) }

// askNo is ask for what must not happen by just pressing Enter, or without asking: only a
// typed yes counts.
func (a *asker) askNo(question string) bool {
	if a.yes {
		return false
	}
	yes, _ := a.question(question, false)
	return yes
}

func (a *asker) question(question string, def bool) (answer, ok bool) {
	if a.yes {
		return true, true
	}
	if !a.env.Interactive {
		return false, false
	}
	choice := "[Y/n]"
	if !def {
		choice = "[y/N]"
	}
	fmt.Fprintf(a.env.Stderr, "%s %s ", question, choice)
	line, err := a.in.ReadString('\n')
	if err != nil && line == "" {
		a.eof = true
		fmt.Fprintln(a.env.Stderr)
		return false, true
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "":
		return def, true
	case "y", "yes":
		return true, true
	}
	return false, true
}

// text asks for a line of text; empty input returns def, as does having no terminal.
func (a *asker) text(question, def string) string {
	if a.yes || !a.env.Interactive {
		return def
	}
	if def != "" {
		question += " [" + def + "]"
	}
	fmt.Fprintf(a.env.Stderr, "%s: ", question)
	line, err := a.in.ReadString('\n')
	if err != nil && line == "" {
		a.eof = true
		fmt.Fprintln(a.env.Stderr)
		return def
	}
	if line = strings.TrimSpace(line); line != "" {
		return line
	}
	return def
}

var fnNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// ownPrograms cannot name the switch function: the guard defines functions for oc and
// kubectl, and the integration calls kubewarp.
var ownPrograms = []string{tools.OC, tools.Kubectl, "kubewarp"}

// validFnName reports whether name works as the switch function in fish, bash and zsh.
func validFnName(name string) bool {
	return fnNameRE.MatchString(name) && !slices.Contains(ownPrograms, name)
}

// checkFnName is validFnName for --name, with the reason.
func checkFnName(name string) error {
	switch {
	case slices.Contains(ownPrograms, name):
		return usagef("invalid function name %q: %s is a program that kubewarp needs; use another name, such as %s", name, name, shell.DefaultFn)
	case !validFnName(name):
		return usagef("invalid function name %q (letters, digits, _ and -; not first: a digit or -)", name)
	}
	return nil
}

// keepInstalled keeps the installed name and guard setting unless flags set them.
func keepInstalled(targets []setup.Target, f *setupFlags) {
	for _, t := range targets {
		if o, ok := setup.Installed(t); ok {
			if !f.nameSet && validFnName(o.Name) { // older versions let oc and kubectl through
				f.opts.Name = o.Name
			}
			if !f.guardSet {
				f.opts.NoGuard = o.NoGuard
			}
			break
		}
	}
}

// currentShell returns the shell kubewarp was started from, else the login shell, else "".
func currentShell(env Env) string {
	if env.ParentShell != nil {
		if sh := env.ParentShell(); sh != "" {
			return sh
		}
	}
	if sh := filepath.Base(env.Getenv("SHELL")); shell.Supported(sh) {
		return sh
	}
	return ""
}

// setupTargets returns the shells to work on: those given by --shell; for --remove every
// detected one; else the current shell.
func setupTargets(env Env, f setupFlags) ([]setup.Target, error) {
	senv := setupEnv(env)
	shells := f.shells
	if len(shells) == 0 {
		if f.remove {
			return setup.Detect(senv), nil
		}
		sh := currentShell(env)
		if sh == "" {
			return nil, usagef("cannot tell which shell you use; pass --shell fish, zsh or bash")
		}
		shells = []string{sh}
	}
	var targets []setup.Target
	for _, sh := range shells {
		if !shell.Supported(sh) {
			return nil, usagef("unsupported shell %q (one of %s)", sh, strings.Join(shell.Shells, ", "))
		}
		targets = append(targets, setup.Target{Shell: sh, File: setup.File(senv, sh)})
	}
	return targets, nil
}

// firstRun offers the setup for the current shell, unless it is set up already. An
// integration that cannot load, because kubewarp is not in PATH, does not count.
func firstRun(ctx context.Context, env Env) error {
	f := setupFlags{opts: setup.Options{Name: shell.DefaultFn}}
	targets, err := setupTargets(env, f)
	if err != nil {
		return err
	}
	t := targets[0]
	_, inPath := tools.LookPath("kubewarp", env.Getenv("PATH"))
	if o, ok := setup.Installed(t); ok && (inPath || o.Path != "" || env.Exe == "") {
		fmt.Fprintf(env.Stderr, "✓ %s is already set up (%s)\n", t.Shell, tilde(env, t.File))
		fmt.Fprintln(env.Stderr, "  to check or change it: kubewarp setup")
		return nil
	}
	a := &asker{env: env, in: bufio.NewReader(env.Stdin)}
	fmt.Fprintln(env.Stderr, "Setup checks your shell, PATH, prompt, clusters and the programs they need.")
	fmt.Fprintln(env.Stderr, "It shows every check and what it does about it.")
	yes, _ := a.ask(fmt.Sprintf("Set up kubewarp for %s now?", t.Shell))
	if !yes {
		cmd := "kubewarp"
		if !inPath && env.Exe != "" {
			cmd = tilde(env, env.Exe)
		}
		fmt.Fprintf(env.Stderr, "Later: %s setup\n", cmd)
		return nil
	}
	env.Stdin = a.in // keep what the reader has buffered
	return runSetup(ctx, env, f)
}

// targetOptions returns the options for t: no prompt hook under Powerlevel10k, no
// right prompt in bash (it has none).
func targetOptions(t setup.Target, o setup.Options) setup.Options {
	if o.Prompt != "" && o.Prompt != shell.PromptNone && setup.UsesP10k(t) {
		o.Prompt, o.PromptRight = "", false
	}
	if t.Shell == "bash" {
		o.PromptRight = false
	}
	return o
}

func runSetup(ctx context.Context, env Env, f setupFlags) error {
	if err := checkFnName(f.opts.Name); err != nil {
		return err
	}
	if f.promptSet && !slices.Contains(shell.PromptStyles, f.opts.Prompt) {
		return usagef("invalid prompt style %q (%s)", f.opts.Prompt, strings.Join(shell.PromptStyles, ", "))
	}
	if f.promptRightSet && f.opts.PromptRight && f.promptSet && f.opts.Prompt == shell.PromptNone {
		return usagef("--prompt-right needs --prompt plain or arrow")
	}
	if f.remove && f.profile != "" {
		return usagef("--remove and --profile do not go together")
	}
	targets, err := setupTargets(env, f)
	if err != nil {
		return err
	}
	p, err := paths.FromEnv(env.Getenv)
	if err != nil {
		return err
	}
	// Before anything is asked or changed: a file that cannot be read, or whose kubewarp
	// block is not complete.
	for _, t := range targets {
		if _, err := setup.Status(t, f.opts); err != nil {
			return err
		}
	}
	w := env.Stderr
	a := &asker{env: env, yes: f.yes || f.dryRun, in: bufio.NewReader(env.Stdin)}
	keepInstalled(targets, &f)
	if f.remove {
		return removeSetup(env, a, targets, f)
	}
	var prof *profile.Profile
	if f.profile != "" { // before anything is changed
		if prof, err = loadProfile(ctx, env, f.profile); err != nil {
			return err
		}
	}

	st := &steps{w: w, of: 7}
	fmt.Fprintln(w, "kubewarp setup")
	shellStep(st, targets, len(f.shells) > 0)
	pathStep(env, a, st, targets, &f)
	promptStep(env, a, st, targets, &f)
	changed, err := startupStep(env, a, st, targets, f)
	if err != nil {
		return err
	}
	if !f.dryRun {
		if err := ensureNone(p); err != nil {
			return err
		}
	}
	clustersErr := clustersStep(ctx, env, a, st, p, prof, f.dryRun)
	toolsStep(env, st, p)
	updatesErr := updatesStep(env, a, st, p, errors.Is(clustersErr, errStopped))
	if clustersErr == nil {
		clustersErr = updatesErr
	}
	if f.dryRun {
		fmt.Fprintln(w, "\nDry run: nothing was changed.")
		return clustersErr
	}
	if legacy := setup.Legacy(setupEnv(env)); len(legacy) > 0 && slices.Contains(changed, "fish") {
		fmt.Fprintln(w, "\nFiles of the old ks shell tool are still installed. Where kubewarp defines a function")
		fmt.Fprintln(w, "of the same name (oc and kubectl with the guard on), kubewarp's takes precedence;")
		fmt.Fprintln(w, "remove these files once you no longer need them (remove the calls to old prompt")
		fmt.Fprintln(w, "functions first: they use some of these):")
		for _, l := range legacy {
			fmt.Fprintln(w, "  "+tilde(env, l))
		}
	}
	if len(changed) > 0 {
		next, does := f.opts.Name, "pick a cluster"
		if cfg, _, err := config.Load(p.ConfigFile()); err == nil && len(cfg.Clusters) == 0 {
			next, does = f.opts.Name+" new", "add your first cluster"
		}
		reload := "exec " + changed[0]
		if changed[0] == "bash" && env.GOOS == "darwin" {
			reload += " -l" // .bash_profile is read by login shells only
		}
		fmt.Fprintf(w, "\nDone. Now run:\n  %-12s load it in this shell (new shells have it)\n  %-12s %s\n", reload, next, does)
	} else {
		fmt.Fprintln(w, "\nDone.")
	}
	return clustersErr
}

// removeSetup takes the integration out of targets.
func removeSetup(env Env, a *asker, targets []setup.Target, f setupFlags) error {
	w := env.Stderr
	var skipped []string
	for _, t := range targets {
		st, err := setup.Status(t, f.opts)
		if err != nil {
			return err
		}
		if st == setup.Missing {
			continue
		}
		file := tilde(env, t.File)
		if !a.yes && !env.Interactive {
			skipped = append(skipped, t.Shell)
			continue
		}
		if yes, _ := a.ask(fmt.Sprintf("Remove the %s integration from %s?", t.Shell, file)); !yes {
			continue
		}
		if f.dryRun {
			fmt.Fprintf(w, "would remove from %s:\n%s", file, setup.Preview(t, f.opts, true))
			continue
		}
		if err := setup.Apply(t, f.opts, true); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		fmt.Fprintf(w, "✓ %s removed from %s\n", t.Shell, file)
	}
	if len(skipped) > 0 {
		fmt.Fprintf(w, "no terminal to ask: %s not changed; run kubewarp setup --remove --yes\n", strings.Join(skipped, ", "))
		return exitError{ExitError}
	}
	return nil
}

// needsSetup reports whether no detected shell has the integration yet.
func needsSetup(env Env) bool {
	targets := setup.Detect(setupEnv(env))
	for _, t := range targets {
		if st, err := setup.Status(t, setup.Options{}); err != nil || st != setup.Missing {
			return false
		}
	}
	return len(targets) > 0
}
