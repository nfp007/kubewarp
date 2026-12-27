package menu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/keymap"
)

// Manager changes the cluster list from the manage screen. The CLI supplies it; every
// function must be set.
type Manager struct {
	Rows      func() ([]Row, error)
	Details   func(name string) (Details, error)
	CheckName func(name string) error
	SetType   func(name, typ string) error
	SetColor  func(name, color string) error
	Server    func(name string) string
	SetServer func(name, server string) error
	Rename    func(oldName, newName string) error
	Delete    func(name string) error
	Move      func(name string, delta int) error
	Dangling  func(name string) bool
	Relink    func(name, target string) error
	// Unlisted returns the kubeconfig files in the kube dir that the list does not have
	// yet; Add puts one of them in the list as it is.
	Unlisted func() []Unlisted
	Add      func(name, typ, color string) error
	// Terminal actions run while the menu has handed the terminal over. Test checks the
	// cluster, logs in if needed and lists its nodes; it returns the new status.
	Test   func(ctx context.Context, name string, in io.Reader, out io.Writer) (state, detail string)
	Edit   func(ctx context.Context, name string, in io.Reader, out io.Writer) error
	Create func(ctx context.Context, c NewCluster, in io.Reader, out io.Writer) error
}

// NewCluster is what the create dialog collected.
type NewCluster struct {
	Name, Type, Color string
	URL               string // openshift: API URL for the browser login
	CopyFrom          string // kubernetes: kubeconfig to copy; "" = template in the editor
}

// Unlisted is a kubeconfig file in the kube dir that is not in the cluster list. Type
// and colour are guesses (server URL, old side files); Problem says why it cannot be
// added.
type Unlisted struct {
	Name, Type, Color, Server string
	Problem                   string
}

// Details is the content of the detail pane for one cluster (from files and the status
// cache only).
type Details struct {
	File, LinkTarget      string // File as shown (~/…)
	Dangling              bool
	State, StateDetail    string
	Checked               time.Time
	Type, Color           string
	Login                 string // as in Row
	Server, User, Context string
	Contexts, Order, Of   int
	Problem               string // kubeconfig unreadable
	// MCP lists the MCP servers whose KUBECONFIG includes the file (nil: no MCP
	// configuration found).
	MCP []string
}

// WithManager enables the manage screen (key `e` in the switch menu).
func (m Model) WithManager(mgr *Manager, keys keymap.Map, title string) Model {
	m.mgr, m.mkeys, m.manageTitle = mgr, keys, title
	return m
}

// ManageOnly opens the menu on the manage screen; leaving it ends the menu.
func (m Model) ManageOnly() Model {
	m.manageOnly = true
	return m.enterManage()
}

// CreateOnly opens the create dialog (name prefilled, if given); the menu ends with it.
func (m Model) CreateOnly(name string) Model {
	m = m.ManageOnly()
	m.exitAfter = true
	return m.startCreate(name)
}

func (m Model) enterManage() Model {
	name := m.cursorName()
	m.screen, m.filter, m.searching, m.flash = screenManage, "", false, ""
	m.cursor = 0
	m.unlisted = len(m.mgr.Unlisted())
	return m.focus(name)
}

func (m Model) leaveManage() Model {
	name := m.cursorName()
	m.screen, m.filter, m.searching, m.flash = screenSwitch, "", false, ""
	m.cursor = 0
	return m.focus(name)
}

// cursorName is the cluster under the cursor ("" when the list is empty).
func (m Model) cursorName() string {
	if e, ok := m.at(); ok {
		return m.rows[e.row].Name
	}
	return ""
}

func (m Model) say(format string, a ...any) Model {
	m.flash, m.flashErr = fmt.Sprintf(format, a...), false
	return m
}

func (m Model) fail(err error) Model {
	m.flash, m.flashErr = err.Error(), true
	return m
}

