// SPDX-License-Identifier: GPL-3.0-or-later

// Package setup installs the shell integration into the user's shell startup files.
//
// fish gets a file of its own in conf.d. bash and zsh get a marked block in their rc file;
// everything outside the block is kept byte for byte. A symlinked file stays a symlink, and
// its mode is kept. The installed code is one guarded line that runs `kubewarp init`,
// so upgrades of kubewarp need no new setup.
package setup

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/nfp007/kubewarp/internal/fsutil"
	"github.com/nfp007/kubewarp/internal/shell"
)

// Block markers in bash and zsh rc files.
const (
	BeginMarker = "# >>> kubewarp >>>"
	EndMarker   = "# <<< kubewarp <<<"
)

// Env is what setup needs from the process.
type Env struct {
	Getenv   func(string) string
	LookPath func(string) bool // shell installed?
	GOOS     string
}

// Target is one shell and the file that loads the integration.
type Target struct {
	Shell string
	File  string
	Login bool // the user's login shell ($SHELL)
}

// Options are the `kubewarp init` flags written into the startup file.
type Options struct {
	Name    string // switch function name; "" = shell.DefaultFn
	NoGuard bool
	// Prompt is the prompt style (shell.PromptNone/Plain/Arrow); "" = never chosen (an
	// integration installed before prompts existed). PromptRight adds the context on
	// the right.
	Prompt      string
	PromptRight bool
	// Path is a directory the block adds to PATH when it is missing there, as PathText
	// writes it ("" = PATH is left alone).
	Path string
}

// PathText returns dir as the startup file writes it, with the home directory as $HOME.
// ok = false: dir cannot be written safely (or cannot be in PATH at all).
func PathText(env Env, dir string) (text string, ok bool) {
	prefix := ""
	if h := home(env); h != "" && (dir == h || strings.HasPrefix(dir, h+"/")) {
		prefix, dir = "$HOME", dir[len(h):]
	}
	if prefix == "" && !filepath.IsAbs(dir) || strings.ContainsAny(dir, "\"$`\\:!\n") {
		return "", false
	}
	return prefix + dir, true
}

// Around the directory in the line that adds it to PATH; Installed reads it back.
const (
	fishPathStart, fishPathEnd = `; or set -gx PATH "`, `" $PATH`
	rcPathStart, rcPathEnd     = `  *) export PATH="`, `:$PATH" ;;`
)

func pathLines(sh, dir string) string {
	switch {
	case dir == "":
		return ""
	case sh == "fish":
		return `contains -- "` + dir + `" $PATH` + fishPathStart + dir + fishPathEnd + "\n"
	}
	return "case \":$PATH:\" in\n  *\":" + dir + ":\"*) ;;\n" + rcPathStart + dir + rcPathEnd + "\nesac\n"
}

func parsePath(sh string, data []byte) string {
	start, end := rcPathStart, rcPathEnd
	if sh == "fish" {
		start, end = fishPathStart, fishPathEnd
	}
	_, rest, ok := strings.Cut(string(data), start)
	if !ok {
		return ""
	}
	dir, _, ok := strings.Cut(rest, end)
	if !ok {
		return ""
	}
	return dir
}

func (o Options) initArgs(sh string) string {
	args := "init " + sh
	if o.Name != "" && o.Name != shell.DefaultFn {
		args += " --name " + o.Name
	}
	if o.NoGuard {
		args += " --no-guard"
	}
	if o.Prompt != "" {
		args += " --prompt " + o.Prompt
	}
	if o.PromptRight {
		args += " --prompt-right"
	}
	return args
}

func home(env Env) string { return env.Getenv("HOME") }

// configHome is XDG_CONFIG_HOME, which counts only if absolute, as in package paths.
func configHome(env Env) string {
	if dir := env.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(home(env), ".config")
}

// bashLoginFiles are the files a bash login shell looks for, in this order.
var bashLoginFiles = []string{".bash_profile", ".bash_login", ".profile"}

// File returns the startup file setup writes for sh.
func File(env Env, sh string) string {
	switch sh {
	case "fish":
		return filepath.Join(configHome(env), "fish", "conf.d", "kubewarp.fish")
	case "zsh":
		dir := env.Getenv("ZDOTDIR")
		if dir == "" {
			dir = home(env)
		}
		return filepath.Join(dir, ".zshrc")
	case "bash":
		// macOS terminals start login shells, which read only the first of these files
		// that exists: a new .bash_profile would hide the user's .profile.
		if env.GOOS == "darwin" {
			for _, name := range bashLoginFiles {
				f := filepath.Join(home(env), name)
				if _, err := os.Stat(f); err == nil {
					return f
				}
			}
			return filepath.Join(home(env), bashLoginFiles[0])
		}
		return filepath.Join(home(env), ".bashrc")
	}
	return ""
}

