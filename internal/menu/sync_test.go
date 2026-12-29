// SPDX-License-Identifier: GPL-3.0-or-later

package menu

import (
	"context"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nfp007/kubewarp/internal/keymap"
)

// syncModel has three clusters of a list, a, b and c, and one of the user's own, mine; the
// sync turns them into what next returns.
func syncModel(t *testing.T, current string, res *SyncResult) (Model, *int) {
	t.Helper()
	keys, errs := keymap.Build(keymap.MenuSwitch, nil)
	mkeys, errs2 := keymap.Build(keymap.MenuManage, nil)
	if len(errs)+len(errs2) != 0 {
		t.Fatal(errs, errs2)
	}
	applied := new(int)
	store := &fakeStore{rows: syncRows(), dangling: map[string]bool{}}
	ops := &Ops{
		Ctx:   context.Background(),
		Check: func(_ context.Context, name string) (string, string) { return "valid", "checked " + name },
		Login: func(context.Context, string) (string, string, bool) { return "valid", "", false },
		Cert:  func(context.Context, string) CertPrompt { return CertPrompt{Actions: []string{CertTrust}} },
		ResolveCert: func(context.Context, string, string, string) error {
			return nil
		},
		Sync: &Sync{Read: func() {}, Apply: func() SyncResult { *applied++; store.rows = slices.Clone(res.Rows); return *res }},
	}
	m := New(syncRows(), current, keys, ops).WithManager(store.manager(), mkeys, "manage")
	return m, applied
}

func syncRows() []Row {
	return []Row{
		{Name: "a", ID: "l/1", Type: "openshift", Server: "https://a", State: "valid", Stale: true},
		{Name: "b", ID: "l/2", Type: "openshift", Server: "https://b", State: "expired", Stale: true},
		{Name: "mine", Type: "kubernetes", Server: "https://m", State: "reachable"},
		{Name: "c", ID: "l/3", Type: "openshift", Server: "https://c", State: "valid"},
	}
}

func update(t *testing.T, m Model, msg tea.Msg) (Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

func names(m Model) string {
	var out []string
	for _, r := range m.rows {
		n := r.Name
		if r.Gone {
			n = "-" + n
		}
		out = append(out, n)
	}
	return strings.Join(out, " ")
}

// checksOf runs the commands (not the ticks) and returns the names that are checked.
func checksOf(cmd tea.Cmd) []resultMsg {
	var out []resultMsg
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			out = append(out, checksOf(c)...)
		}
	case resultMsg:
		out = append(out, msg)
	}
	return out
}

func rowsWith(edit func(r []Row) []Row) *SyncResult { return &SyncResult{Rows: edit(syncRows())} }

func TestSyncKeepsCursor(t *testing.T) {
	removeA := func(r []Row) []Row { return r[1:] }
	renameB := func(r []Row) []Row { r[1].Name = "bb"; return r }
	swap := func(r []Row) []Row { r[0].Name, r[1].Name = "b", "a"; return r }
	add := func(r []Row) []Row { return append(r, Row{Name: "new", ID: "l/9", Stale: true}) }
	order := func(r []Row) []Row { slices.Reverse(r); return r } // another terminal reordered them
	for _, tt := range []struct {
		name   string
		edit   func([]Row) []Row
		before []string // keys before the result arrives
		after  []string
		names  string
		want   Result // {}: the menu stays open
	}{
		{"one above is removed", removeA, []string{"down"}, []string{"enter"}, "-a b mine c", Result{Kind: Selected, Name: "b", ID: "l/2"}},
		{"numbers stay", removeA, nil, []string{"4"}, "-a b mine c", Result{Kind: Selected, Name: "c", ID: "l/3"}},
		{"removed under the cursor", removeA, nil, []string{"enter"}, "-a b mine c", Result{}},
		{"removed, by number", removeA, nil, []string{"1"}, "-a b mine c", Result{}},
		{"renamed under the cursor", renameB, []string{"down"}, []string{"enter"}, "a bb mine c", Result{Kind: Selected, Name: "bb", ID: "l/2"}},
		{"names swapped under the cursor", swap, nil, []string{"enter"}, "b a mine c", Result{Kind: Selected, Name: "b", ID: "l/1"}},
		{"names swapped, by number", swap, nil, []string{"2"}, "b a mine c", Result{Kind: Selected, Name: "a", ID: "l/2"}},
		{"new ones come last", add, []string{"up"}, []string{"enter"}, "a b mine c new", Result{Kind: Selected, Name: "c", ID: "l/3"}},
		{"another order", order, []string{"down"}, []string{"enter"}, "a b mine c", Result{Kind: Selected, Name: "b", ID: "l/2"}},
		{"renamed in a search", renameB, []string{"/", "b"}, []string{"enter", "enter"}, "a bb mine c", Result{Kind: Selected, Name: "bb", ID: "l/2"}},
		{"renamed out of a search", func(r []Row) []Row { r[1].Name = "x"; return r }, []string{"/", "b"}, []string{"enter", "enter"}, "a x mine c", Result{Kind: Selected, Name: "x", ID: "l/2"}},
		{"renamed into a search", func(r []Row) []Row { r[0].Name = "mm"; return r }, []string{"/", "m"}, []string{"enter", "enter"}, "mm b mine c", Result{Kind: Selected, Name: "mine"}},
		{"own cluster", removeA, []string{"3"}, nil, "", Result{Kind: Selected, Name: "mine"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, applied := syncModel(t, "", rowsWith(tt.edit))
			m = press(m, tt.before...)
			m, _ = update(t, m, syncReadMsg{})
			if tt.after == nil { // chosen before the lists were read
				if *applied != 0 || m.Result() != tt.want {
					t.Errorf("applied %d after the end, %+v", *applied, m.Result())
				}
				return
			}
			if names(m) != tt.names || *applied != 1 {
				t.Fatalf("rows %q, applied %d", names(m), *applied)
			}
			m = press(m, tt.after...)
			if m.Result() != tt.want || m.Done() != (tt.want.Kind != "") {
				t.Errorf("done %v %+v, want %+v", m.Done(), m.Result(), tt.want)
			}
			if tt.want.Kind == "" && !strings.Contains(strip(m), "a was removed while the menu was open") {
				t.Errorf("no reason:\n%s", strip(m))
			}
		})
	}
}