func (m Model) handleManage(key string) Model {
	m.flash = ""
	a := m.mkeys.Action(key)
	switch a {
	case keymap.Up:
		return m.move(-1)
	case keymap.Down:
		return m.move(1)
	case keymap.Search:
		m.searching = true
		m.cursor = 0
		return m
	case keymap.Back:
		if m.manageOnly {
			return m.finish(Result{Kind: Cancelled})
		}
		return m.leaveManage()
	case keymap.Quit:
		return m.finish(Result{Kind: Cancelled})
	case keymap.New:
		return m.startCreate("")
	case keymap.Relogin:
		m.pending = m.expired()
		if len(m.pending) == 0 {
			return m.say("no expired clusters")
		}
		return m
	case "":
		return m
	}
	e, ok := m.at()
	if !ok {
		return m
	}
	name := m.rows[e.row].Name
	if m.mgr.Dangling(name) && !slices.Contains([]string{keymap.Edit, keymap.Delete, keymap.MoveUp, keymap.MoveDown}, a) {
		return m.fail(fmt.Errorf("%s is a broken link: only [%s] relink and [%s] delete",
			name, keyLabel(m.mkeys.First(keymap.Edit)), keyLabel(m.mkeys.First(keymap.Delete))))
	}
	switch a {
	case keymap.Open, keymap.Test:
		return m.test(name)
	case keymap.Type:
		return m.pickType(name)
	case keymap.Color:
		return m.pickColor(name)
	case keymap.Server:
		return m.askServer(name)
	case keymap.Rename:
		if m.busy[name] != "" {
			return m.fail(fmt.Errorf("%s is being checked or logged in; rename it when that is done", name))
		}
		return m.askRename(name)
	case keymap.Edit:
		if m.mgr.Dangling(name) {
			return m.askRelink(name)
		}
		return m.edit(name)
	case keymap.Delete:
		if m.busy[name] != "" {
			return m.fail(fmt.Errorf("%s is being checked or logged in; delete it when that is done", name))
		}
		return m.askDelete(name)
	case keymap.MoveUp, keymap.MoveDown:
		d := -1
		if a == keymap.MoveDown {
			d = 1
		}
		if err := m.mgr.Move(name, d); err != nil {
			return m.fail(err)
		}
		m = m.reload(name)
		if d < 0 {
			return m.say("moved %s up", name)
		}
		return m.say("moved %s down", name)
	}
	return m
}

// reload reads the rows again after a change and keeps the cursor on focus.
func (m Model) reload(focus string) Model {
	rows, err := m.mgr.Rows()
	if err != nil {
		return m.fail(err)
	}
	m.rows = rows
	m.unlisted = len(m.mgr.Unlisted())
	return m.focus(focus)
}

// recheck starts a background check of name.
func (m Model) recheck(name string) Model {
	if m.ops == nil || m.ops.Check == nil {
		return m
	}
	busy := make(map[string]string, len(m.busy)+1)
	for k, v := range m.busy {
		busy[k] = v
	}
	busy[name] = busyCheck
	m.busy = busy
	m.queued = append(m.queued, m.run(name, busyCheck))
	return m
}

// ---------- dialogs ----------

// dialog is a picker (options) or a text input, drawn in the menu box.
type dialog struct {
	title   string
	warn    bool // title in red (delete)
	input   bool
	value   string
	hint    string
	body    []string // lines shown above the options
	options []option
	cursor  int
	err     string
	// apply gets the menu without the dialog. An error keeps the dialog open and shows
	// the error; apply may open the next dialog.
	apply func(m Model, value string) (Model, error)
}

type option struct {
	value, label string
	style        lipgloss.Style
}

var errCancelled = errors.New("cancelled — nothing changed")

func (m Model) handleDialog(key string) Model {
	d := *m.dialog
	switch key {
	case "esc", "ctrl+c":
		m.dialog = nil
		if m.exitAfter {
			return m.finish(Result{Kind: Cancelled})
		}
		return m.fail(errCancelled)
	case "enter":
		v := d.value
		if !d.input {
			v = d.options[d.cursor].value
		}
		next := m
		next.dialog = nil
		nm, err := d.apply(next, v)
		if err != nil {
			d.err = err.Error()
			m.dialog = &d
			return m
		}
		if nm.exitAfter && nm.dialog == nil && !nm.done && len(nm.queued) == 0 {
			return nm.finish(Result{Kind: Cancelled})
		}
		return nm
	}
	d.err = ""
	if !d.input {
		switch key {
		case "up", "k", "ctrl+p":
			d.cursor = (d.cursor + len(d.options) - 1) % len(d.options)
		case "down", "j", "ctrl+n":
			d.cursor = (d.cursor + 1) % len(d.options)
		}
		m.dialog = &d
		return m
	}
	switch key {
	case "backspace":
		if d.value != "" {
			_, size := utf8.DecodeLastRuneInString(d.value)
			d.value = d.value[:len(d.value)-size]
		}
	case "ctrl+u":
		d.value = ""
	case "space":
		d.value += " "
	default:
		if utf8.RuneCountInString(key) == 1 {
			d.value += key
		}
	}
	m.dialog = &d
	return m
}

