// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/manage"
	"github.com/nfp007/kubewarp/internal/profile"
)

// Result is what a sync did, or would do, with one list.
type Result struct {
	Source  config.Source
	Title   string // name of the list
	Changes []Change
	Clashes []Clash
	Notes   []string // for whoever looks after the list
	Err     error    // why the list was not applied
	// Waiting: the list was only looked at (Syncer.Finish, mode notify).
	Waiting bool
	// Held: an automatic sync applied nothing of the list, because of names that pass on.
	Held bool
}

// Kind is the kind of a Change.
type Kind int

// Kinds of changes.
const (
	Added Kind = iota
	Changed
	Removed
)

// Change is what happened to one cluster.
type Change struct {
	Kind   Kind
	ID     string
	Name   string // now
	Old    string // before
	Server string
	What   []string
	// ServerChanged: it is on another server now, and its login was removed.
	ServerChanged bool
	// Insecure: it is used without certificate checks from now on.
	Insecure bool
	// Took: until this sync, Name was the name of another cluster. A terminal that has it
	// selected uses the same file, so it talks to this cluster from now on.
	Took bool
	// Recheck: what an earlier check said about it does not count any more.
	Recheck bool
}

// Clash is a cluster where the list and the user disagree: the user's side stays.
type Clash struct {
	ID, Name string // in the list
	Text     string
	// Link is set if a cluster of the user's own has the same server: see Syncer.Link.
	Link *Link
	// Known: the last sync found it too.
	Known bool
}

// Link is an offer to let a list keep one of the user's own clusters up to date.
type Link struct {
	Local string // its name
	List  Values
}

// plan is everything one sync of one list changes. Making it writes nothing.
type plan struct {
	src   config.Source
	was   *config.Config    // as it is
	cfg   *config.Config    // as it will be
	dirty bool              // cfg differs from the one on disk
	last  map[string]Values // to remember afterwards
	base  map[string]Values // what is there now, of what lists said earlier
	drops []config.Cluster  // as they are now
	conns []conn
	execs []setLogin
	moves []move
	adds  []add
	ahead ahead
	res   Result
}

// ahead is what lists before this one would do to the files, by cluster name. Only a dry
// run needs it: a sync has done it already.
type ahead map[string]struct {
	file   string // where the kubeconfig still is; "" is nowhere
	server string // the new one
}

// file returns the kubeconfig of cl, wherever an unfinished rename has left it.
func (p *plan) file(store manage.Store, cl config.Cluster) string {
	if a, ok := p.ahead[cl.Name]; ok {
		return a.file
	}
	return fileOf(store.Paths, cl)
}

// server returns the API server of cl, "" if it cannot be read.
func (p *plan) server(store manage.Store, cl config.Cluster) string {
	if a := p.ahead[cl.Name]; a.server != "" {
		return a.server
	}
	info, err := kubeconfig.Read(p.file(store, cl))
	if err != nil {
		return ""
	}
	return info.Server
}

// then is ahead for the list after p.
func (p *plan) then(store manage.Store, before *config.Config) ahead {
	out := maps.Clone(p.ahead)
	if out == nil {
		out = ahead{}
	}
	files := map[string]string{}
	for _, cl := range before.Clusters {
		files[cl.Name] = p.file(store, cl)
	}
	for _, cl := range p.drops {
		out[cl.Name] = ahead{}[""]
	}
	for _, c := range p.conns {
		a := out[c.before.Name]
		a.file, a.server = files[c.before.Name], c.to.Server
		out[c.before.Name] = a
	}
	was := maps.Clone(out)
	for _, m := range p.moves {
		out[m.from] = ahead{}[""]
	}
	for _, m := range p.moves {
		a := was[m.from]
		a.file = files[m.from]
		out[m.to] = a
	}
	for _, n := range p.adds {
		a := ahead{}[""]
		a.server = n.to.Server
		out[n.name] = a
	}
	return out
}

// conn changes how the cluster is reached, in its kubeconfig.
type conn struct {
	before config.Cluster
	from   string // the server now
	to     Values
	move   bool // to another server: without the login
	ca     func(have []byte) []byte
}

