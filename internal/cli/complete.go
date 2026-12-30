// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"io"
	"slices"
	"strings"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
)

// complete prints the candidates of the kw function's first or second argument, one per
// line: "word\tdescription" (fish, bash) or "word:description" (zsh). The arguments of
// kw sync are completed with "sync" and the words after it, that of kw update with "update".
func complete(env Env, args []string) error {
	pos, zsh := "1", false
	var after []string
	isSync := len(args) > 0 && args[0] == "sync"
	if isSync {
		args, after = nil, args[1:]
		if n := len(after); n > 0 && after[n-1] == "--zsh" {
			zsh, after = true, after[:n-1]
		}
		after = slices.DeleteFunc(after, func(w string) bool { return w == "" })
	}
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
	isUpdate := pos == "update"
	if isUpdate {
		lines = [][2]string{
			{config.UpdateNotify, "say when there is a new version"},
			{config.UpdateAuto, "install new versions"},
			{config.UpdateOff, "never look for new versions"},
			{"--check", "only look now"},
		}
	}
	if isSync {
		lines = syncWords(p, cfg, after)
	}
	for _, cl := range cfg.Clusters {
		if isSync || isUpdate {
			break
		}
		desc := cl.Type
		if info, err := kubeconfig.Read(p.KubeConfig(cl.Name)); err == nil && info.Server != "" {
			desc = info.Server
		}
		lines = append(lines, [2]string{cl.Name, desc})
	}
	if pos == "1" && !isSync {
		lines = append(lines, [2]string{"none", "select no cluster"})
		lines = append(lines, ksSubcommandHelp...)
	}
	sep := "\t"
	if zsh {
		sep = ":"
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(clean.Line(l[0]) + sep + clean.Line(l[1]) + "\n") // the server is free text
	}
	_, err = io.WriteString(env.Stdout, b.String())
	return err
}

var ksSubcommandHelp = [][2]string{
	{"login", "check the selected cluster, log in if needed"},
	{"list", "check all clusters now and list them"},
	{"ls", "short for list"},
	{"import", "add kubeconfigs, the clusters of a large one, or a shared list"},
	{"export", "write a cluster list for your team, without credentials"},
	{"sync", "apply the changes of shared lists; add, remove, list, ..."},
	{"clone", "copy a cluster as one of your own"},
	{"doctor", "check the setup"},
	{"setup", "set up your shell"},
	{"manage", "add, clone, rename, recolour, reorder, delete clusters"},
	{"new", "create a cluster"},
	{"update", "update kubewarp; notify, auto, off: what happens with new versions"},
	{"uninstall", "remove kubewarp"},
	{"version", "show the version"},
	{"help", "show all commands"},
}
