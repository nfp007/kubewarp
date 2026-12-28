package keymap

import (
	"strings"
	"testing"
)

func TestDefaults(t *testing.T) {
	m, errs := Build(MenuSwitch, nil)
	if len(errs) != 0 {
		t.Fatalf("defaults conflict: %v", errs)
	}
	for key, want := range map[string]string{"enter": Switch, "esc": Quit, "/": Search, "3": Jump(3), "x": ""} {
		if got := m.Action(key); got != want {
			t.Errorf("Action(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestOverride(t *testing.T) {
	m, errs := Build(MenuSwitch, map[string][]string{Quit: {"x"}, Switch: {"enter", "l"}})
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if m.Action("esc") != "" || m.Action("x") != Quit || m.Action("l") != Switch || m.First(Quit) != "x" {
		t.Errorf("override not applied")
	}
}

func TestUnbind(t *testing.T) {
	m, _ := Build(MenuSwitch, map[string][]string{None: {}})
	if m.Action("n") != "" || m.First(None) != "" {
		t.Error("none should be unbound")
	}
}

func TestErrors(t *testing.T) {
	_, errs := Build(MenuSwitch, map[string][]string{"fly": {"f"}, Quit: {"enter"}})
	joined := ""
	for _, e := range errs {
		joined += e.Error() + "\n"
	}
	if !strings.Contains(joined, `unknown action "fly"`) || !strings.Contains(joined, `key "enter" bound to both`) {
		t.Errorf("errors = %s", joined)
	}
	if _, errs := Build("nope", nil); len(errs) != 1 {
		t.Error("unknown menu not reported")
	}
}

func TestCtrlCAlwaysQuits(t *testing.T) {
	for _, keys := range [][]string{{"esc", "q"}, {}} {
		m, errs := Build(MenuSwitch, map[string][]string{Quit: keys})
		if len(errs) != 0 || m.Action("ctrl+c") != Quit {
			t.Errorf("%v: %q %v", keys, m.Action("ctrl+c"), errs)
		}
	}
	if m, _ := Build(MenuSwitch, map[string][]string{Quit: {"q"}, None: {"ctrl+c"}}); m.Action("ctrl+c") != None {
		t.Error("an own binding of ctrl+c is ignored")
	}
}
