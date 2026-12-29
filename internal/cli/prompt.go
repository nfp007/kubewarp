// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"io"

	"github.com/spf13/cobra"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/palette"
	"github.com/nfp007/kubewarp/internal/shell"
)

func promptCmd(env Env) *cobra.Command {
	var sh, style string
	var context, fields bool
	c := &cobra.Command{
		Use:   "prompt",
		Short: "Print the prompt segment of the selected cluster (nothing and exit 1 if none)",
		Long: `Print the selected cluster for a shell prompt, in its colour:

  kubewarp prompt                 ⎈ prod
  kubewarp prompt --context       ⎈ <current-context> [prod]
  kubewarp prompt --style arrow   a block in the colour with a Powerline arrow
  kubewarp prompt --fields        name, colour, context and colour as hex on separate
                                  lines, no escapes (for themes that draw segments)

--shell bash|zsh wraps the colour codes so the shell measures the prompt correctly.
The arrow needs a Powerline or Nerd font in the terminal.`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if style != shell.PromptPlain && style != shell.PromptArrow {
				return usagef("invalid style %q (plain or arrow)", style)
			}
			p, cfg, err := load(env)
			if err != nil {
				return exitError{ExitError}
			}
			name := current(env, p, cfg)
			if name == "" {
				return exitError{ExitError}
			}
			cl, _ := cfg.Find(name)
			ctx := ""
			if context || fields {
				if info, err := kubeconfig.Read(p.KubeConfig(name)); err == nil {
					ctx = clean.Line(info.Context)
				}
			}
			var out string
			switch {
			case fields:
				out = name + "\n" + cl.ColorOf() + "\n" + ctx + "\n" + palette.Hex(cl.ColorOf()) + "\n"
			case context && ctx != "":
				out = shell.Segment(sh, style, cl.ColorOf(), "⎈ "+ctx+" ["+name+"]")
			default:
				out = shell.Segment(sh, style, cl.ColorOf(), "⎈ "+name)
			}
			_, err = io.WriteString(env.Stdout, out)
			return err
		},
	}
	c.Flags().StringVar(&sh, "shell", "", "shell whose prompt escapes to use (bash, zsh; fish needs none)")
	c.Flags().BoolVar(&context, "context", false, "include the kubeconfig's current context")
	c.Flags().BoolVar(&fields, "fields", false, "print name, colour, context and hex colour as plain lines")
	c.Flags().StringVar(&style, "style", shell.PromptPlain, "plain or arrow")
	return c
}