// Detect returns the supported shells that are installed or have a startup file, the
// login shell first.
func Detect(env Env) []Target {
	login := filepath.Base(env.Getenv("SHELL"))
	var out []Target
	for _, sh := range []string{"fish", "zsh", "bash"} {
		f := File(env, sh)
		_, statErr := os.Stat(f)
		if !env.LookPath(sh) && statErr != nil {
			continue
		}
		t := Target{Shell: sh, File: f, Login: sh == login}
		if t.Login {
			out = append([]Target{t}, out...)
		} else {
			out = append(out, t)
		}
		// Set up earlier in a login file that another one hides now: still ours to remove.
		if sh == "bash" && env.GOOS == "darwin" {
			for _, name := range bashLoginFiles {
				other := filepath.Join(home(env), name)
				data, err := os.ReadFile(other) //nolint:gosec // fixed names in the home directory
				if _, _, ok, berr := findMarkers(data); err == nil && (ok || berr != nil) && other != f {
					out = append(out, Target{Shell: sh, File: other})
				}
			}
		}
	}
	return out
}

// Snippet returns the code setup installs for sh (for bash and zsh without markers).
func Snippet(sh string, o Options) string {
	if sh == "fish" {
		return fmt.Sprintf(`# kubewarp shell integration, written by kubewarp setup (remove: kubewarp setup --remove)
%sif status is-interactive; and command -q kubewarp
    kubewarp %s | source
end
`, pathLines(sh, o.Path), o.initArgs(sh))
	}
	return fmt.Sprintf(`%sif command -v kubewarp >/dev/null 2>&1; then
  eval "$(kubewarp %s)"
fi
`, pathLines(sh, o.Path), o.initArgs(sh))
}

// State of a target.
const (
	Missing  = "not set up"
	Current  = "set up"
	Outdated = "set up with other options"
)

// Status reports whether t is set up with options o. The error is a *BlockError if the
// markers in the file are not one complete pair: then neither setup nor removal is safe.
func Status(t Target, o Options) (string, error) {
	data, err := os.ReadFile(t.File)
	if errors.Is(err, fs.ErrNotExist) {
		return Missing, nil
	}
	if err != nil {
		return "", err
	}
	if t.Shell == "fish" {
		if string(data) == Snippet("fish", o) {
			return Current, nil
		}
		return Outdated, nil
	}
	start, end, ok, err := findMarkers(data)
	switch {
	case err != nil:
		return "", inFile(err, t.File)
	case !ok:
		return Missing, nil
	case string(data[start:end]) == blockText(t, o):
		return Current, nil
	}
	return Outdated, nil
}

// Installed returns the options of the integration installed for t (ok = false if none).
func Installed(t Target) (o Options, ok bool) {
	data, err := os.ReadFile(t.File)
	if err != nil {
		return Options{}, false
	}
	if t.Shell != "fish" {
		start, end, ok := blockRange(data)
		if !ok {
			return Options{}, false
		}
		data = data[start:end]
	}
	for line := range strings.Lines(string(data)) {
		_, rest, found := strings.Cut(line, "kubewarp init "+t.Shell)
		if !found {
			continue
		}
		o.Name, o.Path = shell.DefaultFn, parsePath(t.Shell, data)
		f := strings.FieldsFunc(rest, func(r rune) bool { return strings.ContainsRune(" \t\n)\"|", r) })
		for i := range f {
			switch {
			case f[i] == "--name" && i+1 < len(f):
				o.Name = f[i+1]
			case f[i] == "--no-guard":
				o.NoGuard = true
			case f[i] == "--prompt" && i+1 < len(f):
				o.Prompt = f[i+1]
			case f[i] == "--prompt-right":
				o.PromptRight = true
			}
		}
		return o, true
	}
	return Options{}, false
}

// Describe says what o installs, e.g. "function kw, guard off".
func (o Options) Describe() string {
	name, guard := o.Name, "on"
	if name == "" {
		name = shell.DefaultFn
	}
	if o.NoGuard {
		guard = "off"
	}
	out := "function " + name + ", guard " + guard
	if o.Prompt != "" {
		out += ", prompt " + o.Prompt
		if o.PromptRight {
			out += " + context right"
		}
	}
	if o.Path != "" {
		out += ", adds " + o.Path + " to PATH"
	}
	return out
}

