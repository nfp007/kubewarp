package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/setup"
	"github.com/nfp007/kubewarp/internal/shell"
)

func TestSetupAsks(t *testing.T) {
	f := newFixture(t)
	f.h.Setenv("SHELL", "/bin/zsh")
	f.h.Write(t, ".zshrc", "export A=1\n")

	// No terminal, no --yes: nothing changes.
	if code := f.run("setup"); code != ExitError || !strings.Contains(f.stderr.String(), "run kubewarp setup --yes") {
		t.Fatalf("no terminal: %d %s", code, f.stderr.String())
	}
	if f.h.Read(t, ".zshrc") != "export A=1\n" {
		t.Fatal("changed without asking")
	}

	f.interactive = true
	f.stdin = "\ny\n" // default prompt, import
	if code := f.run("setup"); code != ExitOK {
		t.Fatalf("setup: %d %s", code, f.stderr.String())
	}
	for _, not := range []string{"PATH", "Name of", "right prompt"} {
		if strings.Contains(f.stderr.String(), not) {
			t.Errorf("asked about %q:\n%s", not, f.stderr.String())
		}
	}
	if got := f.h.Read(t, ".zshrc"); !strings.Contains(got, setup.BeginMarker) || !strings.Contains(got, `eval "$(kubewarp init zsh --prompt plain)"`) {
		t.Errorf("zshrc:\n%s", got)
	}
	if !strings.Contains(f.h.Read(t, ".config/kubewarp/config.yaml"), "name: prod") {
		t.Error("import not done")
	}
	if _, err := os.Stat(filepath.Join(f.h.Dir, ".local/state/kubewarp/none.kubeconfig")); err != nil {
		t.Error("none placeholder missing")
	}
	if f.stdout.Len() != 0 {
		t.Errorf("setup wrote to stdout: %q", f.stdout.String())
	}

	before := f.h.Read(t, ".zshrc")
	if code := f.run("setup"); code != ExitOK || !strings.Contains(f.stderr.String(), "already set up") || f.h.Read(t, ".zshrc") != before {
		t.Errorf("second run: %d %s", code, f.stderr.String())
	}
	if code := f.run("setup", "--yes", "--remove"); code != ExitOK || f.h.Read(t, ".zshrc") != "export A=1\n\n" {
		t.Errorf("remove: %d %q", code, f.h.Read(t, ".zshrc"))
	}
}

func TestSetupYesAndFirstRun(t *testing.T) {
	f := newFixture(t)
	f.h.Write(t, ".bashrc", "")
	if code := f.run(); code != ExitOK || !strings.Contains(f.stdout.String(), "Usage:") {
		t.Errorf("no terminal: help expected, got %d %q", code, f.stdout.String())
	}
	f.interactive = true
	f.parent = "bash"
	f.stdin = "n\n"
	if code := f.run(); code != ExitOK || f.h.Read(t, ".bashrc") != "" {
		t.Fatalf("declined: %d %s", code, f.stderr.String())
	}
	f.stdin = "y\n\nn\n" // yes, default prompt, no import
	if code := f.run(); code != ExitOK || !strings.Contains(f.stderr.String(), "Set up kubewarp for bash now? [Y/n]") {
		t.Fatalf("first run: %d %s", code, f.stderr.String())
	}
	if !strings.Contains(f.h.Read(t, ".bashrc"), "kubewarp init bash") {
		t.Error("bashrc not set up")
	}
	if code := f.run(); code != ExitOK || !strings.Contains(f.stdout.String(), "Usage:") {
		t.Errorf("after setup: help expected")
	}

	f.interactive = false
	if code := f.run("setup", "--yes", "--shell", "fish", "--name", "k"); code != ExitOK {
		t.Fatalf("fish: %d %s", code, f.stderr.String())
	}
	if got := f.h.Read(t, ".config/fish/conf.d/kubewarp.fish"); !strings.Contains(got, "kubewarp init fish --name k | source") {
		t.Errorf("fish file:\n%s", got)
	}
	if code := f.run("setup", "--shell", "tcsh"); code != ExitUsage {
		t.Errorf("tcsh: %d", code)
	}
}

