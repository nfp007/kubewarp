// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
)

func cloneCmd(env Env) *cobra.Command {
	var withLogin bool
	c := &cobra.Command{
		Use:   "clone <name|number> <new name>",
		Short: "Copy a cluster as one of your own",
		Long: `Copies a cluster and its kubeconfig under a new name, below the first one.

The copy is one of your own clusters: a shared list never changes or removes it, also if
the first one belongs to a list. Change it afterwards in kubewarp's manage menu. The first
cluster stays as it is.

Without --with-login no token, password, certificate or unknown login program is copied, and
you log in to the copy separately. A plain OIDC, EKS, GKE or AKS login is copied always: it
only says how to log in and holds no secret. These programs keep their logins themselves, so
the copy may be logged in at once.`,
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeFirst(env),
		RunE: func(_ *cobra.Command, args []string) error {
			p, cfg, err := load(env)
			if err != nil {
				return err
			}
			cl, err := findCluster(env, cfg, args[0])
			if err != nil {
				return err
			}
			if err := newStore(p).Clone(cl.Name, args[1], withLogin); err != nil {
				return err
			}
			fmt.Fprintf(env.Stderr, "✓ %s is a copy of %s and your own cluster\n", args[1], cl.Name)
			switch {
			case withLogin:
			case hasProgram(p.KubeConfig(args[1])):
				fmt.Fprintf(env.Stderr, "  It logs in with the same program as %s\n", cl.Name)
			case cl.Type == config.TypeOpenShift:
				fmt.Fprintf(env.Stderr, "  It has no login: %s %s logs in\n", fnName(env), args[1])
			default:
				fmt.Fprintf(env.Stderr, "  It has no login: add one to %s\n", tilde(env, p.KubeConfig(args[1])))
			}
			return nil
		},
	}
	c.Flags().BoolVar(&withLogin, "with-login", false, "copy the login too, with its secrets")
	return c
}

// hasProgram reports whether the kubeconfig at path names a login program.
func hasProgram(path string) bool {
	info, err := kubeconfig.Read(path)
	return err == nil && info.Exec != ""
}

// completeFirst completes the first argument with the clusters.
func completeFirst(env Env) cobra.CompletionFunc {
	return func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		var out []string
		if _, cfg, err := load(env); err == nil && len(args) == 0 {
			for _, cl := range cfg.Clusters {
				out = append(out, clean.Line(cl.Name)+"\t"+cl.Type)
			}
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}
