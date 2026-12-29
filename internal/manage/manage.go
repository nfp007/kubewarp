// SPDX-License-Identifier: GPL-3.0-or-later

// Package manage changes the cluster list: the entries in config.yaml and the
// per-cluster kubeconfig files (~/.kube/config.<name>) that belong to them.
//
// Every change reloads config.yaml under a lock, so two menus (or a menu and an import)
// do not overwrite each other's changes. Kubeconfig files hold tokens: delete removes
// only config.<name> itself (a symlink, never its target), rename and create refuse to
// replace anything that exists, including dangling symlinks.
package manage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/flock"
	"github.com/nfp007/kubewarp/internal/importer"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/profile"
	"github.com/nfp007/kubewarp/internal/status"
)

// Store changes the cluster list of one kubewarp setup.
type Store struct {
	Paths paths.Paths
	// Reserved names cannot be cluster names: `kw <name>` would run the subcommand.
	Reserved []string
	// Wait is how long a change waits for another process that changes the config; 0 is
	// 10 seconds.
	Wait time.Duration
}

// Load reads the current config.yaml.
func (s Store) Load() (*config.Config, error) {
	cfg, _, err := config.Load(s.Paths.ConfigFile())
	return cfg, err
}

// errUnchanged ends an update without writing the config.
var errUnchanged = errors.New("unchanged")