func (m Model) open(d dialog) Model {
	m.dialog = &d
	return m
}

func typeOptions() []option {
	var out []option
	for _, t := range config.Types {
		out = append(out, option{value: t, label: typeLabel(t), style: plain})
	}
	return out
}

func colorOptions() []option {
	var out []option
	for _, c := range config.Colors {
		out = append(out, option{value: c, label: c, style: ColorStyle(c)})
	}
	return out
}

func preselect(opts []option, value string) int {
	return max(slices.IndexFunc(opts, func(o option) bool { return o.value == value }), 0)
}

func (m Model) row(name string) Row {
	for _, r := range m.rows {
		if r.Name == name {
			return r
		}
	}
	return Row{}
}

func (m Model) pickType(name string) Model {
	opts := typeOptions()
	return m.open(dialog{
		title: "Type of " + name, options: opts, cursor: preselect(opts, m.row(name).Type),
		apply: func(m Model, v string) (Model, error) {
			if v == m.row(name).Type {
				return m, nil
			}
			if err := m.mgr.SetType(name, v); err != nil {
				return m, err
			}
			return m.reload(name).recheck(name).say("%s: type %s", name, typeLabel(v)), nil
		},
	})
}

func (m Model) pickColor(name string) Model {
	opts := colorOptions()
	return m.open(dialog{
		title: "Colour of " + name, options: opts, cursor: preselect(opts, m.row(name).Color),
		apply: func(m Model, v string) (Model, error) {
			if err := m.mgr.SetColor(name, v); err != nil {
				return m, err
			}
			return m.reload(name), nil
		},
	})
}

func (m Model) askServer(name string) Model {
	cur := m.mgr.Server(name)
	return m.open(dialog{
		title: "Server URL of " + name, input: true, value: cur, hint: "written to the kubeconfig's current cluster",
		apply: func(m Model, v string) (Model, error) {
			v = strings.TrimSpace(v)
			if v == "" || v == cur {
				return m, nil
			}
			if err := checkServerURL(v); err != nil {
				return m, err
			}
			if err := m.mgr.SetServer(name, v); err != nil {
				return m, err
			}
			return m.reload(name).recheck(name).say("%s: server %s", name, v), nil
		},
	})
}

func (m Model) askRename(name string) Model {
	return m.open(dialog{
		title: "New name for " + name, input: true, value: name, hint: "letters, digits, . _ -",
		apply: func(m Model, v string) (Model, error) {
			v = strings.TrimSpace(v)
			if v == name {
				return m, nil
			}
			if err := m.mgr.Rename(name, v); err != nil {
				return m, err
			}
			if m.current == name {
				m.current, m.currentChanged = v, true
			}
			return m.reload(v).say("%s → %s", name, v), nil
		},
	})
}

func (m Model) askDelete(name string) Model {
	file := ""
	if d, err := m.mgr.Details(name); err == nil {
		file = d.File
	}
	return m.open(dialog{
		title: "Delete " + name, warn: true, input: true,
		hint: fmt.Sprintf("removes %s and the entry; type %q to delete", file, name),
		apply: func(m Model, v string) (Model, error) {
			if v != name {
				return m, errors.New("name does not match")
			}
			if err := m.mgr.Delete(name); err != nil {
				return m, err
			}
			if m.current == name {
				m.current, m.currentChanged = "", true
			}
			return m.reload("").say("deleted %s", name), nil
		},
	})
}

func (m Model) askRelink(name string) Model {
	target := ""
	if d, err := m.mgr.Details(name); err == nil {
		target = d.LinkTarget
	}
	return m.open(dialog{
		title: "New link target for " + name, input: true, value: target, hint: "path of an existing kubeconfig",
		apply: func(m Model, v string) (Model, error) {
			if err := m.mgr.Relink(name, strings.TrimSpace(v)); err != nil {
				return m, err
			}
			return m.reload(name).recheck(name).say("%s → %s", name, v), nil
		},
	})
}

// createNew is the option value of "create new…" in the first create dialog (no cluster
// name can be empty).
const createNew = ""

