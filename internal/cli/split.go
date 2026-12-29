// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/manage"
	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/paths"
)

// isKubeconfig reports whether file is one (and not a shared cluster list or an address).
func isKubeconfig(file string) bool {
	f, err := os.Open(file) //nolint:gosec // a file the user chose
	if err != nil {
		return false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 16<<20))
	return err == nil && kubeconfig.IsKubeconfig(data)
}

// splitItem is a part of a kubeconfig with what the user sees of it.
type splitItem struct {
	part    kubeconfig.Part
	cluster config.Cluster
	update  bool // cluster is in the list: replace its login
	item    menu.Item
}

// listed is a cluster of the list with its current login.
type listed struct {
	cluster config.Cluster
	part    kubeconfig.Part
	taken   bool // a part of the file is already offered as its new login
}

func sameServer(a, b kubeconfig.Part) bool {
	return strings.TrimSuffix(a.Info.Server, "/") == strings.TrimSuffix(b.Info.Server, "/")
}

// match finds the listed cluster that part belongs to: one with the same server and the
// same login, else with the same user, else one that has no login yet.
func match(have []*listed, part kubeconfig.Part) (l *listed, same bool) {
	for _, h := range have {
		if sameServer(h.part, part) && h.part.SameLogin(part) {
			return h, true
		}
	}
	for _, fits := range []func(*listed) bool{
		func(h *listed) bool { return h.part.Info.User == part.Info.User },
		func(h *listed) bool { return h.part.NoLogin },
	} {
		for _, h := range have {
			if h.part.Info.Server == part.Info.Server && !h.taken && fits(h) {
				return h, false
			}
		}
	}
	return nil, false
}

// planSplit names the parts and picks those worth having.
func planSplit(store manage.Store, p paths.Paths, cfg *config.Config, parts []kubeconfig.Part) []splitItem {
	var have []*listed
	for _, cl := range cfg.Clusters {
		if cur, err := kubeconfig.Current(p.KubeConfig(cl.Name)); err == nil && cur.Problem == "" {
			have = append(have, &listed{cluster: cl, part: cur})
		}
	}
	out := make([]splitItem, 0, len(parts))
	used := map[string]bool{}
	count := map[string]int{}
	for _, part := range parts {
		if part.Problem == "" {
			count[part.Name]++
		}
	}
	for _, part := range parts {
		it := splitItem{part: part}
		if part.Problem != "" {
			name := clean.Short(part.Contexts[0], 40)
			it.item = menu.Item{Name: name, Fixed: true, Text: "✗ " + clean.Short(part.Problem, 100)}
			out = append(out, it)
			continue
		}
		mine, same := match(have, part)
		if mine != nil && (same || !mine.taken && !part.NoLogin) {
			it.cluster = mine.cluster
			it.item = menu.Item{Name: mine.cluster.Name, Color: mine.cluster.ColorOf(), Keep: true}
			server := " · " + strings.TrimPrefix(part.Info.Server, "https://")
			if part.UserName != "" && part.Info.User != part.Info.Cluster {
				server += "  " + part.UserName
			}
			switch {
			case same:
				it.item.Fixed, it.item.Text = true, "✓ you have it with this login"
			case mine.part.NoLogin:
				it.update, it.item.Picked, it.item.Text = true, part.Missing == "", "add this login to it"
			default:
				it.update, it.item.Text = true, "replace its login by the one in the file"
			}
			if !same {
				mine.taken = true
				if part.Missing != "" {
					it.item.Text += " (missing file " + part.Missing + ")"
				}
				if part.Info.Exec != "" {
					server += "  (runs " + part.Info.Program() + ")"
				}
			}
			it.item.Text = clean.Short(it.item.Text+server, 200)
			out = append(out, it)
			continue
		}
		base := part.Name
		if base == "" {
			base = "cluster"
		}
		if count[part.Name] > 1 && part.UserName != "" { // several logins or clusters
			base += "-" + part.UserName
		}
		name := base
		for i := 2; used[name] || store.CheckNewName(name) != nil; i++ {
			name = base + "-" + strconv.Itoa(i)
			if i > 999 {
				break
			}
		}
		used[name] = true
		typ := config.TypeKubernetes
		if kubeconfig.LooksLikeOpenShift(part.Info.Server) {
			typ = config.TypeOpenShift
		}
		it.cluster = config.Cluster{Name: name, Type: typ, Color: config.DefaultColor}

		var why, notes []string // why it is not picked; other things to know
		flaw := &why
		if len(parts) == 1 { // the user named this one cluster
			flaw = &notes
		}
		if i := slices.IndexFunc(have, func(l *listed) bool { return sameServer(l.part, part) }); i >= 0 {
			why = append(why, "you have this server as "+have[i].cluster.Name)
		}
		if part.NoLogin {
			*flaw = append(*flaw, "no login")
		}
		if part.Missing != "" {
			*flaw = append(*flaw, "missing file "+part.Missing)
		}
		if !strings.HasPrefix(part.Info.Server, "https://") {
			*flaw = append(*flaw, "not https")
		}
		if part.Info.Insecure {
			notes = append(notes, "certificate checks off")
		}
		if part.Info.Exec != "" {
			notes = append(notes, "runs "+part.Info.Program())
		}
		if n := len(part.Contexts); n > 1 {
			notes = append(notes, fmt.Sprintf("%d contexts", n))
		}
		text := strings.TrimPrefix(part.Info.Server, "https://")
		if part.UserName != "" && part.Info.User != part.Info.Cluster {
			text += "  " + part.UserName
		}
		if len(notes) > 0 {
			text += "  (" + strings.Join(notes, ", ") + ")"
		}
		if len(why) > 0 { // first, as a narrow terminal cuts the end
			text = strings.Join(why, ", ") + " · " + text
		}
		it.item = menu.Item{Name: name, Color: it.cluster.Color, Text: clean.Short(text, 200), Picked: len(why) == 0}
		out = append(out, it)
	}
	return out
}