// setLogin changes the login of the cluster in its kubeconfig, on the same server.
type setLogin struct {
	name   string // before a rename
	server string
	was    *kubeconfig.Exec // what may be replaced; nil: only an empty login
	to     *kubeconfig.Exec // nil: none
}

type move struct{ id, from, to string }

type add struct {
	id   string
	name string
	to   Values
}

func connection(v Values) kubeconfig.Connection {
	return kubeconfig.Connection{Server: v.Server, CA: []byte(v.CA), Insecure: v.Insecure, Login: v.Login.Exec()}
}

func owned(cl config.Cluster, source string) bool { return cl.ID != "" && cl.Source == source }

func (p *plan) clash(c profile.Cluster, name, format string, a ...any) {
	if name == "" {
		name = c.Name
	}
	p.res.Clashes = append(p.res.Clashes, Clash{ID: c.ID, Name: name, Text: fmt.Sprintf(format, a...)})
}

// makePlan compares the list with cfg, the kubeconfigs and what is remembered. src is one
// of cfg.Sources.
func makePlan(store manage.Store, cfg *config.Config, src config.Source, list *profile.Profile, mem Memory, before ahead) (*plan, error) {
	next := *cfg
	next.Clusters, next.Sources = slices.Clone(cfg.Clusters), slices.Clone(cfg.Sources)
	p := &plan{src: src, was: cfg, cfg: &next, last: map[string]Values{}, base: map[string]Values{}, ahead: before}
	p.res = Result{Source: src, Title: list.Name, Notes: list.Notes}

	want := map[string]profile.Cluster{}
	for _, c := range list.Clusters {
		want[c.ID] = c
	}
	changes := map[string]*Change{}
	dropped := map[string]string{} // name → why
	seen := map[string]bool{}
	for _, cl := range cfg.Clusters {
		if !owned(cl, src.ID) {
			continue
		}
		if seen[cl.ID] {
			return nil, fmt.Errorf("two clusters in your config.yaml have the id %s: remove the id and source of one", cl.ID)
		}
		seen[cl.ID] = true
		if c, ok := want[cl.ID]; !ok || c.Retired() {
			dropped[cl.Name] = "no longer in the list"
			if ok {
				dropped[cl.Name] = "retired"
			}
		}
	}
	// One that has to stay can be linked to another one: until nothing changes.
	for again := true; again; {
		again = false
		for _, cl := range cfg.Clusters {
			if dropped[cl.Name] == "" {
				continue
			}
			if by := p.linkTo(store, cfg, cl, func(name string) bool { return dropped[name] != "" }); by != "" {
				p.clash(profile.Cluster{ID: cl.ID}, cl.Name, "%s, but %s uses its kubeconfig, so it stays", dropped[cl.Name], by)
				delete(dropped, cl.Name)
				again = true
			}
		}
	}
	for _, cl := range cfg.Clusters {
		if why := dropped[cl.Name]; why != "" {
			p.drops = append(p.drops, cl)
			p.res.Changes = append(p.res.Changes, Change{Kind: Removed, ID: cl.ID, Name: cl.Name, Old: cl.Name, What: []string{why}})
		}
	}
	p.cfg.Clusters = slices.DeleteFunc(p.cfg.Clusters, func(cl config.Cluster) bool { return dropped[cl.Name] != "" })

	// Clusters that stay. Their names come after all others are known.
	rename := map[int]string{} // index in p.cfg.Clusters → new name
	missing := map[int]bool{}  // without a kubeconfig
	for i := range p.cfg.Clusters {
		cl := &p.cfg.Clusters[i]
		if !owned(*cl, src.ID) {
			continue
		}
		c := want[cl.ID]
		last, known := mem.Clusters[cl.ID]
		if known {
			p.last[cl.ID], p.base[cl.ID] = last, last
		}
		if c.ID == "" || c.Retired() {
			continue // it could not be removed
		}
		ch := &Change{Kind: Changed, ID: cl.ID, Name: cl.Name, Old: cl.Name, Server: c.Server}
		changes[cl.ID] = ch
		now := valuesOf(c)
		p.fields(cl, c, last, ch)
		if !p.connect(store, cfg, cl, c, mem, ch) {
			// A clash: remember the values it had, so that it is found again.
			now.Server, now.CA, now.Insecure, now.Login = last.Server, last.CA, last.Insecure, last.Login
		} else if !p.login(store, cfg, cl, c, mem, ch) {
			now.Login = last.Login
		}
		missing[i] = noFile(p.file(store, *cl))
		pend, ok := mem.Pending[cl.ID]
		if base := p.base[cl.ID]; ok && cl.Name == pend.Name {
			base.Name = pend.Name
			p.base[cl.ID] = base
		}
		if last.Name == "" || cl.Name == last.Name || ok && cl.Name == pend.Name {
			if cl.Name != c.Name {
				rename[i] = c.Name
			}
		} // else: the user gave it another name
		p.last[cl.ID] = now
	}
	p.rename(store, cfg, rename, want, dropped, changes)
	for i := range p.cfg.Clusters {
		if cl := p.cfg.Clusters[i]; missing[i] {
			p.adds = append(p.adds, add{cl.ID, cl.Name, valuesOf(want[cl.ID])})
			changes[cl.ID].Recheck = true
			what := "its kubeconfig was missing and is created again, without a login"
			if l := want[cl.ID].Login; l != nil {
				what = "its kubeconfig was missing and is created again, " + withLogin(l)
			}
			changes[cl.ID].What = append(changes[cl.ID].What, what)
		}
	}
	for _, cl := range p.cfg.Clusters {
		if ch := changes[cl.ID]; owned(cl, src.ID) && ch != nil && len(ch.What) > 0 {
			ch.Name = cl.Name
			p.res.Changes = append(p.res.Changes, *ch)
		}
	}
	p.addNew(store, cfg, list, dropped)
	p.dirty = !reflect.DeepEqual(p.cfg, cfg)
	return p, nil
}

