// SPDX-License-Identifier: GPL-3.0-or-later

package shell

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Parent returns the supported shell this process was started from: the nearest ancestor
// process that is fish, bash or zsh ("" if there is none). $SHELL is only the login shell
// and stays unchanged in a nested shell or after su.
func Parent() string { return parent(os.Getppid(), process) }

func parent(pid int, lookup func(int) (ppid int, comm string, ok bool)) string {
	for range 16 { // sudo, mise, a script and the like may sit in between
		if pid <= 1 {
			return ""
		}
		ppid, comm, ok := lookup(pid)
		if !ok {
			return ""
		}
		// Login shells are named "-zsh"; ps on macOS prints the full path.
		if sh := filepath.Base(strings.TrimPrefix(comm, "-")); Supported(sh) {
			return sh
		}
		pid = ppid
	}
	return ""
}

// process returns the parent and command name of pid, from /proc or else ps.
func process(pid int) (ppid int, comm string, ok bool) {
	id := strconv.Itoa(pid)
	if data, err := os.ReadFile("/proc/" + id + "/stat"); err == nil { //nolint:gosec // id is a number
		return parseStat(data)
	}
	out, err := exec.Command("ps", "-o", "ppid=,comm=", "-p", id).Output() //nolint:gosec // id is a number
	if err != nil {
		return 0, "", false
	}
	first, rest, found := strings.Cut(strings.TrimSpace(string(out)), " ")
	ppid, err = strconv.Atoi(first)
	return ppid, strings.TrimSpace(rest), found && err == nil
}

// parseStat reads "pid (comm) state ppid ..."; comm may contain spaces and parentheses.
func parseStat(data []byte) (ppid int, comm string, ok bool) {
	open, end := bytes.IndexByte(data, '('), bytes.LastIndexByte(data, ')')
	if open < 0 || end < open {
		return 0, "", false
	}
	f := strings.Fields(string(data[end+1:]))
	if len(f) < 2 {
		return 0, "", false
	}
	ppid, err := strconv.Atoi(f[1])
	return ppid, string(data[open+1 : end]), err == nil
}
