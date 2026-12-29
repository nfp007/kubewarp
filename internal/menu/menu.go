// SPDX-License-Identifier: GPL-3.0-or-later

// Package menu implements the interactive switch menu.
//
// Key handling is a pure function of the model (see Model.Handle), so it is unit-tested
// without a terminal. Run draws on the terminal device, never on stdout, because the
// shell wrapper evaluates stdout.
//
// With Ops set, the menu opens from cached status at once, re-checks stale rows in the
// background and updates each row as its result arrives.
package menu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/keymap"
)

// Row is one cluster line.
type Row struct {
	Name   string
	Color  string
	Type   string
	Server string
	State  string // status cache state; "" = unknown
	Detail string
	Stale  bool // re-check when the menu opens
	// CanLogin: a Kubernetes cluster whose login kubewarp can start.
	CanLogin bool
	// Login names how a Kubernetes cluster is logged in to (eks, gke, aks, oidc); "" =
	// not known. Shown behind the type.
	Login string
	// ID is what a cluster of a shared list keeps when it gets another name; "" = one of the
	// user's own.
	ID string
	// Gone: it was removed while the menu is open. The row stays, so that no other row moves
	// to its place, but nothing can be done with it.
	Gone bool
	was  []string // names it had since the menu opened: a search still finds it
}

// Outcome kinds.
const (
	Cancelled = ""
	Selected  = "select"
	Unselect  = "unselect"
)

// Result is what the user chose.
type Result struct {
	Kind string
	Name string // for Selected
	ID   string // of its row: by now the name can be that of another cluster
	// CurrentChanged is set when the manage screen renamed or deleted the selected
	// cluster; Current is its new name ("" = deleted).
	CurrentChanged bool
	Current        string
	// CertAnswered: the user already decided about the server certificate in the menu;
	// the switch must not ask again.
	CertAnswered bool
	// Message reports what the menu changed, for the caller to print (`kw new` adding
	// an existing file).
	Message string
}

// Ops runs checks and logins for the menu. Functions may be nil.
type Ops struct {
	Ctx context.Context
	// Check and the logins return no state if they could not run; detail then says why.
	Check func(ctx context.Context, name string) (state, detail string)
	// Login runs a login without a terminal. needsTerminal reports that the login
	// could not finish without asking the user (oc's certificate prompt).
	Login func(ctx context.Context, name string) (state, detail string, needsTerminal bool)
	// LoginTerminal runs a login with the terminal handed over, so the user can answer
	// oc's prompts. If nil, logins that need a terminal stay failed.
	LoginTerminal func(ctx context.Context, name string, in io.Reader, out io.Writer) (state, detail string)
	// Skip reports rows that cannot be checked (their tool is missing).
	Skip func(row Row) bool
	// Cert reads the server certificate of an untrusted cluster for the dialog that
	// Enter opens; ResolveCert carries out the action the user picked for the
	// certificate shown (identified by its fingerprint). Both nil: Enter just switches.
	Cert        func(ctx context.Context, name string) CertPrompt
	ResolveCert func(ctx context.Context, name, action, id string) error
	// Sync brings the list up to date while the menu is open; nil: nothing to do.
	Sync *Sync
}

// CertPrompt is the certificate dialog of a cluster.
type CertPrompt struct {
	Lines   []string // the certificates (and why nothing can be done, if so)
	Actions []string // CertTrust, CertInsecure, CertRemove, CertSecure; none: nothing to do
	ID      string   // identifies the certificates shown
	// Changed: a certificate the user accepted was replaced by one that is not trusted.
	Changed bool
}

// Certificate actions (the same values as the check package's).
const (
	CertTrust    = "trust"    // accept the presented certificates
	CertInsecure = "insecure" // switch certificate checks off
	CertRemove   = "remove"   // the system trusts the servers: drop the accepted certificates
	CertSecure   = "secure"   // the system trusts the servers: switch certificate checks on again
)

// certMsg carries the certificate read for the dialog.
type certMsg struct {
	name   string
	prompt CertPrompt
}

// Busy states of a row.
const (
	busyCheck = "check"
	busyLogin = "login"
)

// resultMsg carries the result of a background check or login.
type resultMsg struct {
	name, state, detail string
	needsTerminal       bool
	run                 int // see Model.runs
}

