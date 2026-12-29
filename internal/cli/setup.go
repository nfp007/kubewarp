// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/importer"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/shell"
)

func initCmd(env Env) *cobra.Command {
	var name, prompt string
	var noGuard, promptRight bool
	c := &cobra.Command{
		Use:   "init fish|bash|zsh",
		Short: "Print the shell integration (the kw function)",
		Long: `Print the shell integration: the kw function and its completion, kubewarp's
completion, and oc/kubectl functions that refuse to run while no cluster is selected
(--no-guard leaves them out). --prompt plain|arrow adds the selected cluster to your
existing prompt (arrow needs a Powerline or Nerd font), --prompt-right the kube context
on the right (fish, zsh). kubewarp setup loads it from your shell config; by hand:

  fish:  kubewarp init fish | source        (~/.config/fish/conf.d/kubewarp.fish)
  bash:  eval "$(kubewarp init bash)"       (~/.bashrc)
  zsh:   eval "$(kubewarp init zsh)"        (~/.zshrc)`,
		Args:      cobra.ExactArgs(1),
		ValidArgs: shell.Shells,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !config.ValidName(name) || strings.ContainsAny(name, ".") {
				return usagef("invalid function name %q", name)
			}
			if !slices.Contains(shell.PromptStyles, prompt) {
				return usagef("invalid prompt style %q (%s)", prompt, strings.Join(shell.PromptStyles, ", "))
			}
			if promptRight && prompt == shell.PromptNone {
				return usagef("--prompt-right needs --prompt plain or arrow")
			}
			p, err := paths.FromEnv(env.Getenv)
			if err != nil {
				return err
			}
			if err := ensureNone(p); err != nil {
				return err
			}
			var comp bytes.Buffer
			switch args[0] {
			case "fish":
				err = cmd.Root().GenFishCompletion(&comp, true)
			case "bash":
				err = cmd.Root().GenBashCompletionV2(&comp, true)
			case "zsh":
				err = cmd.Root().GenZshCompletion(&comp)
			}
			if err != nil {
				return err
			}
			code, err := shell.Init(args[0], shell.Options{
				Fn: name, NonePath: p.NoneFile(), StatusDir: p.StatusDir(), Guard: !noGuard, Completion: comp.String(),
				Prompt: prompt, PromptRight: promptRight,
			})
			if err != nil {
				return usageError{err}
			}
			_, err = io.WriteString(env.Stdout, code)
			return err
		},
	}
	c.Flags().StringVar(&name, "name", shell.DefaultFn, "name of the shell function")
	c.Flags().BoolVar(&noGuard, "no-guard", false, "do not wrap oc and kubectl")
	c.Flags().StringVar(&prompt, "prompt", shell.PromptNone, "add the selected cluster to the prompt: none, plain, arrow")
	c.Flags().BoolVar(&promptRight, "prompt-right", false, "show the kube context in the right prompt (fish, zsh)")
	return c
}

func importCmd(env Env) *cobra.Command {
	var dryRun, yes bool
	c := &cobra.Command{
		Use:   "import [file or https address]",
		Short: "Add kubeconfigs from ~/.kube, split a large one, or add a shared list",
		Long: `Without an argument: add the ~/.kube/config.<name> files that are not in the cluster
list yet. Files that cannot be a cluster, such as lock files and backup copies, are skipped
and named.

With a kubeconfig of one or many clusters, such as ~/.kube/config: pick the clusters to
add. Each gets its own ~/.kube/config.<name> with nothing but its own login; the file
itself is never changed. Contexts that differ only in the namespace become one cluster.
For a cluster you have, it offers to add or replace the login; --yes never replaces one.

With a shared cluster list, a file or an https address, for example one your team keeps
(kubewarp export writes it): add its clusters. It shows the clusters and asks first.
Clusters you have and existing kubeconfigs are never changed; new ones get a kubeconfig
without credentials, and with the login method that the list names, if any. The clusters are
then your own; to follow the list instead, use kubewarp sync add. The list:

  version: 2
  id: example-team-4m2x8c      # both IDs: written by kubewarp export, never change them
  clusters:
    - id: prod-7k3f9a
      name: prod
      server: https://api.prod.example.com:6443
      type: openshift    # or kubernetes; guessed from the server if missing
      color: red         # optional, as are description, labels, ca, insecure, login

It must not contain credentials or commands. It can switch certificate checks off for a
cluster (insecure: true), which is shown before you are asked. Lists of version 1 have no
IDs and only name, server, type and colour.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			p, cfg, err := load(env)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				if file := expandHome(env, args[0]); isKubeconfig(file) {
					return importSplit(env, p, file, yes, dryRun)
				}
				prof, err := loadProfile(c.Context(), env, args[0])
				if err != nil {
					return err
				}
				a := &asker{env: env, yes: yes, in: bufio.NewReader(env.Stdin)}
				return applyProfile(env, a, p, prof, dryRun)
			}
			var res importer.Result
			if dryRun {
				res, err = importer.Import(cfg, p.KubeDir, reservedNames()) // changes only the copy in memory
			} else {
				res, err = newStore(p).Import(nil)
			}
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(env.Stdout, 0, 0, 2, ' ', 0)
			for _, cl := range res.Added {
				runs := ""
				if prog := res.Program[cl.Name]; prog != "" {
					runs = "runs: " + clean.Short(prog, 120)
				}
				fmt.Fprintf(tw, "+\t%s\t%s\t%s\t%s\n", cl.Name, cl.Type, cl.Color, runs)
			}
			for _, n := range res.Missing {
				fmt.Fprintf(tw, "!\t%s\tkubeconfig %s missing\t\n", n, p.KubeConfig(n))
			}
			for _, f := range res.Skipped {
				fmt.Fprintf(tw, "-\t%s\tskipped: %s\t\n", f.Name, f.Reason())
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			switch {
			case len(res.Added) == 0:
				fmt.Fprintln(env.Stdout, "nothing to import")
				return nil
			case dryRun:
				fmt.Fprintf(env.Stdout, "dry run: %d cluster(s) not written\n", len(res.Added))
				return nil
			}
			fmt.Fprintf(env.Stdout, "%d cluster(s) added to %s\n", len(res.Added), p.ConfigFile())
			return nil
		},
	}
	c.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be added")
	c.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask: add what is ticked, or the whole shared list")
	return c
}
