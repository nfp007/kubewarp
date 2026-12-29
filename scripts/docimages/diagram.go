// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"strings"

	"github.com/nfp007/kubewarp/internal/palette"
)

// teamDiagram shows how a team list gets into the menus of a team. It has a background of
// its own, so it looks the same on light and dark pages.
func teamDiagram() string {
	const (
		height = 316
		sans   = "Helvetica Neue, Helvetica, Arial, sans-serif"
		accent = "#89b4fa"
		grey   = "#a6adc8"
	)
	type cluster struct{ name, color string }
	shared := []cluster{{"dev", "green"}, {"stage", "yellow"}, {"prod", "red"}}

	var b strings.Builder
	text := func(x, y float64, size int, fill, anchor, attr, s string) {
		fmt.Fprintf(&b, `<text x="%g" y="%g" font-size="%d" fill="%s" text-anchor="%s"%s>%s</text>`+"\n", x, y, size, fill, anchor, attr, s)
	}
	const bold = ` font-weight="bold"`
	mono := ` font-family="` + fonts + `"`
	box := func(x, y, w, h float64, stroke string) {
		fmt.Fprintf(&b, `<rect x="%g" y="%g" width="%g" height="%g" rx="8" fill="#28283d" stroke="%s" stroke-width="1.5"/>`+"\n", x, y, w, h, stroke)
	}
	row := func(x, y float64, c cluster) {
		fmt.Fprintf(&b, `<circle cx="%g" cy="%g" r="5" fill="#%s"/>`+"\n", x, y-5, palette.Hex(c.color))
		text(x+14, y, 14, foreground, "start", mono, c.name)
	}

	fmt.Fprintf(&b, `<svg width="%g" height="%d" viewBox="0 0 %[1]g %[2]d" xmlns="http://www.w3.org/2000/svg">
<rect width="%[1]g" height="%[2]d" rx="8" fill="%[3]s"/>
<g font-family="%[4]s">
`, width, height, background, sans)

	text(140, 36, 15, "#ffffff", "middle", bold, "One list for the team")
	box(30, 64, 220, 208, accent)
	text(48, 92, 14, accent, "start", bold+mono, "clusters.yaml")
	for i, c := range shared {
		row(55, 126+float64(i)*28, c)
	}
	text(140, 230, 13, grey, "middle", "", "in a folder, a Git repository,")
	text(140, 250, 13, grey, "middle", "", "on a web server or in S3")

	// From the list to each member.
	fmt.Fprintf(&b, `<path d="M252 168H290" stroke="%s" stroke-width="2"/>`+"\n", accent)
	for _, y := range []float64{113, 223} {
		fmt.Fprintf(&b, `<path d="M380 168C405 168 390 %g 420 %[1]g" fill="none" stroke="%s" stroke-width="2"/><path d="M418 %[3]gl10 5l-10 5z" fill="%[2]s"/>`+"\n", y, accent, y-5)
	}
	fmt.Fprintf(&b, `<rect x="288" y="153" width="92" height="30" rx="15" fill="%s"/>`+"\n", accent)
	text(334, 173, 14, background, "middle", bold+mono, "kw sync")

	text(568, 36, 15, "#ffffff", "middle", bold, "Everyone's menu")
	member := func(y float64, name string, own *cluster) {
		box(432, y, 272, 98, "#585b70")
		text(450, y+24, 13, grey, "start", bold, name)
		for i, c := range shared {
			row(456, y+46+float64(i)*20, c)
		}
		if own != nil {
			row(572, y+46, *own)
			text(586, y+66, 12, grey, "start", "", "their own cluster,")
			text(586, y+82, 12, grey, "start", "", "never touched")
		}
	}
	member(64, "Alice", &cluster{"my-lab", "magenta"})
	member(174, "Bob", nil)
	text(width/2, 298, 13, grey, "middle", "", "Change the list once: everyone has the change the next time they use kubewarp.")
	b.WriteString("</g>\n</svg>\n")
	return b.String()
}
