// SPDX-License-Identifier: GPL-3.0-or-later

package manage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nfp007/kubewarp/internal/flock"
)

// LoginRunningError says that a login of the cluster Name keeps its kubeconfig from being
// moved or removed.
type LoginRunningError struct{ Name string }

func (e *LoginRunningError) Error() string {
	return fmt.Sprintf("a login of %s is running: nothing was changed; try again when it has ended", e.Name)
}

// LockLogins makes sure that no login runs for the clusters names, whose files change: oc
// writes the token to the path it started with, which may be another cluster's afterwards,
// or none's. It does not wait, as a login can take minutes: the error is a
// LoginRunningError then. The caller holds the config lock. A login takes the two the other
// way round, but as nothing waits for a login here, they cannot block each other.
func (s Store) LockLogins(names []string) (unlock func(), err error) {
	var held []func()
	var files []fs.FileInfo
	unlock = func() {
		for _, u := range held {
			u()
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // one try
	for _, name := range names {
		file := s.Paths.LockFile("login", name)
		// On some file systems prod and Prod have one lock file.
		if st, err := os.Stat(file); err == nil && slices.ContainsFunc(files, func(f fs.FileInfo) bool { return os.SameFile(f, st) }) {
			continue
		}
		u, err := flock.Lock(ctx, file)
		if err != nil {
			unlock()
			if errors.Is(err, flock.ErrTimeout) {
				return nil, &LoginRunningError{name}
			}
			return nil, err
		}
		held = append(held, u)
		if st, err := os.Stat(file); err == nil {
			files = append(files, st)
		}
	}
	return unlock, nil
}

// LinkTo returns a file in the kube dir, such as config or config.<other>, that is a symlink
// to the kubeconfig file and would lead nowhere without it, "" if there is none. gone tells
// which clusters go away too.
func (s Store) LinkTo(file string, gone func(name string) bool) string {
	mine, err := os.Lstat(file)
	if err != nil {
		return ""
	}
	entries, _ := os.ReadDir(s.Paths.KubeDir)
	for _, e := range entries {
		name, isOne := strings.CutPrefix(e.Name(), "config.")
		if e.Type()&fs.ModeSymlink == 0 || !isOne && e.Name() != "config" || isOne && gone(name) {
			continue
		}
		path := filepath.Join(s.Paths.KubeDir, e.Name())
		if leadsTo(path, mine) {
			return path
		}
	}
	return ""
}

// leadsTo reports whether the symlink path points to file, also over other symlinks.
func leadsTo(path string, file fs.FileInfo) bool {
	for range 40 { // the kernel's limit
		to, err := os.Readlink(path)
		if err != nil {
			return false
		}
		if !filepath.IsAbs(to) {
			to = filepath.Join(filepath.Dir(path), to)
		}
		st, err := os.Lstat(to)
		if err != nil {
			return false
		}
		if os.SameFile(st, file) {
			return true
		}
		path = to
	}
	return false
}

// checkLinks reports a symlink that needs the kubeconfig of name.
func (s Store) checkLinks(name string) error {
	file := s.Paths.KubeConfig(name)
	if by := s.LinkTo(file, func(string) bool { return false }); by != "" {
		return fmt.Errorf("%s is a symlink to %s: remove or change it first", by, file)
	}
	return nil
}
