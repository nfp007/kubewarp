// SPDX-License-Identifier: GPL-3.0-or-later

package shell

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestQuote(t *testing.T) {
	if got := posixQuote(`a'b c`); got != `'a'\''b c'` {
		t.Errorf("posix = %s", got)
	}
	if got := fishQuote(`a'b\c`); got != `'a\'b\\c'` {
		t.Errorf("fish = %s", got)
	}
}

func TestInitUnsupported(t *testing.T) {
	if _, err := Init("tcsh", Options{Fn: "kw", NonePath: "/x"}); err == nil {
		t.Error("expected error")
	}
}

// TestShellsEvaluate runs the generated code in each installed shell and checks the
// exported variables. Shells that are not installed are skipped.
func TestShellsEvaluate(t *testing.T) {
	const kc = `/tmp/it's here/config.dev`
	for _, sh := range Shells {
		t.Run(sh, func(t *testing.T) {
			bin, err := exec.LookPath(sh)
			if err != nil {
				t.Skipf("%s not installed", sh)
			}
			script := Select(sh, kc, "dev") + `echo "$KUBECONFIG|$KUBEWARP_CLUSTER"` + "\n" +
				Unselect(sh, "/none") + `echo "$KUBECONFIG|$KUBEWARP_CLUSTER"` + "\n"
			cmd := exec.Command(bin, "-c", script)
			cmd.Dir = t.TempDir() // not the developer's settings
			cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + cmd.Dir}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			want := kc + "|dev\n/none|\n"
			if string(out) != want {
				t.Errorf("got %q, want %q", out, want)
			}
		})
	}
}

func TestInitParses(t *testing.T) {
	for _, sh := range Shells {
		t.Run(sh, func(t *testing.T) {
			bin, err := exec.LookPath(sh)
			if err != nil {
				t.Skipf("%s not installed", sh)
			}
			code, err := Init(sh, Options{Fn: "kw", NonePath: "/state/none.kubeconfig", StatusDir: "/cache", Guard: true})
			if err != nil {
				t.Fatal(err)
			}
			// Load the integration without KUBEWARP_CLUSTER: KUBECONFIG must point at none.
			script := code + `echo "$KUBECONFIG"` + "\n"
			cmd := exec.Command(bin, "-c", script)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if !strings.HasSuffix(string(out), "/state/none.kubeconfig\n") {
				t.Errorf("got %q", out)
			}
		})
	}
}

