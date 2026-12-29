// SPDX-License-Identifier: GPL-3.0-or-later

// Package teamsync keeps clusters up to date with shared cluster lists.
//
// A cluster belongs to a list only if config.yaml says so: source and id. Every other
// cluster is the user's own and is never changed. The package decides and writes; it
// prints nothing and asks nothing, see Result.
//
// A sync changes several files, and can be interrupted after each of them. The order of
// the writes (see apply) lets the next sync finish the work.
package teamsync

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/flock"
	"github.com/nfp007/kubewarp/internal/fsutil"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/manage"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/profile"
	"github.com/nfp007/kubewarp/internal/status"
)

// Syncer syncs the lists of one kubewarp setup.
type Syncer struct {
	Store manage.Store
	Read  Reader
	Now   func() time.Time
	// Auto is a sync that the user did not ask for. It applies nothing of a list in which a
	// name passes to another cluster (see Change.Took), and reports that as clashes.
	Auto bool

	// written is called after each write with its name (tests); an error stops the sync
	// there, like a crash.
	written func(step string) error
}

// New returns a Syncer that reads with a.
func New(store manage.Store, a Access) Syncer {
	return Syncer{Store: store, Read: a.Read, Now: time.Now}
}

func (s Syncer) step(name string) error {
	if s.written == nil {
		return nil
	}
	return s.written(name)
}

// fetched is a list as read, before anything is locked.
type fetched struct {
	src   config.Source
	list  *profile.Profile
	began time.Time
	err   error
}

func (s Syncer) fetch(ctx context.Context, src config.Source) fetched {
	f := fetched{src: src, began: s.Now()}
	data, err := s.Read(ctx, src)
	if err == nil {
		f.list, err = profile.Parse(data)
		if k, _ := kindOf(src.From); err != nil && k == kindHTTPS && bytes.HasPrefix(bytes.TrimSpace(data), []byte("<")) {
			err = fmt.Errorf("%w; for a Git repository write git+https://…", err)
		}
	}
	switch {
	case err != nil:
		f.err = err
	case f.list.Version < 2:
		f.err = errors.New("the list is of version 1, which has no IDs; write it again with kw export --force")
	case src.ID != "" && f.list.ID != src.ID:
		f.err = fmt.Errorf("the address has another list now (id %s, expected %s)", f.list.ID, src.ID)
	}
	return f
}

// Sync applies all lists, in the order of the config, or only looks what it would do
// (dryRun). A list that cannot be read, or not completely, changes nothing.
func (s Syncer) Sync(ctx context.Context, dryRun bool) ([]Result, error) {
	cfg, err := s.Store.Load()
	if err != nil {
		return nil, err
	}
	lists := make([]fetched, len(cfg.Sources))
	var wg sync.WaitGroup
	for i, src := range cfg.Sources {
		wg.Go(func() { lists[i] = s.fetch(ctx, src) })
	}
	wg.Wait()
	if errors.Is(ctx.Err(), context.Canceled) { // by the user: nothing has changed yet
		return nil, ctx.Err()
	}
	if dryRun {
		return s.look(cfg, lists), nil
	}
	out := make([]Result, 0, len(lists))
	for _, f := range lists {
		out = append(out, s.applyOne(f))
	}
	return out, nil
}

// applyOne applies one list to the config as it is now.
func (s Syncer) applyOne(f fetched) (res Result) {
	err := s.Store.Locked(func(cfg *config.Config) error {
		i := cfg.FindSource(f.src.ID)
		if i < 0 { // removed while it was read
			res = Result{Source: f.src}
			return nil
		}
		f.src = cfg.Sources[i]
		res = s.one(cfg, f)
		return nil
	})
	if err != nil {
		return failed(f, Recall(s.Store.Paths, f.src.ID), err)
	}
	return res
}

func failed(f fetched, mem Memory, err error) Result {
	return Result{Source: f.src, Title: mem.Name, Err: err}
}

// look plans without writing. A list sees what those before it would do.
func (s Syncer) look(cfg *config.Config, lists []fetched) []Result {
	held := recallHolders(s.Store.Paths)
	held.see(cfg)
	var out []Result
	var done ahead
	for _, f := range lists {
		mem := Recall(s.Store.Paths, f.src.ID)
		if f.err != nil {
			out = append(out, failed(f, mem, f.err))
			continue
		}
		p, err := makePlan(s.Store, cfg, f.src, f.list, mem, done)
		if err != nil {
			out = append(out, failed(f, mem, err))
			continue
		}
		done = p.then(s.Store, cfg)
		cfg = p.cfg
		held.mark(p.res.Changes, f.src.ID)
		out = append(out, p.res)
	}
	return out
}

