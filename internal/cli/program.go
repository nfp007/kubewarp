// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"fmt"

	"github.com/nfp007/kubewarp/internal/check"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/status"
)

// allowProgram asks before a program that the kubeconfig of cl names, and that kubewarp
// does not know, is run for the first time or after it changed. It returns the cluster as
// now configured, and false if the program must not run.
func allowProgram(env Env, p paths.Paths, chk *check.Checker, cl config.Cluster) (config.Cluster, bool) {
	info, err := kubeconfig.Read(p.KubeConfig(cl.Name))
	if err != nil || !chk.NeedsConsent(cl, info) {
		return cl, true // unreadable: the check says so
	}
	w := env.Stderr
	if !env.Interactive {
		fmt.Fprintf(w, "%s: its kubeconfig runs a program that you have not allowed: %s\n", cl.Name, info.Program())
		fmt.Fprintf(w, "To decide, run in a terminal: %s %s\n", fnName(env), cl.Name)
		return cl, false
	}
	allowed := false
	lines := programLines(info, cl.Program != "")
	_, err = env.RunMenu(menu.ProgramOnly(cl.Name, lines, func() error {
		if err := newStore(p).AllowProgram(cl.Name, info.ProgramID()); err != nil {
			return err
		}
		allowed = true
		return nil
	}))
	if err != nil {
		fmt.Fprintln(w, "kubewarp:", err)
	}
	if !allowed {
		fmt.Fprintf(w, "%s: program not allowed, nothing was run\n", cl.Name)
		return cl, false
	}
	// The cached state comes from a check without the program.
	_ = status.Remove(p.StatusDir(), cl.Name)
	cl.Program = info.ProgramID()
	return cl, true
}

// choose notes that the user has chosen cl by switching or logging in to it. If that cannot
// be written down, its login program must not run: that is an error, unless it has none.
func choose(p paths.Paths, cl config.Cluster) (config.Cluster, error) {
	now, err := newStore(p).Choose(cl)
	if err != nil && !hasProgram(p.KubeConfig(cl.Name)) {
		return cl, nil
	}
	if err != nil {
		return cl, fmt.Errorf("%s: cannot note in config.yaml that you use it now: %w", cl.Name, err)
	}
	return now, nil
}

const (
	programWidth    = 72
	programLinesMax = 12
)

// programLines is the text of the question. A long command is shown in full, or says how
// much is missing: nothing may hide behind its length.
func programLines(info kubeconfig.Info, changed bool) []string {
	out := []string{"To log in, its kubeconfig runs this program on your computer:"}
	if changed {
		out = []string{"The program its kubeconfig runs has CHANGED since you allowed it:"}
	}
	add := func(prefix, text string) {
		r := []rune(text)
		for n := 0; len(r) > 0; n++ {
			if n == programLinesMax {
				out = append(out, fmt.Sprintf("  … %d more characters: look at the kubeconfig first", len(r)))
				return
			}
			k := min(len(r), programWidth)
			out = append(out, "  "+prefix+string(r[:k]))
			r = r[k:]
		}
	}
	add("", info.Program())
	if env := info.ProgramEnv(); env != "" {
		out = append(out, "with these settings:")
		add("", env)
	}
	return append(out, "Allow it only if you trust whoever gave you the kubeconfig.")
}
