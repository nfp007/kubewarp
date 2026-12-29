// SPDX-License-Identifier: GPL-3.0-or-later

// Package tools finds the external programs kubewarp calls (oc, kubectl) and suggests how
// to install them when they are missing.
package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nfp007/kubewarp/internal/clean"
)

// External programs.
const (
	OC      = "oc"
	Kubectl = "kubectl"
	Git     = "git"
	AWS     = "aws"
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

// Find finds a program like kubectl does: a name in PATH, a relative path from dir, the
// directory of the kubeconfig.
func Find(name, pathEnv, dir string) (string, bool) {
	if !strings.Contains(name, "/") {
		return LookPath(name, pathEnv)
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(dir, name)
	}
	if st, err := os.Stat(name); err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o111 == 0 {
		return "", false
	}
	return name, true
}

// loginPrograms are the login programs of Kubernetes clusters: what they are and where
// their install instructions are.
var loginPrograms = map[string][2]string{
	"aws":                    {"AWS CLI, for EKS clusters", "https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html"},
	"aws-iam-authenticator":  {"for EKS clusters", "https://github.com/kubernetes-sigs/aws-iam-authenticator"},
	"gcloud":                 {"Google Cloud CLI, for GKE clusters", "https://cloud.google.com/sdk/docs/install"},
	"gke-gcloud-auth-plugin": {"for GKE clusters", "https://cloud.google.com/kubernetes-engine/docs/how-to/cluster-access-for-kubectl"},
	"kubelogin":              {"for AKS clusters", "https://azure.github.io/kubelogin/install.html"},
	"az":                     {"Azure CLI, for AKS clusters", "https://learn.microsoft.com/cli/azure/install-azure-cli"},
	"azd":                    {"Azure Developer CLI, for AKS clusters", "https://learn.microsoft.com/azure/developer/azure-developer-cli/install-azd"},
	"kubectl-oidc_login":     {"kubectl oidc-login, for clusters with an OIDC login", "https://github.com/int128/kubelogin#setup"},
}

// Missing says in one line that a program needed for what is not installed.
func Missing(tool, what string) string {
	page := "https://git-scm.com/downloads"
	if tool != Git {
		page = loginPrograms[tool][1]
	}
	return fmt.Sprintf("%s needs %s, which is not in your PATH; install it: %s", what, tool, page)
}

// InstallHint returns install instructions for tool on the given platform (GOOS, GOARCH).
func InstallHint(tool, goos, goarch string) string {
	tool = clean.Line(tool) // may come from a kubeconfig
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
		p, ok := loginPrograms[filepath.Base(tool)]
		if !ok {
			return fmt.Sprintf("%s is the login program of a cluster; install it as the cluster's provider describes.\n", tool)
		}
		fmt.Fprintf(&b, "%s (%s)\n  Install:   %s\n", tool, p[0], p[1])
	}
	return b.String()
}
