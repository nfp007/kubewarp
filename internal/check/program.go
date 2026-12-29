// SPDX-License-Identifier: GPL-3.0-or-later

package check

import (
	"slices"
	"strings"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/tools"
)

// ProgramNotAllowed is the detail of a cluster that answers, but whose kubeconfig names a
// program the user has not allowed yet: it is not run, so the login is not checked.
const ProgramNotAllowed = "its login program is not allowed yet; switch to it to decide"

// safeEnv is what a kubeconfig may set for a known program. Others can make it run
// something else (PATH, AWS_CONFIG_FILE with a credential_process, PYTHONPATH, …).
var safeEnv = []string{
	"AWS_PROFILE", "AWS_REGION", "AWS_DEFAULT_REGION", "AWS_STS_REGIONAL_ENDPOINTS",
	"USE_GKE_GCLOUD_AUTH_PLUGIN",
	"AAD_LOGIN_METHOD", "AAD_SERVICE_PRINCIPAL_CLIENT_ID", "AZURE_CLIENT_ID", "AZURE_TENANT_ID",
}

// runFlags make a known program run another one or load code.
var runFlags = []string{"--browser-command", "--azure-config-dir"}

// NeedsConsent reports whether the kubeconfig names a program that the clients would run
// and that kubewarp neither knows nor was allowed to run. Such a kubeconfig may come from
// someone else, and adding it to the list must not be enough to run what it names.
func (c *Checker) NeedsConsent(cl config.Cluster, info kubeconfig.Info) bool {
	return info.Exec != "" && !c.knownProgram(info) && cl.Program != info.ProgramID()
}

func (c *Checker) knownProgram(info kubeconfig.Info) bool {
	if _, ok := MethodOf(info); !ok {
		return false
	}
	if i := strings.LastIndexByte(info.Exec, '/'); i >= 0 {
		// A path is the known program only if it is the installed one.
		if p, ok := tools.LookPath(info.Exec[i+1:], c.pathEnv()); !ok || p != info.Exec {
			return false
		}
	}
	for _, kv := range info.ExecEnv {
		if k, _, _ := strings.Cut(kv, "="); !slices.Contains(safeEnv, k) {
			return false
		}
	}
	return !slices.ContainsFunc(runFlags, func(f string) bool { return hasFlag(info.ExecArgs, f) })
}
