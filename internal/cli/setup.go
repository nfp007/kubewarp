package cli

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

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
	var dryRun bool
	c := &cobra.Command{
		Use:   "import",
		Short: "Add existing ~/.kube/config.<name> files to the cluster list",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			p, cfg, err := load(env)
			if err != nil {
				return err
			}
			res, err := importer.Import(cfg, p.KubeDir)
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(env.Stdout, 0, 0, 2, ' ', 0)
			for _, cl := range res.Added {
				fmt.Fprintf(tw, "+\t%s\t%s\t%s\n", cl.Name, cl.Type, cl.Color)
			}
			for _, n := range res.Missing {
				fmt.Fprintf(tw, "!\t%s\tkubeconfig %s missing\t\n", n, p.KubeConfig(n))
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
			if err := cfg.Save(p.ConfigFile()); err != nil {
				return err
			}
			fmt.Fprintf(env.Stdout, "%d cluster(s) added to %s\n", len(res.Added), p.ConfigFile())
			return nil
		},
	}
	c.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be added")
	return c
}

func listCmd(env Env) *cobra.Command {
	var names bool
	c := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List clusters with their cached status",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			p, cfg, err := load(env)
			if err != nil {
				return err
			}
			if names {
				for _, cl := range cfg.Clusters {
					fmt.Fprintln(env.Stdout, cl.Name)
				}
				return nil
			}
			cur := current(env, p, cfg)
			tw := tabwriter.NewWriter(env.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "\t#\tNAME\tSTATUS\tTYPE\tSERVER")
			for i, r := range buildRows(p, cfg) {
				mark := ""
				if r.Name == cur {
					mark = "*"
				}
				st := r.State
				if st == "" {
					st = "-"
				}
				fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%s\t%s\n", mark, i+1, r.Name, st, r.Type, r.Server)
			}
			return tw.Flush()
		},
	}
	c.Flags().BoolVar(&names, "names", false, "print only the names")
	return c
}