// startCreate opens the create dialogs. Kubeconfig files in the kube dir that the list
// does not have yet are offered first; a name that is one of them adds that file.
func (m Model) startCreate(name string) Model {
	unlisted := m.mgr.Unlisted()
	if u, ok := findUnlisted(unlisted, name); ok && u.Problem == "" {
		return m.askAdd(u)
	}
	if name != "" || len(unlisted) == 0 {
		return m.askNew(name, unlisted)
	}
	w := 0
	for _, u := range unlisted {
		w = max(w, utf8.RuneCountInString(u.Name))
	}
	var opts []option
	for _, u := range unlisted {
		detail, style := u.Server, ColorStyle(u.Color)
		if u.Problem != "" {
			detail, style = u.Problem, dim
		}
		opts = append(opts, option{
			value: u.Name, style: style,
			label: fmt.Sprintf("%-*s  %-10s  %s", w, u.Name, typeLabel(u.Type), detail),
		})
	}
	opts = append(opts, option{value: createNew, label: "create new…", style: plain})
	return m.open(dialog{
		title: "New cluster: add or create", options: opts,
		hint: fmt.Sprintf("%d kubeconfig file(s) not in the list", len(unlisted)),
		apply: func(m Model, v string) (Model, error) {
			if v == createNew {
				return m.askNew("", unlisted), nil
			}
			u, _ := findUnlisted(unlisted, v)
			if u.Problem != "" {
				return m, fmt.Errorf("%s: %s", u.Name, u.Problem)
			}
			return m.askAdd(u), nil
		},
	})
}

func findUnlisted(list []Unlisted, name string) (Unlisted, bool) {
	i := slices.IndexFunc(list, func(u Unlisted) bool { return u.Name == name })
	if i < 0 || name == "" {
		return Unlisted{}, false
	}
	return list[i], true
}

// askAdd adds an existing kubeconfig file to the list; only the colour is asked.
func (m Model) askAdd(u Unlisted) Model {
	opts := colorOptions()
	hint := "the file stays as it is"
	if u.Server != "" {
		hint = u.Server + " · " + hint
	}
	return m.open(dialog{
		title: "Add " + u.Name + " (" + typeLabel(u.Type) + "): colour", options: opts,
		cursor: preselect(opts, u.Color), hint: hint,
		apply: func(m Model, c string) (Model, error) {
			if err := m.mgr.Add(u.Name, u.Type, c); err != nil {
				return m, err
			}
			msg := fmt.Sprintf("added %s (%s)", u.Name, typeLabel(u.Type))
			if m.exitAfter {
				return m.finish(Result{Kind: Cancelled, Message: msg}), nil
			}
			return m.reload(u.Name).recheck(u.Name).say("%s", msg), nil
		},
	})
}

// askNew runs the dialogs for a new kubeconfig: name, type, colour, then the API URL
// (OpenShift) or the kubeconfig to copy (Kubernetes), then the login or the editor. A
// name of an unlisted file switches to adding that file.
func (m Model) askNew(name string, unlisted []Unlisted) Model {
	nc := NewCluster{}
	askName := dialog{
		title: "New cluster: name", input: true, value: name, hint: "letters, digits, . _ -",
		apply: func(m Model, v string) (Model, error) {
			v = strings.TrimSpace(v)
			if u, ok := findUnlisted(unlisted, v); ok {
				if u.Problem != "" {
					return m, fmt.Errorf("%s exists but cannot be added: %s", u.Name, u.Problem)
				}
				return m.askAdd(u), nil
			}
			if err := m.mgr.CheckName(v); err != nil {
				return m, err
			}
			nc.Name = v
			opts := typeOptions()
			return m.open(dialog{
				title: "New cluster " + v + ": type", options: opts, cursor: preselect(opts, config.TypeKubernetes),
				apply: func(m Model, t string) (Model, error) {
					nc.Type = t
					opts := colorOptions()
					return m.open(dialog{
						title: "New cluster " + v + ": colour", options: opts, cursor: preselect(opts, config.DefaultColor),
						apply: func(m Model, c string) (Model, error) {
							nc.Color = c
							if nc.Type == config.TypeOpenShift {
								return m.open(dialog{
									title: "New cluster " + v + ": API URL", input: true, value: "https://api.",
									hint: "then the browser login (oc login -w) writes the kubeconfig",
									apply: func(m Model, u string) (Model, error) {
										u = strings.TrimSpace(u)
										if err := checkAPIURL(u); err != nil {
											return m, err
										}
										nc.URL = u
										return m.create(nc), nil
									},
								}), nil
							}
							return m.open(dialog{
								title: "New cluster " + v + ": kubeconfig to copy", input: true,
								hint: "path of an existing kubeconfig; empty = a template in your editor",
								apply: func(m Model, p string) (Model, error) {
									nc.CopyFrom = strings.TrimSpace(p)
									return m.create(nc), nil
								},
							}), nil
						},
					}), nil
				},
			}), nil
		},
	}
	if u, ok := findUnlisted(unlisted, name); ok {
		askName.err = fmt.Sprintf("%s exists but cannot be added: %s", u.Name, u.Problem)
	} else if name != "" {
		if err := m.mgr.CheckName(name); err != nil {
			askName.err = err.Error()
		}
	}
	return m.open(askName)
}

