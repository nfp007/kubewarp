// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/importer"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/manage"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/profile"
)

// loadProfile reads a shared cluster list from a file or an https address.
func loadProfile(ctx context.Context, env Env, src string) (*profile.Profile, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client := env.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	return profile.Load(ctx, client, expandHome(env, src))
}

// profileItem is what applying a profile does with one of its clusters.
type profileItem struct {
	cluster config.Cluster
	conn    kubeconfig.Connection
	hasFile bool // config.<name> exists: list it, do not write it
	add     bool
	note    string
}

func planProfile(store manage.Store, p paths.Paths, cfg *config.Config, prof *profile.Profile) []profileItem {
	var out []profileItem
	for _, c := range prof.Clusters {
		if c.Retired() {
			continue
		}
		it := profileItem{
			cluster: config.Cluster{Name: c.Name, Type: c.Type, Color: c.Color, Description: c.Description, Labels: c.Labels, Insecure: c.Insecure, Unused: true},
			conn:    kubeconfig.Connection{Server: c.Server, CA: []byte(c.CA), Insecure: c.Insecure, Login: c.Login.Exec()},
		}
		// The ID is kept for a later export or sync; it does not tie the cluster to the list.
		if !slices.ContainsFunc(cfg.Clusters, func(have config.Cluster) bool { return have.ID == c.ID }) {
			it.cluster.ID = c.ID
		}
		info, err := kubeconfig.Read(p.KubeConfig(c.Name))
		listed := slices.ContainsFunc(cfg.Clusters, func(have config.Cluster) bool {
			return have.Name == c.Name || importer.SameFile(p.KubeDir, have.Name, c.Name)
		})
		switch nameErr := store.CheckNewName(c.Name); {
		case listed:
			it.note = "already in your list"
			if err == nil && info.Server != c.Server {
				it.note += ", with the server " + clean.Line(info.Server)
			}
		case config.Reserved(store.Reserved, c.Name):
			it.note = "✗ the name is reserved for a command"
		case nameErr == nil:
			it.add, it.note = true, "new"
			if c.CA != "" {
				it.note += ", with its CA certificate"
			}
			if c.Login != nil {
				it.note += ", with login " + c.Login.Method
			}
			if c.Insecure {
				it.note += ", WITHOUT certificate checks (insecure)"
			}
		case err != nil:
			it.note = "✗ " + nameErr.Error()
		default:
			it.add, it.hasFile, it.note = true, true, "uses your existing kubeconfig"
			it.cluster.Insecure, it.cluster.Unused = false, false // the file decides, and kubewarp did not write it
			if info.Server != c.Server {
				it.note += ", with the server " + clean.Line(info.Server)
			}
			if info.Exec != "" {
				it.note += ", runs " + clean.Short(info.Program(), 100)
			}
		}
		out = append(out, it)
	}
	return out
}

// applyProfile shows what the list would change, asks, and adds the missing clusters.
// Clusters in the list and existing kubeconfigs are never changed.
func applyProfile(env Env, a *asker, p paths.Paths, prof *profile.Profile, dryRun bool) error {
	store := newStore(p)
	cfg, err := store.Load()
	if err != nil {
		return err
	}
	w := env.Stderr
	for _, n := range prof.Notes {
		fmt.Fprintf(w, "%snote: %s\n", lineIndent, n)
	}
	items := planProfile(store, p, cfg, prof)
	n := 0
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, it := range items {
		mark := " "
		if it.add {
			mark = "+"
			n++
		}
		fmt.Fprintf(tw, "%s%s %s\t%s\t%s\t%s\n", lineIndent, mark, it.cluster.Name, it.cluster.Type, it.conn.Server, it.note)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	switch {
	case n == 0:
		fmt.Fprintf(w, "%snone; nothing to add\n", actionLabel)
		return nil
	case dryRun:
		fmt.Fprintf(w, "%swould add %s\n", actionLabel, plural(n, "cluster"))
		return nil
	}
	yes, asked := a.ask(fmt.Sprintf("%sAdd %s?", actionLabel, plural(n, "cluster")))
	if !asked {
		fmt.Fprintln(w, "no terminal to ask: nothing added; use --yes")
		return exitError{ExitError}
	}
	if !yes {
		return nil
	}
	var errs []error
	added, bare := 0, []string{}
	for _, it := range items {
		if !it.add {
			continue
		}
		if it.hasFile {
			err = store.Add(it.cluster)
		} else {
			err = store.AddFile(it.cluster, kubeconfig.ForCluster(it.cluster.Name, it.conn))
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		added++
		if !it.hasFile && it.cluster.Type == config.TypeKubernetes && it.conn.Login == nil {
			bare = append(bare, it.cluster.Name)
		}
	}
	fmt.Fprintf(w, "%s✓ %s added to %s\n", lineIndent, plural(added, "cluster"), tilde(env, p.ConfigFile()))
	if len(bare) > 0 {
		fmt.Fprintf(w, "%s%s: no login yet; add it with kubewarp's manage menu\n%s(%s manage, then e), or with your provider's command.\n", lineIndent, strings.Join(bare, ", "), lineIndent, fnName(env))
	}
	return errors.Join(errs...)
}
