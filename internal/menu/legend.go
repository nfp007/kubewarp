// SPDX-License-Identifier: GPL-3.0-or-later

package menu

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/nfp007/kubewarp/internal/keymap"
)

// legend cell: key and label.
type cell struct {
	key, label string
	bar        string // shown instead, highlighted, with a space on both sides
	dimmed     bool   // the key has nothing to do now
	width      int    // least width, so that no state of the cell moves the others
}

func (c cell) text() string {
	if c.bar != "" {
		return c.bar
	}
	return "[" + c.key + "] " + c.label
}

// reserved is the width of the cell without the space around a bar.
func (c cell) reserved() int { return max(c.width, ansi.StringWidth(c.text())) }

func (c cell) render() string {
	switch {
	case c.bar != "":
		return barS.Render(" " + c.bar + " ")
	case c.dimmed:
		return dim.Render(c.text())
	}
	return dim.Render("[") + yellow.Render(c.key) + dim.Render("]") + " " + c.label
}

// reloginCell is the cell of the key that logs in to all expired clusters: how many it
// would log in to, or how many of these logins still run.
func (m Model) reloginCell(key string) cell {
	count := func(n int) string { return fmt.Sprintf("[%s] Re-login %d expired", key, n) }
	c := cell{key: key, label: "Re-login expired", width: ansi.StringWidth(count(max(len(m.rows), 10)))}
	running := 0
	for _, b := range m.busy {
		if b == busyLogin {
			running++
		}
	}
	if n := len(m.expired()); running > 0 {
		c.bar = fmt.Sprintf("%s Logging in %d…", m.spinner(), running)
	} else if n > 0 {
		c.bar = count(n)
	} else {
		c.dimmed = true
	}
	return c
}

func keyLabel(k string) string {
	switch k {
	case "enter":
		return "↵"
	case "esc":
		return "Esc"
	case "space":
		return "Space"
	case "up":
		return "↑"
	case "down":
		return "↓"
	case "tab":
		return "Tab"
	}
	if rest, ok := strings.CutPrefix(k, "ctrl+"); ok {
		return "Ctrl-" + strings.ToUpper(rest)
	}
	return k
}

// leaveCell is the legend cell of a quit/back action: a plain key first, Esc in
// brackets ([q] Quit (Esc)).
func leaveCell(keys []string, label string) (cell, bool) {
	if len(keys) == 0 {
		return cell{}, false
	}
	main := keys[0]
	for _, k := range keys {
		if k != "esc" && !strings.HasPrefix(k, "ctrl+") {
			main = k
			break
		}
	}
	if main != "esc" && slices.Contains(keys, "esc") {
		label += " (Esc)"
	}
	return cell{key: keyLabel(main), label: label}, true
}

// newLabel is the legend label of the New key; it counts the kubeconfig files that are
// not in the list yet.
func (m Model) newLabel() string {
	if m.unlisted > 0 {
		return fmt.Sprintf("New (%d not added)", m.unlisted)
	}
	return "New"
}

// legend returns the key legend of the current screen, generated from the key map.
func (m Model) legend() []cell {
	var cells []cell
	add := func(keys keymap.Map, action, label string) {
		if k := keys.First(action); k != "" {
			cells = append(cells, cell{key: keyLabel(k), label: label})
		}
	}
	relogin := func(keys keymap.Map) {
		if k := keys.First(keymap.Relogin); k != "" && m.ops != nil && m.ops.Login != nil {
			cells = append(cells, m.reloginCell(keyLabel(k)))
		}
	}
	if m.screen == screenManage {
		k := m.mkeys
		add(k, keymap.Test, "Test / login")
		add(k, keymap.Type, "Type")
		add(k, keymap.Color, "Color")
		add(k, keymap.Server, "Server URL")
		add(k, keymap.Rename, "Rename")
		add(k, keymap.Edit, "Edit raw")
		add(k, keymap.Delete, "Delete")
		add(k, keymap.Clone, "Clone")
		add(k, keymap.New, m.newLabel())
		add(k, keymap.MoveUp, "Move up")
		add(k, keymap.MoveDown, "Move down")
		relogin(k)
		add(k, keymap.Search, "Search")
		label := "Back"
		if m.manageOnly {
			label = "Quit"
		}
		if c, ok := leaveCell(k.Keys(keymap.Back), label); ok {
			cells = append(cells, c)
		}
		return cells
	}
	k := m.keys
	if k.First(keymap.Jump(1)) == "1" && k.First(keymap.Jump(9)) == "9" {
		cells = append(cells, cell{key: "1-9", label: "Switch to number"})
	}
	add(k, keymap.Switch, "Switch")
	add(k, keymap.None, "None (no cluster)")
	if m.mgr != nil {
		add(k, keymap.Manage, "Manage / create")
	}
	relogin(k)
	add(k, keymap.Search, "Search")
	if c, ok := leaveCell(k.Keys(keymap.Quit), "Quit"); ok {
		cells = append(cells, c)
	}
	return cells
}

// legendLines lays the cells out in as few lines as fit width (0 = one line), spread
// evenly over the lines, with aligned columns.
func legendLines(cells []cell, width int) []string {
	if len(cells) == 0 {
		return nil
	}
	widths := func(cols int) []int {
		w := make([]int, cols)
		for i, c := range cells {
			n := c.reserved()
			if c.width > 0 && i%cols == cols-1 {
				n++ // the space after a bar, which is between two columns otherwise
			}
			w[i%cols] = max(w[i%cols], n)
		}
		return w
	}
	cols := len(cells)
	for lines := 1; lines <= len(cells); lines++ {
		cols = (len(cells) + lines - 1) / lines
		total := 2 - 3
		for _, x := range widths(cols) {
			total += x + 3
		}
		if width <= 0 || total <= width {
			break
		}
	}
	w := widths(cols)
	var out []string
	for start := 0; start < len(cells); start += cols {
		var b strings.Builder
		at, col := 0, 2 // the end of the line so far, where the cell starts
		for j, c := range cells[start:min(start+cols, len(cells))] {
			from := col
			if c.bar != "" {
				from-- // so that its text stays in the column
			}
			text := c.render()
			b.WriteString(strings.Repeat(" ", from-at) + text)
			at, col = from+ansi.StringWidth(text), col+w[j]+3
		}
		out = append(out, b.String())
	}
	return out
}

// legendWidth is the width the legend may use: the left column on the manage screen
// with the detail box beside it, else the whole box.
func (m Model) legendWidth() int {
	if m.screen == screenManage && m.paneSide() && m.innerWidth() > 0 {
		return m.leftWidth() - 1
	}
	return m.innerWidth()
}
