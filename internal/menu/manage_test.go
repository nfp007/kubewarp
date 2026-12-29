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

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/keymap"
)

// fakeStore is an in-memory cluster list behind a Manager.
type fakeStore struct {
	rows     []Row
	dangling map[string]bool
	created  []NewCluster
	calls    []string
	unlisted []Unlisted
}

func (f *fakeStore) find(name string) int {
	return slices.IndexFunc(f.rows, func(r Row) bool { return r.Name == name })
}

func (f *fakeStore) manager() *Manager {
	return &Manager{
		Rows: func() ([]Row, error) { return slices.Clone(f.rows), nil },
		Details: func(name string) (Details, error) {
			i := f.find(name)
			if i < 0 {
				return Details{}, errors.New("gone")
			}
			r := f.rows[i]
			return Details{
				File: "~/.kube/config." + name, Type: r.Type, Color: r.Color, Server: r.Server,
				State: r.State, Order: i + 1, Of: len(f.rows), Dangling: f.dangling[name],
			}, nil
		},
		CheckName: func(name string) error {
			if name == "" || f.find(name) >= 0 || name == "none" {
				return fmt.Errorf("cannot use %q", name)
			}
			return nil
		},
		SetType: func(n, t string) error {
			f.rows[f.find(n)].Type = t
			f.calls = append(f.calls, "type "+n+" "+t)
			return nil
		},
		SetColor: func(n, c string) error {
			f.rows[f.find(n)].Color = c
			f.calls = append(f.calls, "color "+n+" "+c)
			return nil
		},
		Server: func(n string) string { return f.rows[f.find(n)].Server },
		SetServer: func(n, s string) error {
			f.rows[f.find(n)].Server = s
			f.calls = append(f.calls, "server "+n+" "+s)
			return nil
		},
		Rename: func(o, n string) error {
			f.rows[f.find(o)].Name = n
			f.calls = append(f.calls, "rename "+o+" "+n)
			return nil
		},
		Delete: func(n string) error {
			f.rows = slices.Delete(f.rows, f.find(n), f.find(n)+1)
			f.calls = append(f.calls, "delete "+n)
			return nil
		},
		Clone: func(n, as string, login bool) error {
			r := f.rows[f.find(n)]
			r.Name = as
			f.rows = slices.Insert(f.rows, f.find(n)+1, r)
			f.calls = append(f.calls, fmt.Sprintf("clone %s %s %v", n, as, login))
			return nil
		},
		CloneName: func(n string) string { return n + "-2" },
		Move: func(n string, d int) error {
			i := f.find(n)
			if j := i + d; j >= 0 && j < len(f.rows) {
				f.rows[i], f.rows[j] = f.rows[j], f.rows[i]
			}
			f.calls = append(f.calls, fmt.Sprintf("move %s %+d", n, d))
			return nil
		},
		Dangling: func(n string) bool { return f.dangling[n] },
		Relink: func(n, t string) error {
			f.dangling[n] = false
			f.calls = append(f.calls, "relink "+n+" "+t)
			return nil
		},
		Unlisted: func() []Unlisted { return slices.Clone(f.unlisted) },
		Add: func(n, t, c string) error {
			f.rows = append(f.rows, Row{Name: n, Type: t, Color: c})
			f.unlisted = slices.DeleteFunc(f.unlisted, func(u Unlisted) bool { return u.Name == n })
			f.calls = append(f.calls, "add "+n+" "+t+" "+c)
			return nil
		},
		Test: func(context.Context, string, io.Reader, io.Writer) (string, string) { return "valid", "user1" },
		Edit: func(context.Context, string, io.Reader, io.Writer) error { return nil },
		Create: func(_ context.Context, c NewCluster, _ io.Reader, _ io.Writer) error {
			f.created = append(f.created, c)
			return nil
		},
	}
}

