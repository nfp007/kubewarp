// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/fsutil"
	"github.com/nfp007/kubewarp/internal/paths"
)

// holders are the clusters that have a name, or had it last, by name in small letters: some
// file systems do not tell a from A. They are kept between syncs without a time limit, as
// another terminal may have a name selected for months: one that became free, whoever freed
// it, does not pass to another cluster unnoticed later.
type holders map[string]string

// namesFile cannot be the memory of a list: no ID starts with a dot.
func namesFile(p paths.Paths) string { return filepath.Join(p.SyncDir(), ".names.json") }

func recallHolders(p paths.Paths) holders {
	h := holders{}
	if data, err := os.ReadFile(namesFile(p)); err != nil || json.Unmarshal(data, &h) != nil || h == nil {
		return holders{}
	}
	return h
}

// see takes in who has the names in cfg. The names nobody has now stay as they were.
func (h holders) see(cfg *config.Config) {
	for _, cl := range cfg.Clusters {
		h[strings.ToLower(cl.Name)] = cl.Source + "/" + cl.ID
	}
}

// keep is see for the holders on disk. The config must be locked.
func (h holders) keep(p paths.Paths, cfg *config.Config) error {
	was := maps.Clone(h)
	if h.see(cfg); maps.Equal(was, h) {
		return nil
	}
	data, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(namesFile(p), data, 0o600)
}

// mark sets Took in the changes of the list source, and returns these as clashes.
func (h holders) mark(changes []Change, source string) []Clash {
	var out []Clash
	for i := range changes {
		c := &changes[i]
		was := h[strings.ToLower(c.Name)]
		if c.Kind == Removed || c.Kind == Changed && c.Name == c.Old || was == "" || was == source+"/"+c.ID {
			continue
		}
		c.Took = true
		out = append(out, Clash{ID: c.ID, Name: c.Name, Text: "the name passes from one cluster to another, which only kw sync applies: other terminals that use it would talk to another cluster unnoticed"})
	}
	return out
}
