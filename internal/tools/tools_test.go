// SPDX-License-Identifier: GPL-3.0-or-later

package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLookPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "oc"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "kubectl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if p, ok := LookPath("oc", "/nonexistent:"+dir); !ok || p != filepath.Join(dir, "oc") {
		t.Errorf("oc: %q %v", p, ok)
	}
	if _, ok := LookPath("kubectl", dir); ok {
		t.Error("non-executable file found")
	}
}

func TestInstallHint(t *testing.T) {
	tests := []struct{ tool, goos, goarch, want string }{
		{OC, "linux", "amd64", "openshift-client-linux.tar.gz"},
		{OC, "linux", "arm64", "openshift-client-linux-arm64.tar.gz"},
		{OC, "darwin", "arm64", "brew install openshift-cli"},
		{OC, "darwin", "amd64", "openshift-client-mac.tar.gz"},
		{Kubectl, "linux", "arm64", "bin/linux/arm64/kubectl"},
		{Kubectl, "darwin", "amd64", "brew install kubectl"},
	}
	for _, tt := range tests {
		if got := InstallHint(tt.tool, tt.goos, tt.goarch); !strings.Contains(got, tt.want) {
			t.Errorf("%s %s/%s lacks %q:\n%s", tt.tool, tt.goos, tt.goarch, tt.want, got)
		}
	}
}