// TestGuard runs oc through the generated guard in each installed shell.
func TestGuard(t *testing.T) {
	for _, sh := range Shells {
		t.Run(sh, func(t *testing.T) {
			bin, err := exec.LookPath(sh)
			if err != nil {
				t.Skipf("%s not installed", sh)
			}
			dir := t.TempDir()
			fakeBin, statusDir := filepath.Join(dir, "bin"), filepath.Join(dir, "status")
			for _, d := range []string{fakeBin, statusDir} {
				if err := os.Mkdir(d, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(fakeBin, "oc"), []byte("#!/bin/sh\necho \"ran $*\"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(statusDir, "dev.json"), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			code, err := Init(sh, Options{Fn: "kw", NonePath: "/none", StatusDir: statusDir, Guard: true})
			if err != nil {
				t.Fatal(err)
			}
			rc := `echo "rc=$?"`
			if sh == "fish" {
				rc = `echo "rc=$status"`
			}
			script := code + `
oc get pods; ` + rc + `
oc version --client
oc version --client=true
oc --kubeconfig=/x get pods
oc help
oc get routes --help
oc get nodes -o wide -h
oc exec pod -- ls --help; ` + rc + `
` + Select(sh, "/k/config.dev", "dev") + `oc get pods
oc login -w; ` + rc + "\n"
			cmd := exec.Command(bin, "-c", script)
			cmd.Env = []string{"PATH=" + fakeBin + ":/usr/bin:/bin", "HOME=" + dir}
			out, _ := cmd.CombinedOutput()
			want := []string{
				"oc: no cluster selected; run kw", "rc=1",
				"ran version --client\n", "ran version --client=true", "ran --kubeconfig=/x get pods", "ran help",
				"ran get routes --help", "ran get nodes -o wide -h",
				"ran get pods", "ran login -w", "rc=0",
			}
			got := string(out)
			for _, w := range want {
				if !strings.Contains(got, w) {
					t.Errorf("output lacks %q:\n%s", w, got)
				}
			}
			if strings.Contains(got, "ran exec") {
				t.Errorf("--help after -- belongs to the other command:\n%s", got)
			}
			if strings.Count(got, "ran get pods") != 1 {
				t.Errorf("unselected oc get pods ran:\n%s", got)
			}
			if _, err := os.Stat(filepath.Join(statusDir, "dev.json")); err == nil {
				t.Error("oc login did not drop the cached status")
			}
		})
	}
}

func TestColorize(t *testing.T) {
	if got := Colorize("bash", "red", "x"); got != "\001\033[1;38;5;196m\002x\001\033[0m\002" {
		t.Errorf("bash: %q", got)
	}
	if got := Colorize("zsh", "nope", "x"); got != "%{\033[1;38;5;33m%}x%{\033[0m%}" {
		t.Errorf("zsh: %q", got)
	}
	if got := Colorize("fish", "green", "x"); got != "\033[1;38;5;46mx\033[0m" {
		t.Errorf("fish: %q", got)
	}
}

func TestSegment(t *testing.T) {
	if got, want := Segment("fish", PromptPlain, "red", "⎈ prod"), Colorize("fish", "red", "⎈ prod"); got != want {
		t.Errorf("plain = %q, want %q", got, want)
	}
	for _, tc := range []struct{ sh, color, want string }{
		{"fish", "red", "\033[1;38;5;231;48;5;196m ⎈ prod \033[0;38;5;196m\033[0m "},
		{"fish", "yellow", "\033[1;38;5;16;48;5;226m ⎈ prod \033[0;38;5;226m\033[0m "},
		{"bash", "red", "\001\033[1;38;5;231;48;5;196m\002 ⎈ prod \001\033[0;38;5;196m\002\001\033[0m\002 "},
		{"zsh", "red", "%{\033[1;38;5;231;48;5;196m%} ⎈ prod %{\033[0;38;5;196m%}%{\033[0m%} "},
		{"fish", "nonsense", "\033[1;38;5;231;48;5;33m ⎈ prod \033[0;38;5;33m\033[0m "},
	} {
		if got := Segment(tc.sh, PromptArrow, tc.color, "⎈ prod"); got != tc.want {
			t.Errorf("arrow %s %s = %q, want %q", tc.sh, tc.color, got, tc.want)
		}
	}
	if TextColor("cyan") != "black" || TextColor("red") != "white" {
		t.Error("TextColor")
	}
}

// TestPromptHook runs the generated prompt hook in each installed shell with a fake
// kubewarp that echoes its arguments.
func TestPromptHook(t *testing.T) {
	scripts := map[string]string{
		// fish: the hook wraps fish_prompt on the first prompt event.
		"fish": `function fish_prompt; echo -n "orig($status)>"; end
function fish_right_prompt; echo -n "R"; end
emit fish_prompt
false; fish_prompt; echo
set -gx KUBEWARP_CLUSTER dev
false; fish_prompt; echo
true; fish_prompt; echo
fish_right_prompt; echo
function prompt_segment; echo -n "PS($argv)"; end
fish_prompt; echo
set -gx KUBEWARP_CLUSTER ''
fish_prompt; echo
`,
		"zsh": `PROMPT='orig>'; RPROMPT='R'
false; __kubewarp_prompt; echo "rc=$? $PROMPT|$RPROMPT"
KUBEWARP_CLUSTER=dev
false; __kubewarp_prompt; echo "rc=$? $PROMPT|$RPROMPT"
__kubewarp_prompt; echo "again $PROMPT"
PROMPT='new>'; __kubewarp_prompt; echo "changed $PROMPT"
KUBEWARP_CLUSTER=; __kubewarp_prompt; echo "none $PROMPT|$RPROMPT"
echo "hooks ${#precmd_functions}"
`,
		"bash": `PS1='orig>'
false; eval "$PROMPT_COMMAND"; echo "rc=$? $PS1"
KUBEWARP_CLUSTER=dev
false; eval "$PROMPT_COMMAND"; echo "rc=$? $PS1"
eval "$PROMPT_COMMAND"; echo "again $PS1"
PS1='new>'; eval "$PROMPT_COMMAND"; echo "changed $PS1"
KUBEWARP_CLUSTER=; eval "$PROMPT_COMMAND"; echo "none $PS1"
echo "pc $PROMPT_COMMAND"
`,
	}
	want := map[string][]string{
		"fish": {
			"orig(1)>",
			"SEG(prompt --style arrow)orig(1)>",
			"SEG(prompt --style arrow)orig(0)>",
			"SEG(prompt --context) R",
			"PS(ffff00 black ⎈ dev)orig(0)>",
			"orig(0)>",
		},
		"zsh": {
			"rc=1 orig>|R",
			"rc=1 SEG(prompt --shell zsh --style arrow)orig>|SEG(prompt --shell zsh --context) R",
			"again SEG(prompt --shell zsh --style arrow)orig>",
			"changed SEG(prompt --shell zsh --style arrow)new>",
			"none new>|R",
			"hooks 1",
		},
		"bash": {
			"rc=1 orig>",
			"rc=1 SEG(prompt --shell bash --style arrow)orig>",
			"again SEG(prompt --shell bash --style arrow)orig>",
			"changed SEG(prompt --shell bash --style arrow)new>",
			"none new>",
			"pc __kubewarp_prompt",
		},
	}
	for _, sh := range Shells {
		t.Run(sh, func(t *testing.T) {
			bin, err := exec.LookPath(sh)
			if err != nil {
				t.Skipf("%s not installed", sh)
			}
			dir := t.TempDir()
			fake := "#!/bin/sh\ncase \"$*\" in *--fields*) printf 'dev\\nyellow\\nctx\\nffff00\\n' ;; *) printf 'SEG(%s)' \"$*\" ;; esac\n"
			if err := os.WriteFile(filepath.Join(dir, "kubewarp"), []byte(fake), 0o700); err != nil {
				t.Fatal(err)
			}
			code, err := Init(sh, Options{Fn: "kw", NonePath: "/none", StatusDir: dir, Prompt: PromptArrow, PromptRight: true})
			if err != nil {
				t.Fatal(err)
			}
			// Loading the integration twice must not add the hook twice.
			script := code + code + scripts[sh]
			args := []string{"-c", script}
			if sh == "fish" {
				args = append([]string{"--no-config"}, args...) // no system hooks (OSC 7)
			}
			cmd := exec.Command(bin, args...)
			cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "HOME=" + dir}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			got := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
			if strings.Join(got, "\n") != strings.Join(want[sh], "\n") {
				t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want[sh], "\n"))
			}
		})
	}
}

