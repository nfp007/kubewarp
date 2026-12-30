// SPDX-License-Identifier: GPL-3.0-or-later

package selfupdate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nfp007/kubewarp/internal/flock"
	"github.com/nfp007/kubewarp/internal/fsutil"
)

// Interval is the time between two looks for a new version.
const Interval = 24 * time.Hour

// Dir keeps the state of the daily look for a new version, shared by all processes.
type Dir string

// State is the result of the last look.
type State struct {
	Checked time.Time `json:"checked"`           // when it began, whatever came of it
	Latest  string    `json:"latest,omitempty"`  // the newest release seen
	Problem string    `json:"problem,omitempty"` // why the last look or update failed
}

// Due reports whether it is time to look again. A time in the future comes from a clock
// that was wrong and does not count.
func (s State) Due(now time.Time) bool {
	ago := now.Sub(s.Checked)
	return ago < 0 || ago >= Interval
}

// Lock lets one process at a time look or update. It waits until ctx is done.
func (d Dir) Lock(ctx context.Context) (unlock func(), waited bool, err error) {
	return flock.LockWaited(ctx, d.file("lock"))
}

func (d Dir) file(name string) string { return filepath.Join(string(d), name) }

// Read returns the state; the zero State if there is none that can be read.
func (d Dir) Read() State {
	var s State
	data, err := os.ReadFile(d.file("state.json"))
	if err != nil || json.Unmarshal(data, &s) != nil {
		return State{}
	}
	return s
}

// Write replaces the state. The caller holds the lock.
func (d Dir) Write(s State) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(d.file("state.json"), append(data, '\n'), 0o600)
}

// Leave keeps a message for the next command in a terminal. It replaces an older one.
func (d Dir) Leave(text string) error {
	return fsutil.WriteAtomic(d.file("message"), []byte(text+"\n"), 0o600)
}

// Drop deletes the message.
func (d Dir) Drop() { _ = os.Remove(d.file("message")) }

// Take returns the message, "" if there is none. Of several processes, one gets it: the
// one that manages to delete it.
func (d Dir) Take() string {
	data, err := os.ReadFile(d.file("message"))
	if err != nil || os.Remove(d.file("message")) != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
