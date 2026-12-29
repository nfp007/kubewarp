// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/status"
)

// Offer is a list that is not followed yet, with what adding it would do.
type Offer struct {
	Result
	list fetched
}

// Look reads the list of src (see Address) without changing anything of the user's.
func (s Syncer) Look(ctx context.Context, src config.Source) (Offer, error) {
	cfg, err := s.Store.Load()
	if err != nil {
		return Offer{}, err
	}
	f := s.fetch(ctx, src)
	if f.err != nil {
		return Offer{}, f.err
	}
	f.src.ID = f.list.ID
	if err := notFollowed(cfg, f.src); err != nil {
		return Offer{}, err
	}
	cfg.Sources = append(cfg.Sources, f.src)
	p, err := makePlan(s.Store, cfg, f.src, f.list, Memory{}, nil)
	if err != nil {
		return Offer{}, err
	}
	return Offer{Result: p.res, list: f}, nil
}

func notFollowed(cfg *config.Config, src config.Source) error {
	if i := cfg.FindSource(src.ID); i >= 0 {
		return fmt.Errorf("you follow this list already (%s, from %s)", src.ID, Shown(cfg.Sources[i]))
	}
	return nil
}

// Add follows the list of o from now on and applies it as it was shown.
func (s Syncer) Add(o Offer) (Result, error) {
	var res Result
	err := s.Store.Locked(func(cfg *config.Config) error {
		if err := notFollowed(cfg, o.list.src); err != nil {
			return err
		}
		if err := forget(s.Store.Paths, o.list.src.ID); err != nil { // from an earlier time
			return err
		}
		cfg.Sources = append(cfg.Sources, o.list.src)
		// First, so that an interrupted sync is finished by the next one.
		if err := cfg.Save(s.Store.Paths.ConfigFile()); err != nil {
			return err
		}
		res = s.one(cfg, o.list)
		return res.Err
	})
	return res, err
}

// Link lets the list source keep the user's own cluster of l up to date. Its login, name
// and colour stay; the rest comes with the next sync.
func (s Syncer) Link(source, id string, l Link) error {
	return s.Store.Locked(func(cfg *config.Config) error {
		if cfg.FindSource(source) < 0 {
			return fmt.Errorf("you do not follow the list %s", source)
		}
		i := slices.IndexFunc(cfg.Clusters, func(cl config.Cluster) bool { return cl.Name == l.Local })
		if i < 0 {
			return fmt.Errorf("no cluster %q", l.Local)
		}
		if slices.ContainsFunc(cfg.Clusters, func(cl config.Cluster) bool { return owned(cl, source) && cl.ID == id }) {
			return fmt.Errorf("the list has a cluster with the id %s already", id)
		}
		info, err := kubeconfig.Read(s.Store.Paths.KubeConfig(l.Local))
		if err != nil {
			return err
		}
		if !kubeconfig.SameServer(info.Server, l.List.Server) {
			return fmt.Errorf("%s has another server by now", l.Local)
		}
		// Known name and colour: a difference is the user's choice. No server: the list's
		// certificate settings apply.
		mem := Recall(s.Store.Paths, source)
		if mem.Clusters == nil {
			mem.Clusters = map[string]Values{}
		}
		mem.Clusters[id] = Values{Name: l.List.Name, Color: l.List.Color}
		if err := mem.save(s.Store.Paths, source); err != nil {
			return err
		}
		cfg.Clusters[i].ID, cfg.Clusters[i].Source, cfg.Clusters[i].Clone = id, source, false
		return cfg.Save(s.Store.Paths.ConfigFile())
	})
}

// Owned returns the names of the clusters that belong to the list source.
func Owned(cfg *config.Config, source string) []string {
	var out []string
	for _, cl := range cfg.Clusters {
		if owned(cl, source) {
			out = append(out, cl.Name)
		}
	}
	return out
}

