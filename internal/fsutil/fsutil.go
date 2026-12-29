// SPDX-License-Identifier: GPL-3.0-or-later

// Package fsutil holds small file helpers shared by kubewarp's packages.
package fsutil

import (
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Target returns the file that path names, following symlinks also when the last one
// points at a file that does not exist yet.
func Target(path string) string {
	for range 40 { // the kernel's limit
		if real, err := filepath.EvalSymlinks(path); err == nil {
			return real
		}
		l, err := os.Readlink(path)
		if err != nil {
			return path
		}
		if !filepath.IsAbs(l) {
			l = filepath.Join(filepath.Dir(path), l)
		}
		path = l
	}
	return path
}

// tmpRE matches the names of CreateTemp.
var tmpRE = regexp.MustCompile(`^\..+\.kubewarp-\d+$`)

// CreateTemp creates a hidden file next to path, only for the user.
func CreateTemp(path string) (*os.File, error) {
	return os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".kubewarp-*")
}

// TidyTemp deletes files of CreateTemp in dir that a killed kubewarp left an hour ago or
// earlier. They can hold a copy of a login.
func TidyTemp(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !tmpRE.MatchString(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		if st, err := e.Info(); err == nil && time.Since(st.ModTime()) > time.Hour {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// WriteAtomic writes data to path via a temp file in the same directory and a rename, so
// readers never see a partial file. Missing parent directories are created with mode 0700.
func WriteAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := CreateTemp(path)
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close() //nolint:gosec // write error takes precedence
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close() //nolint:gosec // chmod error takes precedence
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
