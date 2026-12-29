// SPDX-License-Identifier: GPL-3.0-or-later

// Package keymap maps keys to named menu actions. Defaults are built in; the config file
// can replace the keys of any action. Key names are Bubble Tea's key strings ("enter",
// "esc", "ctrl+c", "up", "/", "1", …).
package keymap

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
)

// Menus.
const (
	MenuSwitch = "switch"
	MenuManage = "manage"
)

// Actions of the switch menu.
const (
	Up      = "up"
	Down    = "down"
	Switch  = "switch"
	None    = "none"
	Search  = "search"
	Quit    = "quit"
	Relogin = "relogin-expired"
	Manage  = "manage" // switch menu: open the manage screen

	// Manage screen.
	Open     = "open" // Enter: test/login a cluster, run a special row
	Test     = "test"
	Type     = "type"
	Color    = "color"
	Server   = "server"
	Rename   = "rename"
	Edit     = "edit"
	Delete   = "delete"
	Clone    = "clone"
	New      = "new"
	MoveUp   = "move-up"
	MoveDown = "move-down"
	Back     = "back"
)

// Jump returns the action that switches to the n-th cluster (1–9).
func Jump(n int) string { return "jump-" + strconv.Itoa(n) }

// Defaults holds the built-in bindings per menu.
var Defaults = map[string]map[string][]string{
	MenuSwitch: func() map[string][]string {
		m := map[string][]string{
			Up:      {"up", "k", "ctrl+p"},
			Down:    {"down", "j", "ctrl+n"},
			Switch:  {"enter"},
			None:    {"n"},
			Search:  {"/"},
			Quit:    {"esc", "q", "ctrl+c"},
			Relogin: {"r"},
			Manage:  {"e"},
		}
		for i := 1; i <= 9; i++ {
			m[Jump(i)] = []string{strconv.Itoa(i)}
		}
		return m
	}(),
	// As in the predecessor's manage menu: k/j move the highlighted cluster, the arrow
	// keys navigate.
	MenuManage: {
		Up:       {"up", "ctrl+p"},
		Down:     {"down", "ctrl+n"},
		Open:     {"enter"},
		Test:     {"t"},
		Type:     {"y"},
		Color:    {"c"},
		Server:   {"s"},
		Rename:   {"r"},
		Edit:     {"e"},
		Delete:   {"d"},
		Clone:    {"p"},
		New:      {"n"},
		Relogin:  {"l"},
		MoveUp:   {"k", "K"},
		MoveDown: {"j", "J"},
		Search:   {"/"},
		Back:     {"q", "esc"},
		Quit:     {"ctrl+c"},
	},
}

// added are the actions that got default keys after people could bind keys themselves: a
// key that the user has given to another action stays there, without a warning.
var added = map[string][]string{MenuManage: {Clone}} // 0.7.0

// Map is the active binding of one menu.
type Map struct {
	byKey    map[string]string
	byAction map[string][]string
}

// Build merges overrides (action → keys) into the menu's defaults. An override replaces
// the action's default keys; an empty list unbinds the action. Unknown actions and keys
// bound to two actions are reported; the returned Map is usable either way (on a
// conflict the key keeps the first action in sorted action order).
func Build(menu string, overrides map[string][]string) (Map, []error) {
	defaults, ok := Defaults[menu]
	if !ok {
		return Map{}, []error{fmt.Errorf("unknown menu %q", menu)}
	}
	var errs []error
	byAction := map[string][]string{}
	for a, keys := range defaults {
		byAction[a] = slices.Clone(keys)
	}
	for _, a := range sortedKeys(overrides) {
		if _, known := defaults[a]; !known {
			errs = append(errs, fmt.Errorf("keys.%s: unknown action %q", menu, a))
			continue
		}
		byAction[a] = slices.Clone(overrides[a])
	}
	for _, a := range added[menu] {
		if _, own := overrides[a]; own {
			continue
		}
		byAction[a] = slices.DeleteFunc(byAction[a], func(key string) bool {
			for other, keys := range overrides {
				if _, known := defaults[other]; known && slices.Contains(keys, key) {
					return true
				}
			}
			return false
		})
	}
	byKey := map[string]string{}
	for _, a := range sortedKeys(byAction) {
		for _, k := range byAction[a] {
			if prev, dup := byKey[k]; dup {
				errs = append(errs, fmt.Errorf("keys.%s: key %q bound to both %q and %q", menu, k, prev, a))
				continue
			}
			byKey[k] = a
		}
	}
	return Map{byKey: byKey, byAction: byAction}, errs
}

// Action returns the action bound to key, or "". Ctrl-C quits unless it is bound to
// something else, so no configuration leaves a menu without a way out.
func (m Map) Action(key string) string {
	if a := m.byKey[key]; a != "" || key != "ctrl+c" {
		return a
	}
	return Quit
}

// Keys returns the keys bound to action.
func (m Map) Keys(action string) []string { return m.byAction[action] }

// First returns the first key bound to action, or "".
func (m Map) First(action string) string {
	if k := m.byAction[action]; len(k) > 0 {
		return k[0]
	}
	return ""
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
