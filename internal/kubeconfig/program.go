// SPDX-License-Identifier: GPL-3.0-or-later

package kubeconfig

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"

	"github.com/nfp007/kubewarp/internal/clean"
)

// ProgramID identifies the login program with its arguments and environment, "" if there
// is none. It changes when any of them does.
func (i Info) ProgramID() string {
	if i.Exec == "" {
		return ""
	}
	h := sha256.New()
	for _, list := range [][]string{{i.Exec}, i.ExecArgs, i.ExecEnv} {
		h.Write([]byte(strconv.Itoa(len(list)) + "\x00"))
		for _, s := range list {
			h.Write([]byte(strconv.Itoa(len(s)) + "\x00" + s))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Program is the login program with its arguments, to show it to the user.
func (i Info) Program() string {
	if i.Exec == "" {
		return ""
	}
	return words(append([]string{i.Exec}, i.ExecArgs...))
}

// ProgramEnv is what the kubeconfig sets in the program's environment, to show it.
func (i Info) ProgramEnv() string { return words(i.ExecEnv) }

var (
	secretRE = regexp.MustCompile(`(?i)(secret|password|passwd|token|access[-_]?key)$`)
	plainRE  = regexp.MustCompile(`^[\w@%+=:,./~-]+$`)
)

// words joins list like a command line. Values of secrets are replaced, but only plain
// ones: anything a shell could run is always shown. Text that is not plain is quoted, so
// what is one argument looks like one.
func words(list []string) string {
	out := make([]string, 0, len(list))
	hide := false
	for n, w := range list {
		k, _, eq := strings.Cut(w, "=")
		switch {
		case !plainRE.MatchString(w):
			w, hide = strconv.QuoteToGraphic(w), false
		case hide && !strings.HasPrefix(w, "-"):
			w, hide = "***", false
		case eq && secretRE.MatchString(k):
			w = k + "=***"
		case n > 0 && strings.HasPrefix(w, "-"):
			hide = secretRE.MatchString(w)
		}
		out = append(out, clean.Line(w))
	}
	return strings.Join(out, " ")
}
