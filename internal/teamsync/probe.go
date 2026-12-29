// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
)

// Probed is what reading a list has shown.
type Probed struct {
	Title    string
	Clusters int // without the retired ones
	Err      error
}

// Probe reads the list of src like a sync, for at most limit, and changes nothing: give the
// Syncer an Access without CacheDir and Prompt.
func (s Syncer) Probe(ctx context.Context, src config.Source, limit time.Duration) Probed {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	got := make(chan fetched, 1)
	go func() { got <- s.fetch(ctx, src) }()
	f := fetched{err: context.DeadlineExceeded}
	select {
	case f = <-got:
	case <-ctx.Done():
		select {
		case f = <-got:
		case <-time.After(killWait): // a file on a server that is gone
		}
	}
	if f.err != nil {
		if errors.Is(f.err, context.DeadlineExceeded) || errors.Is(f.err, context.Canceled) {
			f.err = fmt.Errorf("cannot load %s: no complete answer in time", Shown(src))
		}
		return Probed{Err: f.err}
	}
	out := Probed{Title: f.list.Name}
	for _, c := range f.list.Clusters {
		if !c.Retired() {
			out.Clusters++
		}
	}
	return out
}

// NeedsLogin reports whether git could not read a list because it was not allowed to ask.
func NeedsLogin(err error) bool { return errors.Is(err, errNeedsLogin) }
