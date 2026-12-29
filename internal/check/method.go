// SPDX-License-Identifier: GPL-3.0-or-later

package check

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
)

// Method is how a Kubernetes cluster is logged in to: which login program (exec plugin)
// its kubeconfig names, and how that program gets its login. Experimental: written from
// the documentation and source of these programs.
type Method struct {
	Provider string
	// Label is shown behind the cluster type: eks, gke, aks or oidc.
	Label string
	// Programs: the one the kubeconfig names, which every check needs, then those that
	// only a login needs for certain.
	Programs []string
	// Command logs in; nil if the program does it itself (Self) or cannot.
	Command []string
	// Self: the program asks the user to log in, mostly in a browser, whenever it is
	// called without a valid login. It is never called in the background.
	Self bool
	// Terminal: the login shows or asks something in the terminal.
	Terminal bool
	// Env is what the kubeconfig sets for the program.
	Env []string
}

// Label returns how a Kubernetes cluster is logged in to, "" if that is not known.
func Label(typ string, info kubeconfig.Info) string {
	if typ == config.TypeOpenShift {
		return ""
	}
	m, _ := MethodOf(info)
	return m.Label
}

// CanLogin reports whether kubewarp can start the login.
func (m Method) CanLogin() bool { return m.Command != nil || m.Self }

// flagValue returns the value of flags in args (--flag v, --flag=v): the last one, which is
// the one these programs use.
func flagValue(args []string, flags ...string) (value string) {
	for i, a := range args {
		k, v, eq := strings.Cut(a, "=")
		if !slices.Contains(flags, k) {
			continue
		}
		if eq {
			value = v
		} else if i+1 < len(args) {
			value = args[i+1]
		}
	}
	return value
}

func envValue(env []string, key string) string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

func hasFlag(args []string, flag string) bool {
	return slices.ContainsFunc(args, func(a string) bool { return a == flag || strings.HasPrefix(a, flag+"=") })
}

func isEKS(args []string) bool {
	i := slices.Index(args, "eks")
	return i >= 0 && i+1 < len(args) && args[i+1] == "get-token"
}

// MethodOf recognises the login program of a kubeconfig. ok = false: none, or unknown. It
// says how that program logs in, not that it may be run: see Checker.NeedsConsent.
func MethodOf(info kubeconfig.Info) (m Method, ok bool) {
	args := info.ExecArgs
	m = Method{Programs: []string{info.Exec}, Env: info.ExecEnv}
	switch base := filepath.Base(info.Exec); {
	case base == "aws" && isEKS(args), base == "aws-iam-authenticator":
		m.Provider, m.Label = "AWS", "eks"
		if base != "aws" {
			m.Programs = append(m.Programs, "aws")
		}
		// Which of aws' logins applies shows in its error: see awsLogin.
		m.Command = []string{"aws", "sso", "login"}
		profile := flagValue(args, "--profile")
		if profile == "" {
			profile = envValue(info.ExecEnv, "AWS_PROFILE")
		}
		if profile != "" {
			m.Command = append(m.Command, "--profile", profile)
		}
	case base == "gke-gcloud-auth-plugin":
		m.Provider, m.Label = "Google Cloud", "gke"
		m.Programs = append(m.Programs, "gcloud")
		m.Command = []string{"gcloud", "auth", "login"}
		if hasFlag(args, "--use_application_default_credentials") {
			m.Command = []string{"gcloud", "auth", "application-default", "login"}
		} else if a := flagValue(args, "--account"); a != "" && !strings.HasPrefix(a, "-") {
			m.Command = append(m.Command, a)
		}
	case base == "kubectl" && slices.Contains(args, "oidc-login"),
		base == "kubectl-oidc_login", base == "kubelogin" && hasFlag(args, "--oidc-issuer-url"):
		m.Provider, m.Label, m.Self = "OIDC", "oidc", true
		if base == "kubectl" {
			m.Programs = []string{"kubectl-oidc_login"}
		}
		switch flagValue(args, "--grant-type") {
		case "password", "device-code", "authcode-keyboard":
			m.Terminal = true
		}
	case base == "kubelogin":
		m.Provider, m.Label = "Azure", "aks"
		login := flagValue(args, "--login", "-l")
		if login == "" {
			login = envValue(info.ExecEnv, "AAD_LOGIN_METHOD")
		}
		switch login {
		case "azurecli":
			m.Programs = append(m.Programs, "az")
			m.Command = []string{"az", "login"}
			if t := flagValue(args, "--tenant-id", "-t"); t != "" {
				m.Command = append(m.Command, "--tenant", t)
			}
		case "azd":
			m.Programs = append(m.Programs, "azd")
			m.Command = []string{"azd", "auth", "login"}
		case "interactive":
			m.Self = true
		case "", "devicecode":
			m.Self, m.Terminal = true, true
		} // else: a service identity, nobody to log in
	default:
		return Method{}, false
	}
	return m, true
}

var (
	awsLoginRE = regexp.MustCompile(`(?i)'aws login'|login session`)
	awsSSORE   = regexp.MustCompile(`(?i)\bsso\b`)
)

// awsLogin picks the login command from what the failed check printed: aws sso login for
// IAM Identity Center profiles, aws login for console logins, nil for anything else, such
// as access keys, which no login renews.
func awsLogin(command []string, out string) []string {
	switch {
	case awsLoginRE.MatchString(out):
		return append([]string{"aws", "login"}, command[3:]...)
	case awsSSORE.MatchString(out):
		return command
	}
	return nil
}
