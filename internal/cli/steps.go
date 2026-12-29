// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nfp007/kubewarp/internal/check"
	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/importer"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/profile"
	"github.com/nfp007/kubewarp/internal/setup"
	"github.com/nfp007/kubewarp/internal/shell"
	"github.com/nfp007/kubewarp/internal/tools"
)

// steps prints the setup as numbered steps: what was checked, then what is done about it.
type steps struct {
	w     io.Writer
	n, of int
}

func (s *steps) next(title string) {
	s.n++
	fmt.Fprintf(s.w, "\n[%d/%d] %s\n", s.n, s.of, title)
}

const (
	actionLabel = "  action  "
	lineIndent  = "          "
)

func (s *steps) check(format string, a ...any)  { fmt.Fprintf(s.w, "  check   "+format+"\n", a...) }
func (s *steps) action(format string, a ...any) { fmt.Fprintf(s.w, actionLabel+format+"\n", a...) }
func (s *steps) more(format string, a ...any)   { fmt.Fprintf(s.w, lineIndent+format+"\n", a...) }

// choice asks for one of the options 1..n. After the end of the input it returns def.
func (a *asker) choice(n, def int) int {
	for {
		answer := a.text(lineIndent+"Choice", strconv.Itoa(def))
		if i, err := strconv.Atoi(answer); err == nil && i >= 1 && i <= n {
			return i
		}
		fmt.Fprintf(a.env.Stderr, "%s%q: answer a number from 1 to %d\n", lineIndent, answer, n)
	}
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// shellStep says which shells are set up and what is there already.
func shellStep(st *steps, targets []setup.Target, picked bool) {
	st.next("Shell")
	for _, t := range targets {
		from := " (your shell)"
		if picked {
			from = " (--shell)"
		}
		if o, ok := setup.Installed(t); ok {
			st.check("%s%s: set up already, %s", t.Shell, from, o.Describe())
		} else {
			st.check("%s%s: not set up yet", t.Shell, from)
		}
	}
	st.action("none here; step 4 writes the startup file if needed")
}

// clustersStep fills the cluster list: from prof if given, else from the kubeconfigs found
// or a file the user names.
func clustersStep(ctx context.Context, env Env, a *asker, st *steps, p paths.Paths, prof *profile.Profile, dryRun bool) error {
	st.next("Clusters")
	cfg, _, err := config.Load(p.ConfigFile())
	if err != nil {
		st.check("✗ your cluster list cannot be read: %v", err)
		st.action("none; correct the file, then run kubewarp setup again")
		return exitError{ExitError}
	}
	files, _ := importer.Scan(cfg, p.KubeDir, reservedNames()) // an error: no kube dir yet
	var pend []config.Cluster
	var skipped, programs []string
	for _, f := range files {
		if why := f.Reason(); why != "" {
			skipped = append(skipped, f.Name+": "+why)
			continue
		}
		pend = append(pend, f.Cluster)
		if f.Program != "" {
			programs = append(programs, f.Name+" runs a login program: "+clean.Short(f.Program, 100))
		}
	}
	dir := tilde(env, p.KubeDir)
	found := "no kubeconfigs named config.<name> in " + dir
	if len(pend) > 0 {
		found = fmt.Sprintf("%s in %s: %s", plural(len(pend), "new kubeconfig"), dir, joinNames(pend))
	}
	switch {
	case prof != nil:
		st.check("%s in your list; %s in the file you gave", plural(len(cfg.Clusters), "cluster"), plural(len(prof.Clusters), "cluster"))
		return applyProfile(env, a, p, prof, dryRun)
	case len(cfg.Clusters) > 0:
		st.check("✓ %s in your list", plural(len(cfg.Clusters), "cluster"))
		if len(pend) > 0 {
			st.more("%s", found)
		}
	default:
		st.check("your cluster list is empty; %s", found)
		for _, l := range skipped {
			st.more("- skipped %s", l)
		}
		for _, l := range programs {
			st.more("- %s", l)
		}
	}
	// The kubeconfig that oc and kubectl use by default often holds many clusters.
	big := filepath.Join(p.KubeDir, "config")
	inBig := newInFile(p, cfg, big)
	if inBig > 0 {
		st.more("%s in %s", plural(inBig, "new cluster"), tilde(env, big))
	}
	empty := len(cfg.Clusters) == 0
	switch {
	case !empty && len(pend) == 0 && inBig == 0:
		st.action("none")
		return nil
	case !a.yes && !env.Interactive, a.yes && !empty:
		cmds := []string{}
		if len(pend) > 0 || inBig == 0 {
			cmds = append(cmds, "kubewarp import")
		}
		if inBig > 0 {
			cmds = append(cmds, "kubewarp import "+tilde(env, big))
		}
		why := "none; add them with: "
		if empty {
			cmds = append(cmds, "kubewarp sync add <address of a team list>")
			why = "none: no terminal to ask; add clusters with: "
		}
		st.action("%s%s", why, strings.Join(cmds, " or "))
		return nil
	case a.yes:
		if len(pend) == 0 && inBig == 0 {
			st.action("none; add clusters later")
			return nil
		}
		if len(pend) > 0 {
			if err := importFound(env, st, p, pend, dryRun); err != nil {
				return err
			}
		}
		if inBig > 0 {
			return importSplit(env, p, big, true, dryRun)
		}
		return nil
	}
	return chooseClusters(ctx, env, a, st, p, pend, big, inBig, empty, dryRun)
}

// chooseClusters asks where clusters come from, again until the user skips or nothing
// that was found is left.
func chooseClusters(ctx context.Context, env Env, a *asker, st *steps, p paths.Paths, pend []config.Cluster, big string, inBig int, empty, dryRun bool) error {
	for {
		const (
			addFound = iota
			splitBig
			loadList
			followList
			skip
		)
		var kinds []int
		var options []string
		option := func(kind int, text string) { kinds, options = append(kinds, kind), append(options, text) }
		if len(pend) > 0 {
			option(addFound, "add "+plural(len(pend), "found kubeconfig")+" to the list (the files are not changed)")
		}
		if inBig > 0 {
			option(splitBig, fmt.Sprintf("pick clusters from %s (%d new; each gets its own file, this one is not changed)", tilde(env, big), inBig))
		}
		found := len(options) > 0
		option(loadList, "load a kubeconfig or a cluster list from a file or https address")
		option(followList, "follow a team list: kubewarp keeps its clusters up to date (folder, https, Git or S3)")
		option(skip, "skip; add clusters later")
		def := 1
		if !found || !empty {
			def = len(options)
		}
		st.action("choose where your clusters come from:")
		for i, o := range options {
			st.more("%d) %s", i+1, o)
		}
		n := a.choice(len(options), def)
		if a.eof {
			return nil
		}
		switch kinds[n-1] {
		case skip:
			return nil
		case addFound:
			if err := importFound(env, st, p, pend, dryRun); err != nil {
				return err
			}
			pend = nil
		case splitBig:
			if err := importSplit(env, p, big, false, dryRun); err != nil {
				return err
			}
			inBig = 0
		case loadList:
			return askSource(ctx, env, a, st, p, dryRun)
		case followList:
			return askList(ctx, env, a, st, p)
		}
		if len(pend) == 0 && inBig == 0 {
			return nil
		}
		empty = false
	}
}

// askSource imports from a file or address the user names.
func askSource(ctx context.Context, env Env, a *asker, st *steps, p paths.Paths, dryRun bool) error {
	for {
		src := a.text(lineIndent+"File or https address (Enter = skip)", "")
		if src == "" {
			return nil
		}
		if file := expandHome(env, src); isKubeconfig(file) {
			err := importSplit(env, p, file, false, dryRun)
			if err == nil {
				return nil
			}
			st.more("✗ %v", err)
			continue
		}
		prof, err := loadProfile(ctx, env, src)
		if err == nil {
			return applyProfile(env, a, p, prof, dryRun)
		}
		st.more("✗ %v", err)
	}
}

// askList follows a team list whose address the user names, like kubewarp sync add.
func askList(ctx context.Context, env Env, a *asker, st *steps, p paths.Paths) error {
	for {
		src := a.text(lineIndent+"Address of the list (Enter = skip)", "")
		if src == "" {
			return nil
		}
		err := runSyncAdd(ctx, env, a, newSyncer(env, p), src, config.Source{})
		if err == nil || errors.Is(err, errStopped) {
			return err
		}
		st.more("✗ %s", clean.Text(err.Error()))
	}
}

func joinNames(cls []config.Cluster) string {
	const most = 8
	var names []string
	for _, cl := range cls[:min(len(cls), most)] {
		names = append(names, cl.Name)
	}
	out := strings.Join(names, ", ")
	if len(cls) > most {
		out += ", ..."
	}
	return out
}

// importFound adds the kubeconfigs the user was shown.
func importFound(env Env, st *steps, p paths.Paths, found []config.Cluster, dryRun bool) error {
	if dryRun {
		st.action("would add %s to %s", plural(len(found), "cluster"), tilde(env, p.ConfigFile()))
		return nil
	}
	names := make([]string, 0, len(found))
	for _, cl := range found {
		names = append(names, cl.Name)
	}
	res, err := newStore(p).Import(names)
	if err != nil {
		return err
	}
	st.more("✓ %s added to %s", plural(len(res.Added), "cluster"), tilde(env, p.ConfigFile()))
	return nil
}

// toolCheck is the state of one external program.
type toolCheck struct {
	Name, Path string   // Path "" = not found
	Need       int      // clusters that need it
	For        string   // what needs it
	Clusters   []string // login plugin: the clusters that log in with it
	LoginOnly  bool     // only a login needs it; checks work without
}

func (t toolCheck) missing() bool { return t.Path == "" && t.Need > 0 && !t.LoginOnly }

func (t toolCheck) String() string {
	t.Name = clean.Line(t.Name) // may come from a kubeconfig
	switch {
	case t.Path != "":
		return fmt.Sprintf("✓ %-8s %s", t.Name, t.Path)
	case t.LoginOnly:
		return fmt.Sprintf("- %-8s not found; you may need it to log in to %s", t.Name, strings.Join(t.Clusters, ", "))
	case len(t.Clusters) > 0:
		return fmt.Sprintf("✗ %-8s not found; login program of %s", t.Name, strings.Join(t.Clusters, ", "))
	case t.Need > 0:
		return fmt.Sprintf("✗ %-8s not found; needed for %s", t.Name, plural(t.Need, t.For+" cluster"))
	}
	return fmt.Sprintf("- %-8s not found; only needed for %s clusters", t.Name, t.For)
}

// checkTools looks for oc, kubectl and the login programs (exec plugins) that the
// kubeconfigs in the list name.
func checkTools(env Env, p paths.Paths, cfg *config.Config) []toolCheck {
	out := []toolCheck{{Name: tools.OC, For: "OpenShift"}, {Name: tools.Kubectl, For: "Kubernetes"}}
	for _, cl := range cfg.Clusters {
		for i := range out[:2] {
			if out[i].Name == check.Tool(cl.Type) {
				out[i].Need++
			}
		}
		info, err := kubeconfig.Read(p.KubeConfig(cl.Name))
		if err != nil || info.Exec == "" || cl.Type == config.TypeOpenShift {
			continue
		}
		programs := []string{info.Exec}
		if m, ok := check.MethodOf(info); ok {
			programs = m.Programs
		}
		for n, name := range programs {
			i := slices.IndexFunc(out, func(t toolCheck) bool { return t.Name == name })
			if i < 0 {
				i = len(out)
				out = append(out, toolCheck{Name: name, LoginOnly: true})
			}
			out[i].LoginOnly = out[i].LoginOnly && n > 0
			out[i].Need++
			out[i].Clusters = append(out[i].Clusters, cl.Name)
		}
	}
	for i := range out {
		out[i].Path, _ = tools.Find(out[i].Name, env.Getenv("PATH"), p.KubeDir)
	}
	return out
}

func toolsStep(env Env, st *steps, p paths.Paths) {
	st.next("Programs")
	cfg, _, err := config.Load(p.ConfigFile())
	if err != nil {
		cfg = config.New()
	}
	found, hints := 0, ""
	for i, t := range checkTools(env, p, cfg) {
		if i == 0 {
			st.check("%s", t)
		} else {
			st.more("%s", t)
		}
		if t.Path != "" {
			found++
		}
		if t.missing() {
			hints += tools.InstallHint(t.Name, env.GOOS, env.GOARCH)
		}
	}
	switch {
	case hints != "":
		st.action("install what is missing yourself:")
		for l := range strings.Lines(hints) {
			fmt.Fprint(st.w, lineIndent+l)
		}
	case found == 0:
		st.action("install the one your clusters need: https://github.com/nfp007/kubewarp/blob/main/docs/install.md#required-programs")
	default:
		st.action("none")
	}
}

// promptStep keeps the installed prompt options unless flags set them, and in a terminal
// asks for the style (default: the installed one, else plain). The arrow is shown as it
// will look, so a font without Powerline symbols is visible before choosing.
func promptStep(env Env, a *asker, st *steps, targets []setup.Target, f *setupFlags) {
	st.next("Prompt")
	if f.promptRightSet && f.opts.PromptRight && slices.ContainsFunc(targets, func(t setup.Target) bool { return t.Shell == "bash" }) {
		st.check("- --prompt-right is not available in bash (only in fish and zsh)")
	}
	fresh := true
	// The first shell that has a prompt chosen (a Powerlevel10k zsh has none).
	for _, t := range targets {
		o, ok := setup.Installed(t)
		fresh = fresh && !ok
		if ok && o.Prompt != "" {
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
	p10k := 0
	for _, t := range targets {
		if setup.UsesP10k(t) {
			p10k++
			st.check("%s uses Powerlevel10k, which draws its own prompt; kubewarp adds nothing there", tilde(env, t.File))
			st.more("(docs/install.md shows a segment for ~/.p10k.zsh)")
		}
	}
	if p10k == len(targets) {
		st.action("none")
		return
	}
	shown := f.opts.Prompt != "" && f.opts.Prompt != shell.PromptNone
	switch {
	case f.promptSet:
		st.check("style given with --prompt")
		st.action("use %s", f.opts.Prompt)
		return
	case shown:
		st.check("✓ your prompt shows the selected cluster (%s)", f.opts.Prompt)
	default:
		st.check("your prompt does not show the selected cluster")
	}
	// --yes takes the default of a new setup and leaves an existing one as it is;
	// --prompt-right alone needs some style.
	right := f.promptRightSet && f.opts.PromptRight
	if !shown && ((a.yes && fresh) || (right && (a.yes || !env.Interactive))) {
		f.opts.Prompt = shell.PromptPlain
		st.action("show it (plain); change it with: kubewarp setup --prompt plain|arrow|none")
		return
	}
	if a.yes || !env.Interactive {
		st.action("none; change it with: kubewarp setup --prompt plain|arrow|none")
		return
	}
	symbolChecks(env, st)
	styles := []string{shell.PromptPlain, shell.PromptArrow, shell.PromptNone}
	def := max(slices.Index(styles, f.opts.Prompt), 0) + 1
	st.action("choose how to show it:")
	st.more("1) %s", shell.Segment("", shell.PromptPlain, "blue", "⎈ prod"))
	st.more("2) %s  (if it ends in a box or \"?\", your font has no arrow: take 1)", shell.Segment("", shell.PromptArrow, "blue", "⎈ prod"))
	st.more("3) do not show it")
	f.opts.Prompt = styles[a.choice(len(styles), def)-1]
}

// symbolChecks says whether the terminal can show the prompt's symbols, as far as that can
// be told: no program can ask a terminal which font it uses.
func symbolChecks(env Env, st *steps) {
	for _, k := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		v := env.Getenv(k)
		if v == "" {
			continue
		}
		if u := strings.ToUpper(v); !strings.Contains(u, "UTF-8") && !strings.Contains(u, "UTF8") {
			st.more("✗ %s=%s is not a UTF-8 setting: symbols may show as \"?\"", k, v)
		}
		break // the first one that is set counts
	}
	if env.Getenv("SSH_CONNECTION") != "" {
		st.more("- you are connected through SSH: the font on your own computer counts")
		return
	}
	fc, ok := tools.LookPath("fc-list", env.Getenv("PATH"))
	if !ok {
		return // macOS: judge by the sample below
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, fc, ":charset=e0b0", "family") //nolint:gosec // fc-list from PATH
	cmd.Env = env.Environ
	out, err := cmd.Output()
	if err != nil {
		return
	}
	if len(bytes.TrimSpace(out)) == 0 {
		st.more("✗ no installed font has the arrow of style 2 (Powerline or Nerd font)")
		return
	}
	st.more("✓ a font with the arrow of style 2 is installed; the sample shows if your terminal uses it")
}

// pathStep decides whether the startup file adds kubewarp's directory to PATH: without
// it the shell finds neither kubewarp nor, therefore, its integration. It asks only when
// kubewarp is not in PATH and the directory is not in the startup file yet.
func pathStep(env Env, a *asker, st *steps, targets []setup.Target, f *setupFlags) {
	st.next("PATH")
	never := f.addPathSet && !f.addPath
	if !never {
		for _, t := range targets {
			if o, ok := setup.Installed(t); ok && o.Path != "" {
				f.opts.Path = o.Path
				break
			}
		}
	}
	at, found := tools.LookPath("kubewarp", env.Getenv("PATH"))
	if found {
		st.check("✓ your shell finds kubewarp (%s)", tilde(env, at))
	}
	if env.Exe == "" || never || (found && !f.addPath) {
		if !found {
			st.check("your shell does not find kubewarp")
		}
		if never {
			st.action("none (--add-path=false)")
		} else {
			st.action("none")
		}
		return
	}
	dir := filepath.Dir(env.Exe)
	text, ok := setup.PathText(setupEnv(env), dir)
	if ok && text == f.opts.Path {
		if !found {
			st.check("✓ %s is added to PATH by your startup file; new terminals have it", tilde(env, dir))
		}
		st.action("none")
		return
	}
	if !found {
		st.check("%s is not in your PATH, so your shell does not find kubewarp", tilde(env, dir))
	}
	switch {
	case !ok:
		st.action("add %s to PATH yourself, or %s will not load", dir, f.opts.Name)
	case f.addPath || a.yes:
		st.action("add it")
		f.opts.Path = text
	case !env.Interactive:
		st.action("none: no terminal to ask")
	default:
		if yes, _ := a.ask(actionLabel + "Add it?"); yes {
			f.opts.Path = text
		} else {
			st.more("note: %s will not load until %s is in your PATH", f.opts.Name, tilde(env, dir))
		}
	}
}

// startupStep writes the startup files. It returns the shells that were changed.
func startupStep(env Env, a *asker, st *steps, targets []setup.Target, f setupFlags) (changed []string, err error) {
	st.next("Startup file")
	for _, t := range targets {
		opts := targetOptions(t, f.opts)
		state, err := setup.Status(t, opts)
		if err != nil {
			return changed, err
		}
		file := tilde(env, t.File)
		switch state {
		case setup.Current:
			st.check("✓ %s already set up (%s)", t.Shell, file)
			st.action("none")
			continue
		case setup.Missing:
			st.check("%s does not load kubewarp yet", file)
		default:
			st.check("%s loads kubewarp with other settings", file)
		}
		if opts.Prompt == shell.PromptPlain || opts.Prompt == shell.PromptArrow {
			for _, n := range setup.PromptSegments(t, opts.PromptRight) {
				st.more("note: %s %s", tilde(env, n.File), n.Hint)
			}
		}
		switch {
		case f.dryRun:
			st.action("would write to %s:", file)
			fmt.Fprint(st.w, setup.Preview(t, opts, false))
			continue
		case !a.yes && !env.Interactive:
			st.action("none: no terminal to ask")
			fmt.Fprintf(st.w, "\nno terminal to ask: %s not changed; run kubewarp setup --yes\n", t.Shell)
			return changed, exitError{ExitError}
		}
		if err := setup.Apply(t, opts, false); err != nil {
			return changed, fmt.Errorf("%s: %w", file, err)
		}
		changed = append(changed, t.Shell)
		st.action("✓ %s set up in %s", t.Shell, file)
	}
	return changed, nil
}
