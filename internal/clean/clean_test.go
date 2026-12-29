// SPDX-License-Identifier: GPL-3.0-or-later

package clean

import "testing"

func TestClean(t *testing.T) {
	for _, tt := range [][2]string{
		{Text("a\x1b[2J\nb\u202e"), "a?[2J\nb?"},
		{Line("ä\nb\r\tc"), "ä?b??c"},
		{Short("abcdef", 4), "abc…"},
		{Short("äbcd", 4), "äbcd"},
		{Pasted("  https://api.example.com:6443\r\n"), "https://api.example.com:6443"},
		{Pasted("/my dir/\x1b[31mx"), "/my dir/[31mx"},
	} {
		if tt[0] != tt[1] {
			t.Errorf("got %q, want %q", tt[0], tt[1])
		}
	}
}