// one applies one list. The config is locked.
func (s Syncer) one(cfg *config.Config, f fetched) Result {
	paths := s.Store.Paths
	mem := Recall(paths, f.src.ID)
	now := s.Now()
	held := recallHolders(paths)
	// Before anything changes: also what frees a name in another way is noticed then.
	if err := held.keep(paths, cfg); err != nil && f.err == nil {
		return failed(f, mem, err)
	}
	if f.err != nil {
		mem.Error = clean.Text(f.err.Error())
		_ = mem.save(paths, f.src.ID) // only for kw sync list
		return failed(f, mem, f.err)
	}
	if mem.Read.After(f.began) && !mem.Read.After(now) {
		// Another sync has read the list after this one and applied it.
		return Result{Source: f.src, Title: mem.Name}
	}
	if err := s.recoverMoves(cfg, now); err != nil {
		return failed(f, mem, err)
	}
	p, err := makePlan(s.Store, cfg, f.src, f.list, mem, nil)
	if err == nil {
		took := held.mark(p.res.Changes, f.src.ID)
		known(took, mem)
		known(p.res.Clashes, mem)
		if s.Auto && len(took) > 0 {
			mem.Clashes, mem.Error = nil, ""
			for _, c := range took {
				mem.Clashes = append(mem.Clashes, c.Name+": "+c.Text)
			}
			_ = mem.save(paths, f.src.ID)
			return Result{Source: f.src, Title: p.res.Title, Clashes: took, Held: true}
		}
		mem.Read = f.began
		if err = s.apply(p, mem, now); err == nil {
			_ = held.keep(paths, p.cfg) // else the next sync does it
		}
	}
	if err != nil {
		if m := Recall(paths, f.src.ID); m.Error != err.Error() {
			m.Error = clean.Text(err.Error())
			_ = m.save(paths, f.src.ID)
		}
		return failed(f, mem, err)
	}
	return p.res
}

// known marks the clashes that the last sync found as well.
func known(clashes []Clash, mem Memory) {
	for i := range clashes {
		c := &clashes[i]
		c.Known = slices.Contains(mem.Clashes, c.Name+": "+c.Text)
	}
}

