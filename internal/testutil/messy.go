// SPDX-License-Identifier: GPL-3.0-or-later

package testutil

import (
	_ "embed"
	"testing"
)

//go:embed testdata/messy.kubeconfig
var messy string

// Messy writes a large, untidy kubeconfig with the files it names to dir (below the home)
// and returns its path.
func (h *Home) Messy(t *testing.T, dir string) string {
	t.Helper()
	for _, f := range []string{"ca.crt", "admin.crt", "admin.key"} {
		h.Write(t, dir+"/certs/"+f, f)
	}
	return h.Write(t, dir+"/config", messy)
}