// Model is the menu state.
type Model struct {
	rows      []Row
	current   string
	keys      keymap.Map
	ops       *Ops
	busy      map[string]string // row name → busyCheck / busyLogin
	spinning  bool              // a tick for the icon is on its way
	frame     int               // of the icon
	pending   []string          // logins requested by Handle, started by Update
	warnings  []string
	cursor    int // index into visible()
	filter    string
	searching bool
	result    Result
	done      bool
	title     string

	// Manage screen (nil mgr: not available).
	mgr            *Manager
	mkeys          keymap.Map
	manageTitle    string
	screen         int
	manageOnly     bool // opened as `kw manage` / `kw new`: leaving the screen ends the menu
	exitAfter      bool // `kw new`: the menu ends when the create dialog does
	dialog         *dialog
	flash          string
	flashErr       bool
	unlisted       int // kubeconfig files not in the list (manage screen)
	queued         []tea.Cmd
	currentChanged bool
	// Background checks and logins get a number; only the result of the last one of a name
	// counts. 0 is the first check.
	runs    map[string]int
	lastRun int
	// The sync: the lists are being read; they are, but not applied yet; what it said.
	syncing, toApply bool
	notes            []string
	terminals        int  // terminal actions queued or running
	certRead         bool // the certificate for a dialog is being read
	// Terminal size (0 = unknown: no height limit, width fits the content) and the
	// first visible row when the list scrolls.
	width, height, offset int
}

// New builds a menu over rows. The cursor starts on the current cluster. ops may be nil
// (no live checks).
func New(rows []Row, current string, keys keymap.Map, ops *Ops) Model {
	m := Model{rows: rows, current: current, keys: keys, ops: ops, busy: map[string]string{}}
	for i, r := range rows {
		if r.Name == current {
			m.cursor = i
		}
		if ops != nil && ops.Check != nil && r.Stale && (ops.Skip == nil || !ops.Skip(r)) {
			m.busy[r.Name] = busyCheck
		}
	}
	m.syncing = ops != nil && ops.Sync != nil
	m.spinning = len(m.busy) > 0 || m.syncing // Init starts it
	return m
}

// WithWarnings returns the menu with lines shown above the list.
func (m Model) WithWarnings(w []string) Model {
	m.warnings = w
	return m
}

// Result returns the outcome once the menu is done.
func (m Model) Result() Result { return m.result }

// Done reports whether the menu has finished.
func (m Model) Done() bool { return m.done }

// Screens.
const (
	screenSwitch = iota
	screenManage
)

// entry is one line of the list.
type entry struct {
	row int
}

// entries returns the lines the cursor moves over.
func (m Model) entries() []entry {
	var out []entry
	for _, i := range m.visible() {
		out = append(out, entry{row: i})
	}
	return out
}

// at returns the entry under the cursor.
func (m Model) at() (entry, bool) {
	es := m.entries()
	if m.cursor < 0 || m.cursor >= len(es) {
		return entry{}, false
	}
	return es[m.cursor], true
}

// focus puts the cursor on the named cluster (if shown).
func (m Model) focus(name string) Model {
	for i, e := range m.entries() {
		if r := m.rows[e.row]; r.Name == name && !r.Gone {
			m.cursor = i
			return m
		}
	}
	m.cursor = min(m.cursor, max(len(m.entries())-1, 0))
	return m
}

// visible returns the indexes of rows matching the filter.
func (m Model) visible() []int {
	var idx []int
	f := strings.ToLower(m.filter)
	for i, r := range m.rows {
		if slices.ContainsFunc(append([]string{r.Name}, r.was...), func(n string) bool { return strings.Contains(strings.ToLower(n), f) }) {
			idx = append(idx, i)
		}
	}
	return idx
}

func (m Model) finish(r Result) Model {
	if m.currentChanged {
		r.CurrentChanged, r.Current = true, m.current
	}
	if r.Kind == Selected {
		r.ID = m.row(r.Name).ID
	}
	m.result, m.done = r, true
	return m
}

func (m Model) move(d int) Model {
	n := len(m.entries())
	if n == 0 {
		m.cursor = 0
		return m
	}
	m.cursor = (m.cursor + d + n) % n
	return m
}