// fields applies what only the config holds.
func (p *plan) fields(cl *config.Cluster, c profile.Cluster, last Values, ch *Change) {
	what := func(format string, a ...any) { ch.What = append(ch.What, fmt.Sprintf(format, a...)) }
	if cl.Type != c.Type {
		what("type %s", c.Type)
		ch.Recheck = true
		cl.Type = c.Type
	}
	if cl.ColorOf() != c.Color && (last.Color == "" || cl.ColorOf() == last.Color) { // else: the user's own colour
		what("colour %s", c.Color)
		cl.Color = c.Color
	}
	if cl.Description != c.Description {
		what("description")
		cl.Description = c.Description
	}
	if !maps.Equal(cl.Labels, c.Labels) {
		what("labels")
		cl.Labels = c.Labels
	}
}

// connect plans the server and certificate settings of cl. false is a clash.
func (p *plan) connect(store manage.Store, cfg *config.Config, cl *config.Cluster, c profile.Cluster, mem Memory, ch *Change) bool {
	file, shown := p.file(store, *cl), store.Paths.KubeConfig(cl.Name)
	want := valuesOf(c)
	if noFile(file) {
		cl.Trusted, cl.Program, cl.Insecure, cl.Unused = nil, "", want.Insecure, true
		ch.Insecure = want.Insecure
		return true
	}
	info, err := kubeconfig.Read(file)
	if err != nil {
		p.clash(c, cl.Name, "its kubeconfig cannot be read: %s", clean.Short(strings.TrimPrefix(err.Error(), file+": "), 120))
		return false
	}
	have := certsOf(info.CAData)
	pins := have.only(cl.Trusted)
	// What the file does not have any more was allowed for another server.
	cl.Trusted = slices.DeleteFunc(slices.Clone(cl.Trusted), func(fp string) bool { return len(have.only([]string{fp})) == 0 })
	if len(cl.Trusted) == 0 {
		cl.Trusted = nil
	}
	if info.Exec == "" {
		cl.Program = ""
	}
	// holds: the file has what a list said earlier, apart from what the user decided in
	// kubewarp's certificate dialog, which the config knows. More certificates are fine.
	holds := func(v Values) bool {
		tlsOK := info.Insecure == cl.Insecure && (info.Insecure && !v.Insecure || !info.Insecure && v.Insecure) // the dialog's
		tlsOK = tlsOK || info.Insecure == v.Insecure && have.hasAll(certsOf([]byte(v.CA)))
		return kubeconfig.SameServer(info.Server, v.Server) && tlsOK
	}
	last, known := mem.Clusters[cl.ID]
	known = known && last.Server != ""
	pend, pending := mem.Pending[cl.ID]
	if base := p.base[cl.ID]; pending && holds(pend) {
		base.Server, base.CA, base.Insecure = pend.Server, pend.CA, pend.Insecure
		p.base[cl.ID] = base
	}
	lastCA, wantCA := certsOf([]byte(last.CA)), certsOf([]byte(want.CA))
	// The file can have what an interrupted sync wrote, not what the list said before. Then the
	// list may have taken that back.
	pendCA := certsOf([]byte(pend.CA))
	written := pending && kubeconfig.SameServer(info.Server, pend.Server) && info.Insecure == pend.Insecure && have.hasAll(pendCA)
	takenBack := written && (pend.Insecure != want.Insecure || !pendCA.hasAll(wantCA) || !wantCA.hasAll(pendCA))
	if written {
		lastCA = lastCA.with(pendCA)
	}
	foreign := have.without(wantCA).without(pins)
	exact := kubeconfig.SameServer(info.Server, want.Server) && info.Insecure == want.Insecure && have.hasAll(wantCA) &&
		!foreign.hasAny(lastCA) && (known || len(wantCA) == 0 || len(foreign) == 0 && info.CAFile == "")
	if known && !holds(last) && !exact && (!pending || !holds(pend)) {
		p.clash(c, cl.Name, "you changed its server or certificate settings in %s, so the list's are not applied; the list has %s", shown, want.Server)
		return false
	}

	move := !kubeconfig.SameServer(info.Server, want.Server)
	changed := !known || takenBack || last.Insecure != want.Insecure || !lastCA.hasAll(wantCA) || !wantCA.hasAll(lastCA)
	serverChanged := known && !kubeconfig.SameServer(last.Server, want.Server)
	before := *cl
	if move || serverChanged {
		// The second without the first: a sync was interrupted after it had changed the
		// kubeconfig, or the user did it first. What was allowed for the old server ends.
		cl.Program, cl.Unused = "", true
	}
	if move {
		cl.Trusted = nil
	}
	if exact {
		cl.Insecure = want.Insecure
		return true
	}
	if !move && !changed {
		return true // only the user's decisions in the dialog differ
	}
	if other := p.sharedWith(store, cfg, *cl); other != "" {
		*cl = restoreTLS(*cl, before)
		p.clash(c, cl.Name, "%s is also used by %s, so the list's server and certificate settings are not applied", shown, other)
		return false
	}
	err = nil
	switch {
	case move:
		err = kubeconfig.CheckMove(file, info.Server, c.Login.Exec())
	case info.CAFile != "":
		err = fmt.Errorf("it takes its CA from %s", info.CAFile)
	case info.CAInvalid:
		err = errors.New("its certificate-authority-data is damaged")
	}
	if err != nil {
		*cl = restoreTLS(*cl, before)
		p.clash(c, cl.Name, "%s cannot be changed safely: %s; the list has %s", shown, clean.Short(strings.ReplaceAll(err.Error(), file, shown), 160), want.Server)
		return false
	}
	cl.Insecure = want.Insecure
	ch.Recheck = true
	if move {
		ch.ServerChanged = true
		ch.What = append(ch.What, fmt.Sprintf("server %s, was %s; the old login is removed", want.Server, clean.Short(info.Server, 200)))
	} else if len(wantCA) > 0 || len(lastCA) > 0 {
		ch.What = append(ch.What, "CA certificate")
	}
	if want.Insecure {
		cl.Trusted = nil
	}
	if want.Insecure != info.Insecure {
		if ch.Insecure = want.Insecure; ch.Insecure {
			ch.What = append(ch.What, "NO certificate checks from now on (insecure)")
		} else {
			ch.What = append(ch.What, "certificate checks are on again")
		}
	}
	was, _ := cfg.Find(cl.Name) // for the archive: also the type and colour it had
	p.conns = append(p.conns, conn{before: was, from: info.Server, to: want, move: move, ca: func(data []byte) []byte {
		have := certsOf(data)
		pins := have.only(before.Trusted)
		switch {
		case known:
			have = have.without(lastCA)
		case len(wantCA) > 0:
			have = nil
		case len(data) > 0:
			return data
		}
		return wantCA.with(have).with(pins).pem()
	}})
	return true
}

