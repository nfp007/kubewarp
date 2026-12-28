package cli

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"

	"github.com/spf13/cobra"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/fsutil"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/profile"
)

func exportCmd(env Env) *cobra.Command {
	var yes, force bool
	c := &cobra.Command{
		Use:   "export <file> [cluster]...",
		Short: "Write a cluster list for your team, without logins",
		Long: `Write clusters of your list to a file that others add with kubewarp import. Without
cluster names you pick them from a list, where you can also change the names they get.
Instead of a name you can give its number from kubewarp list.

The file holds the name, API server, type and colour of each cluster. It never holds
logins or certificates.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			p, cfg, err := load(env)
			if err != nil {
				return err
			}
			return runExport(env, p, cfg, expandHome(env, args[0]), args[1:], yes, force)
		},
	}
	c.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask: export all clusters that others can use")
	c.Flags().BoolVar(&force, "force", false, "replace the file if it exists")
	return c
}

func runExport(env Env, p paths.Paths, cfg *config.Config, file string, names []string, yes, force bool) error {
	if _, err := os.Lstat(file); err == nil && !force {
		return fmt.Errorf("%s exists; use --force to replace it", file)
	}
	names, err := clusterNames(env, cfg, names)
	if err != nil {
		return err
	}
	if len(cfg.Clusters) == 0 {
		return errors.New("your cluster list is empty: nothing to export")
	}
	list := make([]profile.Cluster, len(cfg.Clusters))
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
		list[i] = profile.Cluster{Type: cl.Type, Server: info.Server, Color: cl.ColorOf()}
	}
	switch {
	case yes || len(names) > 0:
	case !env.Interactive:
		return errors.New("no terminal to ask: name the clusters, or use --yes for all")
	default:
		var picked []menu.Item
		body := []string{"The file gets names, servers, types and colours. Logins stay with you."}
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
	var out []profile.Cluster
	for i, it := range items {
		if it.Picked {
			c := list[i]
			c.Name = it.Name
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return errors.New("no cluster that others can use: nothing written")
	}
	data, err := profile.Encode(out)
	if err != nil {
		return err
	}
	if err := fsutil.WriteAtomic(file, data, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(env.Stderr, "✓ %s written to %s, without logins\n  others add them with: kw import %s\n",
		plural(len(out), "cluster"), clean.Line(tilde(env, file)), clean.Line(tilde(env, file)))
	return nil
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
