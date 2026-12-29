// SPDX-License-Identifier: GPL-3.0-or-later

package profile

import (
	"regexp"
	"slices"
	"strings"
)

var (
	roleRE = regexp.MustCompile(`^arn:aws[a-z-]*:iam::[0-9]{12}:role/[A-Za-z0-9_+=,.@/-]{1,512}$`)
	// plainRE is a name, an ID or an account: no address and no file://.
	plainRE  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.:@+=,~-]{0,254}$`)
	scopesRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/:@+~,-]{0,999}$`)
	secretRE = regexp.MustCompile(`^[^-]`)
	aksRE    = regexp.MustCompile(`(?i)^` + aksServerID + `$`)
	// Only this computer may reach the port that waits for the browser.
	listenRE = regexp.MustCompile(`^(localhost|127\.0\.0\.1|\[::1\]):[0-9]{1,5}$`)
	numberRE = regexp.MustCompile(`^[0-9]{1,5}$`)
	boolRE   = regexp.MustCompile(`^(true|false)$`)

	azureModeRE = words("azurecli", "azd", "devicecode", "interactive", "spn", "msi", "workloadidentity", "ropc")
	azureEnvRE  = words("AzurePublicCloud", "AzureUSGovernmentCloud", "AzureChinaCloud") // AKS has one ID in all of them
	oidcGrantRE = words("auto", "authcode", "authcode-keyboard", "password", "device-code")
)

func words(w ...string) *regexp.Regexp {
	return regexp.MustCompile(`^(` + strings.Join(w, "|") + `)$`)
}

// usage is how a login program is used for a kubeconfig: its command words and the options
// that change nothing but which login is meant.
type usage struct {
	command  []string
	options  map[string]*regexp.Regexp
	switches []string // options without a value
	repeated string   // the option that may be given more than once
}

var (
	oidcUsage = usage{
		command: []string{"get-token"},
		options: map[string]*regexp.Regexp{
			"--oidc-issuer-url": issuerRE, "--oidc-client-id": oidcRE, "--oidc-client-secret": secretRE,
			"--oidc-extra-scope": scopesRE, "--oidc-pkce-method": plainRE, "--grant-type": oidcGrantRE,
			"--listen-address": listenRE, "--username": plainRE, "--authentication-timeout-sec": numberRE,
		},
		switches: []string{"--oidc-use-pkce", "--oidc-use-access-token", "--skip-open-browser", "--force-refresh"},
		repeated: "--oidc-extra-scope",
	}
	oidcPluginUsage = usage{
		command: []string{"oidc-login", "get-token"},
		options: oidcUsage.options, switches: oidcUsage.switches, repeated: oidcUsage.repeated,
	}
	azureUsage = usage{
		command: []string{"get-token"},
		options: map[string]*regexp.Regexp{
			"--login": azureModeRE, "-l": azureModeRE, "--server-id": aksRE, "--client-id": plainRE,
			"--tenant-id": tenantRE, "-t": tenantRE, "--environment": azureEnvRE, "-e": azureEnvRE,
		},
	}
	usages = map[string]usage{
		"aws": {
			command: []string{"eks", "get-token"},
			options: map[string]*regexp.Regexp{
				"--cluster-name": awsClusterRE, "--cluster-id": awsClusterRE, "--region": regionRE, "--profile": awsProfileRE,
				"--role-arn": roleRE, "--role": roleRE, "--output": words("json"),
			},
		},
		"aws-iam-authenticator": {
			command: []string{"token"},
			options: map[string]*regexp.Regexp{
				"--cluster-id": awsClusterRE, "-i": awsClusterRE, "--region": regionRE, "--role": roleRE, "-r": roleRE,
				"--session-name": plainRE, "-s": plainRE,
			},
		},
		"gke-gcloud-auth-plugin": {
			options:  map[string]*regexp.Regexp{"--account": plainRE, "--project": gcpRE, "--location": gcpRE, "--cluster": gcpRE},
			switches: []string{"--use_application_default_credentials"},
		},
		"kubectl-oidc_login": oidcUsage,
		"kubectl":            oidcPluginUsage,
	}
)

// UsualLogin reports whether program (without a path) is a known login program and args are
// a usual way to call it. The programs can do much more than log in: send files, change
// their own settings, run other programs or get a token for another service. So everything
// that is not listed here is not usual.
func UsualLogin(program string, args []string) bool {
	u, ok := usages[program]
	if program == "kubelogin" { // two programs have this name
		u, ok = azureUsage, true
		if slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "--oidc-") }) {
			u = oidcUsage
		}
	}
	return ok && u.matches(args)
}

func (u usage) matches(args []string) bool {
	var command []string
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		name, value, eq := strings.Cut(args[i], "=")
		if !strings.HasPrefix(name, "-") {
			command = append(command, args[i])
			continue
		}
		if seen[name] && name != u.repeated {
			return false
		}
		seen[name] = true
		if slices.Contains(u.switches, name) {
			if eq && !boolRE.MatchString(value) {
				return false
			}
			continue
		}
		re := u.options[name]
		if re == nil {
			return false
		}
		if !eq {
			if i++; i == len(args) {
				return false
			}
			value = args[i]
		}
		if !re.MatchString(value) {
			return false
		}
	}
	return slices.Equal(command, u.command)
}
