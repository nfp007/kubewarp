// SPDX-License-Identifier: GPL-3.0-or-later

package menu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nfp007/kubewarp/internal/keymap"
)

func newModel(t *testing.T, current string, overrides map[string][]string) Model {
	t.Helper()
	keys, errs := keymap.Build(keymap.MenuSwitch, overrides)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	rows := []Row{
		{Name: "prod", Color: "red", Type: "openshift", State: "valid"},
		{Name: "stage", Color: "yellow", Type: "openshift", State: "expired"},
		{Name: "dev", Color: "green", Type: "kubernetes"},
	}
	return New(rows, current, keys, nil)
}

func press(m Model, keys ...string) Model {
	for _, k := range keys {
		m = m.Handle(k)
	}
	return m
}

func TestNavigateAndSwitch(t *testing.T) {
	tests := []struct {
		name    string
		current string
		keys    []string
		want    Result
	}{
		{"enter on first", "", []string{"enter"}, Result{Kind: Selected, Name: "prod"}},
		{"cursor starts on current", "stage", []string{"enter"}, Result{Kind: Selected, Name: "stage"}},
		{"down", "", []string{"down", "j", "enter"}, Result{Kind: Selected, Name: "dev"}},
		{"up wraps", "", []string{"up", "enter"}, Result{Kind: Selected, Name: "dev"}},
		{"jump", "", []string{"2"}, Result{Kind: Selected, Name: "stage"}},
		{"jump beyond list ignored", "", []string{"7", "enter"}, Result{Kind: Selected, Name: "prod"}},
		{"none", "prod", []string{"n"}, Result{Kind: Unselect, Name: ""}},
		{"quit", "prod", []string{"esc"}, Result{Kind: Cancelled, Name: ""}},
		{"ctrl+c", "", []string{"ctrl+c"}, Result{Kind: Cancelled, Name: ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := press(newModel(t, tt.current, nil), tt.keys...)
			if !m.Done() || m.Result() != tt.want {
				t.Errorf("done=%v result=%+v, want %+v", m.Done(), m.Result(), tt.want)
			}
		})
	}
}

func TestSearch(t *testing.T) {
	// "n" and "j" are action keys outside search; inside they are text.
	m := press(newModel(t, "", nil), "/", "s", "t")
	if m.Done() || m.filter != "st" {
		t.Fatalf("filter = %q done=%v", m.filter, m.Done())
	}
	m = press(m, "enter") // keep filter, leave search
	if m.searching || m.filter != "st" {
		t.Fatal("enter should keep the filter")
	}
	m = press(m, "enter")
	if m.Result() != (Result{Kind: Selected, Name: "stage"}) {
		t.Errorf("result = %+v", m.Result())
	}

	m = press(newModel(t, "", nil), "/", "n", "o", "backspace", "backspace", "d", "e", "v", "enter", "enter")
	if m.Result() != (Result{Kind: Selected, Name: "dev"}) {
		t.Errorf("result = %+v", m.Result())
	}

	m = press(newModel(t, "", nil), "/", "x", "esc")
	if m.searching || m.filter != "" || m.Done() {
		t.Error("esc should clear and leave search")
	}

	m = press(newModel(t, "", nil), "/", "z", "z", "enter", "enter")
	if m.Done() {
		t.Error("enter with no match must not finish")
	}
}

func TestCustomKeys(t *testing.T) {
	m := press(newModel(t, "", map[string][]string{keymap.Quit: {"x"}}), "esc")
	if m.Done() {
		t.Error("esc was rebound away")
	}
	if m = press(m, "x"); !m.Done() || m.Result().Kind != Cancelled {
		t.Error("x should quit")
	}
	if out := ansi.Strip(m.Render()); !strings.Contains(out, "[x] Quit") || strings.Contains(out, "Esc") {
		t.Errorf("legend:\n%s", out)
	}
}

func TestRender(t *testing.T) {
	out := ansi.Strip(newModel(t, "stage", nil).Render())
	for _, want := range []string{
		"kubewarp — switch kube config", "[1-9] Switch to number", "[↵] Switch", "[n] None (no cluster)",
		"[/] Search", "[q] Quit (Esc)", "CONFIG", "SERVER", "[1] prod", "valid", "expired", "▶", "◀ current", "…",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "◀ current"); n != 1 {
		t.Errorf("current marker %d times", n)
	}
}