// The selected cluster of the terminal is followed.
func TestSyncCurrent(t *testing.T) {
	m, _ := syncModel(t, "b", rowsWith(func(r []Row) []Row { r[0].Name, r[1].Name = "b", "a"; return r }))
	m, _ = update(t, m, syncReadMsg{})
	if m = press(m, "q"); m.Result() != (Result{CurrentChanged: true, Current: "a"}) {
		t.Errorf("%+v", m.Result())
	}
	m, _ = syncModel(t, "b", rowsWith(func(r []Row) []Row { return slices.Delete(r, 1, 2) }))
	m, _ = update(t, m, syncReadMsg{})
	if m = press(m, "q"); m.Result() != (Result{CurrentChanged: true}) {
		t.Errorf("%+v", m.Result())
	}
}

// A check that began before the change says nothing about the cluster that has the name now.
func TestSyncChecks(t *testing.T) {
	res := rowsWith(func(r []Row) []Row {
		r[0].Name, r[1].Name = "b", "a" // swapped
		r[0].State, r[1].State = "", ""
		r[3].Color = "red" // nothing that matters for a check
		return append(r, Row{Name: "new", ID: "l/9", Type: "openshift", Stale: true})
	})
	m, _ := syncModel(t, "", res)
	old := []resultMsg{{name: "a", state: "expired", detail: "old a"}, {name: "b", state: "valid", detail: "old b"}}
	m, cmd := update(t, m, syncReadMsg{})
	for _, msg := range old {
		m, _ = update(t, m, msg)
	}
	if m.rows[0].State != "" || m.rows[1].State != "" || m.busy["a"] != busyCheck || m.busy["b"] != busyCheck {
		t.Fatalf("an old result counts: %+v %v", m.rows, m.busy)
	}
	got := checksOf(cmd)
	var checked []string
	for _, msg := range got {
		checked = append(checked, msg.name)
		m, _ = update(t, m, msg)
	}
	slices.Sort(checked)
	if strings.Join(checked, " ") != "a b new" || m.rows[0].Detail != "checked b" || len(m.busy) != 0 {
		t.Errorf("checked %v, %+v, busy %v", checked, m.rows, m.busy)
	}
	if m.rows[3].State != "valid" || m.rows[3].Color != "red" || m.rows[2].State != "reachable" {
		t.Errorf("unchanged rows: %+v", m.rows)
	}

	// A check of an unchanged row goes on, one of a removed row is forgotten.
	m, _ = syncModel(t, "", rowsWith(func(r []Row) []Row { return r[1:] }))
	m, _ = update(t, m, syncReadMsg{})
	if m.busy["b"] != busyCheck || m.busy["a"] != "" {
		t.Errorf("busy %v", m.busy)
	}
	m, _ = update(t, m, resultMsg{name: "a", state: "valid"})
	if m, _ = update(t, m, resultMsg{name: "b", state: "valid", detail: "u"}); m.rows[1].Detail != "u" || m.rows[0].State != "" || len(m.busy) != 0 {
		t.Errorf("%+v %v", m.rows, m.busy)
	}
}

