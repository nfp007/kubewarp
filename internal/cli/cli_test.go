// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/nfp007/kubewarp/internal/diagnose"
	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/testutil"
)

type fixture struct {
	h              *testutil.Home
	stdout, stderr bytes.Buffer
	menuResult     menu.Result
	menuShown      bool
	menuView       string
	menuFirst      string // the menu as first shown, before menuKeys
	// menuKeys, if set, are pressed in the menu (file changes happen; terminal actions
	// do not run) and the menu's own result is returned instead of menuResult.
	menuKeys    []string
	state       string // fake oc/kubectl state dir
	stdin       string // answers to setup questions
	interactive bool
	parent      string // shell kubewarp is started from
	exe         string
	seen        bool                 // stderr is a terminal
	background  func([]string) error // nil: no update check
	http        *http.Client
	in          io.Reader // instead of stdin
	menuRun     func(menu.Model) (menu.Result, error)
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{h: testutil.NewHome(t)}
	f.h.Write(t, ".kube/config.prod", testutil.KubeConfig("https://api.prod.example.com:6443"))
	f.h.Write(t, ".kube/config.dev", testutil.KubeConfig("https://127.0.0.1:40000"))
	f.tools(t, "oc", "kubectl")
	return f
}

// tools installs fake oc/kubectl (only those named) as the fixture's PATH.
func (f *fixture) tools(t *testing.T, which ...string) {
	t.Helper()
	bin, state := testutil.FakeTools(t, which...)
	f.h.Setenv("PATH", bin)
	f.h.Setenv("FAKE_DIR", state)
	f.state = state
}

func (f *fixture) run(args ...string) int {
	f.stdout.Reset()
	f.stderr.Reset()
	return Run(args, f.env())
}

func (f *fixture) env() Env {
	var in io.Reader = strings.NewReader(f.stdin)
	if f.in != nil {
		in = f.in
	}
	return Env{
		Environ:     f.h.Environ(),
		Stdin:       in,
		Interactive: f.interactive, StderrTerminal: f.seen, Background: f.background,
		ParentShell: func() string { return f.parent },
		Exe:         f.exe,
		HTTP:        f.http,
		Stdout:      &f.stdout,
		Stderr:      &f.stderr,
		GOOS:        "linux",
		GOARCH:      "amd64",
		Diag: &diagnose.Diagnoser{
			ProbeURL:   "https://probe.example",
			Online:     func(context.Context) bool { return true },
			LookupHost: func(context.Context, string) ([]string, error) { return nil, nil },
		},
		RunMenu: func(m menu.Model) (menu.Result, error) {
			f.menuShown = true
			f.menuView = m.Render()
			f.menuFirst = f.menuView
			if f.menuRun != nil {
				return f.menuRun(m)
			}
			if f.menuKeys != nil {
				for _, k := range f.menuKeys {
					m = m.Handle(k)
				}
				f.menuView = m.Render()
				return m.Result(), nil
			}
			return f.menuResult, nil
		},
	}
}

func TestVersion(t *testing.T) {
	f := newFixture(t)
	for _, args := range [][]string{{"version"}, {"--version"}} {
		if code := f.run(args...); code != ExitOK || !strings.HasPrefix(f.stdout.String(), "kubewarp ") {
			t.Errorf("%v: code %d out %q", args, code, f.stdout.String())
		}
	}
	if code := f.run("nope"); code != ExitUsage {
		t.Errorf("unknown command: code %d", code)
	}
}

func TestImportAndList(t *testing.T) {
	f := newFixture(t)
	if code := f.run("import", "--dry-run"); code != ExitOK || !strings.Contains(f.stdout.String(), "dry run") {
		t.Fatalf("dry run: %d %s", code, f.stdout.String())
	}
	if code := f.run("list", "--names"); code != ExitOK || f.stdout.String() != "" {
		t.Fatalf("dry run wrote config: %q", f.stdout.String())
	}
	if code := f.run("import"); code != ExitOK {
		t.Fatalf("import: %d %s", code, f.stderr.String())
	}
	cfg := f.h.Read(t, ".config/kubewarp/config.yaml")
	if !strings.Contains(cfg, "name: prod") || !strings.Contains(cfg, "type: openshift") {
		t.Errorf("config:\n%s", cfg)
	}
	if f.run("list", "--names"); f.stdout.String() != "dev\nprod\n" {
		t.Errorf("names = %q", f.stdout.String())
	}
	f.h.Setenv("KUBECONFIG", filepath.Join(f.h.Dir, ".kube/config.prod"))
	f.run("list")
	if !strings.Contains(f.stdout.String(), "*  2  prod") {
		t.Errorf("list:\n%s", f.stdout.String())
	}
}