// Locked runs fn with the config as it is now while no other process can change it. fn
// saves it itself. fn must not call a method that changes the store: it would wait for
// the same lock.
func (s Store) Locked(fn func(cfg *config.Config) error) error {
	wait := s.Wait
	if wait == 0 {
		wait = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	if err := os.MkdirAll(s.Paths.ConfigDir, 0o700); err != nil {
		return err
	}
	unlock, err := flock.Lock(ctx, s.Paths.ConfigFile()+".lock")
	if err != nil {
		return fmt.Errorf("config is locked by another kubewarp: %w", err)
	}
	defer unlock()
	cfg, err := s.Load()
	if err != nil {
		return err
	}
	return fn(cfg)
}

// Update applies fn to the config under the config lock and saves it (see Locked).
func (s Store) Update(fn func(cfg *config.Config) error) error {
	return s.Locked(func(cfg *config.Config) error {
		if err := fn(cfg); err != nil {
			if errors.Is(err, errUnchanged) {
				return nil
			}
			return err
		}
		return cfg.Save(s.Paths.ConfigFile())
	})
}

func index(cfg *config.Config, name string) (int, error) {
	i := slices.IndexFunc(cfg.Clusters, func(c config.Cluster) bool { return c.Name == name })
	if i < 0 {
		return 0, fmt.Errorf("no cluster %q", name)
	}
	return i, nil
}

// exists reports whether path exists as anything, a dangling symlink included.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// CheckNewName reports why name cannot be used for a new or renamed cluster.
func (s Store) CheckNewName(name string) error {
	if err := config.CheckNewName(name); err != nil {
		return err
	}
	if config.Reserved(s.Reserved, name) {
		return fmt.Errorf("%q is reserved for a command", name)
	}
	cfg, err := s.Load()
	if err != nil {
		return err
	}
	if _, ok := cfg.Find(name); ok {
		return fmt.Errorf("cluster %q already exists", name)
	}
	for _, cl := range cfg.Clusters {
		// Without its file nobody can tell whether both names would be one file.
		if strings.EqualFold(cl.Name, name) && (!exists(s.Paths.KubeConfig(cl.Name)) || importer.SameFile(s.Paths.KubeDir, cl.Name, name)) {
			return fmt.Errorf("cluster %q already exists, and its kubeconfig can be the same file", cl.Name)
		}
	}
	if exists(s.Paths.KubeConfig(name)) {
		return fmt.Errorf("%s already exists", s.Paths.KubeConfig(name))
	}
	return nil
}

// SetCertState records the server certificates the user accepted for name and whether
// kubewarp switched certificate checks off for it.
func (s Store) SetCertState(name string, trusted []string, insecure bool) error {
	return s.Update(func(cfg *config.Config) error {
		i, err := index(cfg, name)
		if err == nil {
			cfg.Clusters[i].Trusted, cfg.Clusters[i].Insecure = trusted, insecure
		}
		return err
	})
}

// AllowProgram records the login program (its ProgramID) the user allowed for name.
func (s Store) AllowProgram(name, id string) error {
	return s.Update(func(cfg *config.Config) error {
		i, err := index(cfg, name)
		if err == nil {
			cfg.Clusters[i].Program = id
		}
		return err
	})
}

// Choose notes that the user has chosen cl, so that its login program may be called (see
// config.Cluster.Unused), and returns it as it is then. cl must still be the same cluster.
func (s Store) Choose(cl config.Cluster) (config.Cluster, error) {
	if !cl.Unused {
		return cl, nil
	}
	err := s.Update(func(cfg *config.Config) error {
		i, err := index(cfg, cl.Name)
		switch {
		case err != nil:
			return err
		case cfg.Clusters[i].ID != cl.ID || cfg.Clusters[i].Source != cl.Source:
			return fmt.Errorf("%s was changed meanwhile; try again", cl.Name)
		case !cfg.Clusters[i].Unused:
			return errUnchanged
		}
		cfg.Clusters[i].Unused = false
		return nil
	})
	if err != nil {
		return cl, err
	}
	cl.Unused = false
	return cl, nil
}

// SetType sets the cluster type (openshift or kubernetes).
func (s Store) SetType(name, typ string) error {
	if !slices.Contains(config.Types, typ) {
		return fmt.Errorf("invalid type %q", typ)
	}
	return s.Update(func(cfg *config.Config) error {
		i, err := index(cfg, name)
		if err == nil {
			cfg.Clusters[i].Type = typ
		}
		return err
	})
}

// SetColor sets the cluster colour.
func (s Store) SetColor(name, color string) error {
	if !slices.Contains(config.Colors, color) {
		return fmt.Errorf("invalid color %q", color)
	}
	return s.Update(func(cfg *config.Config) error {
		i, err := index(cfg, name)
		if err == nil {
			cfg.Clusters[i].Color = color
		}
		return err
	})
}

// Move moves the cluster delta places up (-1) or down (+1); at either end nothing changes.
func (s Store) Move(name string, delta int) error {
	return s.Update(func(cfg *config.Config) error {
		i, err := index(cfg, name)
		if err != nil {
			return err
		}
		j := i + delta
		if j < 0 || j >= len(cfg.Clusters) {
			return nil
		}
		cfg.Clusters[i], cfg.Clusters[j] = cfg.Clusters[j], cfg.Clusters[i]
		return nil
	})
}

// Rename renames the cluster: its kubeconfig file (a symlink is renamed, not its
// target), its entry and its cached status. All under the lock: a sync in between would
// find the cluster without its file. It refuses while a login of the cluster runs or a
// symlink in the kube dir needs the file.
func (s Store) Rename(oldName, newName string) error {
	err := s.Locked(func(cfg *config.Config) error {
		if err := s.CheckNewName(newName); err != nil {
			return err
		}
		i, err := index(cfg, oldName)
		if err != nil {
			return err
		}
		unlock, err := s.LockLogins([]string{oldName, newName})
		if err != nil {
			return err
		}
		defer unlock()
		if err := s.checkLinks(oldName); err != nil {
			return err
		}
		from, to := s.Paths.KubeConfig(oldName), s.Paths.KubeConfig(newName)
		moved := exists(from)
		if moved {
			if err := os.Rename(from, to); err != nil {
				return err
			}
		}
		cfg.Clusters[i].Name = newName
		if err := cfg.Save(s.Paths.ConfigFile()); err != nil {
			if moved {
				if rerr := os.Rename(to, from); rerr != nil {
					return fmt.Errorf("%w; moving %s back failed: %w", err, to, rerr)
				}
			}
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	if e, ok := status.Read(s.Paths.StatusDir(), oldName); ok {
		_ = status.Write(s.Paths.StatusDir(), newName, e)
	}
	_ = status.Remove(s.Paths.StatusDir(), oldName)
	return nil
}

// Clone copies the cluster name as newName and puts the copy below it: one of the user's
// own clusters, whatever the first is, with an ID and a kubeconfig file of its own.
// Without withLogin the copy has only a login program that holds no secret and that a list
// could name too, no other login. The first one does not change.
func (s Store) Clone(name, newName string, withLogin bool) error {
	return s.Locked(func(cfg *config.Config) error {
		i, err := index(cfg, name)
		if err != nil {
			return err
		}
		if err := s.CheckNewName(newName); err != nil {
			return err
		}
		data, err := kubeconfig.Copy(s.Paths.KubeConfig(name), withLogin, profile.PublicExec)
		if err != nil {
			return err
		}
		cl := cfg.Clusters[i]
		cl.Name, cl.ID, cl.Source, cl.Clone = newName, profile.NewID(newName), "", true
		cl.Trusted, cl.Labels = slices.Clone(cl.Trusted), maps.Clone(cl.Labels)
		if !withLogin {
			cl.Program = ""
		}
		if err := s.CreateFile(newName, data); err != nil {
			return err
		}
		_ = status.Remove(s.Paths.StatusDir(), newName)
		cfg.Clusters = slices.Insert(cfg.Clusters, i+1, cl)
		if err := cfg.Save(s.Paths.ConfigFile()); err != nil {
			return errors.Join(err, os.Remove(s.Paths.KubeConfig(newName)))
		}
		return nil
	})
}

// CloneName suggests a name for a copy of name: the first free one of name-2, name-3, …
func (s Store) CloneName(name string) string {
	for i := 2; i < 1000; i++ {
		if n := name + "-" + strconv.Itoa(i); s.CheckNewName(n) == nil {
			return n
		}
	}
	return name
}

// Delete removes the cluster: its entry, its kubeconfig file (only the file or symlink
// config.<name> itself) and its cached status. A cluster of a shared list is noted there,
// so that a sync does not bring it back. It refuses in the same cases as Rename.
func (s Store) Delete(name string) error {
	return s.Locked(func(cfg *config.Config) error {
		i, err := index(cfg, name)
		if err != nil {
			return err
		}
		unlock, err := s.LockLogins([]string{name})
		if err != nil {
			return err
		}
		defer unlock()
		if err := s.checkLinks(name); err != nil {
			return err
		}
		cl := cfg.Clusters[i]
		if j := cfg.FindSource(cl.Source); j >= 0 && cl.ID != "" {
			cfg.Sources[j].Deleted = append(cfg.Sources[j].Deleted, config.Deleted{ID: cl.ID, Name: name})
		}
		cfg.Clusters = slices.Delete(cfg.Clusters, i, i+1)
		if err := cfg.Save(s.Paths.ConfigFile()); err != nil {
			return err
		}
		if err := os.Remove(s.Paths.KubeConfig(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return status.Remove(s.Paths.StatusDir(), name)
	})
}

// Dangling reports whether the cluster's kubeconfig is a symlink whose target is missing.
func (s Store) Dangling(name string) bool {
	p := s.Paths.KubeConfig(name)
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return false
	}
	_, err = os.Stat(p)
	return err != nil
}

// Relink points the cluster's dangling kubeconfig symlink at target.
func (s Store) Relink(name, target string) error {
	if !s.Dangling(name) {
		return errors.New("only a dangling symlink can be relinked")
	}
	if fi, err := os.Stat(target); err != nil {
		return err
	} else if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", target)
	}
	p := s.Paths.KubeConfig(name)
	tmp := filepath.Join(filepath.Dir(p), "."+filepath.Base(p)+".relink")
	_ = os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return status.Remove(s.Paths.StatusDir(), name)
}

// Add appends a cluster whose kubeconfig file already exists.
func (s Store) Add(cl config.Cluster) error {
	if !exists(s.Paths.KubeConfig(cl.Name)) {
		return fmt.Errorf("%s does not exist", s.Paths.KubeConfig(cl.Name))
	}
	return s.Update(func(cfg *config.Config) error {
		for _, have := range cfg.Clusters {
			if have.Name == cl.Name || importer.SameFile(s.Paths.KubeDir, have.Name, cl.Name) {
				return fmt.Errorf("cluster %q already exists", have.Name)
			}
		}
		cfg.Clusters = append(cfg.Clusters, cl)
		return nil
	})
}

// Import adds the kubeconfigs in the kube dir that are not in the list: those in names, or
// all if names is nil. The list is read under the lock, so changes made since the caller
// last looked are kept.
func (s Store) Import(names []string) (importer.Result, error) {
	var res importer.Result
	err := s.Update(func(cfg *config.Config) error {
		had := slices.Clone(cfg.Clusters)
		var err error
		if res, err = importer.Import(cfg, s.Paths.KubeDir, s.Reserved); err != nil {
			return err
		}
		if names != nil {
			res.Added = slices.DeleteFunc(res.Added, func(c config.Cluster) bool { return !slices.Contains(names, c.Name) })
			cfg.Clusters = slices.Concat(had, res.Added)
		}
		if len(res.Added) == 0 {
			return errUnchanged
		}
		return nil
	})
	return res, err
}

// AddServer adds a cluster known only by its API server: it writes a kubeconfig without
// credentials (never over an existing file) and adds cl to the list.
func (s Store) AddServer(cl config.Cluster, server string) error {
	return s.AddFile(cl, kubeconfig.ForServer(cl.Name, server))
}

// SetLogin gives the listed cluster name the login of part.
func (s Store) SetLogin(name string, part kubeconfig.Part) error {
	if err := kubeconfig.SetLogin(s.Paths.KubeConfig(name), part); err != nil {
		return err
	}
	return status.Remove(s.Paths.StatusDir(), name)
}

// AddFile adds the cluster cl with data as its new kubeconfig.
func (s Store) AddFile(cl config.Cluster, data []byte) error {
	if err := s.CheckNewName(cl.Name); err != nil {
		return err
	}
	if err := s.CreateFile(cl.Name, data); err != nil {
		return err
	}
	if err := s.Add(cl); err != nil {
		return errors.Join(err, s.DiscardFile(cl.Name))
	}
	return nil
}

// DiscardFile removes the kubeconfig that CreateFile made for name when the cluster could
// not be added after all. It stays if the list has the cluster by now: another process
// (an import) found the file and added it.
func (s Store) DiscardFile(name string) error {
	return s.Update(func(cfg *config.Config) error {
		if _, err := index(cfg, name); err == nil {
			return errUnchanged
		}
		if err := os.Remove(s.Paths.KubeConfig(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return errUnchanged
	})
}

// Template is the kubeconfig written for a new Kubernetes cluster that the user fills in.
const Template = `apiVersion: v1
kind: Config
clusters: []
contexts: []
current-context: ""
preferences: {}
users: []
`

// CreateFile writes data as the new cluster's kubeconfig (mode 0600). It fails if the
// file exists.
func (s Store) CreateFile(name string, data []byte) error {
	if err := os.MkdirAll(s.Paths.KubeDir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(s.Paths.KubeConfig(name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(f.Name()) // no half a kubeconfig
	}
	return err
}

// Details is what the detail pane shows for one cluster. It is read from files and the
// status cache only, never from the network.
type Details struct {
	File, LinkTarget  string
	Dangling          bool
	Info              kubeconfig.Info
	InfoErr           error
	Status            status.Entry
	HasStatus         bool
	Order, Of         int
	Type, Color, Name string
}

// Details returns the detail pane data of the named cluster.
func (s Store) Details(name string) (Details, error) {
	cfg, err := s.Load()
	if err != nil {
		return Details{}, err
	}
	i, err := index(cfg, name)
	if err != nil {
		return Details{}, err
	}
	cl := cfg.Clusters[i]
	d := Details{Name: cl.Name, Type: cl.Type, Color: cl.ColorOf(), Order: i + 1, Of: len(cfg.Clusters)}
	d.File = s.Paths.KubeConfig(name)
	if t, err := os.Readlink(d.File); err == nil {
		d.LinkTarget = t
	}
	d.Dangling = s.Dangling(name)
	d.Info, d.InfoErr = kubeconfig.Read(d.File)
	d.Status, d.HasStatus = status.Read(s.Paths.StatusDir(), name)
	return d, nil
}
