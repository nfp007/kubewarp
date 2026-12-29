// SPDX-License-Identifier: GPL-3.0-or-later

package fsutil

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTidyTemp(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.prod")
	old := time.Now().Add(-2 * time.Hour)
	keep := []string{".config.prod.123456", ".config.prod.kubewarp-old", "config.prod.kubewarp-123"}
	for _, n := range keep {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(filepath.Join(dir, n), old, old)
	}
	var tmp []string
	for range 2 {
		f, err := CreateTemp(file)
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		tmp = append(tmp, f.Name())
	}
	_ = os.Chtimes(tmp[0], old, old)
	TidyTemp(dir)
	entries, _ := os.ReadDir(dir)
	if _, err := os.Stat(tmp[1]); err != nil || len(entries) != len(keep)+1 {
		t.Errorf("left: %v", entries)
	}
}
