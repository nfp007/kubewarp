// SPDX-License-Identifier: GPL-3.0-or-later

package menu

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nfp007/kubewarp/internal/keymap"
)

const barStyle = "\x1b[1;38;5;16;48;5;214m"

// reloginModel has n expired OpenShift clusters, one expired cluster kubewarp cannot log in
// to, one valid and one removed.
func reloginModel(t *testing.T, n, width int, manage bool, over map[string][]string) Model {
	t.Helper()
	known := func(menu string) map[string][]string {
		out := maps.Clone(over)
		maps.DeleteFunc(out, func(a string, _ []string) bool { _, ok := keymap.Defaults[menu][a]; return !ok })
		return out
	}
	keys, errs := keymap.Build(keymap.MenuSwitch, known(keymap.MenuSwitch))
	mkeys, errs2 := keymap.Build(keymap.MenuManage, known(keymap.MenuManage))
	if len(errs)+len(errs2) > 0 {
		t.Fatal(errs, errs2)
	}
	rows := []Row{
		{Name: "ok", Type: "openshift", State: "valid"},
		{Name: "token", Type: "kubernetes", State: "expired"},
		{Name: "gone", Type: "openshift", Gone: true},
	}
	for i := range n {
		rows = append(rows, Row{Name: fmt.Sprintf("c%02d", i), Type: "openshift", State: "expired"})
	}
	ops := &Ops{Ctx: context.Background(), Login: func(context.Context, string) (string, string, bool) { return "valid", "", false }}
	m := New(rows, "ok", keys, ops).WithManager((&fakeStore{rows: rows}).manager(), mkeys, "manage")
	if manage {
		m = m.enterManage()
	}
	return send(m, tea.WindowSizeMsg{Width: width, Height: 60})
}

func send(m Model, msg tea.Msg) Model {
	next, _ := m.Update(msg)
	return next.(Model)
}

func legendText(m Model) string {
	return strings.Join(legendLines(m.legend(), m.legendWidth()), "\n")
}

// The cell says how many clusters the key logs in to, then how many logins still run.
func TestReloginStates(t *testing.T) {
	for _, tt := range []struct {
		manage bool
		key    string
	}{{false, "r"}, {true, "l"}} {
		m := reloginModel(t, 3, 100, tt.manage, nil)
		want := func(when, text string, bar bool) {
			t.Helper()
			out := legendText(m)
			if !strings.Contains(ansi.Strip(out), text) || strings.Contains(out, barStyle) != bar {
				t.Errorf("%s %s: want %q (bar %v):\n%q", tt.key, when, text, bar, out)
			}
			if bar && !strings.Contains(out, barStyle+" "+text+" ") {
				t.Errorf("%s %s: bar is not padded: %q", tt.key, when, out)
			}
		}
		want("expired", "["+tt.key+"] Re-login 3 expired", true)
		if n := len(m.Handle(tt.key).pending); n != 3 {
			t.Errorf("the key logs in to %d", n)
		}
		m = send(m, keyPress(tt.key))
		want("running", "⠋ Logging in 3…", true)
		m = send(m, tickMsg{})
		want("turning", "⠙ Logging in 3…", true)
		m = send(m, resultMsg{name: "c00", state: "valid"})
		m = send(m, resultMsg{name: "c01"}) // failed: still expired
		want("one left", "⠙ Logging in 1…", true)
		m = send(m, resultMsg{name: "c02", state: "valid"})
		want("one failed", "["+tt.key+"] Re-login 1 expired", true)
		m = send(m, keyPress(tt.key))
		m = send(m, resultMsg{name: "c01", state: "valid"})
		want("done", "["+tt.key+"] Re-login expired", false)
		if out := legendText(m); !strings.Contains(out, dim.Render("["+tt.key+"] Re-login expired")) {
			t.Errorf("%s: not dimmed: %q", tt.key, out)
		}
	}
}

// A search does not change what the key does, so it does not change the number.
func TestReloginCountIgnoresSearch(t *testing.T) {
	m := press(reloginModel(t, 3, 100, false, nil), "/", "c", "0", "1", "enter")
	if out := ansi.Strip(legendText(m)); !strings.Contains(out, "Re-login 3 expired") || len(m.Handle("r").pending) != 3 {
		t.Errorf("%d logins:\n%s", len(m.Handle("r").pending), out)
	}
}

// No state of the cell moves another key, adds a line or makes a line too wide.
func TestReloginMovesNothing(t *testing.T) {
	overrides := []map[string][]string{
		nil,
		{keymap.Relogin: {"ctrl+r"}},
		{keymap.Quit: {}, keymap.Back: {}, keymap.Search: {}}, // the cell is the last one
		{keymap.Relogin: {}},
	}
	for i, over := range overrides {
		for _, manage := range []bool{false, true} {
			for width := 24; width <= 220; width++ {
				idle := reloginModel(t, 12, width, manage, over)
				full := idle
				for n := range 12 {
					idle = idle.Apply(fmt.Sprintf("c%02d", n), "valid", "")
				}
				one := idle.Apply("c00", "expired", "")
				key := "r"
				if manage {
					key = "l"
				}
				if i == 1 {
					key = "ctrl+r"
				}
				running := full.Handle(key)
				running, _ = running.drain()
				base := others(idle)
				for name, m := range map[string]Model{"12 expired": full, "1 expired": one, "running": running} {
					if got := others(m); got != base {
						t.Fatalf("override %d manage %v width %d, %s:\n%s\nidle:\n%s", i, manage, width, name, got, base)
					}
				}
				cellW := 0
				for _, m := range []Model{idle, full, running} {
					for _, c := range m.legend() {
						cellW = max(cellW, c.reserved()+3)
					}
				}
				for _, m := range []Model{idle, full, running} {
					for l := range strings.SplitSeq(legendText(m), "\n") {
						if w := ansi.StringWidth(l); w > max(m.legendWidth(), cellW) {
							t.Fatalf("override %d manage %v width %d: line of %d in %d:\n%s", i, manage, width, w, m.legendWidth(), l)
						}
					}
				}
			}
		}
	}
}

// others is the legend with the cell of the re-login key blanked: line and column of every
// other key.
func others(m Model) string {
	var b strings.Builder
	for i, l := range strings.Split(ansi.Strip(legendText(m)), "\n") {
		for _, c := range m.legend() {
			if strings.Contains(c.label, "expired") || strings.Contains(c.label, "Logging in") {
				continue
			}
			if before, _, ok := strings.Cut(l, "["+c.key+"] "+c.label); ok {
				fmt.Fprintf(&b, "%d:%d %s\n", i, ansi.StringWidth(before), c.label)
			}
		}
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}