func TestShellSelect(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	testutil.SetState(t, f.state, "prod", "valid")

	if code := f.run("shell", "fish", "prod"); code != ExitOK {
		t.Fatalf("code %d: %s", code, f.stderr.String())
	}
	kc := filepath.Join(f.h.Dir, ".kube/config.prod")
	if want := "set -gx KUBECONFIG '" + kc + "'; set -gx KUBEWARP_CLUSTER 'prod'\n"; f.stdout.String() != want || !strings.Contains(f.stderr.String(), "✓") {
		t.Errorf("stdout = %q, want %q", f.stdout.String(), want)
	}

	if code := f.run("shell", "bash", "nope"); code != ExitUsage || f.stdout.Len() != 0 {
		t.Errorf("unknown cluster: code %d stdout %q", code, f.stdout.String())
	}

	if code := f.run("shell", "zsh", "none"); code != ExitOK || !strings.Contains(f.stdout.String(), "none.kubeconfig") {
		t.Errorf("none: %d %q", code, f.stdout.String())
	}

	// Subcommands through kw print to stderr only.
	if code := f.run("shell", "fish", "list"); code != ExitOK || f.stdout.Len() != 0 || !strings.Contains(f.stderr.String(), "prod") {
		t.Errorf("kw list: stdout %q stderr %q", f.stdout.String(), f.stderr.String())
	}
	if code := f.run("shell", "fish", "a", "b"); code != ExitUsage || f.stdout.Len() != 0 {
		t.Errorf("two args: %d", code)
	}
}

func TestShellMenu(t *testing.T) {
	f := newFixture(t)
	// No clusters: the create dialog opens and offers the kubeconfigs not in the list.
	if code := f.run("shell", "bash"); code != ExitOK || !strings.Contains(f.stderr.String(), "kw import") ||
		!strings.Contains(f.menuView, "New cluster: add or create") || !strings.Contains(f.menuView, "prod") {
		t.Errorf("empty config: %d %s\n%s", code, f.stderr.String(), f.menuView)
	}
	// What the menu reports (kw new adding a file) is printed.
	f.menuResult = menu.Result{Kind: menu.Cancelled, Message: "added prod (openshift)"}
	if f.run("shell", "bash", "new", "prod"); !strings.Contains(f.stderr.String(), "✓ added prod (openshift)") || f.stdout.Len() != 0 {
		t.Errorf("message: stdout %q stderr %q", f.stdout.String(), f.stderr.String())
	}
	f.menuResult = menu.Result{}
	f.run("import")

	f.menuResult = menu.Result{Kind: menu.Selected, Name: "dev"}
	if f.run("shell", "bash"); !f.menuShown || !strings.Contains(f.stdout.String(), "KUBEWARP_CLUSTER='dev'") {
		t.Errorf("menu select: %q", f.stdout.String())
	}
	f.menuResult = menu.Result{Kind: menu.Cancelled}
	if code := f.run("shell", "bash"); code != ExitOK || f.stdout.Len() != 0 {
		t.Errorf("cancel printed %q", f.stdout.String())
	}
}

