// SPDX-License-Identifier: GPL-3.0-or-later

package menu

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/keymap"
	"github.com/nfp007/kubewarp/internal/palette"
)

// Layout of the menus (the same as the predecessor's fzf menus):
//
//	╭──────────── kw — switch kube config ─────────────╮
//	│  [1-9] Switch to number   [↵] Switch   [/] Search │  key legend (wraps when narrow)
//	│          CONFIG  STATUS       TYPE       SERVER   │
//	│▌ ▶ [1] prod    valid        openshift  api…:6443 │  gutter, current marker, number
//	│    [2] dev     expired      k8s        127.0.0.1  │
//	│  dev: Unauthorized                                │  why the highlighted row fails
//	╰───────────────────────────────────────────────────╯
//
// The manage screen has no numbers and a detail pane in its own box on the right (below
// the list on narrow terminals). Dialogs replace the box content.

// DefaultTitle is shown in the top border unless WithTitle sets another.
const DefaultTitle = "kubewarp — switch kube config"

// stateWidth fits the longest state and the icon of a running check before it.
const stateWidth = len("unreachable") + 2

// paneMinWidth is the inner width from which the detail pane sits beside the list.
const paneMinWidth = 100

var (
	stateColors = map[string]string{
		"valid": "46", "reachable": "46", "trusted": "46", "expired": "214", "untrusted": "208", "insecure": "196", "unreachable": "196", "broken": "196",
	}
	plain    = lipgloss.NewStyle()
	dim      = lipgloss.NewStyle().Faint(true)
	yellow   = lipgloss.NewStyle().Foreground(lipgloss.Color("226")).Bold(true)
	warn     = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	barS     = lipgloss.NewStyle().Foreground(lipgloss.Color("16")).Background(lipgloss.Color("214")).Bold(true)
	errS     = lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Bold(true)
	okS      = lipgloss.NewStyle().Foreground(lipgloss.Color("46"))
	border   = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	selBG    = lipgloss.Color("236")
	selFG    = lipgloss.Color("254")
	gutter   = lipgloss.NewStyle().Background(lipgloss.Color("235"))
	pointerS = lipgloss.NewStyle().Foreground(lipgloss.Color("161")).Background(lipgloss.Color("235")).Bold(true)
)

// ColorStyle returns the text style for a cluster colour name.
func ColorStyle(name string) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(lipgloss.Color(palette.Code(name))).Bold(true)
}

// StateStyle returns the text style for a status state.
func StateStyle(state string) lipgloss.Style {
	if c, ok := stateColors[state]; ok {
		return lipgloss.NewStyle().Foreground(lipgloss.Color(c)).Bold(true)
	}
	return dim
}

// TypeText is a type with how the cluster is logged in to, if that is known.
func TypeText(typ, login string) string {
	if login == "" {
		return typ
	}
	return typ + " · " + login
}

// typeLabel is the type as shown: kubernetes is shown as k8s.
func typeLabel(t string) string {
	if t == config.TypeKubernetes {
		return "k8s"
	}
	return t
}

// View implements tea.Model. Nothing is left on screen once the menu is done.
func (m Model) View() tea.View {
	if m.done {
		return tea.NewView("")
	}
	return tea.NewView(m.Render())
}

// seg is a piece of a row. On the highlighted row every piece gets the row background,
// and pieces without a colour of their own get the bright foreground.
type seg struct {
	style   lipgloss.Style
	text    string
	colored bool
}

func renderSegs(highlight bool, segs []seg) string {
	var b strings.Builder
	for _, s := range segs {
		st := s.style
		if highlight {
			st = st.Background(selBG)
			if !s.colored {
				st = st.Faint(false).Foreground(selFG)
			}
		}
		b.WriteString(st.Render(s.text))
	}
	return b.String()
}

// withGutter prefixes a row with the gutter column (the pointer when highlighted).
func withGutter(highlight bool, segs []seg) string {
	g := gutter.Render(" ")
	if highlight {
		g = pointerS.Render("▌")
	}
	return g + renderSegs(highlight, segs)
}

