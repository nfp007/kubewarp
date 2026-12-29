// SPDX-License-Identifier: GPL-3.0-or-later

package menu

import (
	"fmt"
	"maps"
	"slices"
)

// Sync brings the list up to date with the shared lists while the menu is open.
type Sync struct {
	// Read returns when the lists are read or given up. It changes nothing.
	Read func()
	// Apply does what follows from them. It is called once after Read, and only while
	// nothing that belongs to a cluster is open: no dialog, editor or login.
	Apply func() SyncResult
}

// SyncResult is the cluster list after a sync.
type SyncResult struct {
	Rows    []Row    // nil: it could not be read
	Recheck []string // clusters whose last check does not count any more
	Notes   []string // shown below the list until the menu ends
}

// syncReadMsg says that Sync.Read has returned.
type syncReadMsg struct{}

// idle reports whether the clusters may change now.
func (m Model) idle() bool {
	if m.done || m.dialog != nil || m.terminals > 0 || m.certRead || len(m.pending) > 0 {
		return false
	}
	for _, b := range m.busy {
		if b == busyLogin {
			return false
		}
	}
	return true
}

// applySync changes the rows in place: each stays where it is, a removed one too, and new
// ones are added at the end. So neither the cursor nor a number means another cluster than
// a moment ago.
func (m Model) applySync() Model {
	m.toApply = false
	res := m.ops.Sync.Apply()
	m.notes = res.Notes
	if res.Rows == nil {
		return m
	}
	at := -1
	if e, ok := m.at(); ok {
		at = e.row
	}
	old, current := m.rows, m.current
	m.rows, m.busy = slices.Clone(old), maps.Clone(m.busy)
	now := matchRows(old, res.Rows)
	var changed []int // rows whose state is not known any more
	for i, r := range old {
		if r.Gone {
			continue
		}
		if now[i] < 0 {
			m.rows[i] = Row{Name: r.Name, Color: r.Color, Type: r.Type, Server: r.Server, ID: r.ID, Gone: true}
			delete(m.busy, r.Name)
			if r.Name == current {
				m.current, m.currentChanged = "", true
			}
			continue
		}
		n := res.Rows[now[i]]
		n.was = r.was
		if n.Name != r.Name {
			n.was = append(slices.Clip(r.was), r.Name)
			if r.Name == current {
				m.current, m.currentChanged = n.Name, true
			}
		}
		if n.Name != r.Name || n.Type != r.Type || n.Server != r.Server || slices.Contains(res.Recheck, n.Name) {
			changed = append(changed, i)
			delete(m.busy, r.Name)
		} else {
			n.State, n.Detail, n.Stale = r.State, r.Detail, r.Stale // a check that runs still counts
		}
		m.rows[i] = n
	}
	for j, n := range res.Rows {
		if !slices.Contains(now, j) {
			changed = append(changed, len(m.rows))
			m.rows = append(m.rows, n)
		}
	}
	for _, i := range changed {
		r := m.rows[i]
		m = m.newRun(r.Name) // a check that still runs was for what had the name before
		if r.Stale && m.ops.Check != nil && (m.ops.Skip == nil || !m.ops.Skip(r)) {
			m = m.recheck(r.Name)
		}
	}
	if m.screen == screenManage {
		m.unlisted = len(m.mgr.Unlisted())
	}
	for i, e := range m.entries() {
		if e.row == at {
			m.cursor = i
		}
	}
	return m
}

// matchRows finds each row of old in now: -1 is gone. By the ID; without one, or if it was
// linked to a list or detached meanwhile, by the name.
func matchRows(old, now []Row) []int {
	out := make([]int, len(old))
	find := func(i int, same func(n Row) bool) {
		if j := slices.IndexFunc(now, same); out[i] < 0 && j >= 0 && !old[i].Gone && !slices.Contains(out, j) {
			out[i] = j
		}
	}
	for i := range out {
		out[i] = -1
	}
	for i, r := range old {
		if r.ID != "" {
			find(i, func(n Row) bool { return n.ID == r.ID })
		} else {
			find(i, func(n Row) bool { return n.ID == "" && n.Name == r.Name })
		}
	}
	for i, r := range old {
		find(i, func(n Row) bool { return (n.ID == "") != (r.ID == "") && n.Name == r.Name && n.Server == r.Server })
	}
	return out
}

// newRun makes the results of all checks of name that run now worthless.
func (m Model) newRun(name string) Model {
	m.runs = maps.Clone(m.runs)
	if m.runs == nil {
		m.runs = map[string]int{}
	}
	m.lastRun++
	m.runs[name] = m.lastRun
	return m
}

func errGone(name string) error {
	return fmt.Errorf("%s was removed while the menu was open", name)
}

// syncLabel is the text in the bottom border while the lists are read.
func (m Model) syncLabel() string {
	if !m.syncing {
		return ""
	}
	return yellow.Render(m.spinner()) + " syncing"
}

func (m Model) noteLines() []string {
	var out []string
	for _, n := range m.notes {
		out = append(out, "  "+warn.Render(n))
	}
	return out
}
