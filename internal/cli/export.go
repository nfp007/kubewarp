// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/fsutil"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/manage"
	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/profile"
	"github.com/nfp007/kubewarp/internal/teamsync"
)

func exportCmd(env Env) *cobra.Command {
	var how exportOptions
	var name string
	c := &cobra.Command{
		Use:   "export <file> [cluster]...",
		Short: "Write a cluster list for your team, without credentials",
		Long: `Write clusters of your list to a file that others add with kubewarp import. Without
cluster names you pick them from a list, where you can also change the names they get.
Instead of a name you can give its number from kubewarp list.

The file holds the ID, name, API server, type and colour of each cluster, its description
and labels, and the CA certificates of its kubeconfig. If a Kubernetes cluster logs in with
OIDC, EKS, GKE or AKS, the file also says how (experimental), but only if it can say all of
it: otherwise the login is left out, with a note. The file never holds tokens, passwords,
private keys, or certificates that only you decided to trust. A cluster without an ID gets
one, which is also kept in your own list.

With --force over an existing list, that list keeps its own ID and name, so whoever follows
it with kubewarp sync gets the changes. For each cluster you export again, insecure stays as
the file has it, and so does its login if your kubeconfig has none that a list can hold.
Clusters of that list that you do not export again leave it, and a sync removes them for
everyone. This is asked first; without a terminal, or with --yes, it needs --drop.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			p, cfg, err := load(env)
			if err != nil {
				return err
			}
			return runExport(env, p, cfg, expandHome(env, args[0]), args[1:], name, how)
		},
	}
	c.Flags().BoolVarP(&how.yes, "yes", "y", false, "do not ask: export all clusters that others can use")
	c.Flags().BoolVar(&how.force, "force", false, "replace the file if it exists")
	c.Flags().BoolVar(&how.drop, "drop", false, "with --force: do not ask before clusters leave the list")
	c.Flags().StringVar(&name, "name", "", "name of the list, for example \"Example team\" (default: the one it has, or the file name)")
	return c
}

type exportOptions struct{ yes, force, drop bool }

func runExport(env Env, p paths.Paths, cfg *config.Config, file string, names []string, listName string, how exportOptions) error {
	if _, err := os.Lstat(file); err == nil && !how.force {
		return fmt.Errorf("%s exists; use --force to replace it", file)
	}
	old, err := oldList(file)
	if err != nil {
		return err
	}
	names, err = clusterNames(env, cfg, names)
	if err != nil {
		return err
	}
	if len(cfg.Clusters) == 0 {
		return errors.New("your cluster list is empty: nothing to export")
	}
	list := make([]profile.Cluster, len(cfg.Clusters))
	notes := make([][]string, len(cfg.Clusters))
	items := make([]menu.Item, len(cfg.Clusters))
	for i, cl := range cfg.Clusters {
		it := menu.Item{Name: cl.Name, Color: cl.ColorOf(), Picked: true}
		info, err := kubeconfig.Read(p.KubeConfig(cl.Name))
		if err == nil {
			it.Text = info.Server
			err = profile.CheckServer(info.Server)
		}
		switch {
		case err != nil:
			it.Picked, it.Fixed, it.Text = false, true, "✗ "+clean.Short(err.Error(), 120)
		case isLocal(info.Server):
			it.Picked, it.Text = false, "only on this computer · "+it.Text
		}
		if len(names) > 0 {
			it.Picked = slices.Contains(names, cl.Name)
			if it.Picked && it.Fixed {
				return fmt.Errorf("%s: %w", cl.Name, err)
			}
		}
		items[i] = it
		list[i] = profile.Cluster{ID: cl.ID, Type: cl.Type, Server: info.Server, Color: cl.ColorOf(), Description: cl.Description, Labels: cl.Labels}
		var was profile.Cluster
		if j := slices.IndexFunc(old.Clusters, func(c profile.Cluster) bool { return c.ID == cl.ID }); j >= 0 {
			was = old.Clusters[j]
		}
		note := func(format string, a ...any) { notes[i] = append(notes[i], fmt.Sprintf(format, a...)) }
		if err == nil {
			list[i].Login = sharedLogin(p.KubeConfig(cl.Name), cl.Type, was.Login, note)
		}
		if info.Insecure {
			// One user's exception must not become the team's by accident.
			if list[i].Insecure = was.Insecure; !was.Insecure {
				note("certificate checks are off in your kubeconfig, but the list does not say so; if the team wants that, add insecure: true")
			}
		} else if list[i].CA, err = teamsync.SharedCA(info, cl.Trusted); err != nil {
			note("its CA certificate is not in the list: %s", clean.Short(err.Error(), 120))
		}
	}
	switch {
	case how.yes || len(names) > 0:
	case !env.Interactive:
		return errors.New("no terminal to ask: name the clusters, or use --yes for all")
	default:
		var picked []menu.Item
		body := []string{"The file gets names, servers, CA certificates, types, colours and how to log in. Tokens and passwords stay with you."}
		_, err := env.RunMenu(menu.Pick("Export to "+clean.Line(tilde(env, file)), body, items, checkExport,
			func(its []menu.Item) error { picked = its; return nil }))
		if err != nil {
			return err
		}
		if picked == nil {
			fmt.Fprintln(env.Stderr, "nothing written")
			return nil
		}
		items = picked
	}
	// IDs first: once the list is out, its IDs must be the ones kept here.
	var need []string
	for i, it := range items {
		if it.Picked {
			need = append(need, cfg.Clusters[i].Name)
		}
	}
	if len(need) == 0 {
		return errors.New("no cluster that others can use: nothing written")
	}
	ids, err := giveIDs(newStore(p), need)
	if err != nil {
		return err
	}
	out := profile.Profile{ID: old.ID, Name: old.Name}
	if listName != "" {
		out.Name = listName
	}
	if out.Name == "" {
		out.Name, _, _ = strings.Cut(filepath.Base(file), ".")
	}
	isNew := out.ID == ""
	if isNew {
		out.ID = profile.NewID(out.Name)
	}
	for i, it := range items {
		if it.Picked {
			c := list[i]
			c.ID, c.Name = ids[cfg.Clusters[i].Name], it.Name
			out.Clusters = append(out.Clusters, c)
			for _, n := range notes[i] {
				fmt.Fprintf(env.Stderr, "! %s: %s\n", it.Name, n)
			}
		}
	}
	var gone []string
	for _, c := range old.Clusters {
		if !c.Retired() && c.ID != "" && !slices.ContainsFunc(out.Clusters, func(n profile.Cluster) bool { return n.ID == c.ID }) {
			gone = append(gone, clean.Line(c.Name))
		}
	}
	if len(gone) > 0 {
		all := strings.Join(gone, ", ")
		if !how.drop {
			if how.yes || !env.Interactive {
				return fmt.Errorf("%s would leave the list, and a sync would remove it for everyone who follows the list: nothing written; export it too, or use --drop", all)
			}
			a := &asker{env: env, in: bufio.NewReader(env.Stdin)}
			if !a.askNo(fmt.Sprintf("Take %s out of the list? A sync then removes it for everyone who follows the list.", all)) {
				fmt.Fprintln(env.Stderr, "nothing written")
				return nil
			}
		}
		fmt.Fprintf(env.Stderr, "! no longer in the list: %s; a sync removes it for everyone who follows the list\n", all)
	}
	data, err := profile.Encode(out)
	if err != nil {
		return err
	}
	if err := fsutil.WriteAtomic(file, data, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(env.Stderr, "✓ %s written to %s, without credentials\n  Put it where your team can read it. Others follow it with: %s sync add <its address>\n",
		plural(len(out.Clusters), "cluster"), clean.Line(tilde(env, file)), fnName(env))
	if isNew {
		fmt.Fprintf(env.Stderr, "  This is a new list, %s. To change it later, export to the same file with --force: it keeps its ID.\n", out.ID)
	}
	return nil
}

// sharedLogin returns how others log in to the cluster of file: as its kubeconfig says, if
// a list can say all of it, else as the list said before (was). What only the list has, such as
// the project of gke, stays.
func sharedLogin(file, typ string, was *profile.Login, note func(string, ...any)) *profile.Login {
	have, err := kubeconfig.ReadLogin(file)
	if err != nil || typ == config.TypeOpenShift {
		return nil
	}
	l, ok := profile.LoginOf(have.Exec)
	if ok && was != nil {
		// Whether everyone uses the same AWS profile is for the list to say.
		other := *l
		if other.Profile = was.Profile; other.Exec().Same(was.Exec()) {
			return was
		}
	}
	switch {
	case was != nil && !ok:
		note("the login (%s) in the list stays, but your kubeconfig has another one or none; to remove it, edit the file", was.Method)
		return was
	case ok && l.Profile != "":
		note("everyone needs an AWS profile named %s for its login; if yours is only on this computer, remove profile from the list", l.Profile)
	case !ok && have.Exec != nil && slices.Contains(have.Exec.Args, "--server-id"):
		note("its login is not in the list: a list can hold only the plain form of an AKS login, with the server ID of AKS")
	case !ok && have.Exec != nil:
		note("its login is not in the list: a list can hold only the plain form of the OIDC, EKS, GKE and AKS logins")
	}
	return l
}

// oldList reads the list that an export replaces, for what must stay the same in it. It is
// empty if there is none, or another file.
func oldList(file string) (profile.Profile, error) {
	data, err := os.ReadFile(file) //nolint:gosec // the file the user named
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		return profile.Profile{}, err
	}
	p, err := profile.Parse(data)
	switch {
	case err == nil:
		return *p, nil // version 1 has no IDs
	case profile.HasID(data):
		return profile.Profile{}, fmt.Errorf("%s is a cluster list, but not a valid one: correct it or delete it first, or its ID would be lost: %w", file, err)
	}
	return profile.Profile{}, nil
}

// giveIDs returns the IDs of the named clusters. Those without one, or with that of
// another cluster, get a new one in the config.
func giveIDs(store manage.Store, names []string) (map[string]string, error) {
	ids := map[string]string{}
	return ids, store.Update(func(cfg *config.Config) error {
		for i := range cfg.Clusters {
			cl := &cfg.Clusters[i]
			if !slices.Contains(names, cl.Name) {
				continue
			}
			taken := func(c config.Cluster) bool { return c.ID == cl.ID && (c.Name != cl.Name) }
			if cl.ID == "" || cl.Source == "" && slices.ContainsFunc(cfg.Clusters, taken) {
				cl.ID = profile.NewID(cl.Name)
			}
			ids[cl.Name] = cl.ID
		}
		return nil
	})
}

// checkExport checks the names the clusters get in the file.
func checkExport(items []menu.Item) error {
	seen := map[string]bool{}
	for _, it := range items {
		if !it.Picked {
			continue
		}
		if err := config.CheckNewName(it.Name); err != nil {
			return err
		}
		if seen[it.Name] {
			return fmt.Errorf("two picked clusters are named %q (e edits a name)", it.Name)
		}
		seen[it.Name] = true
	}
	return nil
}

func isLocal(server string) bool {
	u, err := url.Parse(server)
	if err != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Hostname() == "localhost" || ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}
