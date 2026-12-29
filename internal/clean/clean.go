// SPDX-License-Identifier: GPL-3.0-or-later

// Package clean makes text from outside (servers, certificates, kubeconfigs, the
// clipboard) safe to show: control characters could move the cursor, fake lines or run
// terminal functions.
package clean

import (
	"strings"
	"unicode"
)

// Text replaces everything that is not printable, except line breaks, by "?".
func Text(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && !unicode.IsPrint(r) {
			return '?'
		}
		return r
	}, s)
}

// Line is Text for a single line: line breaks are replaced as well.
func Line(s string) string { return strings.ReplaceAll(Text(s), "\n", "?") }

// Short is Line, cut to n characters.
func Short(s string, n int) string {
	r := []rune(Line(s))
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return string(r)
}

// Pasted is s as typed into a one-line field: without control characters and line breaks,
// and without space around it.
func Pasted(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\t", " ")))
}
