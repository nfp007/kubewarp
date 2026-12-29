// SPDX-License-Identifier: GPL-3.0-or-later

package clean

import (
	"bytes"
	"testing"
)

func TestWriter(t *testing.T) {
	for in, want := range map[string]string{
		"Open https://x\r\n\tcode: A é ü ⎈\n": "Open https://x\r\n\tcode: A é ü ⎈\n",
		"\x1b[1;31mred\x1b[0m":                "\x1b[1;31mred\x1b[0m",
		"a\x1b[2Jb\x1b[1;1Hc\x1b[?25ld":       "abcd",
		"a\x1b]52;c;ZXZpbA==\x07b":            "ab",
		"a\x1b]0;title\x1b\\b":                "ab",
		"a\x1bP1$r\x1b\\b\x1b(0c\x1bcd":       "abcd",
		"a\x07\x08\x7f\x00b\u009bc\u00a0d":    "abc\u00a0d",
		"\x1b[>1mx":                           "x",
	} {
		var whole, split bytes.Buffer
		if n, err := (&Writer{W: &whole}).Write([]byte(in)); n != len(in) || err != nil {
			t.Errorf("%q: %d %v", in, n, err)
		}
		w := &Writer{W: &split}
		for i := range len(in) {
			if _, err := w.Write([]byte{in[i]}); err != nil {
				t.Fatal(err)
			}
		}
		if whole.String() != want || split.String() != want {
			t.Errorf("%q: %q and split %q, want %q", in, whole.String(), split.String(), want)
		}
	}
}
