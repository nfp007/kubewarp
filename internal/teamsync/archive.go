// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/paths"
)

// keepArchived is how long an archived kubeconfig stays.
const keepArchived = 90 * 24 * time.Hour

// Reasons a kubeconfig is in the archive.
const (
	ReasonRemoved = "removed"       // the cluster left the list
	ReasonServer  = "server change" // a copy from before its server changed
	ReasonLost    = "interrupted"   // left over from an interrupted sync
)

// Archived is a kubeconfig in the archive: <base>.kubeconfig, described by <base>.json.
type Archived struct {
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Color       string            `json:"color,omitempty"`
	ID          string            `json:"id,omitempty"`
	Trusted     []string          `json:"trusted,omitempty"`
	Insecure    bool              `json:"insecure,omitempty"`
	Description string            `json:"description,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	Source      string            `json:"source,omitempty"`
	Unused      bool              `json:"unused,omitempty"`
	Reason      string            `json:"reason"`
	Archived    time.Time         `json:"archived"`

	base string // path without the ending
}

func (a Archived) file() string { return a.base + ".kubeconfig" }

// cluster is the entry of the archived cluster as one of the user's own. An allowed login
// program is not kept: it is asked about again.
func (a Archived) cluster(name string) config.Cluster {
	return config.Cluster{
		Name: name, Type: a.Type, Color: a.Color, ID: a.ID, Trusted: a.Trusted, Insecure: a.Insecure,
		Description: a.Description, Labels: a.Labels, Unused: a.Unused,
	}
}

// baseRE matches the names this package gives; a cluster name has no @.
var baseRE = regexp.MustCompile(`^[A-Za-z0-9._-]+@\d{8}T\d{6}Z-[A-Z2-7]{8}$`)

// archive moves the kubeconfig file of cl into the archive. Without a file there is nothing
// to do.
func archive(p paths.Paths, cl config.Cluster, file, reason string, now time.Time) error {
	if _, err := os.Lstat(file); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	a, err := describe(p, cl, reason, now)
	if err != nil {
		return err
	}
	if err := moveFile(file, a.file()); err != nil {
		_ = os.Remove(a.base + ".json")
		return fmt.Errorf("cannot archive %s: %w", file, err)
	}
	return nil
}

// archiveCopy puts data, the kubeconfig of cl, into the archive. discard removes it again.
func archiveCopy(p paths.Paths, cl config.Cluster, data []byte, reason string, now time.Time) (discard func(), err error) {
	discard = func() {}
	a, err := describe(p, cl, reason, now)
	if err != nil {
		return discard, err
	}
	if err := writeNew(a.file(), data); err != nil {
		_ = os.Remove(a.base + ".json")
		return discard, fmt.Errorf("cannot archive the kubeconfig: %w", err)
	}
	return func() {
		_ = os.Remove(a.file())
		_ = os.Remove(a.base + ".json")
	}, nil
}

// describe writes the description of cl for a new file in the archive.
func describe(p paths.Paths, cl config.Cluster, reason string, now time.Time) (Archived, error) {
	dir := p.ArchiveDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Archived{}, err
	}
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // a directory needs x
		return Archived{}, err
	}
	a := Archived{
		Name: cl.Name, Type: cl.Type, Color: cl.Color, ID: cl.ID, Trusted: cl.Trusted, Insecure: cl.Insecure,
		Description: cl.Description, Labels: cl.Labels, Source: cl.Source, Unused: cl.Unused, Reason: reason, Archived: now.UTC(),
		base: filepath.Join(dir, cl.Name+"@"+now.UTC().Format("20060102T150405Z")+"-"+rand.Text()[:8]),
	}
	data, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return a, err
	}
	return a, writeNew(a.base+".json", data)
}

// writeNew writes a file that must not exist yet, for the user only.
func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // path built by kubewarp
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		_ = os.Remove(path)
	}
	return err
}

// rename is os.Rename, replaceable in tests.
var rename = os.Rename

// moveFile moves a kubeconfig, also to another file system, and never over a file. A
// symlink is moved itself, not its target. Afterwards only the user can read it.
func moveFile(from, to string) error {
	st, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if exists(to) {
		return fmt.Errorf("%s already exists", to)
	}
	link := st.Mode()&fs.ModeSymlink != 0
	err = rename(from, to)
	switch {
	case err == nil && link:
		return nil
	case err == nil:
		return os.Chmod(to, 0o600)
	case !errors.Is(err, syscall.EXDEV):
		return err
	}
	if link {
		target, err := os.Readlink(from)
		if err != nil {
			return err
		}
		if err := os.Symlink(target, to); err != nil {
			return err
		}
		return os.Remove(from)
	}
	data, err := os.ReadFile(from) //nolint:gosec // one of kubewarp's kubeconfigs
	if err != nil {
		return err
	}
	if err := writeNew(to, data); err != nil {
		return err
	}
	return os.Remove(from)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// Archive returns what is in the archive, the newest first.
func Archive(p paths.Paths) []Archived {
	var out []Archived
	for _, a := range records(p) {
		if exists(a.file()) {
			out = append(out, a)
		}
	}
	slices.SortStableFunc(out, func(a, b Archived) int {
		return cmp.Or(b.Archived.Compare(a.Archived), cmp.Compare(a.base, b.base))
	})
	return out
}

// Count returns how many kubeconfigs are in the archive, also those without a description.
func Count(p paths.Paths) int {
	entries, _ := os.ReadDir(p.ArchiveDir())
	n := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".kubeconfig") {
			n++
		}
	}
	return n
}

// records reads the descriptions of the files kubewarp put into the archive.
func records(p paths.Paths) []Archived {
	entries, err := os.ReadDir(p.ArchiveDir())
	if err != nil {
		return nil
	}
	var out []Archived
	for _, e := range entries {
		base, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !baseRE.MatchString(base) || !e.Type().IsRegular() {
			continue
		}
		a := Archived{base: filepath.Join(p.ArchiveDir(), base)}
		data, err := os.ReadFile(a.base + ".json")
		if err != nil || json.Unmarshal(data, &a) != nil || a.Archived.IsZero() || !config.ValidName(a.Name) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// tidyArchive deletes what is too old. The age is in the description: moving a file does
// not change its date. Files without a description are not kubewarp's.
func tidyArchive(p paths.Paths, now time.Time) error {
	var errs []error
	for _, a := range records(p) {
		if now.Sub(a.Archived) <= keepArchived {
			continue
		}
		for _, f := range []string{a.file(), a.base + ".json"} { // the description last
			if err := os.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
				break
			}
		}
	}
	return errors.Join(errs...)
}
