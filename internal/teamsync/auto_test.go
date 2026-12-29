// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/flock"
)

// auto is an automatic sync of all lists.
func (tm *team) auto() []Result {
	tm.t.Helper()
	res, err := tm.s.Finish(tm.s.Begin(context.Background(), tm.cfg().Sources, 5*time.Second, true))
	if err != nil {
		tm.t.Fatal(err)
	}
	return res
}

func (tm *team) held(name string) {
	tm.t.Helper()
	before := tm.snapshot()
	res := tm.auto()
	last := res[len(res)-1]
	if !last.Held || len(last.Clashes) != 1 || last.Clashes[0].Name != name || len(last.Changes) > 0 || tm.snapshot() != before {
		tm.t.Errorf("want %s held back: %+v", name, res)
	}
}

func (tm *team) source(id, clusters string) {
	tm.t.Helper()
	cfg := tm.cfg()
	file := tm.h.Write(tm.t, id+".yaml", strings.Replace(head, src, id, 1)+clusters)
	if cfg.FindSource(id) < 0 {
		cfg.Sources = append(cfg.Sources, config.Source{ID: id, From: file})
	}
	if err := cfg.Save(tm.p.ConfigFile()); err != nil {
		tm.t.Fatal(err)
	}
}

func (tm *team) mode(mode string, of ...string) {
	tm.t.Helper()
	cfg := tm.cfg()
	cfg.Sync.Mode = mode
	for i := range of {
		cfg.Sources[i].Mode = of[i]
	}
	if err := cfg.Save(tm.p.ConfigFile()); err != nil {
		tm.t.Fatal(err)
	}
}

// A name stays with the cluster that had it last, however it became free and whenever.
func TestNamePassesOnLater(t *testing.T) {
	start := c("one", "prod") + c("two", "dev")
	for name, tt := range map[string]struct {
		between func(tm *team)
		then    string
	}{
		"removed in an earlier sync": {func(tm *team) { tm.list(c("two", "dev")); tm.auto() }, c("two", "dev") + c("new", "prod")},
		"renamed in an earlier sync": {func(tm *team) { tm.list(c("one", "live") + c("two", "dev")); tm.auto() }, c("one", "live") + c("two", "prod")},
		"other case":                 {func(tm *team) { tm.list(c("two", "dev")); tm.auto() }, c("two", "dev") + c("new", "Prod")},
		"renamed by the user": {func(tm *team) {
			if err := tm.s.Store.Rename("prod", "mine2"); err != nil {
				tm.t.Fatal(err)
			}
		}, start + c("new", "x") + c("new2", "prod2")},
		"deleted by the user": {func(tm *team) {
			if err := tm.s.Store.Delete("prod"); err != nil {
				tm.t.Fatal(err)
			}
		}, c("two", "dev") + c("new", "prod")},
		"another list": {func(tm *team) {
			tm.source("other-222222", c("x", "x"))
			tm.auto()
			tm.list(c("two", "dev"))
			tm.source("other-222222", c("x", "x")+c("new", "prod"))
			tm.auto() // the first list gives the name up in the same sync
		}, c("two", "dev")},
	} {
		t.Run(name, func(t *testing.T) {
			tm := newTeam(t, start)
			tt.between(tm)
			tm.list(tt.then)
			if name == "renamed by the user" {
				if res := tm.auto(); res[0].Held || res[0].Err != nil { // the list still has prod: nothing passes on
					t.Fatalf("%+v", res)
				}
				tm.list(strings.Replace(tt.then, "name: prod\n", "name: p\n", 1) + c("new3", "prod"))
			}
			want := "prod"
			if name == "other case" {
				want = "Prod"
			}
			tm.held(want)
			tm.held(want) // and stays so
			res, err := tm.s.Sync(context.Background(), true)
			if err != nil || res[len(res)-1].Changes[len(res[len(res)-1].Changes)-1].Took != true {
				t.Errorf("a dry run does not say it: %+v %v", res, err)
			}
			if res, err = tm.s.Sync(context.Background(), false); err != nil || res[len(res)-1].Err != nil {
				t.Fatalf("%+v %v", res, err)
			}
			if tm.get(want).Source == "" {
				t.Error("kw sync did not apply it")
			}
			for _, r := range tm.auto() {
				if len(r.Clashes)+len(r.Changes) > 0 {
					t.Errorf("again: %+v", r)
				}
			}
		})
	}
}

// The same cluster may get its old name back.
func TestNameComesBack(t *testing.T) {
	tm := newTeam(t, c("one", "prod")+c("two", "dev"))
	for _, list := range []string{c("one", "live") + c("two", "dev"), c("one", "prod") + c("two", "dev"), c("two", "dev"), c("one", "prod") + c("two", "dev")} {
		tm.list(list)
		if res := tm.auto()[0]; res.Held || res.Err != nil || len(res.Changes) != 1 {
			t.Fatalf("%s: %+v", list, res)
		}
	}
}

func TestAutoModes(t *testing.T) {
	tm := newTeam(t, c("one", "a"))
	tm.source("other-222222", c("two", "b"))
	tm.source("third-222222", c("three", "c"))

	// on, notify, off in one sync; the setting of a list wins over the general one.
	tm.mode("off", "on", "notify", "")
	tm.list(c("one", "a2"))
	res := tm.auto()
	if len(res) != 2 || res[0].Waiting || len(res[0].Changes) != 1 || !res[1].Waiting || len(res[1].Changes) != 1 || tm.names() != "mine,a2" {
		t.Errorf("%+v %s", res, tm.names())
	}
	// notify writes nothing: the next one says it again.
	tm.mode("notify", "", "", "")
	tm.list(c("one", "a3"))
	before := tm.snapshot() + memory(tm)
	for range 2 {
		n := 0
		for _, r := range tm.auto() {
			if n += len(r.Changes); !r.Waiting {
				t.Errorf("%+v", r)
			}
		}
		if n != 3 || tm.snapshot()+memory(tm) != before {
			t.Errorf("notify: %d changes, or it wrote something", n)
		}
	}
	// The look sees what an applied list has just done.
	tm.mode("on", "", "notify", "off")
	tm.source("other-222222", c("two", "a3"))
	if res = tm.auto(); len(res) != 2 || len(res[1].Changes) != 0 || len(res[1].Clashes) != 1 || !strings.Contains(res[1].Clashes[0].Text, "belongs to a cluster of the list "+src) {
		t.Errorf("%+v", res)
	}
}

