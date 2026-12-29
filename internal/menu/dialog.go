// SPDX-License-Identifier: GPL-3.0-or-later

package menu

import (
	"errors"
	"slices"
	"unicode/utf8"

	"charm.land/lipgloss/v2"

	"github.com/nfp007/kubewarp/internal/config"
)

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
	// picked, if not nil, makes the picker a list to tick: one value per option.
	picked []bool
	keys   string // more keys, shown in the footer
	extra  func(m Model, key string) (Model, bool)
	back   *dialog // Esc returns there instead of cancelling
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
		if d.back != nil && key == "esc" {
			m.dialog = d.back
			return m
		}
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
	if d.extra != nil {
		m.dialog = &d
		if nm, ok := d.extra(m, key); ok {
			return nm
		}
	}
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