func TestPromptConfigCheckComplete(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	if code := f.run("prompt"); code != ExitError || f.stdout.Len() != 0 || f.stderr.Len() != 0 {
		t.Errorf("nothing selected: %d %q %q", code, f.stdout.String(), f.stderr.String())
	}
	f.h.Setenv("KUBECONFIG", filepath.Join(f.h.Dir, ".kube/config.prod"))
	if code := f.run("prompt", "--shell", "bash"); code != ExitOK || !strings.Contains(f.stdout.String(), "\001") || !strings.Contains(f.stdout.String(), "⎈ prod") {
		t.Errorf("prompt: %d %q", code, f.stdout.String())
	}
	if f.run("prompt", "--context"); !strings.Contains(f.stdout.String(), "⎈ ctx [prod]") {
		t.Errorf("context: %q", f.stdout.String())
	}
	if f.run("prompt", "--fields"); f.stdout.String() != "prod\nblue\nctx\n0087ff\n" {
		t.Errorf("fields: %q", f.stdout.String())
	}
	if f.run("prompt", "--style", "arrow"); f.stdout.String() != shell.Segment("", shell.PromptArrow, "blue", "⎈ prod") {
		t.Errorf("arrow: %q", f.stdout.String())
	}
	if code := f.run("prompt", "--style", "fancy"); code != ExitUsage {
		t.Errorf("bad style: %d", code)
	}

	if code := f.run("config", "check"); code != ExitOK {
		t.Errorf("config check: %d %s", code, f.stdout.String())
	}
	cfg := f.h.Read(t, ".config/kubewarp/config.yaml")
	f.h.Write(t, ".config/kubewarp/config.yaml", cfg+"keys:\n  switch:\n    nope: [x]\ncolour: red\n")
	if code := f.run("config", "check"); code != ExitError || !strings.Contains(f.stdout.String(), "colour") {
		t.Errorf("unknown key: %d %s", code, f.stdout.String())
	}
	f.h.Write(t, ".config/kubewarp/config.yaml", cfg+"keys:\n  switch:\n    nope: [x]\n")
	if code := f.run("config", "check"); code != ExitError || !strings.Contains(f.stdout.String(), "nope") {
		t.Errorf("bad key action: %d %s", code, f.stdout.String())
	}
	f.h.Write(t, ".config/kubewarp/config.yaml", cfg)

	f.run("shell", "complete", "1")
	for _, want := range []string{"prod\thttps://api.prod.example.com:6443\n", "none\tselect no cluster\n", "login\t"} {
		if !strings.Contains(f.stdout.String(), want) {
			t.Errorf("complete lacks %q:\n%s", want, f.stdout.String())
		}
	}
	if f.run("shell", "complete", "2", "--zsh"); strings.Contains(f.stdout.String(), "none") || !strings.Contains(f.stdout.String(), "dev:https://127.0.0.1:40000") {
		t.Errorf("complete 2:\n%s", f.stdout.String())
	}
}

// Setup touches only the shell it is run from, not $SHELL and not the other ones.
func TestSetupCurrentShell(t *testing.T) {
	f := newFixture(t)
	f.h.Setenv("SHELL", "/bin/zsh")
	f.h.Write(t, ".zshrc", "")
	f.h.Write(t, ".bashrc", "")
	f.parent = "fish"
	if code := f.run("setup", "--yes"); code != ExitOK {
		t.Fatalf("setup: %d %s", code, f.stderr.String())
	}
	if f.h.Read(t, ".zshrc") != "" || f.h.Read(t, ".bashrc") != "" {
		t.Error("another shell was changed")
	}
	if !strings.Contains(f.h.Read(t, ".config/fish/conf.d/kubewarp.fish"), "kubewarp init fish") {
		t.Error("fish not set up")
	}
	if !strings.Contains(f.stderr.String(), "exec fish") {
		t.Errorf("next step:\n%s", f.stderr.String())
	}

	// --remove covers every shell.
	f.run("setup", "--yes", "--shell", "bash")
	if code := f.run("setup", "--yes", "--remove"); code != ExitOK || strings.Contains(f.h.Read(t, ".bashrc"), "kubewarp") {
		t.Errorf("remove: %d %s", code, f.stderr.String())
	}
	if _, err := os.Stat(filepath.Join(f.h.Dir, ".config/fish/conf.d/kubewarp.fish")); err == nil {
		t.Error("fish file not removed")
	}

	f.parent = ""
	f.h.Setenv("SHELL", "/bin/tcsh")
	if code := f.run("setup", "--yes"); code != ExitUsage || !strings.Contains(f.stderr.String(), "--shell") {
		t.Errorf("unknown shell: %d %s", code, f.stderr.String())
	}
}