func TestLiveChecksAndRelogin(t *testing.T) {
	keys, _ := keymap.Build(keymap.MenuSwitch, nil)
	rows := []Row{
		{Name: "prod", Type: "openshift", State: "valid"},
		{Name: "stage", Type: "openshift", State: "expired", Stale: true},
		{Name: "dev", Type: "kubernetes", Stale: true},
		{Name: "lab", Type: "openshift", State: "expired"},
	}
	nop := func(context.Context, string) (string, string) { return "", "" }
	nopLogin := func(context.Context, string) (string, string, bool) { return "", "", false }
	ops := &Ops{Ctx: context.Background(), Check: nop, Login: nopLogin, Skip: func(r Row) bool { return r.Type == "kubernetes" }}
	m := New(rows, "", keys, ops)
	if m.busy["stage"] != busyCheck || m.busy["dev"] != "" || m.busy["prod"] != "" {
		t.Fatalf("busy = %v", m.busy)
	}
	if out := ansi.Strip(m.Render()); !strings.Contains(out, "⠋ expired") || !strings.Contains(out, "[r] Re-login 1 expired") {
		t.Errorf("render:\n%s", out)
	}

	// stage is still being checked, so only lab is re-logged in.
	m = m.Handle("r")
	if len(m.pending) != 1 || m.pending[0] != "lab" {
		t.Fatalf("pending = %v", m.pending)
	}
	next, cmd := m.Update(keyPress("r"))
	m = next.(Model)
	if cmd == nil || m.busy["lab"] != busyLogin || len(m.pending) != 0 {
		t.Fatalf("busy = %v pending = %v", m.busy, m.pending)
	}
	if !strings.Contains(m.Render(), "login") {
		t.Error("login not shown")
	}

	m = m.Apply("lab", "valid", "user1").Apply("stage", "expired", "Unauthorized")
	if m.busy["lab"] != "" || m.rows[3].State != "valid" || m.busy["stage"] != "" {
		t.Errorf("after apply: busy %v rows %+v", m.busy, m.rows)
	}
	m = m.Apply("prod", "", "") // failed check keeps the old state
	if m.rows[0].State != "valid" {
		t.Error("empty result overwrote state")
	}
	// Detail of the highlighted, failing row is shown.
	m = press(m, "down")
	if !strings.Contains(m.Render(), "stage: Unauthorized") {
		t.Errorf("detail missing:\n%s", m.Render())
	}
}

// The icon turns while a check or login runs, moves nothing else and stops when idle.
func TestSpinner(t *testing.T) {
	keys, _ := keymap.Build(keymap.MenuSwitch, nil)
	rows := []Row{
		{Name: "prod", Type: "openshift", State: "unreachable", Server: "https://a.example.com", Stale: true},
		{Name: "dev", Type: "openshift", Server: "https://b.example.com", Stale: true},
		{Name: "lab", Type: "openshift", State: "expired", Server: "https://c.example.com"},
	}
	ops := &Ops{
		Ctx:   context.Background(),
		Check: func(context.Context, string) (string, string) { return "valid", "" },
		Login: func(context.Context, string) (string, string, bool) { return "valid", "", false },
	}
	m := New(rows, "", keys, ops)
	step := func(msg tea.Msg) tea.Cmd {
		next, cmd := m.Update(msg)
		m = next.(Model)
		return cmd
	}
	column := func(server string) int {
		for l := range strings.SplitSeq(ansi.Strip(m.Render()), "\n") {
			if before, _, ok := strings.Cut(l, server); ok {
				return ansi.StringWidth(before)
			}
		}
		return -1
	}
	if !m.spinning || m.Init() == nil {
		t.Fatal("not started with the checks")
	}
	at := column("a.example.com")
	for _, f := range []string{"⠋", "⠙", "⠹"} {
		if out := ansi.Strip(m.Render()); strings.Count(out, f) != 2 || !strings.Contains(out, f+" unreachable") {
			t.Errorf("frame %s:\n%s", f, out)
		}
		if step(tickMsg{}) == nil {
			t.Fatal("stopped while checks run")
		}
	}
	if step(keyPress("down")) != nil {
		t.Error("a key started a second tick")
	}
	step(keyPress("r"))
	if out := ansi.Strip(m.Render()); !strings.Contains(out, m.spinner()+" login") {
		t.Errorf("login without the icon:\n%s", out)
	}
	for _, n := range []string{"prod", "dev", "lab"} {
		step(resultMsg{name: n, state: "valid"})
	}
	if step(tickMsg{}) != nil || m.spinning || strings.ContainsAny(m.Render(), strings.Join(spinnerFrames, "")) {
		t.Errorf("still turning when idle:\n%s", m.Render())
	}
	for _, s := range []string{"a.example.com", "b.example.com", "c.example.com"} {
		if column(s) != at {
			t.Errorf("%s moved from %d to %d", s, at, column(s))
		}
	}
	m = m.recheck("dev") // the manage screen
	if step(tea.WindowSizeMsg{}) == nil || !m.spinning {
		t.Error("not started again")
	}
}