// ---------- terminal actions ----------

// termDoneMsg reports the end of a terminal action; done applies its result.
type termDoneMsg struct{ done func(Model) Model }

// terminalRun runs f while Bubble Tea has released the terminal. It implements
// tea.ExecCommand.
type terminalRun struct {
	f     func(in io.Reader, out io.Writer) error
	pause bool
	in    io.Reader
	out   io.Writer
	err   error
}

func (t *terminalRun) SetStdin(r io.Reader)  { t.in = r }
func (t *terminalRun) SetStdout(w io.Writer) { t.out = w }
func (t *terminalRun) SetStderr(io.Writer)   {}

func (t *terminalRun) Run() error {
	t.err = t.f(t.in, t.out)
	if t.err != nil {
		fmt.Fprintln(t.out, warn.Render(t.err.Error()))
	}
	if t.pause {
		fmt.Fprint(t.out, dim.Render("\nPress Enter to continue "))
		readLine(t.in)
	}
	return nil
}

// readLine reads up to a newline, one byte at a time so nothing is read ahead.
func readLine(r io.Reader) {
	if r == nil {
		return
	}
	b := make([]byte, 1)
	for {
		if n, err := r.Read(b); err != nil || (n == 1 && b[0] == '\n') {
			return
		}
	}
}

// inTerminal hands the terminal to f; then calls done with f's error.
func (m Model) inTerminal(pause bool, f func(in io.Reader, out io.Writer) error, done func(Model, error) Model) Model {
	t := &terminalRun{f: f, pause: pause}
	m.queued = append(m.queued, tea.Exec(t, func(error) tea.Msg {
		return termDoneMsg{done: func(m Model) Model { return done(m, t.err) }}
	}))
	return m
}

func (m Model) ctx() context.Context {
	if m.ops != nil && m.ops.Ctx != nil {
		return m.ops.Ctx
	}
	return context.Background()
}

func (m Model) test(name string) Model {
	var state, detail string
	ctx := m.ctx()
	return m.inTerminal(true, func(in io.Reader, out io.Writer) error {
		fmt.Fprintf(out, "\n%s\n", ColorStyle(m.row(name).Color).Render(name))
		state, detail = m.mgr.Test(ctx, name, in, out)
		return nil
	}, func(m Model, _ error) Model {
		return m.Apply(name, state, detail).reload(name)
	})
}

func (m Model) edit(name string) Model {
	ctx := m.ctx()
	return m.inTerminal(false, func(in io.Reader, out io.Writer) error {
		return m.mgr.Edit(ctx, name, in, out)
	}, func(m Model, err error) Model {
		m = m.reload(name).recheck(name)
		if err != nil {
			return m.fail(err)
		}
		return m
	})
}

func (m Model) create(nc NewCluster) Model {
	ctx := m.ctx()
	return m.inTerminal(true, func(in io.Reader, out io.Writer) error {
		return m.mgr.Create(ctx, nc, in, out)
	}, func(m Model, err error) Model {
		if err != nil {
			m = m.reload(m.cursorName()).fail(fmt.Errorf("%s not created: %w", nc.Name, err))
		} else {
			m = m.reload(nc.Name).recheck(nc.Name).say("created %s (%s)", nc.Name, typeLabel(nc.Type))
		}
		if m.exitAfter {
			return m.finish(Result{Kind: Cancelled})
		}
		return m
	})
}

// checkServerURL accepts an http(s) URL with a host and a valid port, if any.
func checkServerURL(u string) error {
	p, err := url.Parse(u)
	if err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Hostname() == "" {
		return errors.New("enter a URL like https://api.example.com:6443")
	}
	return nil
}

// checkAPIURL accepts an https URL with a complete host name (not the "https://api."
// the dialog starts with).
func checkAPIURL(u string) error {
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "https" || p.Hostname() == "" || strings.HasSuffix(p.Hostname(), ".") {
		return errors.New("enter the full API URL, e.g. https://api.example.com:6443")
	}
	return nil
}