// Handle applies one key press (Bubble Tea key string).
func (m Model) Handle(key string) Model {
	switch {
	case m.dialog != nil:
		return m.handleDialog(key)
	case m.searching:
		return m.handleSearch(key)
	case m.screen == screenManage:
		return m.handleManage(key)
	}
	m.flash = ""
	switch a := m.keys.Action(key); a {
	case keymap.Up:
		return m.move(-1)
	case keymap.Down:
		return m.move(1)
	case keymap.Switch:
		if e, ok := m.at(); ok {
			r := m.rows[e.row]
			if r.Gone {
				return m.fail(errGone(r.Name))
			}
			if (r.State == "untrusted" || r.State == "insecure") && m.busy[r.Name] == "" && m.ops != nil && m.ops.Cert != nil && m.ops.ResolveCert != nil {
				return m.readCert(r.Name)
			}
			return m.finish(Result{Kind: Selected, Name: r.Name})
		}
	case keymap.Manage:
		if m.mgr != nil {
			return m.enterManage()
		}
	case keymap.None:
		return m.finish(Result{Kind: Unselect})
	case keymap.Search:
		m.searching = true
	case keymap.Quit:
		return m.finish(Result{Kind: Cancelled})
	case keymap.Relogin:
		m.pending = m.expired()
	default:
		for i := 1; i <= 9; i++ {
			if a == keymap.Jump(i) && i <= len(m.rows) {
				if m.rows[i-1].Gone {
					return m.fail(errGone(m.rows[i-1].Name))
				}
				return m.finish(Result{Kind: Selected, Name: m.rows[i-1].Name})
			}
		}
	}
	return m
}

// expired lists rows with rejected credentials that kubewarp can log in to and that are
// not busy.
func (m Model) expired() []string {
	if m.ops == nil || m.ops.Login == nil {
		return nil
	}
	var names []string
	for _, r := range m.rows {
		if r.State == "expired" && (r.Type == "openshift" || r.CanLogin) && m.busy[r.Name] == "" {
			names = append(names, r.Name)
		}
	}
	return names
}

// Paste adds pasted text to the open input field or the search; elsewhere it is ignored.
func (m Model) Paste(text string) Model {
	text = clean.Pasted(text)
	switch {
	case m.dialog != nil && m.dialog.input:
		d := *m.dialog
		d.err = ""
		d.value += text
		m.dialog = &d
	case m.dialog == nil && m.searching:
		m.filter += text
		m.cursor = 0
	}
	return m
}

// In search mode printable keys edit the filter; navigation keys stay fixed so that
// letters bound to actions can be typed.
func (m Model) handleSearch(key string) Model {
	switch key {
	case "enter":
		m.searching = false
	case "esc":
		name := ""
		if e, ok := m.at(); ok {
			name = m.rows[e.row].Name
		}
		m.searching, m.filter = false, ""
		return m.focus(name)
	case "ctrl+c":
		return m.finish(Result{Kind: Cancelled})
	case "up", "ctrl+p":
		return m.move(-1)
	case "down", "ctrl+n":
		return m.move(1)
	case "backspace":
		if m.filter != "" {
			_, size := utf8.DecodeLastRuneInString(m.filter)
			m.filter = m.filter[:len(m.filter)-size]
			m.cursor = 0
		}
	case "space":
		m.filter += " "
		m.cursor = 0
	default:
		if utf8.RuneCountInString(key) == 1 {
			m.filter += key
			m.cursor = 0
		}
	}
	return m
}

func (m Model) run(name, kind string) tea.Cmd {
	ops, id := m.ops, m.runs[name]
	if kind == busyLogin {
		return func() tea.Msg {
			state, detail, tty := ops.Login(ops.Ctx, name)
			return resultMsg{name: name, state: state, detail: detail, needsTerminal: tty, run: id}
		}
	}
	return func() tea.Msg {
		state, detail := ops.Check(ops.Ctx, name)
		return resultMsg{name: name, state: state, detail: detail, run: id}
	}
}

// terminalLogin runs Ops.LoginTerminal while Bubble Tea has released the terminal.
// It implements tea.ExecCommand.
type terminalLogin struct {
	ctx           context.Context
	name, reason  string
	f             func(ctx context.Context, name string, in io.Reader, out io.Writer) (string, string)
	in            io.Reader
	out           io.Writer
	state, detail string
}

func (t *terminalLogin) SetStdin(r io.Reader)  { t.in = r }
func (t *terminalLogin) SetStdout(w io.Writer) { t.out = w }
func (t *terminalLogin) SetStderr(io.Writer)   {}