func memory(tm *team) string {
	out := ""
	for _, f := range []string{src, "other-222222", "third-222222", ".names"} {
		if file := filepath.Join(tm.p.SyncDir(), f+".json"); exists(file) {
			out += f + readFile(tm.t, file)
		}
	}
	return out
}

// Clashes found before are marked, so that they need not be shown again.
func TestKnownClashes(t *testing.T) {
	tm := newTeam(t, c("one", "a"))
	tm.list(c("one", "a") + c("x", "mine"))
	for i, known := range []bool{false, true} {
		if res := tm.auto()[0]; len(res.Clashes) != 1 || res.Clashes[0].Known != known {
			t.Errorf("%d: %+v", i, res)
		}
	}
	tm.list(c("one", "a") + c("x", "mine") + c("y", "y", "server: https://mine.example.com"))
	if res := tm.auto()[0]; len(res.Clashes) != 2 || !res.Clashes[0].Known || res.Clashes[1].Known {
		t.Errorf("%+v", res)
	}
}

// Dead lists: their time is short, all are read at once, and the others are applied.
func TestAutoDeadlines(t *testing.T) {
	tm, w := webTeam(t)
	stop := make(chan struct{})
	defer close(stop)
	w.set(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	})
	tm.source("other-222222", c("lab", "lab"))
	tm.source("third-222222", c("x", "x"))
	hang := make(chan struct{})
	defer close(hang)
	inner := tm.s.Read
	tm.s.Read = func(ctx context.Context, src config.Source) ([]byte, error) {
		if src.ID == "third-222222" {
			<-hang // like a file on a server that is gone: no context helps
		}
		return inner(ctx, src)
	}
	begin := func(limit time.Duration, brief bool) ([]Result, time.Duration) {
		start := time.Now()
		res, err := tm.s.Finish(tm.s.Begin(context.Background(), tm.cfg().Sources, limit, brief))
		if err != nil {
			t.Fatal(err)
		}
		return res, time.Since(start)
	}
	res, took := begin(1200*time.Millisecond, true)
	if took > 1200*time.Millisecond+killWait+500*time.Millisecond {
		t.Errorf("took %s", took)
	}
	if res[0].Err == nil || res[1].Err != nil || res[2].Err == nil || tm.names() != "mine,lab" {
		t.Errorf("%+v %s", res, tm.names())
	}
	if !strings.Contains(res[0].Err.Error(), "no complete answer within 1s") {
		t.Errorf("%v", res[0].Err)
	}
	tm.noToken(res[0].Err.Error())

	// Late once: a command gives it a second for a while, the menu its full time.
	tm.s.Read = func(ctx context.Context, src config.Source) ([]byte, error) {
		if src.ID == "third-222222" {
			return nil, errors.New("no")
		}
		return inner(ctx, src)
	}
	if _, took = begin(5*time.Second, true); took > 2*time.Second {
		t.Errorf("late again: %s", took)
	}
	if _, took = begin(1800*time.Millisecond, false); took < 1700*time.Millisecond {
		t.Errorf("the menu gave up after %s", took)
	}
	if !wasLate(tm.p, src) {
		t.Error("not noted as late")
	}
	w.list(head + c("prod", "prod"))
	if res, _ = begin(5*time.Second, true); res[0].Err != nil || wasLate(tm.p, src) {
		t.Errorf("answers again: %+v", res[0])
	}
}

func TestAutoStopped(t *testing.T) {
	tm, w := webTeam(t)
	w.set(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	before := tm.snapshot()
	r := tm.s.Begin(context.Background(), tm.cfg().Sources, 10*time.Second, false)
	start := time.Now()
	r.Stop()
	if _, err := tm.s.Finish(r); !errors.Is(err, context.Canceled) || tm.snapshot() != before || time.Since(start) > time.Second || exists(memoryFile(tm.p, src)) {
		t.Errorf("%v after %s", err, time.Since(start))
	}
	if wasLate(tm.p, src) {
		t.Error("stopped by the user, but noted as late")
	}
	// A command that takes over waits only a little longer.
	r = tm.s.Begin(context.Background(), tm.cfg().Sources, 10*time.Second, false)
	start = time.Now()
	r.Within(300 * time.Millisecond)
	if res, err := tm.s.Finish(r); err != nil || res[0].Err == nil || time.Since(start) > time.Second {
		t.Errorf("%+v %v after %s", res, err, time.Since(start))
	}
}

// Another kubewarp holds the config: an automatic sync does not wait long, and not for
// each list again.
func TestAutoBusy(t *testing.T) {
	tm := newTeam(t, c("one", "a"))
	tm.source("other-222222", c("two", "b"))
	unlock, err := flock.Lock(context.Background(), tm.p.ConfigFile()+".lock")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	start := time.Now()
	res := tm.auto()
	if d := time.Since(start); d > 1500*time.Millisecond || res[0].Err == nil || res[1].Err == nil {
		t.Errorf("%s %+v", d, res)
	}
}
