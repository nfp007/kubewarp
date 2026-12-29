// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

// Package flock provides inter-process file locks (flock(2)), used so that only one
// process checks or logs in to a cluster at a time.
package flock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// ErrTimeout is returned when the lock is still held by another process at the deadline.
var ErrTimeout = errors.New("timed out waiting for lock")

// Lock takes an exclusive lock on path (created if missing), waiting until ctx is done.
// The returned function releases it.
func Lock(ctx context.Context, path string) (func(), error) {
	unlock, _, err := LockWaited(ctx, path)
	return unlock, err
}

// LockWaited is Lock that also reports whether another process held the lock at first.
func LockWaited(ctx context.Context, path string) (unlock func(), waited bool, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // lock file path built by kubewarp
	if err != nil {
		return nil, false, err
	}
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return func() {
				_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
				_ = f.Close()
			}, waited, nil
		}
		if !errors.Is(err, unix.EWOULDBLOCK) {
			_ = f.Close()
			return nil, waited, err
		}
		waited = true
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, waited, ErrTimeout
		case <-time.After(100 * time.Millisecond):
		}
	}
}
