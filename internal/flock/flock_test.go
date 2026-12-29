// SPDX-License-Identifier: GPL-3.0-or-later

package flock

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "l")
	unlock, err := Lock(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := Lock(ctx, path); !errors.Is(err, ErrTimeout) {
		t.Fatalf("second lock: %v", err)
	}
	unlock()
	unlock2, err := Lock(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	unlock2()
}

func TestLockWaited(t *testing.T) {
	path := filepath.Join(t.TempDir(), "l")
	unlock, waited, err := LockWaited(context.Background(), path)
	if err != nil || waited {
		t.Fatal(waited, err)
	}
	time.AfterFunc(20*time.Millisecond, unlock)
	unlock2, waited, err := LockWaited(context.Background(), path)
	if err != nil || !waited {
		t.Fatalf("a short wait is not reported: %v %v", waited, err)
	}
	unlock2()
}
