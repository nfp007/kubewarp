// SPDX-License-Identifier: GPL-3.0-or-later

package menu

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// spinnerFrames is the icon of a running check or login; it shows them in turn.
var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

const spinnerInterval = 100 * time.Millisecond

// tickMsg asks for the next frame.
type tickMsg struct{}

func tick() tea.Cmd {
	return tea.Tick(spinnerInterval, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m Model) spinner() string { return spinnerFrames[m.frame%len(spinnerFrames)] }

// spin adds the next tick to cmd while something runs. Only one tick is on its way at a
// time, and none when the menu is idle.
func (m Model) spin(msg tea.Msg, cmd tea.Cmd) (Model, tea.Cmd) {
	if _, ok := msg.(tickMsg); ok {
		m.spinning = false
		m.frame++
	}
	if m.spinning || m.done || len(m.busy) == 0 && !m.syncing {
		return m, cmd
	}
	m.spinning = true
	return m, tea.Batch(cmd, tick())
}