func withLogin(l *profile.Login) string { return "with login " + l.Method }

// login plans the login of cl after connect, on the server that connect leaves it on. It
// replaces only an empty login or the one that a list has set up: a token, a certificate
// or a program that the user has put there stays. false is a clash.
func (p *plan) login(store manage.Store, cfg *config.Config, cl *config.Cluster, c profile.Cluster, mem Memory, ch *Change) bool {
	file, shown := p.file(store, *cl), store.Paths.KubeConfig(cl.Name)
	want := c.Login.Exec()
	switch {
	case noFile(file):
		return true // created again
	case ch.ServerChanged: // in the same write
		if want != nil {
			ch.What = append(ch.What, withLogin(c.Login))
		}
		return true
	}
	have, err := kubeconfig.ReadLogin(file)
	if err != nil {
		p.clash(c, cl.Name, "its login cannot be read")
		return false
	}
	last, pend := mem.Clusters[cl.ID].Login, mem.Pending[cl.ID].Login
	if pend != nil && have.Exec.Same(pend.Exec()) {
		base := p.base[cl.ID]
		base.Login = pend
		p.base[cl.ID] = base
		last = pend
	}
	lists := last != nil && have.Exec.Same(last.Exec()) // the list's, unchanged
	what := ""
	switch {
	case want == nil && !lists:
		return true
	case want == nil:
		what = "the login " + last.Method + " is removed"
	case profile.PublicExec(have.Exec).Same(want):
		return true
	case have.Empty:
		what = withLogin(c.Login)
	case !lists:
		p.clash(c, cl.Name, "it has a login of your own, so the list's (%s) is not set up; to use the list's, remove yours from %s", c.Login.Method, shown)
		return false
	case last.Method == c.Login.Method:
		what = "login " + last.Method + " changed"
	default:
		what = withLogin(c.Login) + ", was " + last.Method
	}
	if other := p.sharedWith(store, cfg, *cl); other != "" {
		p.clash(c, cl.Name, "%s is also used by %s, so its login is not changed", shown, other)
		return false
	}
	info, err := kubeconfig.Read(file)
	if err == nil {
		err = kubeconfig.CheckExec(file, info.Server, []*kubeconfig.Exec{have.Exec}, want)
	}
	if err != nil {
		p.clash(c, cl.Name, "the login in %s cannot be changed safely: %s", shown, clean.Short(strings.ReplaceAll(err.Error(), file, shown), 160))
		return false
	}
	was, _ := cfg.Find(cl.Name)
	p.execs = append(p.execs, setLogin{was.Name, info.Server, have.Exec, want})
	cl.Program, cl.Unused = "", true
	ch.Recheck = true
	ch.What = append(ch.What, what)
	return true
}

