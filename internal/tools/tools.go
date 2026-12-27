// Package tools finds the external programs kubewarp calls (oc, kubectl) and suggests how
// to install them when they are missing.
package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// External programs.
const (
	OC      = "oc"
	Kubectl = "kubectl"
)

// LookPath finds name in the PATH list pathEnv (not the process PATH, so tests can pass
// their own).
func LookPath(name, pathEnv string) (string, bool) {
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			dir = "."
		}
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0 {
			return p, true
		}
	}
	return "", false
}

// InstallHint returns install instructions for tool on the given platform (GOOS, GOARCH).
func InstallHint(tool, goos, goarch string) string {
	var b strings.Builder
	switch tool {
	case OC:
		file := map[string]string{
			"linux/amd64":  "openshift-client-linux.tar.gz",
			"linux/arm64":  "openshift-client-linux-arm64.tar.gz",
			"darwin/amd64": "openshift-client-mac.tar.gz",
			"darwin/arm64": "openshift-client-mac-arm64.tar.gz",
		}[goos+"/"+goarch]
		b.WriteString("oc (OpenShift CLI) is needed for OpenShift clusters (status check and browser login).\n")
		if goos == "darwin" {
			b.WriteString("  Homebrew:  brew install openshift-cli\n")
		}
		if file != "" {
			fmt.Fprintf(&b, `  Download:  curl -fsSLO https://mirror.openshift.com/pub/openshift-v4/clients/ocp/stable/%[1]s
             tar -xzf %[1]s oc && install -m 0755 oc ~/.local/bin/oc && rm oc %[1]s
`, file)
		}
		b.WriteString("  Docs:      https://docs.redhat.com/en/documentation/openshift_container_platform/latest/html/cli_tools/openshift-cli-oc\n")
		b.WriteString("  Your cluster's web console also offers it under ? → Command line tools (matches the cluster version).\n")
	case Kubectl:
		b.WriteString("kubectl is needed for Kubernetes clusters (status check).\n")
		if goos == "darwin" {
			b.WriteString("  Homebrew:  brew install kubectl\n")
		}
		fmt.Fprintf(&b, `  mise:      mise use -g kubectl
  Download:  curl -fsSLO "https://dl.k8s.io/release/$(curl -fsSL https://dl.k8s.io/release/stable.txt)/bin/%s/%s/kubectl"
             install -m 0755 kubectl ~/.local/bin/kubectl && rm kubectl
  Docs:      https://kubernetes.io/docs/tasks/tools/
`, goos, goarch)
		b.WriteString("  oc also works as kubectl: ln -s \"$(command -v oc)\" ~/.local/bin/kubectl\n")
	default:
		fmt.Fprintf(&b, "%s: no install hint\n", tool)
	}
	return b.String()
}