// importSplit adds clusters of a kubeconfig that holds several, each with a kubeconfig of
// its own. file is only read.
func importSplit(env Env, p paths.Paths, file string, yes, dryRun bool) error {
	parts, err := kubeconfig.Split(file)
	if err != nil {
		return err
	}
	store := newStore(p)
	cfg, err := store.Load()
	if err != nil {
		return err
	}
	if len(parts) == 1 && parts[0].Problem == "" {
		name, isFile := strings.CutPrefix(filepath.Base(file), "config.")
		if _, ok := cfg.Find(name); isFile && !ok && sameDir(filepath.Dir(file), p.KubeDir) {
			return importOwn(env, store, name, dryRun)
		}
		parts[0].Name = fileName(file, parts[0].Name)
	}
	plan := planSplit(store, p, cfg, parts)
	items := make([]menu.Item, len(plan))
	for i, it := range plan {
		items[i] = it.item
	}
	var picked []menu.Item
	if !yes && !dryRun && env.Interactive {
		body := []string{"Each picked cluster gets its own kubeconfig. " + clean.Line(tilde(env, file)) + " stays as it is."}
		_, err := env.RunMenu(menu.Pick("Import from "+clean.Line(tilde(env, file)), body, items,
			func(its []menu.Item) error { return checkNames(store, its) },
			func(its []menu.Item) error { picked = its; return nil }))
		if err != nil {
			return err
		}
		if picked == nil {
			fmt.Fprintln(env.Stderr, "nothing added")
			return nil
		}
	} else {
		n := 0
		tw := tabwriter.NewWriter(env.Stderr, 0, 0, 2, ' ', 0)
		for _, it := range items {
			mark := "-"
			if it.Picked {
				mark = "+"
				n++
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\n", mark, it.Name, it.Text)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		switch {
		case n == 0:
			fmt.Fprintln(env.Stderr, "nothing to add")
			return nil
		case dryRun:
			fmt.Fprintf(env.Stderr, "dry run: would add or update %s\n", plural(n, "cluster"))
			return nil
		case !yes:
			fmt.Fprintln(env.Stderr, "no terminal to ask: nothing added; use --yes for the lines with +")
			return exitError{ExitError}
		}
		picked = items
	}

	var errs []error
	added, updated := 0, 0
	for i, it := range picked {
		if !it.Picked {
			continue
		}
		cl := plan[i].cluster
		if plan[i].update {
			if err := store.SetLogin(cl.Name, plan[i].part); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", cl.Name, err))
				continue
			}
			updated++
			fmt.Fprintf(env.Stderr, "~ %s  login updated in %s\n", cl.Name, tilde(env, p.KubeConfig(cl.Name)))
			continue
		}
		cl.Name = it.Name
		if err := store.AddFile(cl, plan[i].part.Data); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", cl.Name, err))
			continue
		}
		added++
		fmt.Fprintf(env.Stderr, "+ %s  %s\n", cl.Name, tilde(env, p.KubeConfig(cl.Name)))
	}
	fmt.Fprintf(env.Stderr, "%s added, %s updated; %s is unchanged\n", plural(added, "cluster"), plural(updated, "login"), clean.Line(tilde(env, file)))
	return errors.Join(errs...)
}

