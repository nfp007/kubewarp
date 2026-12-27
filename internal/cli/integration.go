package cli

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/importer"
	"github.com/nfp007/kubewarp/internal/keymap"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/paths"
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
	addPath, addPathSet       bool // --add-path
	firstRun                  bool // ask first; do nothing if the shell is set up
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
  bash  ~/.bashrc (~/.bash_profile on macOS)   (a block between kubewarp markers)

Setup asks at most three things: whether to add kubewarp's directory to PATH (only if it
is missing there), how to show the selected cluster in your prompt, and whether to import
existing kubeconfigs (only while the cluster list is empty). Your prompt itself is not
edited: kubewarp init wraps it when the shell starts.

--remove takes the integration out of every shell that has it.
Without a terminal nothing is changed unless --yes is given.`,
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			f.nameSet, f.guardSet = c.Flags().Changed("name"), c.Flags().Changed("no-guard")
			f.promptSet, f.promptRightSet = c.Flags().Changed("prompt"), c.Flags().Changed("prompt-right")
			f.addPathSet = c.Flags().Changed("add-path")
			if f.firstRun {
				return firstRun(env)
			}
			return runSetup(env, f)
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
	c.Flags().BoolVar(&f.firstRun, "first-run", false, "ask whether to set up, unless done already (install script)")
	_ = c.Flags().MarkHidden("first-run")
	return c
}

// asker reads yes/no answers from stdin; prompts go to stderr (stdout may be evaluated).
type asker struct {
	env Env
	yes bool
	in  *bufio.Reader
}

// ask returns the answer, or ok=false when there is no terminal to ask on.
func (a *asker) ask(question string) (answer, ok bool) {
	if a.yes {
		return true, true
	}
	if !a.env.Interactive {
		return false, false
	}
	fmt.Fprintf(a.env.Stderr, "%s [Y/n] ", question)
	line, err := a.in.ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(a.env.Stderr)
		return false, true
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "", "y", "yes":
		return true, true
	}
	return false, true
}

// text asks for a line of text; empty input returns def. ok=false without a terminal.
func (a *asker) text(question, def string) (answer string, ok bool) {
	if a.yes || !a.env.Interactive {
		return def, false
	}
	fmt.Fprintf(a.env.Stderr, "%s [%s]: ", question, def)
	line, err := a.in.ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(a.env.Stderr)
		return def, true
	}
	if line = strings.TrimSpace(line); line != "" {
		return line, true
	}
	return def, true
}

var fnNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// validFnName reports whether name works as a function name in fish, bash and zsh.
func validFnName(name string) bool { return fnNameRE.MatchString(name) }

// keepInstalled keeps the installed name and guard setting unless flags set them.
func keepInstalled(targets []setup.Target, f *setupFlags) {
	for _, t := range targets {
		if o, ok := setup.Installed(t); ok {
			if !f.nameSet {
				f.opts.Name = o.Name
			}
			if !f.guardSet {
				f.opts.NoGuard = o.NoGuard
			}
			break
		}
	}
}

// choosePrompt keeps the installed prompt options unless flags set them, and in a
// terminal asks for the style (default: the installed one, else plain). The arrow is shown
// as it will look, so a font without Powerline symbols is visible before choosing.
func choosePrompt(env Env, a *asker, targets []setup.Target, f *setupFlags) {
	// The first shell that has a prompt chosen (a Powerlevel10k zsh has none).
	for _, t := range targets {
		if o, ok := setup.Installed(t); ok && o.Prompt != "" {
			if !f.promptSet {
				f.opts.Prompt = o.Prompt
			}
			if !f.promptRightSet {
				f.opts.PromptRight = o.PromptRight
			}
			break
		}
	}
	defer func() {
		if f.opts.Prompt == "" || f.opts.Prompt == shell.PromptNone {
			f.opts.PromptRight = false
		}
	}()
	if f.promptSet || a.yes || !env.Interactive || !slices.ContainsFunc(targets, func(t setup.Target) bool { return !setup.UsesP10k(t) }) {
		return
	}
	w := env.Stderr
	styles := []string{shell.PromptPlain, shell.PromptArrow, shell.PromptNone}
	def := max(slices.Index(styles, f.opts.Prompt), 0) + 1
	fmt.Fprintln(w, "\nShow the selected cluster in your prompt?")
	fmt.Fprintf(w, "  1) %s\n", shell.Segment("", shell.PromptPlain, "blue", "⎈ prod"))
	fmt.Fprintf(w, "  2) %s  (if it ends in a box or \"?\", your font has no arrow: take 1)\n", shell.Segment("", shell.PromptArrow, "blue", "⎈ prod"))
	fmt.Fprintln(w, "  3) no")
	for {
		answer, _ := a.text("Choice", strconv.Itoa(def))
		n, err := strconv.Atoi(answer)
		if err != nil {
			n = slices.Index(styles, strings.ToLower(answer)) + 1
		}
		if n >= 1 && n <= len(styles) {
			f.opts.Prompt = styles[n-1]
			return
		}
		fmt.Fprintf(w, "%q: answer 1, 2 or 3\n", answer)
	}
}

// choosePath decides whether the startup file adds kubewarp's directory to PATH: without
// it the shell finds neither kubewarp nor, therefore, its integration. It asks only when
// kubewarp is not in PATH and the directory is not in the startup file yet.
func choosePath(env Env, a *asker, targets []setup.Target, f *setupFlags) {
	if f.addPathSet && !f.addPath {
		return
	}
	for _, t := range targets {
		if o, ok := setup.Installed(t); ok && o.Path != "" {
			f.opts.Path = o.Path
			break
		}
	}
	_, found := tools.LookPath("kubewarp", env.Getenv("PATH"))
	if env.Exe == "" || (found && !f.addPath) {
		return
	}
	dir := filepath.Dir(env.Exe)
	text, ok := setup.PathText(setupEnv(env), dir)
	switch {
	case !ok:
		fmt.Fprintf(env.Stderr, "note: %s is not in your PATH; add it yourself, or %s will not load\n", dir, f.opts.Name)
	case text == f.opts.Path:
	case f.addPath:
		f.opts.Path = text
	default:
		yes, asked := a.ask(fmt.Sprintf("%s is not in your PATH. Add it?", tilde(env, dir)))
		if yes {
			f.opts.Path = text
		} else if asked {
			fmt.Fprintf(env.Stderr, "note: %s will not load until %s is in your PATH\n", f.opts.Name, tilde(env, dir))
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
func firstRun(env Env) error {
	f := setupFlags{opts: setup.Options{Name: shell.DefaultFn}}
	targets, err := setupTargets(env, f)
	if err != nil {
		return err
	}
	t := targets[0]
	_, inPath := tools.LookPath("kubewarp", env.Getenv("PATH"))
	if o, ok := setup.Installed(t); ok && (inPath || o.Path != "" || env.Exe == "") {
		fmt.Fprintf(env.Stderr, "✓ %s is already set up (%s)\n", t.Shell, tilde(env, t.File))
		return nil
	}
	a := &asker{env: env, in: bufio.NewReader(env.Stdin)}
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
	return runSetup(env, f)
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

func runSetup(env Env, f setupFlags) error {
	if !validFnName(f.opts.Name) {
		return usagef("invalid function name %q", f.opts.Name)
	}
	if f.promptSet && !slices.Contains(shell.PromptStyles, f.opts.Prompt) {
		return usagef("invalid prompt style %q (%s)", f.opts.Prompt, strings.Join(shell.PromptStyles, ", "))
	}
	if f.promptRightSet && f.opts.PromptRight && f.promptSet && f.opts.Prompt == shell.PromptNone {
		return usagef("--prompt-right needs --prompt plain or arrow")
	}
	targets, err := setupTargets(env, f)
	if err != nil {
		return err
	}
	p, err := paths.FromEnv(env.Getenv)
	if err != nil {
		return err
	}
	w := env.Stderr
	a := &asker{env: env, yes: f.yes || f.dryRun, in: bufio.NewReader(env.Stdin)}
	keepInstalled(targets, &f)
	if !f.remove {
		choosePath(env, a, targets, &f)
		choosePrompt(env, a, targets, &f)
	}
	var skipped, changed []string
	for _, t := range targets {
		opts := targetOptions(t, f.opts)
		st, err := setup.Status(t, opts)
		if err != nil {
			return err
		}
		file := tilde(env, t.File)
		if f.remove && st == setup.Missing {
			continue
		}
		if !f.remove {
			if setup.UsesP10k(t) && f.opts.Prompt != shell.PromptNone {
				fmt.Fprintf(w, "note: %s uses Powerlevel10k, which draws its own prompt; kubewarp adds no prompt hook there (docs/install.md shows a p10k segment)\n", file)
			}
			if st == setup.Current {
				fmt.Fprintf(w, "✓ %s already set up (%s)\n", t.Shell, file)
				continue
			}
			if opts.Prompt == shell.PromptPlain || opts.Prompt == shell.PromptArrow {
				for _, n := range setup.PromptSegments(t, opts.PromptRight) {
					fmt.Fprintf(w, "note: %s %s\n", tilde(env, n.File), n.Hint)
				}
			}
		}
		if !a.yes && !env.Interactive {
			skipped = append(skipped, t.Shell)
			continue
		}
		if f.remove {
			if yes, _ := a.ask(fmt.Sprintf("Remove the %s integration from %s?", t.Shell, file)); !yes {
				continue
			}
		}
		if f.dryRun {
			fmt.Fprintf(w, "--- %s would contain:\n", file)
			fmt.Fprint(w, setupPreview(t, opts, f.remove))
			continue
		}
		if err := setup.Apply(t, opts, f.remove); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		changed = append(changed, t.Shell)
		verb := "set up in"
		if f.remove {
			verb = "removed from"
		}
		fmt.Fprintf(w, "✓ %s %s %s\n", t.Shell, verb, file)
	}
	if len(skipped) > 0 {
		fmt.Fprintf(w, "no terminal to ask: %s not changed; run kubewarp setup --yes\n", strings.Join(skipped, ", "))
		return exitError{ExitError}
	}
	if f.remove || f.dryRun {
		return nil
	}
	if err := ensureNone(p); err != nil {
		return err
	}
	if err := offerImport(env, a, p); err != nil {
		return err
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
		fmt.Fprintf(w, "\nNow run:\n  %-12s load it in this shell (new shells have it)\n  %-12s %s\n", reload, next, does)
	}
	return nil
}

func setupPreview(t setup.Target, o setup.Options, remove bool) string {
	if t.Shell == "fish" {
		return string(setup.Content(t, nil, o, remove))
	}
	old, _ := os.ReadFile(t.File)
	return string(bytes.TrimPrefix(setup.Content(t, old, o, remove), old))
}

// offerImport asks to import kubeconfigs when the cluster list is empty.
func offerImport(env Env, a *asker, p paths.Paths) error {
	cfg, exists, err := config.Load(p.ConfigFile())
	if err != nil || (exists && len(cfg.Clusters) > 0) {
		return err //nolint:nilerr // a broken config is reported by doctor, not here
	}
	res, err := importer.Import(cfg, p.KubeDir)
	if err != nil || len(res.Added) == 0 {
		return nil //nolint:nilerr // nothing to offer
	}
	q := fmt.Sprintf("Import %d kube config(s) from %s?", len(res.Added), tilde(env, p.KubeDir))
	if yes, ok := a.ask(q); !ok || !yes {
		return nil
	}
	if err := cfg.Save(p.ConfigFile()); err != nil {
		return err
	}
	fmt.Fprintf(env.Stderr, "✓ %d cluster(s) added to %s\n", len(res.Added), tilde(env, p.ConfigFile()))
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

func promptCmd(env Env) *cobra.Command {
	var sh, style string
	var context, fields bool
	c := &cobra.Command{
		Use:   "prompt",
		Short: "Print the prompt segment of the selected cluster (nothing and exit 1 if none)",
		Long: `Print the selected cluster for a shell prompt, in its colour:

  kubewarp prompt                 ⎈ prod
  kubewarp prompt --context       ⎈ <current-context> [prod]
  kubewarp prompt --style arrow   a block in the colour with a Powerline arrow
  kubewarp prompt --fields        name, colour, context and colour as hex on separate
                                  lines, no escapes (for themes that draw segments)

