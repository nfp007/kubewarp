package menu

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/nfp007/kubewarp/internal/keymap"
)

// legend cell: key and label.
type cell struct{ key, label string }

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
	return cell{keyLabel(main), label}, true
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
			cells = append(cells, cell{keyLabel(k), label})
		}
	}
	canLogin := m.ops != nil && m.ops.Login != nil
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
		if canLogin {
			add(k, keymap.Relogin, "Re-login expired")
		}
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
		cells = append(cells, cell{"1-9", "Switch to number"})
	}
	add(k, keymap.Switch, "Switch")
	add(k, keymap.None, "None (no cluster)")
	if m.mgr != nil {
		add(k, keymap.Manage, "Manage / create")
	}
	if canLogin {
		add(k, keymap.Relogin, "Re-login expired")
	}
	add(k, keymap.Search, "Search")
	if c, ok := leaveCell(k.Keys(keymap.Quit), "Quit"); ok {
		cells = append(cells, c)
	}
	return cells
}

// legendLines lays the cells out in as few lines as fit width (0 = one line), spread
// evenly over the lines, with aligned columns.
func legendLines(cells []cell, width int) []string {
	cellText := func(c cell) string { return "[" + c.key + "] " + c.label }
	render := func(c cell, w int) string {
		return dim.Render("[") + yellow.Render(c.key) + dim.Render("]") + " " + pad(c.label, w-ansi.StringWidth(c.key)-3)
	}
	if len(cells) == 0 {
		return nil
	}
	widths := func(cols int) []int {
		w := make([]int, cols)
		for i, c := range cells {
			w[i%cols] = max(w[i%cols], ansi.StringWidth(cellText(c)))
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
		b.WriteString("  ")
		for j, c := range cells[start:min(start+cols, len(cells))] {
			if j > 0 {
				b.WriteString("   ")
			}
			b.WriteString(render(c, w[j]))
		}
		out = append(out, strings.TrimRight(b.String(), " "))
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