func TestPromptHookPlainAndNone(t *testing.T) {
	for _, sh := range Shells {
		code, _ := Init(sh, Options{Fn: "kw", NonePath: "/n", StatusDir: "/s", Prompt: PromptNone})
		if strings.Contains(code, "__kubewarp_prompt") {
			t.Errorf("%s: hook with prompt none", sh)
		}
		code, _ = Init(sh, Options{Fn: "kw", NonePath: "/n", StatusDir: "/s", Prompt: PromptPlain})
		if !strings.Contains(code, "--style plain") || strings.Contains(code, "--context") || strings.Contains(code, "prompt_segment") {
			t.Errorf("%s: plain hook:\n%s", sh, code)
		}
	}
	if got := promptText("zsh", "a%b$(x)`y`\\z"); got != "a%%b?(x)?y??z" {
		t.Errorf("zsh escape %q", got)
	}
	if got := promptText("bash", "a%b$(x)`y`\\z"); got != "a%b?(x)?y??z" {
		t.Errorf("bash escape %q", got)
	}
	if got := promptText("fish", "$(x)"); got != "$(x)" {
		t.Errorf("fish escape %q", got)
	}
}

// TestPromptHookWithoutKubewarp: a removed binary leaves the prompt intact and quiet.
func TestPromptHookWithoutKubewarp(t *testing.T) {
	scripts := map[string]string{
		"fish": "function fish_prompt; echo -n \"orig>\"; end\nemit fish_prompt\nset -gx KUBEWARP_CLUSTER dev\nfalse; fish_prompt; echo \" rc=1\"\nfish_right_prompt; echo\n",
		"zsh":  "PROMPT='orig>'\nKUBEWARP_CLUSTER=dev\nfalse; __kubewarp_prompt; echo \"$PROMPT rc=$?\"\n",
		"bash": "PS1='orig>'\nKUBEWARP_CLUSTER=dev\nfalse; eval \"$PROMPT_COMMAND\"; echo \"$PS1 rc=$?\"\n",
	}
	for _, sh := range Shells {
		t.Run(sh, func(t *testing.T) {
			bin, err := exec.LookPath(sh)
			if err != nil {
				t.Skipf("%s not installed", sh)
			}
			code, err := Init(sh, Options{Fn: "kw", NonePath: "/none", StatusDir: "/s", Prompt: PromptArrow, PromptRight: true})
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"-c", code + scripts[sh]}
			if sh == "fish" {
				args = append([]string{"--no-config"}, args...)
			}
			cmd := exec.Command(bin, args...)
			cmd.Env = []string{"PATH=" + t.TempDir(), "HOME=" + t.TempDir()} // no kubewarp, no coreutils
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if got := strings.TrimSpace(string(out)); got != "orig> rc=1" {
				t.Errorf("got %q", got)
			}
		})
	}
}

