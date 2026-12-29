// SPDX-License-Identifier: GPL-3.0-or-later

package menu

import (
	"fmt"
	"io"

	tea "charm.land/bubbletea/v2"
)

// ---------- terminal actions ----------

// termDoneMsg reports the end of a terminal action; done applies its result.
type termDoneMsg struct{ done func(Model) Model }

// terminalRun runs f while Bubble Tea has released the terminal. It implements
// tea.ExecCommand.
type terminalRun struct {
	f     func(in io.Reader, out io.Writer) error
	pause bool
	in    io.Reader
	out   io.Writer
	err   error
}

func (t *terminalRun) SetStdin(r io.Reader)  { t.in = r }
func (t *terminalRun) SetStdout(w io.Writer) { t.out = w }
func (t *terminalRun) SetStderr(io.Writer)   {}

func (t *terminalRun) Run() error {
	t.err = t.f(t.in, t.out)
	if t.err != nil {
		fmt.Fprintln(t.out, warn.Render(t.err.Error()))
	}
	if t.pause {
		fmt.Fprint(t.out, dim.Render("\nPress Enter to continue "))
		readLine(t.in)
	}
	return nil
}

// readLine reads up to a newline, one byte at a time so nothing is read ahead.
func readLine(r io.Reader) {
	if r == nil {
		return
	}
	b := make([]byte, 1)
	for {
		if n, err := r.Read(b); err != nil || (n == 1 && b[0] == '\n') {
			return
		}
	}
}

// inTerminal hands the terminal to f; then calls done with f's error.
func (m Model) inTerminal(pause bool, f func(in io.Reader, out io.Writer) error, done func(Model, error) Model) Model {
	t := &terminalRun{f: f, pause: pause}
	m.terminals++
	m.queued = append(m.queued, tea.Exec(t, func(error) tea.Msg {
		return termDoneMsg{done: func(m Model) Model { return done(m, t.err) }}
	}))
	return m
}
