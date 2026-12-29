// SPDX-License-Identifier: GPL-3.0-or-later

// Package status reads and writes the per-cluster status cache.
//
// One JSON file per cluster in the cache's status directory. The menu draws from it
// without touching the network; checks and logins write it.
package status

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/fsutil"
)

// States.
const (
	Valid       = "valid"       // OpenShift token accepted
	Expired     = "expired"     // OpenShift token rejected
	Reachable   = "reachable"   // Kubernetes API answered
	Unreachable = "unreachable" // network, DNS or endpoint problem
	Untrusted   = "untrusted"   // the server answered with a certificate the client does not trust
	Trusted     = "trusted"     // like Valid or Reachable, with server certificates the user accepted
	Insecure    = "insecure"    // like Valid or Reachable, with certificate checks switched off
	Broken      = "broken"      // kubeconfig unreadable
)

// Entry is the last known status of one cluster.
type Entry struct {
	Checked time.Time `json:"checked"` // when the check ended
	Started time.Time `json:"started,omitzero"`
	State   string    `json:"state"`
	Detail  string    `json:"detail,omitempty"`
}

// Read returns the cached entry of name. ok is false when there is none or it is
// unreadable.
func Read(dir, name string) (e Entry, ok bool) {
	data, err := os.ReadFile(filepath.Join(dir, name+".json")) //nolint:gosec // name is validated by the caller
	if err != nil {
		return Entry{}, false
	}
	if json.Unmarshal(data, &e) != nil || e.State == "" {
		return Entry{}, false
	}
	e.Detail = clean.Line(e.Detail) // part of it can come from a server
	return e, true
}

// Write stores the entry of name atomically.
func Write(dir, name string, e Entry) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(filepath.Join(dir, name+".json"), data, 0o600)
}

// Remove deletes the entry of name, if any.
func Remove(dir, name string) error {
	err := os.Remove(filepath.Join(dir, name+".json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