// runShell runs script in sh with bin first in PATH and a home directory of its own.
func runShell(t *testing.T, sh, bin, script string) string {
	t.Helper()
	path, err := exec.LookPath(sh)
	if err != nil {
		t.Skipf("%s not installed", sh)
	}
	args := []string{"-c", script}
	if sh == "zsh" {
		args = []string{"-fc", script}
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + cmd.Dir}
	out, _ := cmd.CombinedOutput()
	if _, err := os.Stat(filepath.Join(cmd.Dir, "PWNED")); err == nil {
		t.Errorf("%s ran code from the completion data", sh)
	}
	return string(out)
}

func fakeKubewarp(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kubewarp"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestBashCompletion(t *testing.T) {
	bin := fakeKubewarp(t, `printf 'prod\thttps://api:6443\n$(touch$IFS$HOME/PWNED)\tx\npre*\ty\ndev\t$(touch $HOME/PWNED)\n'`)
	code, err := Init("bash", Options{Fn: "kw", NonePath: "/none"})
	if err != nil {
		t.Fatal(err)
	}
	complete := func(words string, n string) string {
		return runShell(t, "bash", bin, code+"COMP_WORDS=("+words+"); COMP_CWORD="+n+"; __kubewarp_complete_kw; printf '%s,' \"${COMPREPLY[@]}\"")
	}
	for _, tt := range [][3]string{
		{"kw p", "1", "prod,pre*,"},
		{"kw prod", "1", "prod,"},
		{`kw ""`, "1", "prod,$(touch$IFS$HOME/PWNED),pre*,dev,"},
		{"kw '*'", "1", ","},
		{"kw login d", "2", "dev,"},
		{"kw list d", "2", "dev,"},
		{"kw list prod d", "3", "dev,"},
		{"kw ls prod dev p", "4", "prod,pre*,"},
		{"kw login prod d", "3", ","},
		{"kw clone d", "2", "dev,"},
		{"kw import d", "2", ","}, // left to bash: file names
	} {
		if got := complete(tt[0], tt[1]); got != tt[2] {
			t.Errorf("%s: %q, want %q", tt[0], got, tt[2])
		}
	}
}