// restoreTLS is cl with what connect may have changed as in before.
func restoreTLS(cl, before config.Cluster) config.Cluster {
	cl.Trusted, cl.Insecure, cl.Program, cl.Unused = before.Trusted, before.Insecure, before.Program, before.Unused
	return cl
}

// noFile reports whether path does not exist. An empty file counts too: a sync that was
// interrupted while creating it leaves one.
func noFile(path string) bool {
	st, err := os.Lstat(path)
	return errors.Is(err, os.ErrNotExist) || err == nil && st.Mode().IsRegular() && st.Size() == 0
}

// sharedWith returns the cluster or file that uses the same kubeconfig as of through a
// symlink, "" if none does.
func (p *plan) sharedWith(store manage.Store, cfg *config.Config, of config.Cluster) string {
	mine, err := os.Stat(p.file(store, of))
	if err != nil {
		return ""
	}
	for _, cl := range cfg.Clusters {
		if st, err := os.Stat(p.file(store, cl)); err == nil && cl.Name != of.Name && os.SameFile(st, mine) {
			return cl.Name
		}
	}
	main := filepath.Join(store.Paths.KubeDir, "config")
	if st, err := os.Stat(main); err == nil && os.SameFile(st, mine) {
		return main
	}
	return p.linkTo(store, cfg, of, func(string) bool { return false })
}