func TestSetupPath(t *testing.T) {
	f := newFixture(t)
	f.parent, f.interactive = "zsh", true
	f.exe = filepath.Join(f.h.Dir, ".local/bin/kubewarp")
	f.h.Write(t, ".zshrc", "")
	const line = `*) export PATH="$HOME/.local/bin:$PATH" ;;`

	f.stdin = "n\n\nn\n" // no PATH, default prompt, no import
	if code := f.run("setup"); code != ExitOK || strings.Contains(f.h.Read(t, ".zshrc"), "PATH=") ||
		!strings.Contains(f.stderr.String(), "~/.local/bin is not in your PATH. Add it? [Y/n]") ||
		!strings.Contains(f.stderr.String(), "kw will not load until") {
		t.Fatalf("declined: %d %s\n%s", code, f.stderr.String(), f.h.Read(t, ".zshrc"))
	}
	f.stdin = "\n\nn\n"
	if code := f.run("setup"); code != ExitOK || !strings.Contains(f.h.Read(t, ".zshrc"), line) {
		t.Fatalf("accepted: %d %s\n%s", code, f.stderr.String(), f.h.Read(t, ".zshrc"))
	}
	// Not asked again, whether the shell was restarted or not; the entry stays.
	before := f.h.Read(t, ".zshrc")
	for _, restarted := range []bool{false, true} {
		if restarted {
			bin := filepath.Join(f.h.Dir, ".local/bin")
			f.h.Write(t, ".local/bin/kubewarp", "")
			if err := os.Chmod(filepath.Join(bin, "kubewarp"), 0o700); err != nil {
				t.Fatal(err)
			}
			f.h.Setenv("PATH", bin)
		}
		f.stdin = "\nn\n"
		if code := f.run("setup"); code != ExitOK || strings.Contains(f.stderr.String(), "not in your PATH") || f.h.Read(t, ".zshrc") != before {
			t.Errorf("re-run (restarted %v): %d %s", restarted, code, f.stderr.String())
		}
	}
	if code := f.run("setup", "--yes", "--add-path=false"); code != ExitOK || strings.Contains(f.h.Read(t, ".zshrc"), "PATH=") {
		t.Errorf("--add-path=false: %d\n%s", code, f.h.Read(t, ".zshrc"))
	}
	if code := f.run("setup", "--yes", "--add-path"); code != ExitOK || !strings.Contains(f.h.Read(t, ".zshrc"), line) {
		t.Errorf("--add-path: %d\n%s", code, f.h.Read(t, ".zshrc"))
	}
}

