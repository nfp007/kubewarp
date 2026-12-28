package cli

import (
	"io"
	"strings"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
)

// complete prints the candidates of the kw function's first or second argument, one per
// line: "word\tdescription" (fish, bash) or "word:description" (zsh).
func complete(env Env, args []string) error {
	pos, zsh := "1", false
	for _, a := range args {
		if a == "--zsh" {
			zsh = true
		} else {
			pos = a
		}
	}
	p, cfg, err := load(env)
	if err != nil {
		return err
	}
	var lines [][2]string
	for _, cl := range cfg.Clusters {
		desc := cl.Type
		if info, err := kubeconfig.Read(p.KubeConfig(cl.Name)); err == nil && info.Server != "" {
			desc = info.Server
		}
		lines = append(lines, [2]string{cl.Name, desc})
	}
	if pos == "1" {
		lines = append(lines, [2]string{"none", "select no cluster"})
		lines = append(lines, ksSubcommandHelp...)
	}
	sep := "\t"
	if zsh {
		sep = ":"
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l[0] + sep + clean.Line(l[1]) + "\n") // the server is free text
	}
	_, err = io.WriteString(env.Stdout, b.String())
	return err
}

var ksSubcommandHelp = [][2]string{
	{"login", "check the selected cluster, log in if needed"},
	{"list", "check all clusters now and list them"},
	{"ls", "short for list"},
	{"import", "add kubeconfigs, the clusters of a large one, or a shared list"},
	{"export", "write a cluster list for your team, without logins"},
	{"doctor", "check the setup"},
	{"setup", "set up your shell"},
	{"manage", "add, rename, recolour, reorder, delete clusters"},
	{"new", "create a cluster"},
	{"update", "update kubewarp"},
	{"uninstall", "remove kubewarp"},
	{"version", "show the version"},
	{"help", "show all commands"},
}