// UsesP10k reports whether t's startup file loads Powerlevel10k, which redraws the prompt
// itself; kubewarp's prompt hook does not work there.
func UsesP10k(t Target) bool {
	if t.Shell != "zsh" {
		return false
	}
	data, err := os.ReadFile(t.File)
	if err != nil {
		return false
	}
	if start, end, ok := blockRange(data); ok {
		data = append(append([]byte{}, data[:start]...), data[end:]...)
	}
	return bytes.Contains(data, []byte("powerlevel10k")) || bytes.Contains(data, []byte("p10k"))
}

// PromptNote is an existing prompt segment that would show beside kubewarp's.
type PromptNote struct {
	File, Hint string
}

// legacyPrompt names the predecessor's prompt functions (they read its colour file).
var legacyPrompt = []string{"prompt_kube", "__kube_segment_left"}

// PromptSegments finds what already draws a kube segment in t's prompt, so the cluster
// would show twice with kubewarp's hook: calls of `kubewarp prompt` outside the block setup
// writes, calls of the predecessor's prompt functions, and (right = true) its right prompt.
func PromptSegments(t Target, right bool) []PromptNote {
	var files []string
	fishDir := ""
	switch t.Shell {
	case "fish":
		fishDir = filepath.Dir(filepath.Dir(t.File)) // ~/.config/fish
		files = append(files, filepath.Join(fishDir, "config.fish"))
		for _, sub := range []string{"functions", "conf.d"} {
			if m, err := filepath.Glob(filepath.Join(fishDir, sub, "*.fish")); err == nil {
				files = append(files, slices.DeleteFunc(m, func(f string) bool { return f == t.File })...)
			}
		}
	default:
		files = []string{t.File}
	}
	readsColors := func(f string) bool {
		data, err := os.ReadFile(f) //nolint:gosec // the user's own fish functions
		return err == nil && bytes.Contains(data, []byte(".config_colors"))
	}
	var legacy []string
	for _, fn := range legacyPrompt {
		if fishDir != "" && readsColors(filepath.Join(fishDir, "functions", fn+".fish")) {
			legacy = append(legacy, fn)
		}
	}
	var notes []PromptNote
	for _, f := range files {
		data, err := os.ReadFile(f) //nolint:gosec // the user's own shell config files
		if err != nil {
			continue
		}
		if start, end, ok := blockRange(data); ok {
			data = append(append([]byte{}, data[:start]...), data[end:]...)
		}
		base := strings.TrimSuffix(filepath.Base(f), ".fish")
		if bytes.Contains(data, []byte("kubewarp prompt")) {
			notes = append(notes, PromptNote{f, "calls kubewarp prompt: remove that call, or the cluster shows twice"})
		}
		for _, fn := range legacy {
			if base != fn && regexp.MustCompile(`(^|[\s;(|])`+fn+`($|[\s;)|])`).Match(data) {
				notes = append(notes, PromptNote{f, "calls " + fn + ", the old ks segment: remove that call, or the cluster shows twice"})
			}
		}
		if right && t.Shell == "fish" && base == "fish_right_prompt" && readsColors(f) {
			notes = append(notes, PromptNote{f, "is the old ks right prompt: move it aside, or the context shows twice"})
		}
	}
	return notes
}

func blockText(t Target, o Options) string {
	code := Snippet(t.Shell, o)
	if t.Shell == "bash" && filepath.Base(t.File) == ".profile" { // other shells read it too
		code = strings.Replace(code, "if command", `if [ -n "${BASH_VERSION:-}" ] && command`, 1)
	}
	return BeginMarker + "\n" + code + EndMarker + "\n"
}

// BlockError reports markers that are not one complete pair, each on a line of its own.
// Where the block ends is not known then, and what follows may be the user's.
type BlockError struct {
	File    string
	Line    int
	Problem string
}

func (e *BlockError) Error() string {
	return fmt.Sprintf("%s: line %d: %s; correct or delete the kubewarp lines there, then try again (nothing was changed)", e.File, e.Line, e.Problem)
}

func inFile(err error, file string) error {
	var b *BlockError
	if errors.As(err, &b) {
		b.File = file
	}
	return err
}