func TestSetupFirstRun(t *testing.T) {
	f := newFixture(t)
	f.parent, f.interactive = "fish", true
	f.exe = filepath.Join(f.h.Dir, ".local/bin/kubewarp")
	f.stdin = "n\n"
	if code := f.run("setup", "--first-run"); code != ExitOK || !strings.Contains(f.stderr.String(), "Later: ~/.local/bin/kubewarp setup") {
		t.Errorf("declined: %d %s", code, f.stderr.String())
	}
	f.stdin = "\n\n\nn\n" // yes, PATH, prompt, no import
	if code := f.run("setup", "--first-run"); code != ExitOK || !strings.Contains(f.h.Read(t, ".config/fish/conf.d/kubewarp.fish"), "set -gx PATH") {
		t.Errorf("accepted: %d %s", code, f.stderr.String())
	}
	f.stdin = ""
	if code := f.run("setup", "--first-run"); code != ExitOK || !strings.Contains(f.stderr.String(), "already set up") {
		t.Errorf("again: %d %s", code, f.stderr.String())
	}
	// Set up earlier without PATH: it does not load, so offer to repair it.
	f.run("setup", "--yes", "--add-path=false")
	f.stdin = "\n\n\nn\n"
	if code := f.run("setup", "--first-run"); code != ExitOK || !strings.Contains(f.h.Read(t, ".config/fish/conf.d/kubewarp.fish"), "set -gx PATH") {
		t.Errorf("repair: %d %s", code, f.stderr.String())
	}
}

func TestSetupKeepsOptions(t *testing.T) {
	f := newFixture(t)
	f.parent = "zsh"
	f.h.Write(t, ".zshrc", "")
	if code := f.run("setup", "--yes", "--name", "-x"); code != ExitUsage {
		t.Errorf("invalid name: %d", code)
	}
	if code := f.run("setup", "--yes", "--name", "kx", "--no-guard", "--prompt", "plain"); code != ExitOK {
		t.Fatalf("setup: %d %s", code, f.stderr.String())
	}
	before := f.h.Read(t, ".zshrc")
	if !strings.Contains(before, "kubewarp init zsh --name kx --no-guard --prompt plain") {
		t.Fatalf("zshrc:\n%s", before)
	}
	if code := f.run("setup", "--yes"); code != ExitOK || f.h.Read(t, ".zshrc") != before {
		t.Errorf("--yes changed the options: %d\n%s", code, f.h.Read(t, ".zshrc"))
	}
	f.interactive, f.stdin = true, "\nn\n"
	if code := f.run("setup"); code != ExitOK || f.h.Read(t, ".zshrc") != before {
		t.Errorf("re-run: %d %s", code, f.stderr.String())
	}
}