--shell bash|zsh wraps the colour codes so the shell measures the prompt correctly.
The arrow needs a Powerline or Nerd font in the terminal.`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if style != shell.PromptPlain && style != shell.PromptArrow {
				return usagef("invalid style %q (plain or arrow)", style)
			}
			p, cfg, err := load(env)
			if err != nil {
				return exitError{ExitError}
			}
			name := current(env, p, cfg)
			if name == "" {
				return exitError{ExitError}
			}
			cl, _ := cfg.Find(name)
			ctx := ""
			if context || fields {
				if info, err := kubeconfig.Read(p.KubeConfig(name)); err == nil {
					ctx = info.Context
				}
			}
			var out string
			switch {
			case fields:
				out = name + "\n" + cl.ColorOf() + "\n" + ctx + "\n" + shell.Hex(cl.ColorOf()) + "\n"
			case context && ctx != "":
				out = shell.Segment(sh, style, cl.ColorOf(), "⎈ "+ctx+" ["+name+"]")
			default:
				out = shell.Segment(sh, style, cl.ColorOf(), "⎈ "+name)
			}
			_, err = io.WriteString(env.Stdout, out)
			return err
		},
	}
	c.Flags().StringVar(&sh, "shell", "", "shell whose prompt escapes to use (bash, zsh; fish needs none)")
	c.Flags().BoolVar(&context, "context", false, "include the kubeconfig's current context")
	c.Flags().BoolVar(&fields, "fields", false, "print name, colour, context and hex colour as plain lines")
	c.Flags().StringVar(&style, "style", shell.PromptPlain, "plain or arrow")
	return c
}

func configCmd(env Env) *cobra.Command {
	c := &cobra.Command{Use: "config", Short: "Inspect the configuration"}
	c.AddCommand(&cobra.Command{
		Use:   "check",
		Short: "Validate config.yaml strictly: unknown keys, values, kubeconfig files, keys",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			p, err := paths.FromEnv(env.Getenv)
			if err != nil {
				return err
			}
			problems := configProblems(p)
			for _, e := range problems {
				fmt.Fprintln(env.Stdout, "✗", e)
			}
			if len(problems) > 0 {
				return exitError{ExitError}
			}
			fmt.Fprintf(env.Stdout, "✓ %s\n", p.ConfigFile())
			return nil
		},
	})
	return c
}

// configProblems validates the config file strictly and checks what it refers to.
func configProblems(p paths.Paths) []error {
	cfg, err := config.Strict(p.ConfigFile())
	if err != nil {
		return []error{err}
	}
	var out []error
	for _, cl := range cfg.Clusters {
		if _, err := kubeconfig.Read(p.KubeConfig(cl.Name)); err != nil {
			out = append(out, fmt.Errorf("cluster %q: %w", cl.Name, err))
		}
	}
	for menu, overrides := range cfg.Keys {
		if _, ok := keymap.Defaults[menu]; !ok {
			out = append(out, fmt.Errorf("keys: unknown menu %q", menu))
			continue
		}
		_, errs := keymap.Build(menu, overrides)
		for _, e := range errs {
			out = append(out, fmt.Errorf("keys.%s: %w", menu, e))
		}
	}
	return out
}

// complete prints the candidates of the kw function's first or second argument, one per
// line: "word\tdescription" (fish, bash) or "word:description" (zsh).
func complete(env Env, args []string) error {
	pos, zsh := "1", false
	for _, a := range args {
		if a == "--zsh" {
			zsh = true
		} else {
			pos = a
		}
	}
	p, cfg, err := load(env)
	if err != nil {
		return err
	}
	var lines [][2]string
	for _, cl := range cfg.Clusters {
		desc := cl.Type
		if info, err := kubeconfig.Read(p.KubeConfig(cl.Name)); err == nil && info.Server != "" {
			desc = info.Server
		}
		lines = append(lines, [2]string{cl.Name, desc})
	}
	if pos == "1" {
		lines = append(lines, [2]string{"none", "select no cluster"})
		lines = append(lines, ksSubcommandHelp...)
	}
	sep := "\t"
	if zsh {
		sep = ":"
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l[0] + sep + l[1] + "\n")
	}
	_, err = io.WriteString(env.Stdout, b.String())
	return err
}

var ksSubcommandHelp = [][2]string{
	{"login", "check the selected cluster, log in if needed"},
	{"check", "check all clusters now"},
	{"list", "clusters with cached status"},
	{"import", "add new kubeconfig files"},
	{"doctor", "check the setup"},
	{"manage", "add, rename, recolour, reorder, delete clusters"},
	{"new", "create a cluster"},
	{"update", "update kubewarp"},
	{"uninstall", "remove kubewarp"},
}