// TestInitEndToEnd loads the generated integration in each installed shell with the built
// binary on PATH and switches clusters through the kw function.
func TestInitEndToEnd(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	bin := filepath.Join(t.TempDir(), "kubewarp")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/kubewarp").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	scripts := map[string]string{
		"fish": `kubewarp init fish | source
echo "start=$KUBECONFIG"
kw prod 2>/dev/null; echo "prod=$KUBEWARP_CLUSTER"
kw 1 2>/dev/null; echo "1=$KUBEWARP_CLUSTER"
kw none 2>/dev/null; echo "none=$KUBECONFIG|$KUBEWARP_CLUSTER"
kw nope 2>/dev/null; echo "rc=$status"
`,
		"bash": `eval "$(kubewarp init bash)"
echo "start=$KUBECONFIG"
kw prod 2>/dev/null; echo "prod=$KUBEWARP_CLUSTER"
kw 1 2>/dev/null; echo "1=$KUBEWARP_CLUSTER"
kw none 2>/dev/null; echo "none=$KUBECONFIG|$KUBEWARP_CLUSTER"
kw nope 2>/dev/null; echo "rc=$?"
`,
	}
	scripts["zsh"] = strings.Replace(scripts["bash"], "init bash", "init zsh", 1)
	none := filepath.Join(f.h.Dir, ".local/state/kubewarp/none.kubeconfig")
	want := "start=" + none + "\nprod=prod\n1=dev\nnone=" + none + "|\nrc=3\n"
	for _, sh := range []string{"fish", "bash", "zsh"} {
		t.Run(sh, func(t *testing.T) {
			path, err := exec.LookPath(sh)
			if err != nil {
				t.Skipf("%s not installed", sh)
			}
			cmd := exec.Command(path, "-c", scripts[sh])
			testutil.SetState(t, f.state, "prod", "valid")
			cmd.Env = []string{"HOME=" + f.h.Dir, "FAKE_DIR=" + f.state, "PATH=" + filepath.Dir(bin) + ":" + f.h.Getenv("PATH") + ":/usr/bin:/bin"}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if string(out) != want {
				t.Errorf("got:\n%s\nwant:\n%s", out, want)
			}
		})
	}
}

func TestSwitchLogsIn(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	testutil.SetState(t, f.state, "prod", "expired")
	testutil.AllowLogin(t, f.state, "prod")
	if code := f.run("shell", "bash", "prod"); code != ExitOK {
		t.Fatalf("code %d: %s", code, f.stderr.String())
	}
	if !strings.Contains(f.stdout.String(), "KUBEWARP_CLUSTER='prod'") || strings.Contains(f.stdout.String(), "browser") {
		t.Errorf("stdout must hold only the selection: %q", f.stdout.String())
	}
	if !strings.Contains(f.stderr.String(), "opening browser login") || !strings.Contains(f.stderr.String(), "Opening login URL") {
		t.Errorf("stderr: %s", f.stderr.String())
	}

	// A fresh valid result is trusted: no second check.
	f.run("shell", "bash", "prod")
	if n := strings.Count(readFile(t, filepath.Join(f.state, "calls")), "whoami"); n != 2 {
		t.Errorf("whoami calls = %d, want 2 (before and after login)", n)
	}

	// Login refused: still switched, exit code 1.
	testutil.SetState(t, f.state, "dev", "down")
	if code := f.run("shell", "bash", "dev"); code != ExitUnreachable || !strings.Contains(f.stdout.String(), "'dev'") {
		t.Errorf("unreachable: code %d stdout %q stderr %q", code, f.stdout.String(), f.stderr.String())
	}
	if !strings.Contains(f.stderr.String(), "local endpoint") {
		t.Errorf("diagnosis missing: %s", f.stderr.String())
	}
}

func TestMissingTools(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	f.tools(t, "kubectl") // no oc
	if code := f.run("doctor"); code != ExitError {
		t.Errorf("doctor code %d", code)
	}
	out := f.stdout.String()
	for _, want := range []string{"✗ oc", "needed for 1 OpenShift cluster", "openshift-client-linux.tar.gz", "✓ kubectl"} {
		if !strings.Contains(out, want) {
			t.Errorf("doctor lacks %q:\n%s", want, out)
		}
	}

	// Switching still works, with an install hint.
	if code := f.run("shell", "fish", "prod"); code != ExitError || !strings.Contains(f.stdout.String(), "'prod'") ||
		!strings.Contains(f.stderr.String(), "oc not found in PATH") {
		t.Errorf("switch without oc: %d %q %q", code, f.stdout.String(), f.stderr.String())
	}

	// The menu warns and does not check those clusters.
	f.menuResult = menu.Result{}
	f.run("shell", "fish")
	if !strings.Contains(f.menuView, "oc not found") {
		t.Errorf("menu:\n%s", f.menuView)
	}

	f.tools(t, "oc", "kubectl")
	if code := f.run("doctor"); code != ExitOK {
		t.Errorf("doctor with tools: %d\n%s", code, f.stdout.String())
	}
}