func TestLoginNeedsTerminal(t *testing.T) {
	keys, _ := keymap.Build(keymap.MenuSwitch, nil)
	rows := []Row{{Name: "prod", Type: "openshift", State: "expired"}}
	var gotIn io.Reader
	ops := &Ops{
		Ctx:   context.Background(),
		Login: func(context.Context, string) (string, string, bool) { return "expired", "certificate", true },
		LoginTerminal: func(_ context.Context, name string, in io.Reader, out io.Writer) (string, string) {
			gotIn = in
			fmt.Fprint(out, "Use insecure connections? (y/n): ")
			return "valid", "user1"
		},
	}
	next, _ := New(rows, "", keys, ops).Update(keyPress("r"))
	m := next.(Model)
	next, cmd := m.Update(resultMsg{name: "prod", state: "expired", detail: "certificate", needsTerminal: true})
	m = next.(Model)
	if cmd == nil || m.busy["prod"] != busyLogin {
		t.Fatalf("no hand-over: busy %v", m.busy)
	}

	// What tea.Exec runs once the terminal is released.
	var out strings.Builder
	tl := &terminalLogin{ctx: ops.Ctx, name: "prod", reason: "AKS login needs a terminal", f: ops.LoginTerminal}
	tl.SetStdin(strings.NewReader("y\n"))
	tl.SetStdout(&out)
	if err := tl.Run(); err != nil || gotIn == nil || tl.state != "valid" {
		t.Fatalf("run: %v state %q", err, tl.state)
	}
	if !strings.Contains(out.String(), "prod: AKS login needs a terminal; the terminal is yours") || !strings.Contains(out.String(), "(y/n)") {
		t.Errorf("terminal output:\n%s", out.String())
	}

	// Without LoginTerminal the failure is shown as is.
	ops.LoginTerminal = nil
	next, cmd = m.Update(resultMsg{name: "prod", state: "expired", detail: "certificate", needsTerminal: true})
	if m = next.(Model); cmd != nil || m.busy["prod"] != "" || m.rows[0].Detail != "certificate" {
		t.Errorf("without LoginTerminal: busy %v rows %+v", m.busy, m.rows)
	}
}

func TestReloginWithoutOps(t *testing.T) {
	m := press(newModel(t, "", nil), "r")
	if len(m.pending) != 0 || m.Done() {
		t.Error("r without ops must do nothing")
	}
}

func keyPress(text string) tea.KeyPressMsg {
	r := []rune(text)
	return tea.KeyPressMsg{Code: r[0], Text: text}
}