// apply carries out p. The order matters if it is interrupted:
//
//  0. The config is saved as it is, but with the clusters that get another server or login
//     marked as unused: no check may call a login program for them from here on. If it
//     cannot be written, nothing changes.
//  1. The target values are noted as pending: what a kubeconfig has of them later is
//     known not to be the user's change.
//  2. Kubeconfigs of removed clusters go to the archive. Their entries follow in 5; an
//     entry without a file is removed all the same.
//  3. Servers and certificates change in the kubeconfigs, each in one write. A new server
//     gets the list's login in the same write; on the same server that is a write of its own.
//  4. Files of renamed clusters move to names with their ID. From there the next sync
//     moves them to whatever name the config has for that ID.
//  5. The config is saved, in one write.
//  6. The renamed files get their names.
//  7. New clusters get their kubeconfigs. The next sync creates missing ones.
//  8. The values are remembered.
func (s Syncer) apply(p *plan, mem Memory, now time.Time) error {
	paths := s.Store.Paths
	if err := p.cfg.Validate(); err != nil {
		return err
	}
	unlock, err := s.lockLogins(p)
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.markUnused(p); err != nil {
		return err
	}

	mem.Name, mem.Error = p.res.Title, ""
	if len(p.drops)+len(p.conns)+len(p.execs)+len(p.moves)+len(p.adds) > 0 {
		mem.Clusters, mem.Pending = p.base, p.last
		if err := mem.save(paths, p.src.ID); err != nil {
			return err
		}
		if err := s.step("pending"); err != nil {
			return err
		}
	}
	for _, cl := range p.drops {
		if err := archive(paths, cl, paths.KubeConfig(cl.Name), ReasonRemoved, now); err != nil {
			return err
		}
		if err := s.step("archive"); err != nil {
			return err
		}
	}
	for _, c := range p.conns {
		file := paths.KubeConfig(c.before.Name)
		if c.move {
			discard := func() {}
			err = kubeconfig.MoveServer(file, c.from, connection(c.to), func(old []byte) (err error) {
				discard, err = archiveCopy(paths, c.before, old, ReasonServer, now)
				return err
			})
			if err != nil {
				discard()
			}
		} else {
			err = kubeconfig.SetTLS(file, c.from, c.ca, c.to.Insecure)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", c.before.Name, err)
		}
		if err := s.step("connection"); err != nil {
			return err
		}
	}
	for _, e := range p.execs {
		if err := kubeconfig.SetExec(paths.KubeConfig(e.name), e.server, []*kubeconfig.Exec{e.was}, e.to); err != nil {
			return fmt.Errorf("%s: %w", e.name, err)
		}
		if err := s.step("login"); err != nil {
			return err
		}
	}
	for _, m := range p.moves {
		if file := paths.KubeConfig(m.from); exists(file) {
			if err := moveKept(file, parked(paths, p.src.ID, m.id)); err != nil {
				return err
			}
		}
		if err := s.step("park"); err != nil {
			return err
		}
	}
	if p.dirty {
		if err := p.cfg.Save(paths.ConfigFile()); err != nil {
			return errors.Join(err, s.recoverFromDisk(now))
		}
		if err := s.step("config"); err != nil {
			return err
		}
	}
	for _, name := range p.touched() {
		_ = status.Remove(paths.StatusDir(), name) // it may describe another cluster now
	}
	for _, c := range p.res.Changes {
		if c.Recheck {
			_ = status.Remove(paths.StatusDir(), c.Name)
		}
	}
	for _, m := range p.moves {
		if file := parked(paths, p.src.ID, m.id); exists(file) {
			if err := moveKept(file, paths.KubeConfig(m.to)); err != nil {
				return err
			}
		}
		if err := s.step("rename"); err != nil {
			return err
		}
	}
	for _, a := range p.adds {
		if err := s.create(p, a); err != nil {
			return fmt.Errorf("%s: %w", a.name, err)
		}
		if err := s.step("create"); err != nil {
			return err
		}
	}
	mem.Clusters, mem.Pending, mem.Synced = p.last, nil, now
	mem.Clashes = nil
	for _, c := range p.res.Clashes {
		mem.Clashes = append(mem.Clashes, c.Name+": "+c.Text)
	}
	mem.note(p.res.Changes, now)
	fsutil.TidyTemp(paths.KubeDir)
	fsutil.TidyTemp(paths.ConfigDir)
	return errors.Join(mem.save(paths, p.src.ID), tidyArchive(paths, now))
}

// markUnused is step 0 of apply. It is needed only before kubeconfigs change.
func (s Syncer) markUnused(p *plan) error {
	if !p.dirty || len(p.drops)+len(p.conns)+len(p.execs)+len(p.moves) == 0 {
		return nil
	}
	first := *p.was
	first.Clusters = slices.Clone(first.Clusters)
	mark := func(name string) {
		for i := range first.Clusters {
			if cl := &first.Clusters[i]; cl.Name == name {
				cl.Unused = true
			}
		}
	}
	for _, c := range p.conns {
		if c.move {
			mark(c.before.Name)
		}
	}
	for _, e := range p.execs {
		mark(e.name)
	}
	if err := first.Save(s.Store.Paths.ConfigFile()); err != nil {
		return err
	}
	return s.step("mark")
}

// create writes the kubeconfig of a new cluster. If another program has put a file there
// meanwhile, it is not the list's: the entry goes again.
func (s Syncer) create(p *plan, a add) error {
	file := s.Store.Paths.KubeConfig(a.name)
	if exists(file) && noFile(file) { // empty, see noFile
		if err := os.Remove(file); err != nil {
			return err
		}
	}
	err := s.Store.CreateFile(a.name, kubeconfig.ForCluster(a.name, connection(a.to)))
	if !errors.Is(err, fs.ErrExist) {
		return err
	}
	p.cfg.Clusters = slices.DeleteFunc(p.cfg.Clusters, func(cl config.Cluster) bool { return owned(cl, p.src.ID) && cl.ID == a.id })
	delete(p.last, a.id)
	p.res.Changes = slices.DeleteFunc(p.res.Changes, func(c Change) bool { return c.ID == a.id })
	p.res.Clashes = append(p.res.Clashes, Clash{ID: a.id, Name: a.name, Text: fmt.Sprintf("not added: %s was created meanwhile", file)})
	return p.cfg.Save(s.Store.Paths.ConfigFile())
}