// linkTo returns what stops working if the kubeconfig of the cluster of gets another name or
// goes away: a file in the kube directory, listed or not, that is a symlink to it, or another
// cluster whose name is the same file on this file system. gone tells which clusters go too.
func (p *plan) linkTo(store manage.Store, cfg *config.Config, of config.Cluster, gone func(name string) bool) string {
	mine, err := os.Lstat(p.file(store, of))
	if err != nil {
		return ""
	}
	for _, cl := range cfg.Clusters {
		if cl.Name == of.Name || gone(cl.Name) || !strings.EqualFold(cl.Name, of.Name) {
			continue
		}
		if st, err := os.Lstat(p.file(store, cl)); err == nil && os.SameFile(st, mine) {
			return cl.Name
		}
	}
	entries, _ := os.ReadDir(store.Paths.KubeDir)
	for _, e := range entries {
		name, isOne := strings.CutPrefix(e.Name(), "config.")
		if e.Type()&fs.ModeSymlink == 0 || !isOne && e.Name() != "config" || isOne && gone(name) {
			continue
		}
		path := filepath.Join(store.Paths.KubeDir, e.Name())
		if leadsTo(path, mine) {
			return path
		}
	}
	return ""
}

// leadsTo reports whether the symlink path points to file, also over other symlinks.
func leadsTo(path string, file fs.FileInfo) bool {
	for range 40 { // the kernel's limit
		to, err := os.Readlink(path)
		if err != nil {
			return false
		}
		if !filepath.IsAbs(to) {
			to = filepath.Join(filepath.Dir(path), to)
		}
		st, err := os.Lstat(to)
		if err != nil {
			return false
		}
		if os.SameFile(st, file) {
			return true
		}
		path = to
	}
	return false
}

// taken returns why no cluster can get the name now, "" if one can. free are the clusters
// whose names and files are given up in the same sync.
func (p *plan) taken(store manage.Store, cfg *config.Config, name string, free func(config.Cluster) bool) string {
	if err := config.CheckNewName(name); err != nil {
		return err.Error()
	}
	if config.Reserved(store.Reserved, name) {
		return fmt.Sprintf("the name %s is a command of this kubewarp", name)
	}
	file := store.Paths.KubeConfig(name)
	if a, ok := p.ahead[name]; ok {
		file = a.file
	}
	st, statErr := os.Lstat(file)
	for _, cl := range cfg.Clusters {
		if free(cl) {
			// On some file systems prod and Prod are the same file.
			if f, err := os.Lstat(p.file(store, cl)); err == nil && statErr == nil && os.SameFile(f, st) {
				statErr = os.ErrNotExist
			}
			continue
		}
		if strings.EqualFold(cl.Name, name) {
			if j := cfg.FindSource(cl.Source); j >= 0 && cl.Source != p.src.ID {
				return fmt.Sprintf("the name %s belongs to a cluster of the list %s", cl.Name, cl.Source)
			}
			return fmt.Sprintf("the name %s belongs to another of your clusters", cl.Name)
		}
	}
	if statErr == nil {
		return fmt.Sprintf("%s exists, but is not in your cluster list", store.Paths.KubeConfig(name))
	}
	return ""
}

// rename gives clusters their new names, also swapped ones. Leaving one out can block
// another, so it starts again until nothing changes.
func (p *plan) rename(store manage.Store, cfg *config.Config, names map[int]string, want map[string]profile.Cluster, dropped map[string]string, changes map[string]*Change) {
	for again := true; again; {
		again = false
		for i, cl := range p.cfg.Clusters {
			name, ok := names[i]
			if !ok {
				continue
			}
			why := p.taken(store, cfg, name, func(c config.Cluster) bool {
				if dropped[c.Name] != "" {
					return true
				}
				j := slices.IndexFunc(p.cfg.Clusters, func(n config.Cluster) bool { return n.Name == c.Name })
				_, moving := names[j]
				return j >= 0 && moving
			})
			if by := p.linkTo(store, cfg, cl, func(name string) bool { return dropped[name] != "" }); why == "" && by != "" {
				why = by + " uses its kubeconfig"
			}
			if why == "" {
				continue
			}
			p.clash(want[cl.ID], cl.Name, "the list calls it %s now, but %s", name, why)
			last := p.last[cl.ID]
			last.Name = cl.Name // tried again next time
			p.last[cl.ID] = last
			delete(names, i)
			again = true
		}
	}
	for i := range p.cfg.Clusters {
		if name, ok := names[i]; ok {
			cl := &p.cfg.Clusters[i]
			ch := changes[cl.ID]
			ch.What = append([]string{"renamed from " + cl.Name}, ch.What...)
			p.moves = append(p.moves, move{cl.ID, cl.Name, name})
			for j := range p.res.Clashes { // they are read after the rename
				if c := &p.res.Clashes[j]; c.ID == cl.ID && c.Name == cl.Name {
					c.Name = name
					c.Text = strings.ReplaceAll(c.Text, store.Paths.KubeConfig(cl.Name), store.Paths.KubeConfig(name))
				}
			}
			cl.Name = name
		}
	}
}