// TestLayout checks the box at several terminal sizes: every line is exactly as wide as
// the terminal, the box fits its height, the cursor row is always shown, and the
// highlighted row keeps its background across all its pieces.
func TestLayout(t *testing.T) {
	keys, _ := keymap.Build(keymap.MenuSwitch, nil)
	var rows []Row
	for i := range 14 {
		rows = append(rows, Row{
			Name: fmt.Sprintf("cluster-%02d", i), Color: "green", Type: "openshift", State: "valid",
			Server: fmt.Sprintf("https://api.c%02d.example.com:6443", i),
		})
	}
	rows[3].Name = "a-really-long-cluster-name-that-does-not-fit-narrow-terminals"
	rows[5].State, rows[5].Detail = "expired", "Unauthorized"
	ops := &Ops{Login: func(context.Context, string) (string, string, bool) { return "", "", false }}
	for _, size := range [][2]int{{60, 12}, {80, 24}, {200, 50}, {40, 8}} {
		m0 := New(rows, "cluster-01", keys, ops).WithWarnings([]string{"oc not found"})
		next, _ := m0.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m := next.(Model)
		for step := range len(rows) + 2 {
			out := m.Render()
			lines := strings.Split(out, "\n")
			if size[1] > 0 && len(lines) > size[1]-1 {
				t.Fatalf("%v step %d: %d lines for height %d", size, step, len(lines), size[1])
			}
			for i, l := range lines {
				if w := ansi.StringWidth(l); w != size[0] {
					t.Fatalf("%v step %d line %d: width %d\n%s", size, step, i, w, ansi.Strip(out))
				}
			}
			cur := m.rows[m.visible()[m.cursor]].Name
			var curLine string
			for _, l := range lines {
				if strings.Contains(l, "▌") {
					curLine = l
				}
			}
			if curLine == "" || !strings.Contains(ansi.Strip(curLine), cur[:min(len(cur), 10)]) {
				t.Fatalf("%v step %d: cursor row %s not shown:\n%s", size, step, cur, ansi.Strip(out))
			}
			// Every piece after the gutter carries the row background (48;5;236).
			_, body, _ := strings.Cut(curLine, "▌")
			if n, resets := strings.Count(body, "48;5;236"), strings.Count(body, "\x1b[m")+strings.Count(body, "\x1b[0m"); n < resets-2 {
				t.Fatalf("%v: background lost: %d backgrounds, %d resets: %q", size, n, resets, body)
			}
			next, _ = m.Update(keyPress("down"))
			m = next.(Model)
		}
	}
}