// touched returns the names whose kubeconfig changes, those before and after.
func (p *plan) touched() []string {
	var out []string
	for _, cl := range p.drops {
		out = append(out, cl.Name)
	}
	for _, c := range p.conns {
		out = append(out, c.before.Name)
	}
	for _, e := range p.execs {
		out = append(out, e.name)
	}
	for _, m := range p.moves {
		out = append(out, m.from, m.to)
	}
	for _, a := range p.adds {
		out = append(out, a.name)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// lockLogins makes sure that no login runs for a cluster whose file changes: oc writes the
// token to the path it started with, which may be another cluster's afterwards. It does
// not wait, as a login can take minutes.
func (s Syncer) lockLogins(p *plan) (unlock func(), err error) {
	var held []func()
	var files []fs.FileInfo
	unlock = func() {
		for _, u := range held {
			u()
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // one try
	for _, name := range p.touched() {
		file := s.Store.Paths.LockFile("login", name)
		// On some file systems prod and Prod have one lock file.
		if st, err := os.Stat(file); err == nil && slices.ContainsFunc(files, func(f fs.FileInfo) bool { return os.SameFile(f, st) }) {
			continue
		}
		u, err := flock.Lock(ctx, file)
		if err != nil {
			unlock()
			if errors.Is(err, flock.ErrTimeout) {
				return nil, fmt.Errorf("a login of %s is running: nothing was changed; sync again when it has ended", name)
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

// parkedPrefix starts the names of files that are being renamed. It is no config.<name>,
// so nothing takes them for a cluster.
const parkedPrefix = ".kubewarp-move."

func parked(p paths.Paths, source, id string) string {
	return filepath.Join(p.KubeDir, parkedPrefix+source+"."+id)
}

// fileOf returns the kubeconfig of cl, also if a sync was interrupted while renaming it. A
// sync has finished that before it plans; a dry run has not.
func fileOf(p paths.Paths, cl config.Cluster) string {
	file := p.KubeConfig(cl.Name)
	if cl.ID != "" && cl.Source != "" && !exists(file) {
		if moving := parked(p, cl.Source, cl.ID); exists(moving) {
			return moving
		}
	}
	return file
}

// moveKept renames a kubeconfig in its directory, mode included, but never over a file.
func moveKept(from, to string) error {
	if exists(to) {
		return fmt.Errorf("cannot rename %s: %s exists", from, to)
	}
	return os.Rename(from, to)
}

func (s Syncer) recoverFromDisk(now time.Time) error {
	cfg, err := s.Store.Load()
	if err != nil {
		return err
	}
	return s.recoverMoves(cfg, now)
}

// recoverMoves finishes the renames of an interrupted sync: each file goes to the name
// that the config has for its cluster. One whose cluster is gone, or whose name has a new
// file, goes to the archive.
func (s Syncer) recoverMoves(cfg *config.Config, now time.Time) error {
	entries, err := os.ReadDir(s.Store.Paths.KubeDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), parkedPrefix)
		source, id, ok2 := strings.Cut(rest, ".")
		if !ok || !ok2 || !config.ValidID(source) || !config.ValidID(id) {
			continue
		}
		file := filepath.Join(s.Store.Paths.KubeDir, e.Name())
		i := slices.IndexFunc(cfg.Clusters, func(cl config.Cluster) bool { return owned(cl, source) && cl.ID == id })
		if i >= 0 && !exists(s.Store.Paths.KubeConfig(cfg.Clusters[i].Name)) {
			if err := os.Rename(file, s.Store.Paths.KubeConfig(cfg.Clusters[i].Name)); err != nil {
				return err
			}
			continue
		}
		cl := config.Cluster{Name: id, Type: config.TypeKubernetes, ID: id, Source: source, Unused: true}
		if i >= 0 {
			cl = cfg.Clusters[i]
		}
		if err := archive(s.Store.Paths, cl, file, ReasonLost, now); err != nil {
			return err
		}
	}
	return nil
}

// String is the change in one line.
func (c Change) String() string {
	out := c.Name
	switch c.Kind {
	case Added:
		out += ": added, " + c.Server
	case Removed:
		out += ": removed"
	case Changed:
	}
	sep := ": "
	if c.Kind != Changed {
		sep = ", "
	}
	if len(c.What) > 0 {
		out += sep + strings.Join(c.What, ", ")
	}
	return clean.Line(out)
}
