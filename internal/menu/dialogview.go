// SPDX-License-Identifier: GPL-3.0-or-later

package menu

import (
	"fmt"
)

// renderDialog draws the open dialog in the menu box.
func (m Model) renderDialog() string {
	d := m.dialog
	var lines []string
	for _, l := range d.body {
		lines = append(lines, "  "+l)
	}
	if len(d.body) > 0 {
		lines = append(lines, "")
	}
	if d.input {
		lines = append(lines, "  > "+d.value+"▏")
	}
	var foot []string
	if d.hint != "" {
		foot = append(foot, "  "+dim.Render(d.hint))
	}
	if d.err != "" {
		foot = append(foot, "  "+errS.Render(d.err))
	}
	foot = append(foot, "  "+dim.Render(d.keys+"↵ confirm · Esc cancel"))
	label := ""
	if !d.input {
		// Options scroll on low terminals: two border lines, the body, the footer, one
		// line free.
		n := len(d.options)
		if m.height > 0 {
			n = max(min(n, m.height-2-len(lines)-len(foot)-1), 1)
		}
		start := max(min(d.cursor-n/2, len(d.options)-n), 0)
		for i := start; i < start+n; i++ {
			o := d.options[i]
			lines = append(lines, withGutter(i == d.cursor, []seg{{style: plain, text: " " + d.tick(i)}, {o.style, o.label, o.style.GetBold()}}))
		}
		if n < len(d.options) {
			label = fmt.Sprintf("%d–%d of %d", start+1, start+n, len(d.options))
		}
	}
	lines = append(lines, foot...)
	title := d.title
	if d.warn {
		title = errS.Render(title)
	}
	return m.box(title, lines, label)
}

// tick is the box before option i of a list to tick.
func (d *dialog) tick(i int) string {
	switch {
	case d.picked == nil:
		return ""
	case d.picked[i]:
		return "[x] "
	}
	return "[ ] "
}