func TestUntrustedCertificateDialog(t *testing.T) {
	keys, _ := keymap.Build(keymap.MenuSwitch, nil)
	rows := []Row{
		{Name: "prod", Color: "red", Type: "openshift", State: "untrusted"},
		{Name: "dev", Color: "green", Type: "kubernetes", State: "trusted"},
		{Name: "lab", Color: "blue", Type: "openshift", State: "insecure"},
	}
	var resolved []string
	prompt := CertPrompt{Lines: []string{"API server    https://api.prod.example.com:6443", "  issuer   CN=signer"}, Actions: []string{CertTrust, CertInsecure}, ID: "abcd"}
	ops := &Ops{
		Cert: func(context.Context, string) CertPrompt { return prompt },
		ResolveCert: func(_ context.Context, name, action, id string) error {
			resolved = append(resolved, name+" "+action+" "+id)
			return nil
		},
	}
	open := func(moves ...string) Model {
		m := New(rows, "", keys, ops)
		m = press(m, moves...).Handle("enter")
		if m.done || len(m.queued) != 1 {
			t.Fatalf("enter: done %v queued %d", m.done, len(m.queued))
		}
		msg := m.queued[0]()
		m.queued = nil
		next, _ := m.Update(msg)
		return next.(Model)
	}

	m := open()
	out := strip(m)
	for _, want := range []string{
		"prod: server certificate not trusted", "issuer   CN=signer", "trust these certificates",
		"allow insecure connections (no certificate check)", "change nothing", "then switch to prod",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dialog lacks %q:\n%s", want, out)
		}
	}
	// It starts on "change nothing": a second Enter pressed too fast accepts nothing.
	if n := m.Handle("enter"); !n.done || len(resolved) != 0 || n.result.Message != "" {
		t.Errorf("enter twice: %+v %v", n.result, resolved)
	}
	// Trust: the certificates shown are accepted, then the menu switches.
	m = press(m, "down", "enter")
	if m.result.Message != "prod: certificates accepted (added to the kubeconfig)" {
		t.Errorf("message %q", m.result.Message)
	}
	if !m.done || m.result.Kind != Selected || m.result.Name != "prod" || !m.result.CertAnswered || !slices.Equal(resolved, []string{"prod trust abcd"}) {
		t.Errorf("trust: done %v result %+v resolved %v", m.done, m.result, resolved)
	}
	// Insecure.
	resolved = nil
	if m = press(open(), "up", "enter"); !m.done || !slices.Equal(resolved, []string{"prod insecure abcd"}) {
		t.Errorf("insecure: %+v %v", m.result, resolved)
	}
	// Switch without changing anything.
	resolved = nil
	if m = open().Handle("enter"); !m.done || m.result.Name != "prod" || !m.result.CertAnswered || len(resolved) != 0 {
		t.Errorf("switch without: %+v %v", m.result, resolved)
	}
	// Esc stays in the menu.
	if m = open().Handle("esc"); m.done || m.dialog != nil {
		t.Errorf("esc: done %v dialog %v", m.done, m.dialog)
	}

	// Switching checks on again once the system trusts the servers.
	resolved = nil
	prompt = CertPrompt{Lines: []string{"x"}, Actions: []string{CertSecure}, ID: "ef"}
	m = open("down", "down")
	if out := strip(m); !strings.Contains(out, "lab: the system trusts the servers now") || !strings.Contains(out, "switch certificate checks on again") {
		t.Errorf("secure dialog:\n%s", out)
	}
	if m = m.Handle("enter"); !m.done || !slices.Equal(resolved, []string{"lab secure ef"}) {
		t.Errorf("secure: %+v %v", m.result, resolved)
	}
	// Checks off and nothing to offer: switch at once.
	prompt = CertPrompt{Lines: []string{"x"}}
	if m = open("down", "down"); !m.done || m.dialog != nil || m.result.Name != "lab" {
		t.Errorf("insecure without action: done %v dialog %v", m.done, m.dialog)
	}
	// Untrusted with nothing to offer: the reason, and only switching.
	prompt = CertPrompt{Lines: []string{"x509: certificate has expired"}}
	if out := strip(open()); strings.Contains(out, "trust these") || !strings.Contains(out, "certificate has expired") {
		t.Errorf("no action:\n%s", out)
	}
	// Other rows switch at once.
	if m = New(rows, "", keys, ops).Handle("down").Handle("enter"); !m.done || m.result.Name != "dev" {
		t.Errorf("trusted row: %+v", m.result)
	}
	view := ansi.Strip(New(rows, "", keys, ops).Render())
	if !strings.Contains(view, "trusted") || !strings.Contains(view, "insecure") {
		t.Errorf("states not shown:\n%s", view)
	}
	// Two servers as on an OpenShift cluster being set up fit 80x20, nothing cut.
	peer := func(role, url, issuer, fp1, fp2 string) []string {
		return []string{
			role + " · not trusted · until 2027-01-17", "  " + url, "  issuer  " + issuer,
			"  sha256  " + fp1, "          " + fp2,
		}
	}
	lines := append(peer("API server", "https://api.cluster-01.openshift.example.com:6443",
		"OU=openshift, CN=kube-apiserver-lb-signer (installer)",
		"3B:29:F6:C4:FF:71:5C:3F:43:FD:26:2C:D6:C5:5B:64", "24:41:F7:31:DC:C8:2D:5B:82:18:2D:7F:F7:DF:BB:E1"),
		peer("OAuth server", "https://oauth-openshift.apps.cluster-01.openshift.example.com",
			"CN=ingress-operator@1797603540 (default ingress)",
			"AA:29:F6:C4:FF:71:5C:3F:43:FD:26:2C:D6:C5:5B:64", "24:41:F7:31:DC:C8:2D:5B:82:18:2D:7F:F7:DF:BB:E2")...)
	lines = append(lines, "OpenShift's own certificates: the cluster is probably not fully set up yet.")
	prompt = CertPrompt{Lines: lines, Actions: []string{CertTrust, CertInsecure}, ID: "abcd"}
	m = open()
	m.width, m.height = 80, 20
	out = strip(m)
	if n := strings.Count(out, "\n") + 1; n > 20 {
		t.Errorf("%d rows at height 20:\n%s", n, out)
	}
	for _, want := range []string{
		"BB:E1", "BB:E2", "(installer)", "(default ingress)", "apps.cluster-01.openshift.example.com",
		"not fully set up yet.", "allow insecure connections (no certificate check)", "change nothing",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("80x20 lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "…") {
		t.Errorf("something cut at 80 columns:\n%s", out)
	}
}

