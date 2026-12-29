// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/keymap"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/paths"
)

func configCmd(env Env) *cobra.Command {
	c := &cobra.Command{
		Use:   "config",
		Short: "Inspect the configuration",
		Args:  cobra.NoArgs, // needs RunE: without it cobra prints the help for a wrong subcommand
		RunE:  func(c *cobra.Command, _ []string) error { return c.Help() },
	}
	c.AddCommand(&cobra.Command{
		Use:   "check",
		Short: "Validate config.yaml strictly: unknown keys, values, kubeconfig files, keys",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			p, err := paths.FromEnv(env.Getenv)
			if err != nil {
				return err
			}
			problems := configProblems(p)
			for _, e := range problems {
				fmt.Fprintln(env.Stdout, "✗", clean.Text(e.Error()))
			}
			if len(problems) > 0 {
				return exitError{ExitError}
			}
			fmt.Fprintf(env.Stdout, "✓ %s\n", p.ConfigFile())
			return nil
		},
	})
	return c
}

// configProblems validates the config file strictly and checks what it refers to.
func configProblems(p paths.Paths) []error {
	cfg, err := config.Strict(p.ConfigFile())
	if err != nil {
		return []error{err}
	}
	var out []error
	for _, cl := range cfg.Clusters {
		if _, err := kubeconfig.Read(p.KubeConfig(cl.Name)); err != nil {
			out = append(out, fmt.Errorf("cluster %q: %w", cl.Name, err))
		}
	}
	for menu, overrides := range cfg.Keys {
		if _, ok := keymap.Defaults[menu]; !ok {
			out = append(out, fmt.Errorf("keys: unknown menu %q", menu))
			continue
		}
		_, errs := keymap.Build(menu, overrides)
		for _, e := range errs {
			out = append(out, fmt.Errorf("keys.%s: %w", menu, e))
		}
	}
	return out
}
