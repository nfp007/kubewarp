// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/fsutil"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/selfupdate"
	"github.com/nfp007/kubewarp/internal/setup"
	"github.com/nfp007/kubewarp/internal/shell"
	"github.com/nfp007/kubewarp/internal/teamsync"
	"github.com/nfp007/kubewarp/internal/version"
)

const updateTimeout = 5 * time.Minute

// managedByMise reports whether exe is a version installed by mise, which keeps track of
// its files itself.
func managedByMise(exe string) bool {
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		real = exe
	}
	return strings.Contains(real, "/mise/installs/")
}

const updateModesHelp = `Once a day, when you open the menu, switch to a cluster or run kw list in a terminal,
kubewarp looks in the background whether there is a new version. It sends nothing about you
or your clusters. What happens then is one setting:

  notify  the menu and kw list say so (default)
  auto    it is installed like with kubewarp update, and the next command says so. If
          kubewarp cannot replace its own file, you get the notice instead
  off     it never looks

It never looks in scripts, pipes and CI. kubewarp doctor shows the setting and the last check.`

func updateCmd(env Env) *cobra.Command {
	var checkOnly bool
	c := &cobra.Command{
		Use:   "update",
		Short: "Update kubewarp to the latest release",
		Long: `Download the latest release, check its signature and checksum and replace this kubewarp
binary. Your clusters, settings and shell setup stay as they are.

` + updateModesHelp,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), updateTimeout)
			defer cancel()
			return runUpdate(ctx, env, checkOnly)
		},
	}
	c.Flags().BoolVar(&checkOnly, "check", false, "only show whether a newer release exists")
	for _, mode := range config.UpdateModes {
		c.AddCommand(updateModeCmd(env, mode))
	}
	c.AddCommand(updateBackgroundCmd(env))
	return c
}

// installRelease downloads and checks rel and replaces target, unless someone else has
// replaced or removed it meanwhile.
func installRelease(ctx context.Context, src selfupdate.Source, rel selfupdate.Release, target string) error {
	was, err := os.Stat(target)
	if err != nil {
		return err
	}
	bin, err := src.Binary(ctx, rel)
	if err != nil {
		return err
	}
	if now, err := os.Stat(target); err != nil || !os.SameFile(was, now) {
		return fmt.Errorf("%s was replaced or removed meanwhile", target)
	}
	return fsutil.WriteAtomic(target, bin, 0o755)
}

func runUpdate(ctx context.Context, env Env, checkOnly bool) error {
	src := updateSource(env)
	rel, err := src.Latest(ctx, env.GOOS, env.GOARCH)
	if err != nil {
		return err
	}
	w := env.Stdout
	newer, ok := selfupdate.Newer(rel.Version, version.Version)
	switch {
	case !ok:
		return fmt.Errorf("this kubewarp (%s) was built from source, not installed from a release; the latest release is %s.\n"+
			"Update it the way you built it, or install the release: %s#install", version.Version, rel.Version, selfupdate.Repo)
	case !newer:
		fmt.Fprintf(w, "✓ kubewarp %s is up to date (latest release: %s)\n", version.Version, rel.Version)
		return nil
	case checkOnly:
		fmt.Fprintf(w, "kubewarp %s is available (you have %s): run kubewarp update\n", rel.Version, version.Version)
		return nil
	case env.Exe == "":
		return errors.New("cannot find the kubewarp binary to replace")
	case managedByMise(env.Exe):
		return fmt.Errorf("kubewarp %s is available, but this one was installed with mise; run: mise upgrade", rel.Version)
	}
	// Replace the file itself, not a symlink to it.
	target, err := filepath.EvalSymlinks(env.Exe)
	if err != nil {
		return err
	}
	p, err := paths.FromEnv(env.Getenv)
	if err != nil {
		return err
	}
	was, err := os.Stat(target)
	if err != nil {
		return err
	}
	dir := updateDir(p)
	unlock, waited, err := lockUpdate(ctx, env, dir)
	if err != nil {
		return err
	}
	defer unlock()
	if now, err := os.Stat(target); waited && err == nil && !os.SameFile(was, now) {
		fmt.Fprintln(w, "✓ kubewarp was updated meanwhile; see kubewarp version")
		return nil
	}
	fmt.Fprintf(env.Stderr, "Downloading kubewarp %s ...\n", rel.Version)
	if err := installRelease(ctx, src, rel, target); err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("no permission to write to %s; run the update as the user who installed kubewarp there", filepath.Dir(target))
		}
		return fmt.Errorf("%w; kubewarp %s is unchanged", err, version.Version)
	}
	// It counts as the look of the day, and what an earlier one had to say is over.
	_ = dir.Write(selfupdate.State{Checked: timeNow(), Latest: rel.Version})
	dir.Drop()
	fmt.Fprintf(w, "✓ updated kubewarp %s → %s (%s)\n", version.Version, rel.Version, tilde(env, target))
	fmt.Fprintf(w, "  what changed: %s/releases\n", selfupdate.Repo)
	return nil
}

