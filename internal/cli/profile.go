package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"text/tabwriter"
	"time"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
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
	server  string
	hasFile bool // config.<name> exists: list it, do not write it
	add     bool
	note    string
}

func planProfile(store manage.Store, p paths.Paths, cfg *config.Config, prof *profile.Profile) []profileItem {
	var out []profileItem
	for _, c := range prof.Clusters {
		it := profileItem{cluster: config.Cluster{Name: c.Name, Type: c.Type, Color: c.Color}, server: c.Server}
		info, err := kubeconfig.Read(p.KubeConfig(c.Name))
		_, listed := cfg.Find(c.Name)
		switch nameErr := store.CheckNewName(c.Name); {
		case listed:
			it.note = "already in your list"
			if err == nil && info.Server != c.Server {
				it.note += ", with the server " + clean.Line(info.Server)
			}
		case slices.Contains(store.Reserved, c.Name):
			it.note = "✗ the name is reserved for a command"
		case nameErr == nil:
			it.add, it.note = true, "new"
		case err != nil:
			it.note = "✗ " + nameErr.Error()
		default:
			it.add, it.hasFile, it.note = true, true, "uses your existing kubeconfig"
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
	items := planProfile(store, p, cfg, prof)
	n := 0
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, it := range items {
		mark := " "
		if it.add {
			mark = "+"
			n++
		}
		fmt.Fprintf(tw, "%s%s %s\t%s\t%s\t%s\n", lineIndent, mark, it.cluster.Name, it.cluster.Type, it.server, it.note)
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
	added, kubernetes := 0, false
	for _, it := range items {
		if !it.add {
			continue
		}
		if it.hasFile {
			err = store.Add(it.cluster)
		} else {
			err = store.AddServer(it.cluster, it.server)
			kubernetes = kubernetes || it.cluster.Type == config.TypeKubernetes
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		added++
	}
	fmt.Fprintf(w, "%s✓ %s added to %s\n", lineIndent, plural(added, "cluster"), tilde(env, p.ConfigFile()))
	if kubernetes {
		fmt.Fprintf(w, "%sNew Kubernetes clusters have no login yet: add it with kubewarp's manage menu\n%s(%s manage, then e), or with your provider's command.\n", lineIndent, lineIndent, fnName(env))
	}
	return errors.Join(errs...)
}
