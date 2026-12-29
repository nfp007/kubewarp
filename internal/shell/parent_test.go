// SPDX-License-Identifier: GPL-3.0-or-later

package shell

import "testing"

func TestParent(t *testing.T) {
	type proc struct {
		ppid int
		comm string
	}
	for name, tc := range map[string]struct {
		procs map[int]proc
		want  string
	}{
		"direct":      {map[int]proc{9: {1, "fish"}}, "fish"},
		"login shell": {map[int]proc{9: {1, "-zsh"}}, "zsh"},
		"full path":   {map[int]proc{9: {1, "/bin/zsh"}}, "zsh"},
		"in between":  {map[int]proc{9: {8, "sudo"}, 8: {7, "fish"}, 7: {1, "bash"}}, "fish"},
		"none":        {map[int]proc{9: {8, "sshd"}, 8: {1, "tcsh"}}, ""},
		"gone":        {map[int]proc{}, ""},
		"loop":        {map[int]proc{9: {9, "x"}}, ""},
	} {
		got := parent(9, func(pid int) (int, string, bool) { p, ok := tc.procs[pid]; return p.ppid, p.comm, ok })
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
	if ppid, comm, ok := parseStat([]byte("42 (a (b) c) S 7 42 42")); !ok || ppid != 7 || comm != "a (b) c" {
		t.Errorf("parseStat: %d %q %v", ppid, comm, ok)
	}
	if _, _, ok := parseStat([]byte("garbage")); ok {
		t.Error("parseStat accepted garbage")
	}
}