func uninstallCmd(env Env) *cobra.Command {
	var yes, purge bool
	c := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove kubewarp and its shell setup",
		Long: `Remove the shell setup from every shell and the kubewarp binary. --purge also removes
kubewarp's own config, cache and state, including the kubeconfigs that kubewarp sync
archived. Your kubeconfigs (~/.kube) are never touched.

Shows what will be removed and asks first; without a terminal it needs --yes.`,
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error { return runUninstall(c.Context(), env, yes, purge) },
	}
	c.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask")
	c.Flags().BoolVar(&purge, "purge", false, "also remove kubewarp's config (cluster list), cache and state")
	return c
}

func runUninstall(ctx context.Context, env Env, yes, purge bool) error {
	p, err := paths.FromEnv(env.Getenv)
	if err != nil {
		return err
	}
	w := env.Stderr
	fmt.Fprintln(w, "This removes:")
	for _, t := range setup.Detect(setupEnv(env)) {
		st, err := setup.Status(t, setup.Options{})
		if err != nil {
			return err
		}
		if st == setup.Missing {
			continue
		}
		what := "the kubewarp block in " + tilde(env, t.File)
		if t.Shell == "fish" {
			what = tilde(env, t.File)
		}
		fmt.Fprintf(w, "  %s\n", what)
	}
	mise := env.Exe != "" && managedByMise(env.Exe)
	if env.Exe != "" && !mise {
		fmt.Fprintf(w, "  %s\n", tilde(env, env.Exe))
	}
	own := []string{p.ConfigDir, p.CacheDir, p.StateDir}
	question, archived := "Remove kubewarp?", ""
	if n := teamsync.Count(p); purge && n > 0 {
		archived = plural(n, "archived kubeconfig")
		question = "Remove kubewarp and " + archived + ", logins included?"
	}
	if purge {
		for _, d := range own {
			if _, err := os.Stat(d); err == nil {
				fmt.Fprintf(w, "  %s/\n", tilde(env, d))
				if d == p.StateDir && archived != "" {
					fmt.Fprintf(w, "    ! with %s of clusters that a sync removed or moved. They can hold logins and are then gone for good;\n"+
						"      to keep one: kubewarp sync restore\n", archived)
				}
			}
		}
		fmt.Fprintf(w, "Your kubeconfigs in %s stay.\n", tilde(env, p.KubeDir))
	} else {
		fmt.Fprintf(w, "Your kubeconfigs in %s and your cluster list (%s; remove it with --purge) stay.\n",
			tilde(env, p.KubeDir), tilde(env, p.ConfigFile()))
	}
	if !yes {
		if !env.Interactive {
			fmt.Fprintln(w, "no terminal to ask: nothing removed; run kubewarp uninstall --yes")
			return exitError{ExitError}
		}
		fmt.Fprint(w, question+" [y/N] ")
		line, _ := bufio.NewReader(env.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(w, "Nothing removed.")
			return nil
		}
	}
	// An update that runs would bring the program back.
	if _, err := os.Stat(p.UpdateDir()); err == nil {
		wait, cancel := context.WithTimeout(ctx, updateTimeout)
		defer cancel()
		unlock, _, err := lockUpdate(wait, env, updateDir(p))
		if err != nil {
			return err
		}
		defer unlock()
	}
	if err := runSetup(ctx, env, setupFlags{yes: true, remove: true, opts: setup.Options{Name: shell.DefaultFn}}); err != nil {
		return err
	}
	if purge {
		for _, d := range own {
			if err := os.RemoveAll(d); err != nil {
				return err
			}
		}
		fmt.Fprintln(w, "✓ removed config, cache and state")
	}
	// Last, so that a failure above leaves a kubewarp to try again with.
	switch {
	case mise:
		fmt.Fprintln(w, "This kubewarp was installed with mise; remove the program with mise as well.")
	case env.Exe != "":
		if err := os.Remove(env.Exe); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		fmt.Fprintf(w, "✓ removed %s\n", tilde(env, env.Exe))
	}
	fmt.Fprintln(w, "\nTerminals that are open keep the old kw function until you close them.")
	return nil
}