// importOwn lists a kubeconfig that is in the kube dir already: it needs no copy.
func importOwn(env Env, store manage.Store, name string, dryRun bool) error {
	file := tilde(env, store.Paths.KubeConfig(name))
	if dryRun {
		fmt.Fprintf(env.Stderr, "+ %s  %s\ndry run: would add 1 cluster\n", clean.Line(name), clean.Line(file))
		return nil
	}
	res, err := store.Import([]string{name})
	if err != nil {
		return err
	}
	if len(res.Added) == 0 {
		for _, f := range res.Skipped {
			if f.Name == clean.Line(name) {
				return fmt.Errorf("%s: %s", f.Name, f.Reason())
			}
		}
		return fmt.Errorf("%s was not added", clean.Line(file))
	}
	fmt.Fprintf(env.Stderr, "+ %s  %s\n1 cluster added; its file is used as it is\n", name, file)
	return nil
}

func sameDir(a, b string) bool {
	sa, err1 := os.Stat(a)
	sb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(sa, sb)
}

// fileName names the only cluster of a file: after the file if that is config.<name>, or
// if name is one that tools give to every cluster.
func fileName(file, name string) string {
	base := filepath.Base(file)
	if n, ok := strings.CutPrefix(base, "config."); ok && config.CheckNewName(n) == nil && n != "yaml" && n != "yml" {
		return n
	}
	if !slices.Contains([]string{"", "kubernetes", "default", "cluster", "admin"}, name) {
		return name
	}
	n := strings.TrimSuffix(base, filepath.Ext(base))
	if n == "config" || n == "kubeconfig" || config.CheckNewName(n) != nil {
		return name
	}
	return n
}

// newInFile counts the clusters of the kubeconfig file that an import would pick.
func newInFile(p paths.Paths, cfg *config.Config, file string) int {
	if !isKubeconfig(file) {
		return 0
	}
	parts, err := kubeconfig.Split(file)
	if err != nil {
		return 0
	}
	n := 0
	for _, it := range planSplit(newStore(p), p, cfg, parts) {
		if it.item.Picked {
			n++
		}
	}
	return n
}

// checkNames checks the names of the picked items, also against each other.
func checkNames(store manage.Store, items []menu.Item) error {
	seen := map[string]bool{}
	for _, it := range items {
		if !it.Picked || it.Keep {
			continue
		}
		if err := store.CheckNewName(it.Name); err != nil {
			return err
		}
		if seen[it.Name] {
			return fmt.Errorf("two picked clusters are named %q (e edits a name)", it.Name)
		}
		seen[it.Name] = true
	}
	return nil
}