func pad(s string, w int) string {
	if n := ansi.StringWidth(s); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

func (m Model) stateText(r Row) string {
	if r.Gone {
		return "removed"
	}
	switch m.busy[r.Name] {
	case busyLogin:
		return "login"
	case busyCheck:
		return r.State // the last known one
	}
	switch {
	case r.State == "" && r.Detail != "":
		return "not checked" // Detail says why
	case r.State == "":
		return "…"
	}
	return r.State
}

// stateSegs is the status column of a row: the turning icon while a check or login runs,
// else its place, then the state.
func (m Model) stateSegs(r Row, colored bool) []seg {
	icon := seg{style: plain, text: " "}
	if m.busy[r.Name] != "" && !r.Gone {
		icon = seg{yellow, m.spinner(), true}
	}
	return []seg{icon, {m.stateStyle(r), " " + pad(m.stateText(r), stateWidth-2), colored}}
}

func (m Model) stateStyle(r Row) lipgloss.Style {
	if r.Gone {
		return dim
	}
	switch m.busy[r.Name] {
	case busyLogin:
		return warn
	case busyCheck:
		return dim
	}
	return StateStyle(r.State)
}

// columns returns the widths of the name and type columns.
func (m Model) columns() (wName, wType int) {
	wName, wType = len("CONFIG"), len("TYPE")
	for _, r := range m.rows {
		wName = max(wName, ansi.StringWidth(r.Name))
		wType = max(wType, ansi.StringWidth(TypeText(typeLabel(r.Type), r.Login)))
	}
	return wName, wType
}

func (m Model) numbered() bool { return m.screen == screenSwitch }

// rowLine renders entry e; vi is its index in the entry list.
func (m Model) rowLine(e entry, vi int) string {
	highlight := vi == m.cursor
	i := e.row
	r := m.rows[i]
	wName, wType := m.columns()
	segs := []seg{{style: plain, text: " "}}
	if r.Name == m.current {
		segs = append(segs, seg{yellow, "▶ ", true})
	} else {
		segs = append(segs, seg{style: plain, text: "  "})
	}
	if m.numbered() {
		if i < 9 {
			segs = append(segs, seg{style: dim, text: "["}, seg{yellow, strconv.Itoa(i + 1), true}, seg{style: dim, text: "] "})
		} else {
			segs = append(segs, seg{style: plain, text: "    "})
		}
	}
	_, known := stateColors[r.State]
	stateColored := m.busy[r.Name] == busyLogin || (m.busy[r.Name] == "" && known)
	segs = append(segs,
		seg{ColorStyle(r.Color), pad(r.Name, wName), true},
		seg{style: plain, text: "  "},
	)
	segs = append(segs, m.stateSegs(r, stateColored)...)
	segs = append(segs,
		seg{style: plain, text: "  " + pad(TypeText(typeLabel(r.Type), r.Login), wType) + "  " + displayServer(r.Server)},
	)
	if r.Name == m.current {
		segs = append(segs, seg{style: plain, text: "  "}, seg{yellow, "◀ current", true})
	}
	return withGutter(highlight, segs)
}

func displayServer(s string) string {
	if s == "" {
		return "-"
	}
	return strings.TrimPrefix(s, "https://")
}

func (m Model) columnHeader() string {
	wName, wType := m.columns()
	indent := "    "
	if m.numbered() {
		indent += "    "
	}
	return indent + dim.Render(pad("CONFIG", wName)+"  "+pad("  STATUS", stateWidth)+"  "+pad("TYPE", wType)+"  SERVER")
}

// leftWidth is the width of the list column beside the detail box (45 %, as the
// predecessor's fzf preview window took 55 %).
func (m Model) leftWidth() int { return m.innerWidth() * 45 / 100 }

// innerWidth is the width inside the border (0 = fit the content).
func (m Model) innerWidth() int {
	if m.width <= 0 {
		return 0
	}
	return max(m.width-2, 10)
}

// head returns the lines above the list. On a terminal too low for the legend and at
// least three rows, the legend is left out.
func (m Model) head() []string {
	full := m.headLines(true)
	if m.height > 0 && m.height-len(full)-len(m.notes)-4 < min(len(m.entries()), 3) {
		return m.headLines(false)
	}
	return full
}

func (m Model) headLines(withLegend bool) []string {
	var lines []string
	for _, w := range m.warnings {
		lines = append(lines, "  "+warn.Render(w))
	}
	if m.searching {
		lines = append(lines, "  / "+m.filter+"▏"+dim.Render("   ↵ keep · Esc clear"))
	} else if m.filter != "" {
		lines = append(lines, "  / "+m.filter)
	}
	if withLegend {
		lines = append(lines, legendLines(m.legend(), m.legendWidth())...)
	}
	return append(lines, m.columnHeader())
}

// free is the number of lines left for the list (and the pane) on a terminal of known
// height: two border lines, the head, the notes of a sync, the flash/detail line and one line kept free so
// the inline view never fills the whole terminal.
func (m Model) free() int {
	return m.height - 2 - len(m.head()) - len(m.notes) - 1 - 1
}

// paneSide reports whether the detail pane sits beside the list.
func (m Model) paneSide() bool {
	w := m.innerWidth()
	return w == 0 || w >= paneMinWidth
}

// paneBelow reports whether the detail pane is shown below the list (narrow terminal
// with enough height).
func (m Model) paneBelow() bool {
	if m.screen != screenManage || m.paneSide() {
		return false
	}
	return m.height <= 0 || m.free()-len(m.paneLines())-1 >= 3
}

// listRows is the number of list rows that fit the terminal.
func (m Model) listRows() int {
	n := len(m.entries())
	if m.height <= 0 {
		return max(n, 1)
	}
	free := m.free()
	if m.paneBelow() {
		free -= len(m.paneLines()) + 1
	}
	return max(min(n, free), 1)
}

// windowStart returns the first visible row: the previous one, moved just enough to
// keep the cursor in view.
func (m Model) windowStart(rows int) int {
	start := m.offset
	if m.cursor < start {
		start = m.cursor
	}
	if m.cursor >= start+rows {
		start = m.cursor - rows + 1
	}
	return max(min(start, len(m.entries())-rows), 0)
}

// Render returns the menu as styled text.
func (m Model) Render() string {
	if m.dialog != nil {
		return m.renderDialog()
	}
	es := m.entries()
	rows := m.listRows()
	start := m.windowStart(rows)
	var list []string
	switch {
	case len(m.rows) == 0 && m.screen == screenManage:
		list = append(list, dim.Render("  no clusters: ["+keyLabel(m.mkeys.First(keymap.New))+"] "+m.newLabel()))
	case len(es) == 0:
		list = append(list, dim.Render("  no match"))
	}
	for vi := start; vi < min(start+rows, len(es)); vi++ {
		list = append(list, m.rowLine(es[vi], vi))
	}
	label := ""
	if len(es) > rows {
		label = fmt.Sprintf("%d–%d of %d", start+1, min(start+rows, len(es)), len(es))
	}
	if s := m.syncLabel(); s != "" && label != "" {
		label += " · " + s
	} else if s != "" {
		label = s
	}
	lines := m.head()
	title := m.title
	if m.screen == screenManage && m.paneSide() {
		left := slices.Concat(lines, list, m.noteLines())
		if f := m.flashLine(); f != "" {
			left = append(left, f)
		}
		if m.manageTitle != "" {
			title = m.manageTitle
		}
		return m.box(title, m.besideBox(left), label)
	}
	if m.screen == screenManage {
		title = m.manageTitle
		lines = append(lines, m.withPane(list)...)
	} else {
		lines = append(lines, list...)
		if e, ok := m.at(); ok && m.flash == "" {
			r := m.rows[e.row]
			if r.Detail != "" && m.busy[r.Name] == "" && r.State != "valid" && r.State != "trusted" && r.State != "insecure" {
				lines = append(lines, "  "+dim.Render(r.Name+": "+r.Detail))
			}
		}
	}
	lines = append(lines, m.noteLines()...)
	if f := m.flashLine(); f != "" {
		lines = append(lines, f)
	}
	if title == "" {
		title = DefaultTitle
	}
	return m.box(title, lines, label)
}

func (m Model) flashLine() string {
	if m.flash == "" {
		return ""
	}
	st := okS
	if m.flashErr {
		st = errS
	}
	return "  " + st.Render(m.flash)
}

// box draws a rounded border around lines, with the title centred in the top line and
// label (if any) in the bottom line.
func (m Model) box(title string, lines []string, label string) string {
	w := m.innerWidth()
	if w == 0 {
		w = ansi.StringWidth(title) + 6
		for _, l := range lines {
			w = max(w, ansi.StringWidth(l)+1)
		}
	}
	edge := func(left, right, text string) string {
		if text != "" {
			text = ansi.Truncate(" "+text+" ", max(w-2, 0), "…")
		}
		tw := ansi.StringWidth(text)
		l := (w - tw) / 2
		return border.Render(left+strings.Repeat("─", l)) + text + border.Render(strings.Repeat("─", w-tw-l)+right)
	}
	var b strings.Builder
	b.WriteString(edge("╭", "╮", title) + "\n")
	side := border.Render("│")
	for _, l := range lines {
		l = ansi.Truncate(l, w, "…")
		b.WriteString(side + l + strings.Repeat(" ", w-ansi.StringWidth(l)) + side + "\n")
	}
	b.WriteString(edge("╰", "╯", label))
	return b.String()
}
