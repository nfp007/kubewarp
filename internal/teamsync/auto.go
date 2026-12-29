// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/flock"
	"github.com/nfp007/kubewarp/internal/paths"
)

// A list that did not answer in time gets less time from commands for a while, so that a
// server that is down does not slow each of them down.
const (
	lateFor   = 10 * time.Minute
	lateLimit = time.Second
)

// lockWait is how long an automatic sync waits for another kubewarp that changes the config.
const lockWait = time.Second

// killWait is how long a reader may take to end after its time is up. git and aws are
// killed, so that is short; a file on a server that is gone can hang for ever.
const killWait = 1500 * time.Millisecond

// Reading is lists being read in the background for an automatic sync. Nothing of the
// user's changes until Finish.
type Reading struct {
	lists []fetched
	items []*reading
	end   context.CancelFunc
	ctx   context.Context
	done  chan struct{}
}

type reading struct {
	cut  context.CancelCauseFunc
	slow bool // it was late the last time
}

var errLate = errors.New("no answer in time")

// Begin starts to read the lists in sources, all at once, each for at most limit. brief: a
// command waits for it, so a list that was late a short time ago gets less. The caller must
// call Finish or Stop.
func (s Syncer) Begin(ctx context.Context, sources []config.Source, limit time.Duration, brief bool) *Reading {
	r := &Reading{lists: make([]fetched, len(sources)), done: make(chan struct{})}
	r.ctx, r.end = context.WithCancel(ctx)
	var wg sync.WaitGroup
	for i, src := range sources {
		one, cut := context.WithCancelCause(r.ctx)
		it := &reading{cut: cut, slow: wasLate(s.Store.Paths, src.ID)}
		r.items = append(r.items, it)
		wg.Go(func() {
			defer cut(nil)
			timer := time.AfterFunc(it.limit(limit, brief), func() { cut(errLate) })
			defer timer.Stop()
			r.lists[i] = s.fetchUntil(one, src)
		})
	}
	go func() {
		wg.Wait()
		close(r.done)
	}()
	return r
}

func (it *reading) limit(limit time.Duration, brief bool) time.Duration {
	if brief && it.slow {
		return min(limit, lateLimit)
	}
	return limit
}

// fetchUntil is fetch that returns soon after ctx has ended, even if the reader hangs.
func (s Syncer) fetchUntil(ctx context.Context, src config.Source) fetched {
	start := time.Now()
	got := make(chan fetched, 1)
	go func() { got <- s.fetch(ctx, src) }()
	var f fetched
	select {
	case f = <-got:
	case <-ctx.Done():
		select {
		case f = <-got:
		case <-time.After(killWait):
			f = fetched{src: src, err: ctx.Err()}
		}
	}
	late := f.err != nil && errors.Is(context.Cause(ctx), errLate)
	if late {
		f.err = fmt.Errorf("cannot load %s: no complete answer within %s", Shown(src), max(time.Since(start).Round(time.Second), time.Second))
	}
	if late || f.err == nil {
		noteLate(s.Store.Paths, src.ID, late)
	}
	return f
}

// Done is closed when all lists are read or given up.
func (r *Reading) Done() <-chan struct{} { return r.done }

// Within gives up the lists that are not read after limit more: a command waits now.
func (r *Reading) Within(limit time.Duration) {
	for _, it := range r.items {
		time.AfterFunc(it.limit(limit, true), func() { it.cut(errLate) })
	}
}

// Stop ends the reading and waits until the programs it started have ended.
func (r *Reading) Stop() {
	r.end()
	<-r.done
}

// Finish waits until r is done and does with each list what its mode says: on applies it,
// notify only looks what it would change. It is an automatic sync, see Auto. If the
// context of Begin was cancelled, nothing changes and its error is returned.
func (s Syncer) Finish(r *Reading) ([]Result, error) {
	<-r.done
	defer r.end()
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	s.Auto = true
	s.Store.Wait = lockWait
	cfg, err := s.Store.Load()
	if err != nil {
		return nil, err
	}
	var out []Result
	var looks []fetched
	var busy error
	for _, f := range r.lists {
		i := cfg.FindSource(f.src.ID)
		if i < 0 {
			continue
		}
		switch cfg.ModeOf(cfg.Sources[i]) {
		case config.SyncNotify:
			looks = append(looks, f)
		case config.SyncOn:
			if busy != nil {
				out = append(out, failed(f, Recall(s.Store.Paths, f.src.ID), busy))
				continue
			}
			res := s.applyOne(f)
			if errors.Is(res.Err, flock.ErrTimeout) {
				busy = res.Err
			}
			out = append(out, res)
		}
	}
	if len(looks) == 0 {
		return out, nil
	}
	if cfg, err = s.Store.Load(); err != nil { // as the lists above have left it
		return out, err
	}
	for _, res := range s.look(cfg, looks) {
		res.Waiting = true
		out = append(out, res)
	}
	return out, nil
}

// lateFile is in the cache: it is no part of what is synced.
func lateFile(p paths.Paths, source string) string {
	return filepath.Join(p.ListCacheDir(), source+".late")
}

func wasLate(p paths.Paths, source string) bool {
	st, err := os.Stat(lateFile(p, source))
	if err != nil {
		return false
	}
	age := time.Since(st.ModTime())
	return age >= 0 && age < lateFor
}

func noteLate(p paths.Paths, source string, late bool) {
	file := lateFile(p, source)
	if !late {
		_ = os.Remove(file)
		return
	}
	if wasLate(p, source) {
		return // from the first time: after lateFor it gets the full time once
	}
	_ = os.Remove(file)
	if os.MkdirAll(filepath.Dir(file), 0o700) == nil {
		_ = os.WriteFile(file, nil, 0o600)
	}
}