// Remove stops following the list source. Its clusters become the user's own, or go to the
// archive. It returns their names.
func (s Syncer) Remove(source string, toArchive bool) ([]string, error) {
	var names []string
	err := s.Store.Locked(func(cfg *config.Config) error {
		i := cfg.FindSource(source)
		if i < 0 {
			return fmt.Errorf("you do not follow the list %s", source)
		}
		now := s.Now()
		if err := s.recoverMoves(cfg, now); err != nil {
			return err
		}
		if err := recallHolders(s.Store.Paths).keep(s.Store.Paths, cfg); err != nil {
			return err
		}
		names = Owned(cfg, source)
		if toArchive {
			p := &plan{src: cfg.Sources[i], was: cfg, cfg: cfg, dirty: true}
			for _, cl := range cfg.Clusters {
				if owned(cl, source) {
					p.drops = append(p.drops, cl)
				}
			}
			for _, cl := range p.drops {
				if by := p.linkTo(s.Store, cfg, cl, func(name string) bool { return slices.Contains(names, name) }); by != "" {
					return fmt.Errorf("%s uses the kubeconfig of %s, which would go to the archive; remove it first, or keep the clusters as your own", by, cl.Name)
				}
			}
			unlock, err := s.lockLogins(p)
			if err != nil {
				return err
			}
			defer unlock()
			if err := s.markUnused(p); err != nil { // is it writable?
				return err
			}
			for _, cl := range p.drops {
				if err := archive(s.Store.Paths, cl, s.Store.Paths.KubeConfig(cl.Name), ReasonRemoved, now); err != nil {
					return err
				}
				_ = status.Remove(s.Store.Paths.StatusDir(), cl.Name)
			}
			cfg.Clusters = slices.DeleteFunc(cfg.Clusters, func(cl config.Cluster) bool { return owned(cl, source) })
		}
		for j := range cfg.Clusters {
			if owned(cfg.Clusters[j], source) {
				cfg.Clusters[j].Source = ""
			}
		}
		noteLate(s.Store.Paths, source, false)
		_ = os.Remove(cacheFile(s.Store.Paths.ListCacheDir(), cfg.Sources[i]))
		cfg.Sources = slices.Delete(cfg.Sources, i, i+1)
		if err := cfg.Save(s.Store.Paths.ConfigFile()); err != nil {
			return err
		}
		return forget(s.Store.Paths, source)
	})
	return names, err
}

// ErrNothing means that no deleted or archived cluster has the name.
var ErrNothing = errors.New("no deleted or archived cluster has this name")

// Restored is what Restore brought back.
type Restored struct {
	Name string
	// List is set for a cluster the user had deleted: the next sync of that list adds it.
	List string
}

// Restore brings back a cluster by its name (or ID): one of a list that the user deleted,
// else the newest one in the archive, as the user's own. as gives that another name.
func (s Syncer) Restore(name, as string) (Restored, error) {
	var out Restored
	err := s.Store.Locked(func(cfg *config.Config) error {
		for i := range cfg.Sources {
			src := &cfg.Sources[i]
			if j := slices.IndexFunc(src.Deleted, func(d config.Deleted) bool { return d.Name == name || d.ID == name }); j >= 0 && as == "" {
				out = Restored{Name: src.Deleted[j].Name, List: src.ID}
				src.Deleted = slices.Delete(slices.Clone(src.Deleted), j, j+1)
				return cfg.Save(s.Store.Paths.ConfigFile())
			}
		}
		found := Archive(s.Store.Paths)
		i := slices.IndexFunc(found, func(a Archived) bool { return a.Name == name || a.ID == name })
		if i < 0 {
			return ErrNothing
		}
		a := found[i]
		to := a.Name
		if as != "" {
			to = as
		}
		if err := s.Store.CheckNewName(to); err != nil {
			return fmt.Errorf("%w; choose another name with --as", err)
		}
		if err := os.MkdirAll(s.Store.Paths.KubeDir, 0o700); err != nil {
			return err
		}
		file := s.Store.Paths.KubeConfig(to)
		if err := moveFile(a.file(), file); err != nil {
			return err
		}
		cfg.Clusters = append(cfg.Clusters, a.cluster(to))
		if err := cfg.Save(s.Store.Paths.ConfigFile()); err != nil {
			return errors.Join(err, moveFile(file, a.file()))
		}
		_ = status.Remove(s.Store.Paths.StatusDir(), to)
		_ = os.Remove(a.base + ".json") // without its file it says nothing
		out = Restored{Name: to}
		return nil
	})
	return out, err
}
