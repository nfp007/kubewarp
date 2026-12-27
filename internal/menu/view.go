package menu

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/keymap"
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

const stateWidth = len("unreachable")

// paneMinWidth is the inner width from which the detail pane sits beside the list.
const paneMinWidth = 100

var (
	colorCodes = map[string]string{
		"red": "196", "green": "46", "yellow": "226", "blue": "33", "magenta": "201",
		"cyan": "51", "orange": "214", "white": "231", "black": "240",
	}
	stateColors = map[string]string{
		"valid": "46", "reachable": "46", "trusted": "46", "expired": "214", "untrusted": "208", "insecure": "196", "unreachable": "196", "broken": "196",
	}
	plain    = lipgloss.NewStyle()
	dim      = lipgloss.NewStyle().Faint(true)
	yellow   = lipgloss.NewStyle().Foreground(lipgloss.Color("226")).Bold(true)
	warn     = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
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
	code, ok := colorCodes[name]
	if !ok {
		code = colorCodes["blue"]
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(code)).Bold(true)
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
	switch m.busy[r.Name] {
	case busyLogin:
		return "login…"
	case busyCheck:
		st := r.State
		if st == "" {
			st = "…"
		}
		return pad(st, stateWidth-2) + " ⟳"
	}
	if r.State == "" {
		return "…"
	}
	return r.State
}

func (m Model) stateStyle(r Row) lipgloss.Style {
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
		seg{m.stateStyle(r), pad(m.stateText(r), stateWidth), stateColored},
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
	return indent + dim.Render(pad("CONFIG", wName)+"  "+pad("STATUS", stateWidth)+"  "+pad("TYPE", wType)+"  SERVER")
}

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
	if m.height > 0 && m.height-len(full)-4 < min(len(m.entries()), 3) {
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
// height: two border lines, the head, the flash/detail line and one line kept free so
// the inline view never fills the whole terminal.
func (m Model) free() int {
	return m.height - 2 - len(m.head()) - 1 - 1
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
	lines := m.head()
	title := m.title
	if m.screen == screenManage && m.paneSide() {
		left := append(slices.Clone(lines), list...)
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
			if r.Detail != "" && m.busy[r.Name] == "" && r.State != "valid" && r.State != "reachable" && r.State != "trusted" && r.State != "insecure" {
				lines = append(lines, "  "+dim.Render(r.Name+": "+r.Detail))
			}
		}
	}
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
	foot = append(foot, "  "+dim.Render("↵ confirm · Esc cancel"))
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
			lines = append(lines, withGutter(i == d.cursor, []seg{{style: plain, text: " "}, {o.style, o.label, o.style.GetBold()}}))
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
