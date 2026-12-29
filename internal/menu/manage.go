// SPDX-License-Identifier: GPL-3.0-or-later

package menu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/keymap"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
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
	// Clone copies name as newName, with or without its login; CloneName suggests a name.
	Clone     func(name, newName string, withLogin bool) error
	CloneName func(name string) string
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
	Program               string // the login program its kubeconfig runs
	// MCP lists the MCP servers whose KUBECONFIG includes the file (nil: no MCP
	// configuration found).
	MCP []string
}

// ManageTitle is the title of the manage screen.
const ManageTitle = "kubewarp — manage"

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
	if m.rows[e.row].Gone {
		return m.fail(errGone(name))
	}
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
	case keymap.Clone:
		if m.busy[name] == busyLogin {
			return m.fail(fmt.Errorf("%s is being logged in; clone it when that is done", name))
		}
		return m.askClone(name)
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
	m = m.newRun(name)
	m.queued = append(m.queued, m.run(name, busyCheck))
	return m
}

func (m Model) row(name string) Row {
	for _, r := range m.rows {
		if r.Name == name && !r.Gone {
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
			if !kubeconfig.SameHost(cur, v) {
				return m.confirmServer(name, v), nil
			}
			return m.setServer(name, v)
		},
	})
}

func (m Model) setServer(name, server string) (Model, error) {
	if err := m.mgr.SetServer(name, server); err != nil {
		return m, err
	}
	return m.reload(name).recheck(name).say("%s: server %s", name, server), nil
}

// confirmServer asks before a cluster moves to another host: the check that follows sends
// the saved login there.
func (m Model) confirmServer(name, server string) Model {
	return m.open(dialog{
		title: "Send the login of " + name + " to another server?", warn: true, cursor: 1,
		body: []string{
			"new server: " + clean.Line(server),
			"The login saved in the kubeconfig is sent there from now on.",
			"Certificates you accepted for the old server, and switched-off",
			"certificate checks, do not apply to the new one and are removed.",
		},
		options: []option{
			{value: "yes", label: "change the server", style: plain},
			{value: "", label: "keep the old server", style: plain},
		},
		apply: func(m Model, v string) (Model, error) {
			if v == "" {
				return m, nil
			}
			return m.setServer(name, server)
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

func (m Model) askClone(name string) Model {
	var askName dialog
	askName = dialog{
		title: "Clone " + name + ": new name", input: true, value: m.mgr.CloneName(name), hint: "letters, digits, . _ -",
		apply: func(m Model, v string) (Model, error) {
			v = strings.TrimSpace(v)
			if err := m.mgr.CheckName(v); err != nil {
				return m, err
			}
			back := askName
			back.value = v
			return m.open(dialog{
				title: "Clone " + name + " as " + v + ": login", back: &back,
				options: []option{
					{value: "", label: "log in separately", style: plain},
					{value: "copy", label: "copy the login", style: plain},
				},
				apply: func(m Model, login string) (Model, error) {
					if err := m.mgr.Clone(name, v, login != ""); err != nil {
						return m, err
					}
					return m.reload(v).recheck(v).say("%s is a copy of %s and your own cluster", v, name), nil
				},
			}), nil
		},
	}
	return m.open(askName)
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
