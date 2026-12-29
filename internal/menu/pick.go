// SPDX-License-Identifier: GPL-3.0-or-later

package menu

import (
	"errors"
	"fmt"
	"slices"

	"github.com/charmbracelet/x/ansi"
)

// Item is a line of the list that Pick shows.
type Item struct {
	Name   string // can be edited
	Color  string
	Text   string // shown after the name
	Picked bool
	Fixed  bool // cannot be picked; Text says why
	Keep   bool // the name cannot be edited
}

// Pick is a menu with nothing but a list to tick. check says why items cannot be
// accepted together with their names; done gets them on Enter. The menu ends with the list.
func Pick(title string, body []string, items []Item, check, done func([]Item) error) Model {
	m := Model{exitAfter: true}
	return m.pick(title, body, slices.Clone(items), 0, check, done)
}

func (m Model) pick(title string, body []string, items []Item, cursor int, check, done func([]Item) error) Model {
	w := 0
	for _, it := range items {
		w = max(w, ansi.StringWidth(it.Name))
	}
	var opts []option
	picked := make([]bool, len(items))
	n := 0
	for i, it := range items {
		style := ColorStyle(it.Color)
		if it.Fixed {
			style = dim
		}
		opts = append(opts, option{style: style, label: pad(it.Name, w) + "  " + it.Text})
		if picked[i] = it.Picked; it.Picked {
			n++
		}
	}
	again := func(m Model, items []Item, cursor int) Model {
		return m.pick(title, body, items, cursor, check, done)
	}
	m = m.open(dialog{
		title: title, body: body, options: opts, picked: picked, cursor: cursor,
		hint: fmt.Sprintf("%d of %d picked", n, len(items)),
		keys: "Space tick · a all/none · e edit name · ",
		apply: func(m Model, _ string) (Model, error) {
			if n == 0 {
				return m, errors.New("nothing is picked (Space ticks a line)")
			}
			if err := check(items); err != nil {
				return m, err
			}
			return m, done(items)
		},
	})
	m.dialog.extra = func(m Model, key string) (Model, bool) {
		cur, next := m.dialog.cursor, slices.Clone(items)
		switch key {
		case "space", "x":
			if next[cur].Fixed {
				m.dialog.err = "this one cannot be picked"
				return m, true
			}
			next[cur].Picked = !next[cur].Picked
		case "a":
			all := !slices.ContainsFunc(next, func(it Item) bool { return !it.Fixed && !it.Picked })
			for i := range next {
				next[i].Picked = !next[i].Fixed && !all
			}
		case "e":
			if next[cur].Fixed || next[cur].Keep {
				m.dialog.err = "this name cannot be edited"
				return m, true
			}
			return m.open(dialog{
				title: "New name for " + next[cur].Name, input: true, value: next[cur].Name, back: m.dialog,
				apply: func(m Model, v string) (Model, error) {
					next[cur].Name, next[cur].Picked = v, true
					if err := check(next[cur : cur+1]); err != nil {
						return m, err
					}
					return again(m, next, cur), nil
				},
			}), true
		default:
			return m, false
		}
		return again(m, next, cur), true
	}
	return m
}