func (t *terminalLogin) Run() error {
	reason := t.reason
	if reason == "" {
		reason = "the login needs your input"
	}
	fmt.Fprintf(t.out, "\n%s: %s; the terminal is yours until the login ends.\n", t.name, clean.Line(reason))
	t.state, t.detail = t.f(t.ctx, t.name, t.in, t.out)
	return nil
}

// loginInTerminal returns the command that hands the terminal to the login of name; reason
// says why it needs it.
func (m Model) loginInTerminal(name, reason string) tea.Cmd {
	id := m.runs[name]
	t := &terminalLogin{ctx: m.ops.Ctx, name: name, reason: reason, f: m.ops.LoginTerminal}
	return tea.Exec(t, func(error) tea.Msg {
		return resultMsg{name: name, state: t.state, detail: t.detail, run: id}
	})
}

// Init implements tea.Model: starts the checks of stale rows.
func (m Model) Init() tea.Cmd {
	var cmds []tea.Cmd
	if m.spinning {
		cmds = append(cmds, tick())
	}
	for _, r := range m.rows {
		if m.busy[r.Name] == busyCheck {
			cmds = append(cmds, m.run(r.Name, busyCheck))
		}
	}
	if m.syncing {
		read := m.ops.Sync.Read
		cmds = append(cmds, func() tea.Msg { read(); return syncReadMsg{} })
	}
	return tea.Batch(cmds...)
}

// Apply records a background result.
func (m Model) Apply(name, state, detail string) Model {
	check := m.busy[name] == busyCheck
	busy := make(map[string]string, len(m.busy))
	for k, v := range m.busy {
		if k != name {
			busy[k] = v
		}
	}
	m.busy = busy
	if state == "" && detail == "" {
		return m
	}
	rows := make([]Row, len(m.rows))
	copy(rows, m.rows)
	for i := range rows {
		if rows[i].Name != name || rows[i].Gone {
			continue
		}
		rows[i].Detail = detail
		// Without a state, detail says why the check or login could not run. A failed
		// login leaves the state as it was; after a failed check it is not known.
		if state != "" || check {
			rows[i].State = state
		}
	}
	m.rows = rows
	return m
}

// WithTitle returns the menu with the title shown in its top border.
func (m Model) WithTitle(t string) Model {
	m.title = t
	return m
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	if next.toApply && next.idle() {
		var more tea.Cmd
		next, more = next.applySync().drain()
		cmd = tea.Batch(cmd, more)
	}
	next, cmd = next.spin(msg, cmd)
	next.offset = next.windowStart(next.listRows())
	return next, cmd
}

func (m Model) update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case syncReadMsg:
		m.syncing, m.toApply = false, true
	case resultMsg:
		if msg.run != m.runs[msg.name] {
			return m, nil // of an earlier cluster or server
		}
		if msg.needsTerminal && m.ops != nil && m.ops.LoginTerminal != nil {
			return m, m.loginInTerminal(msg.name, msg.detail) // row stays busy with the login
		}
		return m.Apply(msg.name, msg.state, msg.detail), nil
	case termDoneMsg:
		m.terminals--
		m = msg.done(m)
	case certMsg:
		m.certRead = false
		if m.dialog == nil && !m.done {
			m = m.certDialog(msg.name, msg.prompt)
		}
	case tea.KeyPressMsg:
		m = m.Handle(msg.String())
	case tea.PasteMsg:
		m = m.Paste(msg.Content)
	}
	return m.drain()
}

// drain starts the logins requested by Handle and the queued commands.
func (m Model) drain() (Model, tea.Cmd) {
	cmds := m.queued
	m.queued = nil
	if m.done {
		return m, tea.Quit
	}
	if len(m.pending) > 0 {
		busy := make(map[string]string, len(m.busy)+len(m.pending))
		for k, v := range m.busy {
			busy[k] = v
		}
		for _, n := range m.pending {
			busy[n] = busyLogin
			cmds = append(cmds, m.run(n, busyLogin))
		}
		m.busy, m.pending = busy, nil
	}
	return m, tea.Batch(cmds...)
}

// ErrNoTerminal is returned when no terminal is available for the menu.
var ErrNoTerminal = errors.New("no terminal for the menu (use kw <name>)")

// Run shows the menu on the terminal device and returns the user's choice.
func Run(m Model) (Result, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return Result{}, ErrNoTerminal
	}
	defer tty.Close()
	final, err := tea.NewProgram(m, tea.WithInput(tty), tea.WithOutput(tty)).Run()
	if err != nil {
		return Result{}, err
	}
	fm, ok := final.(Model)
	if !ok {
		return Result{}, errors.New("menu: unexpected model type")
	}
	return fm.Result(), nil
}

