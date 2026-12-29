// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/nfp007/kubewarp/internal/fsutil"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/profile"
)

// Values are what a list says about a cluster and a user can change as well. Comparing
// them with what is there now tells who changed it. An empty name or server: not known.
type Values struct {
	Name     string `json:"name,omitempty"`
	Color    string `json:"color,omitempty"`
	Server   string `json:"server,omitempty"`
	CA       string `json:"ca,omitempty"`
	Insecure bool   `json:"insecure,omitempty"`
	// Login holds no secret. It is compared by the program it stands for.
	Login *profile.Login `json:"login,omitempty"`
}

func valuesOf(c profile.Cluster) Values {
	return Values{Name: c.Name, Color: c.Color, Server: c.Server, CA: c.CA, Insecure: c.Insecure, Login: c.Login}
}

// Memory is what kubewarp remembers about a list between syncs. It can be lost: the
// list's values then apply again, and ownership is in the config.
type Memory struct {
	Name string    `json:"name,omitempty"` // of the list
	Read time.Time `json:"read,omitzero"`  // when the reading of the applied list began
	// Clusters are the values last applied, by ID; Pending those a sync was about to
	// apply. A sync that ended normally leaves no Pending.
	Clusters map[string]Values `json:"clusters,omitempty"`
	Pending  map[string]Values `json:"pending,omitempty"`
	// For the user: the last sync, what the last ones changed, open clashes.
	Synced  time.Time `json:"synced,omitzero"`
	History []Past    `json:"history,omitempty"` // the oldest first
	Clashes []string  `json:"clashes,omitempty"`
	Error   string    `json:"error,omitempty"`
}

// Past is a change that a sync has made.
type Past struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
	// Big: another server, no certificate checks, or removed. Nobody shall miss that, so it
	// outlives other changes.
	Big bool `json:"big,omitempty"`
}

// maxHistory is how many changes are kept for each list.
const maxHistory = 50

func (m *Memory) note(changes []Change, now time.Time) {
	h := slices.Clone(m.History)
	for _, c := range changes {
		h = append(h, Past{At: now, Text: c.String(), Big: c.Kind == Removed || c.ServerChanged || c.Insecure})
	}
	for len(h) > maxHistory {
		i := max(0, slices.IndexFunc(h, func(p Past) bool { return !p.Big }))
		h = slices.Delete(h, i, i+1)
	}
	m.History = h
}

// Recent returns the last n changes and all big ones before them, the newest first.
func (m Memory) Recent(n int) []Past {
	var out []Past
	for i, p := range slices.Backward(m.History) {
		if p.Big || i >= len(m.History)-n {
			out = append(out, p)
		}
	}
	return out
}

func memoryFile(p paths.Paths, source string) string {
	return filepath.Join(p.SyncDir(), source+".json")
}

// Recall returns what is remembered about the list source.
func Recall(p paths.Paths, source string) Memory {
	var m Memory
	data, err := os.ReadFile(memoryFile(p, source))
	if err != nil || json.Unmarshal(data, &m) != nil {
		return Memory{}
	}
	return m
}

func (m Memory) save(p paths.Paths, source string) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(memoryFile(p, source), data, 0o600)
}

func forget(p paths.Paths, source string) error {
	if err := os.Remove(memoryFile(p, source)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