func newManaged(t *testing.T, current string) (Model, *fakeStore) {
	t.Helper()
	keys, _ := keymap.Build(keymap.MenuSwitch, nil)
	mkeys, errs := keymap.Build(keymap.MenuManage, nil)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	f := &fakeStore{
		rows: []Row{
			{Name: "prod", Color: "red", Type: "openshift", State: "valid", Server: "https://api.prod.example.com:6443"},
			{Name: "stage", Color: "yellow", Type: "openshift", State: "expired", Server: "https://api.stage.example.com:6443"},
			{Name: "dev", Color: "green", Type: "kubernetes", Server: "https://127.0.0.1:40000"},
		},
		dangling: map[string]bool{},
	}
	m := New(slices.Clone(f.rows), current, keys, nil).WithManager(f.manager(), mkeys, ManageTitle)
	return m, f
}

func typeText(m Model, s string) Model {
	for _, r := range s {
		m = m.Handle(string(r))
	}
	return m
}

func strip(m Model) string { return ansi.Strip(m.Render()) }

func TestManageScreen(t *testing.T) {
	m, _ := newManaged(t, "stage")
	if !strings.Contains(strip(m), "[e] Manage / create") {
		t.Errorf("switch legend lacks manage:\n%s", strip(m))
	}
	m = m.Handle("e")
	out := strip(m)
	for _, want := range []string{
		" kubewarp — manage ", "[t] Test / login", "[n] New",
		"[k] Move up", "[q] Back (Esc)", "file:    ~/.kube/config.stage", "order:   2", "color:   yellow", "k8s",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("manage lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "[1]") {
		t.Error("manage rows are numbered")
	}
	if strings.Contains(out, "~all clusters~") || strings.Contains(out, "~create new~") {
		t.Error("special rows shown")
	}
	if e, _ := m.at(); m.rows[e.row].Name != "stage" {
		t.Errorf("cursor not on the current cluster: %+v", e)
	}
	// Search; Esc keeps the cursor on the row.
	m = typeText(m.Handle("/"), "de")
	m = m.Handle("esc")
	if m.cursorName() != "dev" {
		t.Errorf("after search: %q", m.cursorName())
	}
	// Back returns to the switch menu on the same cluster.
	m = m.Handle("q")
	if m.screen != screenSwitch || m.cursorName() != "dev" || m.Done() {
		t.Errorf("back: screen %d cursor %q", m.screen, m.cursorName())
	}
}

func TestManageDialogs(t *testing.T) {
	m, f := newManaged(t, "")
	m = m.Handle("e") // the cursor stays on prod

	m = m.Handle("y")
	if m.dialog == nil || !strings.Contains(strip(m), "Type of prod") || !strings.Contains(strip(m), "k8s") {
		t.Fatalf("type dialog:\n%s", strip(m))
	}
	m = m.Handle("down").Handle("enter")
	m = m.Handle("c").Handle("up").Handle("enter")
	m = m.Handle("s").Handle("ctrl+u")
	m = typeText(m, "ftp://x").Handle("enter")
	if !strings.Contains(strip(m), "enter a URL like") {
		t.Errorf("bad URL accepted:\n%s", strip(m))
	}
	m = typeText(m.Handle("ctrl+u"), "https://api.new.example.com:6443x").Handle("enter")
	if !strings.Contains(strip(m), "enter a URL like") {
		t.Errorf("bad port accepted:\n%s", strip(m))
	}
	m = typeText(m.Handle("ctrl+u"), "http://api.new.example.com:6443").Handle("enter")
	if !strings.Contains(strip(m), "enter a URL like") {
		t.Errorf("http accepted:\n%s", strip(m))
	}
	// Another host gets the saved login: asked first, "no" is preselected.
	m = typeText(m.Handle("ctrl+u"), "https://api.other.example.com:6443").Handle("enter")
	if !strings.Contains(strip(m), "Send the login of prod to another server?") || !strings.Contains(strip(m), "https://api.other.example.com:6443") {
		t.Errorf("no question:\n%s", strip(m))
	}
	m = m.Handle("enter").Handle("s").Handle("ctrl+u")
	m = typeText(m, "https://api.new.example.com:6443").Handle("enter").Handle("up").Handle("enter")
	m = m.Handle("j")   // move prod down
	m = m.Handle("esc") // back to switch
	want := []string{
		"type prod kubernetes", "color prod " + config.Colors[len(config.Colors)-1], // up from red wraps
		"server prod https://api.new.example.com:6443", "move prod +1",
	}
	if !slices.Equal(f.calls, want) {
		t.Errorf("calls %v\nwant  %v", f.calls, want)
	}
	if m.cursorName() != "prod" || m.rows[1].Name != "prod" {
		t.Errorf("after move: cursor %q rows %v", m.cursorName(), m.rows)
	}

	// Esc cancels a dialog; nothing is written.
	f.calls = nil
	m = m.Handle("e").Handle("r").Handle("esc")
	if len(f.calls) != 0 || !strings.Contains(strip(m), "cancelled") {
		t.Errorf("cancel: %v\n%s", f.calls, strip(m))
	}
	// Delete needs the name typed.
	m = m.Handle("d")
	m = typeText(m, "nope").Handle("enter")
	if !strings.Contains(strip(m), "name does not match") || len(f.calls) != 0 {
		t.Errorf("delete without confirmation: %v", f.calls)
	}
	m = typeText(m.Handle("ctrl+u"), "prod").Handle("enter")
	if !slices.Equal(f.calls, []string{"delete prod"}) || m.row("prod").Name != "" {
		t.Errorf("delete: %v\n%s", f.calls, strip(m))
	}
}

func TestManageRenameCurrent(t *testing.T) {
	m, _ := newManaged(t, "stage")
	m = m.Handle("e").Handle("r").Handle("ctrl+u")
	m = typeText(m, "test").Handle("enter")
	if m.current != "test" || !m.currentChanged || m.cursorName() != "test" {
		t.Fatalf("current %q changed %v cursor %q", m.current, m.currentChanged, m.cursorName())
	}
	m = m.Handle("q").Handle("q")
	if r := m.Result(); r.Kind != Cancelled || !r.CurrentChanged || r.Current != "test" {
		t.Errorf("result %+v", r)
	}
}

func TestManageBrokenLink(t *testing.T) {
	m, f := newManaged(t, "")
	f.dangling["dev"] = true
	m = m.Handle("e").Handle("down").Handle("down") // prod → dev
	if !strings.Contains(strip(m), "link target missing") {
		t.Errorf("pane:\n%s", strip(m))
	}
	m = m.Handle("t")
	if !strings.Contains(strip(m), "broken link") || len(m.queued) != 0 {
		t.Errorf("t on a broken link:\n%s", strip(m))
	}
	m = m.Handle("e")
	if m.dialog == nil || !strings.Contains(m.dialog.title, "link target") {
		t.Fatal("e does not relink")
	}
	m = typeText(m, "/tmp/x").Handle("enter")
	if !slices.Contains(f.calls, "relink dev /tmp/x") {
		t.Errorf("calls %v", f.calls)
	}
}

func TestManageCreate(t *testing.T) {
	m, f := newManaged(t, "")
	m = m.Handle("e").Handle("n")
	if m.dialog == nil || !strings.Contains(m.dialog.title, "name") {
		t.Fatal("create dialog not opened")
	}
	m = typeText(m, "prod").Handle("enter")
	if !strings.Contains(strip(m), `cannot use "prod"`) {
		t.Errorf("existing name accepted:\n%s", strip(m))
	}
	m = typeText(m.Handle("ctrl+u"), "lab").Handle("enter")
	m = m.Handle("up").Handle("enter") // type: kubernetes preselected, up → openshift
	m = m.Handle("enter")              // colour: default blue
	m = m.Handle("enter")              // URL: the untouched prefill is refused
	if m.dialog == nil || !strings.Contains(strip(m), "full API URL") {
		t.Fatalf("prefill accepted:\n%s", strip(m))
	}
	m = typeText(m, "lab.example.com:6443").Handle("enter")
	if len(m.queued) != 1 {
		t.Fatalf("create not started: dialog %+v", m.dialog)
	}
	// Run the terminal step the way Bubble Tea would.
	run := (&terminalRun{f: func(in io.Reader, out io.Writer) error {
		return m.mgr.Create(context.Background(), NewCluster{Name: "lab", Type: config.TypeOpenShift, Color: "blue", URL: "https://api.lab.example.com:6443"}, in, out)
	}})
	run.SetStdout(io.Discard)
	_ = run.Run()
	if len(f.created) != 1 || f.created[0].Type != config.TypeOpenShift {
		t.Errorf("created %+v", f.created)
	}
}

func TestCreateOnlyEnds(t *testing.T) {
	m, _ := newManaged(t, "")
	m = m.CreateOnly("")
	if m.screen != screenManage || m.dialog == nil {
		t.Fatal("create dialog not open")
	}
	if m = m.Handle("esc"); !m.Done() || m.Result().Kind != Cancelled {
		t.Error("esc does not end kw new")
	}
}

// TestManageLayout checks the manage screen and its dialogs like TestLayout.
func TestManageLayout(t *testing.T) {
	for _, size := range [][2]int{{60, 14}, {90, 24}, {160, 40}, {40, 10}} {
		m, _ := newManaged(t, "stage")
		next, _ := m.Handle("e").Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m = next.(Model)
		views := []Model{m}
		for range 5 {
			next, _ = m.Update(keyPress("down"))
			m = next.(Model)
			views = append(views, m)
		}
		views = append(views, m.Handle("y"), m.Handle("c"), m.Handle("r"), m.Handle("d"), m.Handle("n"))
		for vi, v := range views {
			out := v.Render()
			lines := strings.Split(out, "\n")
			if len(lines) > size[1]-1 {
				t.Errorf("%v view %d: %d lines\n%s", size, vi, len(lines), ansi.Strip(out))
			}
			for i, l := range lines {
				if w := ansi.StringWidth(l); w != size[0] {
					t.Fatalf("%v view %d line %d: width %d\n%s", size, vi, i, w, ansi.Strip(out))
				}
			}
		}
	}
}

func TestManageBusyRow(t *testing.T) {
	m, f := newManaged(t, "")
	m.busy = map[string]string{"prod": busyLogin}
	m = m.Handle("e")
	for _, k := range []string{"r", "d"} {
		m2 := m.Handle(k)
		if m2.dialog != nil || !strings.Contains(strip(m2), "being checked or logged in") {
			t.Errorf("%s on a busy row:\n%s", k, strip(m2))
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("calls %v", f.calls)
	}
}

func TestManageEmpty(t *testing.T) {
	m, _ := newManaged(t, "")
	m = m.Handle("e")
	m.rows = nil
	if !strings.Contains(strip(m), "no clusters: [n] New") {
		t.Errorf("empty list:\n%s", strip(m))
	}
	if m = m.Handle("n"); m.dialog == nil {
		t.Error("n on an empty list opened no dialog")
	}
}

func withUnlisted(f *fakeStore) {
	f.unlisted = []Unlisted{
		{Name: "test123", Type: config.TypeKubernetes, Color: "blue", Server: "https://k.example.com:6443"},
		{Name: "broken", Type: config.TypeKubernetes, Color: "blue", Problem: `no server for context ""`},
	}
}

func TestManageAddUnlisted(t *testing.T) {
	m, f := newManaged(t, "")
	withUnlisted(f)
	m = m.Handle("e")
	if !strings.Contains(strip(m), "[n] New (2 not added)") {
		t.Errorf("legend does not count the unlisted files:\n%s", strip(m))
	}
	m = m.Handle("n")
	out := strip(m)
	for _, want := range []string{"New cluster: add or create", "test123", "https://k.example.com:6443", "broken", "no server for context", "create new…"} {
		if !strings.Contains(out, want) {
			t.Errorf("first create dialog lacks %q:\n%s", want, out)
		}
	}
	// A file that cannot be added keeps the dialog open with the reason.
	m = m.Handle("down").Handle("enter")
	if m.dialog == nil || !strings.Contains(strip(m), "broken: no server") {
		t.Fatalf("broken file accepted:\n%s", strip(m))
	}
	// Adding asks only the colour; the file's type is kept.
	m = m.Handle("up").Handle("enter")
	if m.dialog == nil || !strings.Contains(m.dialog.title, "Add test123 (k8s): colour") {
		t.Fatalf("colour dialog not opened:\n%s", strip(m))
	}
	m = m.Handle("down").Handle("enter")
	want := []string{"add test123 kubernetes " + config.Colors[slices.Index(config.Colors, "blue")+1]}
	if !slices.Equal(f.calls, want) {
		t.Errorf("calls %v, want %v", f.calls, want)
	}
	if m.dialog != nil || !strings.Contains(strip(m), "added test123 (k8s)") || !strings.Contains(strip(m), "[n] New (1 not added)") {
		t.Errorf("after add:\n%s", strip(m))
	}
	if m.cursorName() != "test123" {
		t.Errorf("cursor on %q", m.cursorName())
	}

	// "create new…" leads to the name dialog; typing a broken file's name says why.
	m = m.Handle("n")
	m = m.Handle("down").Handle("enter")
	if m.dialog == nil || !strings.Contains(m.dialog.title, "name") {
		t.Fatalf("create new… did not ask the name:\n%s", strip(m))
	}
	m = typeText(m, "broken").Handle("enter")
	if !strings.Contains(strip(m), "broken exists but cannot be added") {
		t.Errorf("broken name:\n%s", strip(m))
	}
}

func TestCreateOnlyUnlisted(t *testing.T) {
	// kw new <name> of an unlisted file: colour, then the menu ends with a message.
	m, f := newManaged(t, "")
	withUnlisted(f)
	m = m.CreateOnly("test123")
	if m.dialog == nil || !strings.Contains(m.dialog.title, "Add test123") {
		t.Fatalf("kw new test123:\n%s", strip(m))
	}
	if m = m.Handle("enter"); !m.Done() || m.Result().Message != "added test123 (k8s)" {
		t.Errorf("done %v result %+v", m.Done(), m.Result())
	}
	if !slices.Equal(f.calls, []string{"add test123 kubernetes blue"}) {
		t.Errorf("calls %v", f.calls)
	}

	// A broken file's name: the name dialog shows why.
	m, f = newManaged(t, "")
	withUnlisted(f)
	if m = m.CreateOnly("broken"); m.dialog == nil || !strings.Contains(m.dialog.err, "broken exists but cannot be added") {
		t.Errorf("kw new broken:\n%s", strip(m))
	}

	// Without unlisted files, kw new asks the name first.
	m, _ = newManaged(t, "")
	if m = m.CreateOnly(""); m.dialog == nil || !strings.Contains(m.dialog.title, "name") {
		t.Errorf("kw new without unlisted files:\n%s", strip(m))
	}
}

func TestClone(t *testing.T) {
	m, store := newManaged(t, "b")
	first := store.rows[0].Name
	m = press(m, "e", "up", "up", "up")
	m = m.focus(first)
	m = press(m, "p")
	if m.dialog == nil || !strings.Contains(strip(m), "Clone "+first+": new name") || m.dialog.value != first+"-2" {
		t.Fatalf("%s", strip(m))
	}
	// A name that is taken stays in the dialog; Esc in the second goes back to the first.
	m = press(m, "ctrl+u", "n", "o", "n", "e", "enter")
	if m.dialog == nil || !m.dialog.input || m.dialog.err == "" {
		t.Fatalf("a reserved name: %s", strip(m))
	}
	m = press(m, "ctrl+u", "x", "y", "enter")
	if m.dialog == nil || m.dialog.input || m.dialog.cursor != 0 || m.dialog.options[0].label != "log in separately" || len(m.dialog.options) != 2 {
		t.Fatalf("login: %s", strip(m))
	}
	if m = press(m, "esc"); m.dialog == nil || m.dialog.value != "xy" {
		t.Fatalf("back: %s", strip(m))
	}
	m = press(m, "enter", "enter")
	if got := store.calls[len(store.calls)-1]; got != "clone "+first+" xy false" || m.dialog != nil || m.cursorName() != "xy" || m.rows[1].Name != "xy" {
		t.Errorf("%s, cursor %s, %+v", got, m.cursorName(), m.dialog)
	}
	press(m, "p", "enter", "down", "enter")
	if got := store.calls[len(store.calls)-1]; got != "clone xy xy-2 true" {
		t.Error(got)
	}
	n := len(store.calls)
	if m = press(m, "p", "esc"); m.dialog != nil || len(store.calls) != n || !strings.Contains(strip(m), "[p] Clone") {
		t.Errorf("esc: %s", strip(m))
	}
	m.busy = map[string]string{"xy": busyLogin}
	if m = press(m, "p"); m.dialog != nil {
		t.Error("cloned during a login")
	}
}