// The words after kw sync go to kubewarp, which knows what can follow; add takes files.
func TestSyncCompletion(t *testing.T) {
	bin := fakeKubewarp(t, `[ "$1 $2" = "shell complete" ] || exit 0
[ "$3 $4" = "sync add" ] && exit 0
shift 2
sep='	'
for a; do [ "$a" = --zsh ] && sep=:; done
printf '<%s>' "$@" | { read -r l; printf 'got-%s%sx\n' "$l" "$sep"; }`)
	// words typed so far, the last one is completed → what kubewarp was asked for
	for _, tt := range [][2]string{
		{"kw sync ", "<sync>"},
		{"kw sync remove ", "<sync><remove>"},
		{"kw sync remove x ", "<sync><remove><x>"},
		{"kw sync list ", "<sync><list>"},
		{"kw login ", "<2>"},
		{"kw clone ", "<2>"},
		{"kw list ", "<2>"},
		{"kw list prod ", "<2>"},
		{"kw ls prod dev ", "<2>"},
		{"kw update ", "<update>"},
		{"kw clone prod ", ""}, // the new name
		{"kw sync add ", ""},
		{"kw export ", ""},
	} {
		for _, sh := range Shells {
			tt := [2]string{strings.Replace(tt[0], "kw", "ks", 1), tt[1]} // any name works
			code, err := Init(sh, Options{Fn: "ks", NonePath: "/none"})
			if err != nil {
				t.Fatal(err)
			}
			words := strings.Fields(tt[0])
			script := ""
			switch sh {
			case "fish":
				script = "complete -C '" + tt[0] + "'"
			case "bash":
				script = fmt.Sprintf("COMP_WORDS=(%s ''); COMP_CWORD=%d; __kubewarp_complete_ks; printf '%%s\n' \"${COMPREPLY[@]}\"", tt[0], len(words))
			case "zsh":
				script = fmt.Sprintf("_files() { :; }; _describe() { print -rl -- $items; }; words=(%s ''); CURRENT=%d; __kubewarp_complete_ks", tt[0], len(words)+1)
			}
			out := runShell(t, sh, bin, code+script)
			got := strings.ReplaceAll(out, "<--zsh>", "")
			if tt[1] == "" && strings.Contains(got, "got-") || tt[1] != "" && !strings.Contains(got, "got-"+tt[1]) {
				t.Errorf("%s: %q: %q, want %q", sh, tt[0], out, tt[1])
			}
		}
	}
}

// Aliases the user has must not break the integration, and one of the switch function
// must not hide it.
func TestInitWithAliases(t *testing.T) {
	bin := fakeKubewarp(t, `echo "echo switched"`)
	for _, sh := range []string{"bash", "zsh"} {
		t.Run(sh, func(t *testing.T) {
			code, err := Init(sh, Options{Fn: "k", NonePath: "/none", StatusDir: "/s", Guard: true})
			if err != nil {
				t.Fatal(err)
			}
			pre := "alias k=kubectl kubectl=kubecolor oc=ocolor\n"
			if sh == "bash" {
				pre = "shopt -s expand_aliases\n" + pre
			}
			// eval as in the startup file: aliases apply to the generated code.
			script := pre + "eval " + posixQuote(code) + "\neval 'k prod'\nalias kubectl\n\\kubectl get pods\ntype kubecolor\n"
			out := runShell(t, sh, bin, script)
			if !strings.Contains(out, "switched") || !strings.Contains(out, "kubecolor") || !strings.Contains(out, "kubectl: no cluster selected; run k") ||
				strings.Contains(out, "parse error") || strings.Contains(out, "is a function") || strings.Contains(out, "shell function") {
				t.Errorf("%s", out)
			}
		})
	}
}

// A shell started from one where kubewarp ran keeps the KUBECONFIG it inherits, also one
// the user set after "kw none".
func TestChildShellKeepsKubeconfig(t *testing.T) {
	for _, sh := range Shells {
		t.Run(sh, func(t *testing.T) {
			code, err := Init(sh, Options{Fn: "kw", NonePath: "/none"})
			if err != nil {
				t.Fatal(err)
			}
			own := "export KUBECONFIG=/my/own\n"
			if sh == "fish" {
				own = "set -gx KUBECONFIG /my/own\n"
			}
			show := "\necho \"<$KUBECONFIG>\"\n"
			if out := runShell(t, sh, t.TempDir(), own+code+show); !strings.Contains(out, "</none>") {
				t.Errorf("new shell: %s", out)
			}
			if out := runShell(t, sh, t.TempDir(), Unselect(sh, "/none")+own+code+show); !strings.Contains(out, "</my/own>") {
				t.Errorf("child after none: %s", out)
			}
			if out := runShell(t, sh, t.TempDir(), Select(sh, "/k/config.dev", "dev")+code+show); !strings.Contains(out, "</k/config.dev>") {
				t.Errorf("child after dev: %s", out)
			}
		})
	}
}
