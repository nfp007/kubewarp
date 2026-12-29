// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"html"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/nfp007/kubewarp/internal/shell"
)

// The look of the pictures: a dark terminal window as wide as the one of the menu.
const (
	width      = 735.0
	background = "#1e1e2e"
	foreground = "#c4c4c4"
	fonts      = "DejaVu Sans Mono, Menlo, Consolas, monospace"
	charWidth  = 0.602 // of the font size
	lineHeight = 1.17  // of the font size
	maxFont    = 14.0
	top        = 32.0 // below the window buttons
	side       = 20.0
)

// style is the state of the terminal's text attributes.
type style struct {
	fg, bg      string
	bold, faint bool
}

// run is text in one style, starting in column col.
type run struct {
	style
	col  int
	text string
}

// window draws terminal output as a window, in a font as large as its longest line allows.
func window(out string) string {
	var lines [][]run
	cols := 0
	for l := range strings.SplitSeq(strings.Trim(out, "\n"), "\n") {
		cols = max(cols, ansi.StringWidth(l))
		lines = append(lines, runs(l))
	}
	font := min(maxFont, (width-2*side)/(float64(cols)*charWidth))
	cw, lh := font*charWidth, font*lineHeight
	height := top + float64(len(lines))*lh + 18

	var b strings.Builder
	fmt.Fprintf(&b, `<svg width="%.0f" height="%.0f" viewBox="0 0 %[1]g %.0[2]f" xmlns="http://www.w3.org/2000/svg">
<rect width="%[1]g" height="%.0[2]f" rx="8" fill="%[3]s"/>
<circle cx="13.5" cy="12" r="5.5" fill="#ff5a54"/><circle cx="32.5" cy="12" r="5.5" fill="#e6bf29"/><circle cx="51.5" cy="12" r="5.5" fill="#52c12b"/>
<g font-family="%[4]s" font-size="%.2[5]f" fill="%[6]s">
`, width, height, background, fonts, font, foreground)
	for i, line := range lines {
		y := top + float64(i)*lh
		for _, r := range line {
			drawRun(&b, r, y, cw, lh)
		}
	}
	b.WriteString("</g>\n</svg>\n")
	return b.String()
}

func drawRun(b *strings.Builder, r run, y, cw, lh float64) {
	x, w := side+float64(r.col)*cw, float64(ansi.StringWidth(r.text))*cw
	if r.text == shell.ArrowGlyph { // few readers have a font with it
		fmt.Fprintf(b, `<path d="M%.2f %.2fL%.2f %.2fL%.2f %.2fZ" fill="%s"/>`+"\n", x, y, x+w, y+lh/2, x, y+lh, r.fg)
		return
	}
	if r.bg != "" {
		fmt.Fprintf(b, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="%s"/>`+"\n", x, y, w+0.3, lh+0.3, r.bg)
	}
	if strings.TrimSpace(r.text) == "" {
		return
	}
	attr := ""
	if r.fg != "" {
		attr += ` fill="` + r.fg + `"`
	}
	if r.bold {
		attr += ` font-weight="bold"`
	}
	if r.faint {
		attr += ` opacity="0.6"`
	}
	// textLength keeps the columns, whatever font the reader has.
	fmt.Fprintf(b, `<text x="%.2f" y="%.2f" textLength="%.2f" lengthAdjust="spacingAndGlyphs" xml:space="preserve"%s>%s</text>`+"\n",
		x, y+lh*0.76, w, attr, html.EscapeString(r.text))
}

// runs splits a line of terminal output into text of one style each. The colours are those
// that kubewarp uses: SGR 38;5;n and 48;5;n.
func runs(line string) []run {
	var out []run
	var st style
	col := 0
	add := func(s string) {
		if s != "" {
			out = append(out, run{style: st, col: col, text: s})
			col += ansi.StringWidth(s)
		}
	}
	for line != "" {
		text, rest, found := strings.Cut(line, "\x1b[")
		for i, part := range strings.Split(text, shell.ArrowGlyph) {
			if i > 0 {
				add(shell.ArrowGlyph)
			}
			add(part)
		}
		if !found {
			break
		}
		params, after, _ := strings.Cut(rest, "m")
		st = st.apply(params)
		line = after
	}
	return out
}

func (s style) apply(params string) style {
	p := strings.Split(params, ";")
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case "", "0":
			s = style{}
		case "1":
			s.bold = true
		case "2":
			s.faint = true
		case "22":
			s.bold, s.faint = false, false
		case "39":
			s.fg = ""
		case "49":
			s.bg = ""
		case "38", "48":
			if i+2 >= len(p) || p[i+1] != "5" {
				panic("a colour this program does not know: " + params)
			}
			n, err := strconv.Atoi(p[i+2])
			if err != nil {
				panic(err)
			}
			c := rgb(n)
			if p[i] == "38" {
				s.fg = c
			} else {
				s.bg = c
			}
			i += 2
		default:
			panic("a style this program does not know: " + params)
		}
	}
	return s
}

// rgb returns the colour n (16 to 255) of the xterm palette.
func rgb(n int) string {
	switch {
	case n >= 232:
		v := 8 + (n-232)*10
		return fmt.Sprintf("#%02x%02x%02x", v, v, v)
	case n >= 16:
		level := func(v int) int {
			if v == 0 {
				return 0
			}
			return 55 + v*40
		}
		n -= 16
		return fmt.Sprintf("#%02x%02x%02x", level(n/36), level(n/6%6), level(n%6))
	}
	panic(fmt.Sprintf("colour %d differs between terminals", n))
}
