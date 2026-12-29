// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/fsutil"
)

// cached is a list as last read from a server. Mark tells whether it is still the one
// there: an ETag or a commit.
type cached struct {
	Mark string    `json:"mark"`
	Read time.Time `json:"read"`
	Sum  string    `json:"sum"` // of Data
	Data []byte    `json:"data"`
}

func sum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// cacheFile names the file after a hash of the address, which may hold a login.
func cacheFile(dir string, src config.Source) string {
	return filepath.Join(dir, sum([]byte(strings.Join([]string{src.From, src.Branch, src.Path}, "\x00")))+".json")
}

// cached returns the list remembered for src, an empty one if there is none or it is damaged.
func (a Access) cached(src config.Source) cached {
	var c cached
	if a.CacheDir == "" {
		return c
	}
	data, err := os.ReadFile(cacheFile(a.CacheDir, src))
	if err != nil || json.Unmarshal(data, &c) != nil || c.Mark == "" || c.Sum != sum(c.Data) {
		return cached{}
	}
	return c
}

// remember keeps the list for the next reading. If that fails, the next one loads it again.
func (a Access) remember(src config.Source, mark string, list []byte) {
	if a.CacheDir == "" {
		return
	}
	file := cacheFile(a.CacheDir, src)
	if mark == "" || len(mark) > 1024 {
		_ = os.Remove(file)
		return
	}
	if data, err := json.Marshal(cached{Mark: mark, Read: time.Now(), Sum: sum(list), Data: list}); err == nil {
		_ = fsutil.WriteAtomic(file, data, 0o600)
	}
}