func TestCheckAndLoginCommands(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	testutil.SetState(t, f.state, "prod", "expired")
	testutil.SetState(t, f.state, "dev", "valid")
	if code := f.run("list"); code != ExitOK {
		t.Fatal(code)
	}
	out := f.stdout.String()
	if !strings.Contains(out, "prod  expired") || !strings.Contains(out, "dev   reachable") {
		t.Errorf("check:\n%s", out)
	}
	// Now, not from the cache; one cluster asks only that one.
	testutil.SetState(t, f.state, "prod", "valid")
	_ = os.Remove(filepath.Join(f.state, "calls"))
	if f.run("list", "prod"); !strings.Contains(f.stdout.String(), "valid") || strings.Contains(f.stdout.String(), "dev") {
		t.Errorf("list prod:\n%s", f.stdout.String())
	}
	if calls := readFile(t, filepath.Join(f.state, "calls")); strings.Contains(calls, " dev ") || strings.Contains(calls, "login") {
		t.Errorf("list prod ran:\n%s", calls)
	}
	testutil.SetState(t, f.state, "prod", "expired")
	if code := f.run("login"); code != ExitUsage {
		t.Errorf("login without selection: %d", code)
	}
	if code := f.run("login", "prod"); code != ExitError {
		t.Errorf("login refused: %d %s", code, f.stderr.String())
	}
	testutil.AllowLogin(t, f.state, "prod")
	if code := f.run("login", "prod", "--nodes"); code != ExitOK || !strings.Contains(f.stderr.String(), "get nodes") && !strings.Contains(readFile(t, filepath.Join(f.state, "calls")), "get nodes") {
		t.Errorf("login: %d %s", code, f.stderr.String())
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestManageFromShell(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	f.h.Setenv("KUBECONFIG", filepath.Join(f.h.Dir, ".kube/config.dev"))
	// Fresh valid status: no row is busy with a check (busy rows refuse rename/delete).
	testutil.SetState(t, f.state, "dev", "valid")
	testutil.SetState(t, f.state, "prod", "valid")
	f.run("list")

	if code := f.run("shell", "bash", "manage"); code != ExitOK || !strings.Contains(f.menuView, " kubewarp — manage ") ||
		!strings.Contains(ansi.Strip(f.menuView), "[n] New") || !strings.Contains(ansi.Strip(f.menuView), "[r] Rename") {
		t.Errorf("manage: %d\n%s", code, f.menuView)
	}
	if code := f.run("shell", "bash", "new", "prod"); code != ExitOK || !strings.Contains(f.menuView, "already exists") {
		t.Errorf("new prod: %d\n%s", code, f.menuView)
	}
	if code := f.run("shell", "bash", "new", "a", "b"); code != ExitUsage {
		t.Errorf("new a b: %d", code)
	}

	// Rename the selected cluster (e opens manage; the cursor is on dev): the shell
	// follows it.
	f.menuKeys = []string{"e", "r", "ctrl+u", "s", "t", "a", "g", "e", "enter", "q", "q"}
	if code := f.run("shell", "bash"); code != ExitOK || !strings.Contains(f.stdout.String(), "KUBEWARP_CLUSTER='stage'") {
		t.Fatalf("rename: %d %q %s\n%s", code, f.stdout.String(), f.stderr.String(), f.menuView)
	}
	if !strings.Contains(f.h.Read(t, ".config/kubewarp/config.yaml"), "name: stage") {
		t.Error("config not renamed")
	}
	if _, err := os.Stat(filepath.Join(f.h.Dir, ".kube/config.stage")); err != nil {
		t.Error("kubeconfig not renamed")
	}

	// Delete it: the shell unselects.
	f.h.Setenv("KUBECONFIG", filepath.Join(f.h.Dir, ".kube/config.stage"))
	f.menuKeys = []string{"e", "d", "s", "t", "a", "g", "e", "enter", "q", "q"}
	if code := f.run("shell", "bash"); code != ExitOK || !strings.Contains(f.stdout.String(), "KUBEWARP_CLUSTER=''") {
		t.Fatalf("delete: %d %q\n%s", code, f.stdout.String(), f.menuView)
	}
	if strings.Contains(f.h.Read(t, ".config/kubewarp/config.yaml"), "stage") {
		t.Error("stage still in config")
	}
	if _, err := os.Lstat(filepath.Join(f.h.Dir, ".kube/config.stage")); err == nil {
		t.Error("kubeconfig not deleted")
	}

	// Reserved names are refused.
	f.menuKeys = []string{"e", "n", "l", "i", "s", "t", "enter"}
	f.run("shell", "bash")
	if !strings.Contains(f.menuView, "reserved") {
		t.Errorf("reserved name accepted:\n%s", f.menuView)
	}
}

func TestUsageErrors(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	for _, args := range [][]string{
		{"login", "--timeout", "abc"},
		{"login", "--timeout"},
		{"list", "-z"},
		{"list", "--nope"},
		{"nope"},
		{"login", "a", "b"},
		{"list", "nope"},
		{"check"},
		{"login", "nope"},
		{"shell", "zsh", "nope"},
		{"shell", "zsh", "list", "--nope"},
		{"config", "check", "extra"},
		{"config", "nope"},
		{"sync", "remove", "x", "--keep", "--archive"},
		{"shell", "zsh", "sync", "remove", "x", "--keep", "--archive"},
	} {
		if code := f.run(args...); code != ExitUsage || f.stdout.Len() != 0 {
			t.Errorf("%v: %d %q %q", args, code, f.stdout.String(), f.stderr.String())
		}
	}
}

func TestConfigHelp(t *testing.T) {
	f := newFixture(t)
	if code := f.run("config"); code != ExitOK || !strings.Contains(f.stdout.String(), "config check") && !strings.Contains(f.stdout.String(), "Validate config.yaml") {
		t.Errorf("config: %d %q %q", code, f.stdout.String(), f.stderr.String())
	}
}

func TestDoctorCountsClusters(t *testing.T) {
	f := newFixture(t)
	f.h.Write(t, ".config/kubewarp/config.yaml", "version: 1\nclusters:\n  - {name: prod, type: openshift}\n")
	if f.run("doctor"); !strings.Contains(f.stdout.String(), "(1 cluster)") {
		t.Errorf("one cluster:\n%s", f.stdout.String())
	}
}

// The switch function evaluates stdout, so forwarded commands must not print there.
func TestForwarded(t *testing.T) {
	f := newFixture(t)
	for _, tt := range [][2]string{{"setup --dry-run --yes --shell zsh", "zsh"}, {"--version", "kubewarp"}} {
		if code := f.run(append([]string{"shell", "zsh"}, strings.Fields(tt[0])...)...); code != ExitOK || f.stdout.Len() != 0 || !strings.Contains(f.stderr.String(), tt[1]) {
			t.Errorf("%s: %d %q %q", tt[0], code, f.stdout.String(), f.stderr.String())
		}
	}
}

// Text from a kubeconfig or a server cannot control the terminal.
func TestHostileText(t *testing.T) {
	f := newFixture(t)
	const esc = `\x1b]52;c;eA==\a\n#ff0000`
	kc := strings.NewReplacer("https://api.prod.example.com:6443", `"https://api.prod.example.com`+esc+`"`, "name: ctx", `name: "ctx`+esc+`"`, "current-context: ctx", `current-context: "ctx`+esc+`"`).
		Replace(testutil.KubeConfig("https://api.prod.example.com:6443"))
	f.h.Write(t, ".kube/config.prod", kc)
	f.run("import")
	f.h.Write(t, ".cache/kubewarp/status/prod.json", `{"checked":"2026-01-01T00:00:00Z","state":"unreachable","detail":"x\u001b[2Jy"}`)
	f.h.Write(t, ".kube/config.dev", `clusters: "\x1b]52;c;eA==\a"`+"\n") // quoted in the parse error
	f.h.Write(t, ".kube/config.cloud", strings.Replace(testutil.KubeConfig("https://127.0.0.1:1"), "user: {}", `user: {exec: {command: "\x1b]0;x\a"}}`, 1))
	f.run("import")
	f.h.Setenv("KUBECONFIG", filepath.Join(f.h.Dir, ".kube/config.prod"))
	for _, args := range [][]string{{"prompt", "--context"}, {"prompt", "--fields"}, {"shell", "zsh", "manage"}, {"list"}, {"config", "check"}, {"doctor"}} {
		f.run(args...)
		out := f.stdout.String() + f.stderr.String() + f.menuFirst
		if args[0] == "shell" && !strings.Contains(out, "x?[2Jy") {
			t.Errorf("the hostile detail is not shown at all:\n%s", out)
		}
		if strings.Contains(out, "\x1b]") || strings.Contains(out, "\x1b[2J") || strings.Contains(out, "\a") {
			t.Errorf("%v: %q", args, out)
		}
		if args[len(args)-1] == "--fields" && (strings.Count(out, "\n") != 4 || !strings.Contains(out, "ctx?")) {
			t.Errorf("fields: %q", out)
		}
	}
}