func TestSetupPrompt(t *testing.T) {
	f := newFixture(t)
	f.h.Setenv("SHELL", "/bin/zsh")
	f.h.Write(t, ".zshrc", "")

	// An install from before prompts existed: --yes keeps it without a prompt.
	if code := f.run("setup", "--yes", "--shell", "zsh"); code != ExitOK {
		t.Fatalf("setup --yes: %d %s", code, f.stderr.String())
	}
	old := f.h.Read(t, ".zshrc")
	if strings.Contains(old, "--prompt") {
		t.Fatalf("--yes added a prompt:\n%s", old)
	}
	if code := f.run("setup", "--yes", "--shell", "zsh"); code != ExitOK || f.h.Read(t, ".zshrc") != old {
		t.Errorf("--yes changed an old install: %d\n%s", code, f.h.Read(t, ".zshrc"))
	}

	f.interactive = true
	f.stdin = "fancy\n4\n2\nn\n" // two invalid answers; arrow; no import
	if code := f.run("setup", "--shell", "zsh", "--prompt-right"); code != ExitOK {
		t.Fatalf("setup: %d %s", code, f.stderr.String())
	}
	errOut := f.stderr.String()
	for _, want := range []string{`"fancy": answer 1, 2 or 3`, `"4": answer`, shell.ArrowGlyph, "Choice [1]: "} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
	if got := f.h.Read(t, ".zshrc"); !strings.Contains(got, "kubewarp init zsh --prompt arrow --prompt-right") {
		t.Fatalf("zshrc:\n%s", got)
	}
	// The installed style is the default.
	f.stdin = "\nn\n"
	if code := f.run("setup", "--shell", "zsh"); code != ExitOK || !strings.Contains(f.stderr.String(), "Choice [2]: ") || !strings.Contains(f.stderr.String(), "already set up") {
		t.Errorf("re-run: %d %s", code, f.stderr.String())
	}

	// Flags skip the questions.
	f.interactive = false
	if code := f.run("setup", "--yes", "--shell", "zsh", "--prompt", "arrow"); code != ExitOK || !strings.Contains(f.h.Read(t, ".zshrc"), "--prompt arrow --prompt-right") {
		t.Errorf("--prompt arrow: %d\n%s", code, f.h.Read(t, ".zshrc"))
	}
	if code := f.run("setup", "--yes", "--prompt", "fancy"); code != ExitUsage {
		t.Errorf("--prompt fancy: %d", code)
	}

	// Powerlevel10k: no hook, a note.
	f.h.Write(t, ".zshrc", "source ~/powerlevel10k/powerlevel10k.zsh-theme\n")
	if code := f.run("setup", "--yes", "--shell", "zsh", "--prompt", "plain"); code != ExitOK || !strings.Contains(f.stderr.String(), "Powerlevel10k") {
		t.Errorf("p10k: %d %s", code, f.stderr.String())
	}
	if got := f.h.Read(t, ".zshrc"); strings.Contains(got, "--prompt") || !strings.Contains(got, "kubewarp init zsh") {
		t.Errorf("p10k zshrc:\n%s", got)
	}

	// Segments already in the prompt are reported precisely (the predecessor's layout:
	// a theme calling prompt_kube, which reads the old colour file).
	f.h.Write(t, ".config/fish/functions/fish_prompt.fish", "function fish_prompt\n  prompt_status\n  prompt_kube\n  prompt_dir\nend\n")
	f.h.Write(t, ".config/fish/functions/prompt_kube.fish", "function prompt_kube\n  grep x ~/.kube/.config_colors\nend\n")
	f.h.Write(t, ".config/fish/functions/ks_color.fish", "function ks_color\n  echo >> ~/.kube/.config_colors\nend\n")
	f.h.Write(t, ".config/fish/functions/fish_right_prompt.fish", "function fish_right_prompt\n  grep x ~/.kube/.config_colors\nend\n")
	f.h.Write(t, ".config/fish/config.fish", "function fish_greeting; kubewarp prompt; end\n")
	if code := f.run("setup", "--yes", "--shell", "fish", "--prompt", "arrow", "--prompt-right"); code != ExitOK {
		t.Fatalf("fish: %d %s", code, f.stderr.String())
	}
	errOut = f.stderr.String()
	for _, want := range []string{
		"~/.config/fish/functions/fish_prompt.fish calls prompt_kube, the old ks segment: remove that call",
		"~/.config/fish/functions/fish_right_prompt.fish is the old ks right prompt: move it aside",
		"~/.config/fish/config.fish calls kubewarp prompt: remove that call",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
	for _, not := range []string{"ks_color.fish calls", "ks_color.fish is", "prompt_kube.fish calls", "prompt_kube.fish is"} {
		if strings.Contains(errOut, not) {
			t.Errorf("stderr names %q:\n%s", not, errOut)
		}
	}

	// A Powerlevel10k zsh as login shell does not strip fish's prompt on --yes.
	fish := f.h.Read(t, ".config/fish/conf.d/kubewarp.fish")
	if code := f.run("setup", "--yes"); code != ExitOK || f.h.Read(t, ".config/fish/conf.d/kubewarp.fish") != fish {
		t.Errorf("--yes with p10k zsh changed fish: %d\n%s", code, f.h.Read(t, ".config/fish/conf.d/kubewarp.fish"))
	}

	// --prompt-right needs a style; bash gets no right prompt.
	if code := f.run("setup", "--yes", "--prompt", "none", "--prompt-right"); code != ExitUsage {
		t.Errorf("--prompt none --prompt-right: %d", code)
	}
	if code := f.run("init", "bash", "--prompt-right"); code != ExitUsage {
		t.Errorf("init --prompt-right alone: %d", code)
	}
	f.h.Write(t, ".bashrc", "")
	if code := f.run("setup", "--yes", "--shell", "bash", "--prompt", "plain", "--prompt-right"); code != ExitOK ||
		!strings.Contains(f.h.Read(t, ".bashrc"), "init bash --prompt plain)") {
		t.Errorf("bash right: %d\n%s", code, f.h.Read(t, ".bashrc"))
	}
}