// Nothing changes while something that belongs to a cluster is open.
func TestSyncWaits(t *testing.T) {
	res := rowsWith(func(r []Row) []Row { r[1].Name = "bb"; return r[1:] })
	untrusted := func(m Model) Model { m.rows[2].State = "untrusted"; return m }
	for name, tt := range map[string]struct {
		open  func(t *testing.T, m Model) Model
		close func(t *testing.T, m Model) Model
	}{
		"dialog": {
			func(t *testing.T, m Model) Model { return press(m, "e", "down", "down", "c") },
			func(t *testing.T, m Model) Model { m, _ = update(t, m, tea.KeyPressMsg{Code: tea.KeyEscape}); return m },
		},
		"editor": {
			func(t *testing.T, m Model) Model { return press(m, "e", "down", "down", "e") },
			func(t *testing.T, m Model) Model {
				m, _ = update(t, m, termDoneMsg{done: func(m Model) Model { return m }})
				return m
			},
		},
		"login": {
			func(t *testing.T, m Model) Model {
				m, _ = update(t, m, resultMsg{name: "b", state: "expired"})
				m, _ = update(t, m, keyPress("r"))
				return m
			},
			func(t *testing.T, m Model) Model { m, _ = update(t, m, resultMsg{name: "b", state: "valid"}); return m },
		},
		"certificate": {
			func(t *testing.T, m Model) Model { return press(untrusted(m), "down", "down", "enter") },
			func(t *testing.T, m Model) Model {
				m, _ = update(t, m, certMsg{name: "mine", prompt: CertPrompt{Actions: []string{CertTrust}}})
				if m.dialog == nil {
					t.Fatal("no dialog")
				}
				m, _ = update(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
				return m
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, applied := syncModel(t, "", res)
			m, _ = update(t, tt.open(t, m), syncReadMsg{})
			m, _ = update(t, m, tickMsg{})
			if *applied != 0 || names(m) != "a b mine c" {
				t.Fatalf("applied while it is open: %s", names(m))
			}
			if m = tt.close(t, m); *applied != 1 || names(m) != "-a bb mine c" {
				t.Errorf("not applied afterwards: %d %s", *applied, names(m))
			}
			if _, _ = update(t, m, tickMsg{}); *applied != 1 {
				t.Error("applied twice")
			}
		})
	}
}

func TestSyncManage(t *testing.T) {
	m, _ := syncModel(t, "", rowsWith(func(r []Row) []Row { return r[1:] }))
	m, _ = update(t, press(m, "e"), syncReadMsg{})
	for _, k := range []string{"t", "c", "d", "e", "s", "enter"} {
		if m = press(m, k); m.dialog != nil || !strings.Contains(m.flash, "a was removed") {
			t.Errorf("%s: %q", k, m.flash)
		}
	}
	if m = press(m, "down", "c"); m.dialog == nil || !strings.Contains(m.dialog.title, "Colour of b") {
		t.Error("the next one cannot be changed")
	}
}

func TestSyncShown(t *testing.T) {
	res := rowsWith(func(r []Row) []Row { return r[1:] })
	res.Notes = []string{"! Example team: not synced: no answer"}
	m, _ := syncModel(t, "", res)
	m, _ = update(t, m, tea.WindowSizeMsg{Width: 90, Height: 12})
	line := func(m Model, text string) int {
		return slices.IndexFunc(strings.Split(ansi.Strip(m.Render()), "\n"), func(l string) bool { return strings.Contains(l, text) })
	}
	if !strings.Contains(strip(m), "syncing") || m.Init() == nil {
		t.Errorf("not shown:\n%s", strip(m))
	}
	was := line(m, "] b ")
	for _, r := range []string{"a", "b"} {
		m, _ = update(t, m, resultMsg{name: r, state: "valid"})
	}
	if m, _ = update(t, m, tickMsg{}); !m.spinning {
		t.Error("the icon stands still while the lists are read")
	}
	m, _ = update(t, m, syncReadMsg{})
	out := strip(m)
	if strings.Contains(out, "syncing") || !strings.Contains(out, "! Example team: not synced") || !strings.Contains(out, "removed") || line(m, "] b ") != was {
		t.Errorf("%s", out)
	}
	if m = press(m, "down"); !strings.Contains(strip(m), "! Example team") {
		t.Error("the note is gone after a key")
	}
	if n := strings.Count(strip(m), "\n") + 1; n > 11 {
		t.Errorf("%d lines on a terminal of 12", n)
	}
	// Without lists: no icon, and nothing runs when idle.
	m = New(nil, "", keymap.Map{}, &Ops{})
	if m.syncing || m.spinning || strings.Contains(m.Render(), "syncing") {
		t.Error("syncs without lists")
	}
}
