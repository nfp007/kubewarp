// SPDX-License-Identifier: GPL-3.0-or-later

package menu

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/keymap"
)

// withPane puts the detail pane below the list (narrow terminals).
func (m Model) withPane(list []string) []string {
	if !m.paneBelow() {
		return list
	}
	sep := "  " + border.Render(strings.Repeat("─", max(m.innerWidth()-4, 4)))
	return append(append(list, sep), m.paneLines()...)
}

// besideBox puts the detail pane, in a box of its own, to the right of the left column
// (legend, column header, list), as the predecessor's fzf preview window.
func (m Model) besideBox(left []string) []string {
	pane := m.paneLines()
	lw, rw := 0, 0
	if inner := m.innerWidth(); inner > 0 {
		lw = m.leftWidth()
		rw = inner - lw
	} else {
		for _, l := range left {
			lw = max(lw, ansi.StringWidth(l)+1)
		}
		for _, l := range pane {
			rw = max(rw, ansi.StringWidth(l)+4)
		}
	}
	n := max(len(left), len(pane)+2)
	if m.height > 0 {
		n = min(n, max(m.height-3, len(left)))
	}
	bw := max(rw-1, 4) // detail box width; one column gap to the outer border
	cw := bw - 4       // content width inside the detail box
	right := make([]string, n)
	right[0] = border.Render("╭"+strings.Repeat("─", bw-2)+"╮") + " "
	right[n-1] = border.Render("╰"+strings.Repeat("─", bw-2)+"╯") + " "
	for i := 1; i < n-1; i++ {
		c := ""
		if i-1 < len(pane) {
			c = ansi.Truncate(pane[i-1], cw, "··")
		}
		right[i] = border.Render("│") + " " + pad(c, cw) + " " + border.Render("│") + " "
	}
	out := make([]string, n)
	for i := range n {
		l := ""
		if i < len(left) {
			l = ansi.Truncate(left[i], lw, "··")
		}
		out[i] = pad(l, lw) + right[i]
	}
	return out
}

// paneLines is the detail pane of the entry under the cursor. It reads files and the
// status cache only, never the network.
func (m Model) paneLines() []string {
	e, ok := m.at()
	if !ok || m.mgr == nil {
		return nil
	}
	r := m.rows[e.row]
	if r.Gone {
		return []string{errS.Render(errGone(r.Name).Error())}
	}
	d, err := m.mgr.Details(r.Name)
	if err != nil {
		return []string{errS.Render(err.Error())}
	}
	field := func(k, v string) string { return pad(k+":", 9) + v }
	out := []string{ColorStyle(d.Color).Render(r.Name)}
	file := d.File
	if d.LinkTarget != "" {
		file += " -> " + d.LinkTarget
	}
	out = append(out, field("file", file))
	if d.Dangling {
		edit, del := keyLabel(m.mkeys.First(keymap.Edit)), keyLabel(m.mkeys.First(keymap.Delete))
		return append(out, errS.Render("link target missing"), "", fmt.Sprintf("[%s] relink   [%s] delete", edit, del))
	}
	status := StateStyle(d.State).Render(stateOr(d.State))
	if d.StateDetail != "" {
		status += " (" + d.StateDetail + ")"
	}
	if !d.Checked.IsZero() {
		status += "  " + dim.Render("checked "+ago(d.Checked)+" ago")
	}
	out = append(out,
		field("status", status),
		field("type", TypeText(typeLabel(d.Type), d.Login)),
		field("server", orDash(d.Server)),
		field("color", d.Color),
		field("user", orDash(d.User)),
		field("context", fmt.Sprintf("%s (%d total)", orDash(d.Context), d.Contexts)),
	)
	if d.Program != "" {
		out = append(out, field("runs", clean.Short(d.Program, 160)))
	}
	if d.MCP != nil {
		mcp := strings.Join(d.MCP, " ")
		if mcp == "" {
			mcp = "none"
		}
		out = append(out, field("in MCP", mcp))
	}
	out = append(out, field("order", strconv.Itoa(d.Order)))
	if d.Problem != "" {
		out = append(out, "", errS.Render("kubeconfig: ")+d.Problem)
	}
	return out
}

func stateOr(s string) string {
	if s == "" {
		return "not checked"
	}
	return s
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// ago formats the time since t: 42s, 5m, 3h, 2d.
func ago(t time.Time) string {
	d := timeSince(t)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// timeSince is replaceable in tests.
var timeSince = time.Since