// addNew plans the clusters that the user does not have yet.
func (p *plan) addNew(store manage.Store, cfg *config.Config, list *profile.Profile, dropped map[string]string) {
	gone := func(c config.Cluster) bool { return dropped[c.Name] != "" }
	moved := func(c config.Cluster) bool {
		return gone(c) || slices.ContainsFunc(p.moves, func(m move) bool { return m.from == c.Name })
	}
	servers := map[string]string{} // by name
	for _, cl := range cfg.Clusters {
		if !gone(cl) {
			servers[cl.Name] = p.server(store, cl)
		}
	}
next:
	for _, c := range list.Clusters {
		if c.Retired() || slices.ContainsFunc(p.src.Deleted, func(d config.Deleted) bool { return d.ID == c.ID }) ||
			slices.ContainsFunc(cfg.Clusters, func(cl config.Cluster) bool { return owned(cl, p.src.ID) && cl.ID == c.ID }) {
			continue
		}
		var link *Link
		for _, cl := range cfg.Clusters {
			theirs := cl.ID != "" && cl.Source != p.src.ID && cfg.FindSource(cl.Source) >= 0
			same := servers[cl.Name] != "" && kubeconfig.SameServer(servers[cl.Name], c.Server)
			switch {
			case theirs && (same || cl.ID == c.ID):
				p.clash(c, "", "the list %s has this cluster already, as %s, and keeps it", cl.Source, cl.Name)
				continue next
			case cl.Clone && cl.ID != c.ID: // the same ID: the user has put the clone itself in the list
			case same && !owned(cl, p.src.ID) && (link == nil || cl.Name == c.Name):
				link = &Link{Local: cl.Name, List: valuesOf(c)}
			}
		}
		if link != nil {
			p.clash(c, "", "your own cluster %s has this server already", link.Local)
			p.res.Clashes[len(p.res.Clashes)-1].Link = link
			continue
		}
		why := p.taken(store, cfg, c.Name, moved)
		if slices.ContainsFunc(p.cfg.Clusters, func(cl config.Cluster) bool { return strings.EqualFold(cl.Name, c.Name) }) && why == "" {
			why = fmt.Sprintf("the name %s belongs to another of your clusters", c.Name)
		}
		if why != "" {
			p.clash(c, "", "not added: %s", why)
			continue
		}
		p.cfg.Clusters = append(p.cfg.Clusters, config.Cluster{
			Name: c.Name, Type: c.Type, Color: c.Color, ID: c.ID, Source: p.src.ID,
			Insecure: c.Insecure, Description: c.Description, Labels: c.Labels, Unused: true,
		})
		p.last[c.ID] = valuesOf(c)
		p.adds = append(p.adds, add{c.ID, c.Name, valuesOf(c)})
		ch := Change{Kind: Added, ID: c.ID, Name: c.Name, Server: c.Server, Insecure: c.Insecure, Recheck: true}
		if c.CA != "" {
			ch.What = append(ch.What, "with its CA certificate")
		}
		if c.Login != nil {
			ch.What = append(ch.What, withLogin(c.Login))
		}
		if c.Insecure {
			ch.What = append(ch.What, "NO certificate checks (insecure)")
		}
		p.res.Changes = append(p.res.Changes, ch)
	}
}