// readCert reads the server certificate of an untrusted cluster in the background; the
// dialog opens when it arrives.
func (m Model) readCert(name string) Model {
	ctx, read := m.ctx(), m.ops.Cert
	m.certRead = true
	m.flash, m.flashErr = "reading the server certificate of "+name+" …", false
	m.queued = append(m.queued, func() tea.Msg { return certMsg{name: name, prompt: read(ctx, name)} })
	return m
}

// certDialog asks what to do about the certificates of name. Every choice switches to
// the cluster; Esc stays in the menu. A cluster with certificate checks off and nothing
// to offer is switched to at once.
func (m Model) certDialog(name string, pr CertPrompt) Model {
	m.flash = ""
	if len(pr.Actions) == 0 && m.row(name).State == "insecure" {
		return m.finish(Result{Kind: Selected, Name: name, CertAnswered: true})
	}
	ctx, resolve := m.ctx(), m.ops.ResolveCert
	return m.askCert(name, pr, "then switch to "+name+" · Esc stays here",
		func(action string) error { return resolve(ctx, name, action, pr.ID) },
		Result{Kind: Selected, Name: name, CertAnswered: true})
}

// CertOnly is a menu with nothing but the certificate dialog of name, for commands that
// run without the menu (`kw <name>`, `kw login`). resolve carries out the action picked;
// it is not called when the user changes nothing. The menu ends with the dialog.
func CertOnly(name string, pr CertPrompt, resolve func(action string) error) Model {
	m := Model{exitAfter: true}
	return m.askCert(name, pr, "", resolve, Result{Kind: Cancelled})
}

// ProgramOnly is a menu with nothing but the question whether the login program of name
// may run. It starts on no; allow is called only for a yes.
func ProgramOnly(name string, lines []string, allow func() error) Model {
	m := Model{exitAfter: true}
	return m.open(dialog{
		title: name + ": allow this program?", warn: true, body: lines, cursor: 1,
		options: []option{
			{value: "yes", label: "allow it for this cluster", style: plain},
			{value: "", label: "do not run it", style: plain},
		},
		apply: func(m Model, v string) (Model, error) {
			if v != "" {
				if err := allow(); err != nil {
					return m, err
				}
			}
			return m.finish(Result{Kind: Cancelled}), nil
		},
	})
}

// askCert opens the certificate dialog; the menu ends with res after any choice. It
// starts on "change nothing" when the choices lower security, so that Enter pressed too
// often accepts nothing.
func (m Model) askCert(name string, pr CertPrompt, hint string, resolve func(action string) error, res Result) Model {
	labels := map[string]string{
		CertTrust:    "trust these certificates",
		CertInsecure: "allow insecure connections (no certificate check)",
		CertRemove:   "remove the accepted certificates",
		CertSecure:   "switch certificate checks on again",
	}
	var opts []option
	for _, a := range pr.Actions {
		if l, ok := labels[a]; ok {
			opts = append(opts, option{value: a, label: l, style: plain})
		}
	}
	opts = append(opts, option{value: "", label: "change nothing", style: plain})
	title, cursor := name+": server certificate not trusted", len(opts)-1
	if len(pr.Actions) > 0 && (pr.Actions[0] == CertRemove || pr.Actions[0] == CertSecure) {
		title, cursor = name+": the system trusts the servers now", 0
	} else if pr.Changed {
		title = name + ": server certificate CHANGED"
	}
	return m.open(dialog{
		title: title, warn: pr.Changed, body: pr.Lines, options: opts, cursor: cursor, hint: hint,
		apply: func(m Model, v string) (Model, error) {
			res := res
			if v != "" {
				if err := resolve(v); err != nil {
					return m, err
				}
				res.Message = certDone(name, v)
			}
			return m.finish(res), nil
		},
	})
}

// certDone is the line shown after a certificate action.
func certDone(name, action string) string {
	switch action {
	case CertTrust:
		return name + ": certificates accepted (added to the kubeconfig)"
	case CertInsecure:
		return name + ": certificate checks switched off (insecure-skip-tls-verify)"
	case CertRemove:
		return name + ": accepted certificates removed"
	}
	return name + ": certificate checks switched on again"
}