// findMarkers returns where the block is, including the markers and the final newline;
// ok = false: there is none, or it is not complete (err).
func findMarkers(data []byte) (start, end int, ok bool, err error) {
	begin, pos, n := 0, 0, 0 // begin: line of the start marker
	for line := range bytes.Lines(data) {
		n++
		isBegin, isEnd := bytes.Contains(line, []byte(BeginMarker)), bytes.Contains(line, []byte(EndMarker))
		text, problem := string(bytes.TrimSpace(line)), ""
		switch {
		case !isBegin && !isEnd:
		case text != BeginMarker && text != EndMarker:
			problem = "a marker of the kubewarp block is not on a line of its own"
		case isBegin && begin > 0:
			problem = "the kubewarp block starts a second time"
		case isBegin:
			start, begin = pos, n
		case begin == 0:
			problem = "the kubewarp block ends here, but its start (" + BeginMarker + ") is missing"
		case ok:
			problem = "the kubewarp block ends a second time"
		default:
			end, ok = pos+len(line), true
		}
		if problem != "" {
			return 0, 0, false, &BlockError{Line: n, Problem: problem}
		}
		pos += len(line)
	}
	if begin > 0 && !ok {
		return 0, 0, false, &BlockError{Line: begin, Problem: "the kubewarp block starts here, but its end (" + EndMarker + ") is missing"}
	}
	return start, end, ok, nil
}

func blockRange(data []byte) (start, end int, ok bool) {
	start, end, ok, _ = findMarkers(data)
	return start, end, ok
}

// Preview returns only what Apply writes (remove = false) or takes out, without the rest of
// the startup file, which can hold secrets.
func Preview(t Target, o Options, remove bool) string {
	if !remove {
		if t.Shell == "fish" {
			return Snippet("fish", o)
		}
		return blockText(t, o)
	}
	data, err := os.ReadFile(t.File)
	if err != nil || t.Shell == "fish" {
		return string(data)
	}
	start, end, _ := blockRange(data)
	return string(data[start:end])
}

// Content returns the new content of t's file with the integration installed (remove =
// false) or removed. old is the current content (nil if the file does not exist); its
// markers must be complete, see Status.
func Content(t Target, old []byte, o Options, remove bool) []byte {
	if t.Shell == "fish" {
		if remove {
			return nil
		}
		return []byte(Snippet("fish", o))
	}
	start, end, ok := blockRange(old)
	var out []byte
	switch {
	case ok:
		out = append(out, old[:start]...)
		if !remove {
			out = append(out, blockText(t, o)...)
		}
		out = append(out, old[end:]...)
	case remove:
		return old
	default:
		out = append(out, old...)
		if len(out) > 0 && out[len(out)-1] != '\n' {
			out = append(out, '\n')
		}
		if len(out) > 0 {
			out = append(out, '\n')
		}
		out = append(out, blockText(t, o)...)
	}
	return out
}

// Apply installs (or removes) the integration for t. Removing a symlinked fish file removes
// the link: what it points at is the user's, for example in a dotfiles repository.
func Apply(t Target, o Options, remove bool) error {
	if t.Shell == "fish" {
		if remove {
			err := os.Remove(t.File)
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		path, mode, _, err := readRC(t.File)
		if err != nil {
			return err
		}
		return fsutil.WriteAtomic(path, []byte(Snippet("fish", o)), mode)
	}
	path, mode, old, err := readRC(t.File)
	if err != nil {
		return err
	}
	if _, _, _, err := findMarkers(old); err != nil {
		return inFile(err, t.File)
	}
	return writeKeepingFile(path, Content(t, old, o, remove), mode)
}

// readRC resolves symlinks and returns the real path, its mode and content.
func readRC(file string) (path string, mode fs.FileMode, data []byte, err error) {
	path, mode = fsutil.Target(file), 0o644
	data, err = os.ReadFile(path) //nolint:gosec // the user's own rc file
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return path, mode, nil, nil
	case err != nil:
		return "", 0, nil, err
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", 0, nil, err
	}
	return path, st.Mode().Perm(), data, nil
}

// writeKeepingFile replaces path atomically (temp file + rename in the same directory)
// with the given mode. path is the symlink target, so links stay intact.
func writeKeepingFile(path string, data []byte, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".kubewarp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Legacy lists files of the predecessor shell tool (fish functions of `ks`) that are
// still installed. They keep working beside kubewarp, but kubewarp's functions, defined
// at startup, take precedence.
func Legacy(env Env) []string {
	fish := filepath.Join(configHome(env), "fish")
	var found []string
	for _, rel := range []string{
		"conf.d/kube.fish", "functions/ks.fish", "functions/kube_switch.fish",
		"functions/__ks_check.fish", "functions/__ks_guard.fish", "functions/__ks_selected.fish",
		"functions/__ks_type.fish", "functions/ks_color.fish",
	} {
		p := filepath.Join(fish, rel)
		if _, err := os.Stat(p); err == nil {
			found = append(found, p)
		}
	}
	for _, rel := range []string{"functions/oc.fish", "functions/kubectl.fish"} {
		p := filepath.Join(fish, rel)
		if data, err := os.ReadFile(p); err == nil && strings.Contains(string(data), "__ks_guard") { //nolint:gosec // fixed names under the fish config
			found = append(found, p)
		}
	}

	return found
}