// TestCertOnly is the certificate dialog without the menu (`kw <name>`, `kw login`).
func TestCertOnly(t *testing.T) {
	var got []string
	var fail error
	resolve := func(action string) error { got = append(got, action); return fail }
	lower := CertPrompt{Lines: []string{"API server"}, Actions: []string{CertTrust, CertInsecure}}
	again := CertPrompt{Lines: []string{"API server"}, Actions: []string{CertSecure}}
	tests := []struct {
		name    string
		prompt  CertPrompt
		keys    []string
		want    []string
		message string
	}{
		{"enter changes nothing", lower, []string{"enter"}, nil, ""},
		{"esc", lower, []string{"esc"}, nil, ""},
		{"ctrl+c", again, []string{"ctrl+c"}, nil, ""},
		{"trust", lower, []string{"down", "enter"}, []string{CertTrust}, "prod: certificates accepted (added to the kubeconfig)"},
		{"insecure", lower, []string{"up", "enter"}, []string{CertInsecure}, "prod: certificate checks switched off (insecure-skip-tls-verify)"},
		{"secure is preselected", again, []string{"enter"}, []string{CertSecure}, "prod: certificate checks switched on again"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got = nil
			m := CertOnly("prod", tt.prompt, resolve)
			if out := strip(m); !strings.Contains(out, "API server") || strings.Contains(out, "switch to") {
				t.Errorf("dialog:\n%s", out)
			}
			m = press(m, tt.keys...)
			if !m.done || m.result.Kind != Cancelled || m.result.Message != tt.message || !slices.Equal(got, tt.want) {
				t.Errorf("done %v result %+v actions %v", m.done, m.result, got)
			}
		})
	}
	// An action that fails keeps the dialog open and shows why.
	fail = errors.New("kubeconfig is locked")
	if m := press(CertOnly("prod", again, resolve), "enter"); m.done || !strings.Contains(strip(m), "kubeconfig is locked") {
		t.Errorf("failure: done %v\n%s", m.done, strip(m))
	}
}

func TestPaste(t *testing.T) {
	var got string
	m := Model{}.open(dialog{title: "URL", input: true, value: "https://", apply: func(m Model, v string) (Model, error) {
		got = v
		return m, nil
	}})
	next, _ := m.Update(tea.PasteMsg{Content: " api.example.com:6443\x1b[2J\r\n"})
	m = next.(Model)
	if m.Handle("enter"); got != "https://api.example.com:6443[2J" {
		t.Errorf("dialog: %q", got)
	}
	s := newModel(t, "", nil)
	if s = s.Paste("pr"); s.filter != "" {
		t.Error("pasted into the menu itself")
	}
	s.searching = true
	if s = s.Paste("pr\n"); s.filter != "pr" {
		t.Errorf("search: %q", s.filter)
	}
	c := Model{}.askCert("prod", CertPrompt{Lines: []string{"x"}, Actions: []string{CertTrust}, Changed: true}, "", nil, Result{})
	if v := c.Render(); !strings.Contains(v, "server certificate CHANGED") || c.dialog.cursor != 1 {
		t.Errorf("changed certificate:\n%s", v)
	}
}

// A check or login that cannot run says why in the row's line.
func TestReasonShown(t *testing.T) {
	m := New([]Row{{Name: "dev", State: "valid", Stale: true}}, "dev", keymap.Map{}, &Ops{Check: func(context.Context, string) (string, string) { return "", "" }})
	m = m.Apply("dev", "", "aws not found in PATH")
	if v := m.Render(); !strings.Contains(v, "not checked") || !strings.Contains(v, "dev: aws not found in PATH") {
		t.Errorf("check:\n%s", v)
	}
	m = m.Apply("dev", "expired", "x")
	if v := m.Apply("dev", "", "aws not found in PATH").Render(); !strings.Contains(v, "expired") || !strings.Contains(v, "aws not found") {
		t.Errorf("login:\n%s", v)
	}
}
