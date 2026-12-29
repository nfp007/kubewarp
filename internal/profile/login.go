// SPDX-License-Identifier: GPL-3.0-or-later

package profile

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
)

// Login methods.
const (
	LoginOIDC = "oidc"
	LoginEKS  = "eks"
	LoginGKE  = "gke"
	LoginAKS  = "aks"
)

// Login says how users log in to a Kubernetes cluster. It holds no credentials and no
// command: kubewarp builds the command from these fields (Exec).
type Login struct {
	Method   string   `yaml:"method"`
	Issuer   string   `yaml:"issuer,omitempty"`      // oidc
	Scopes   []string `yaml:"scopes,omitempty,flow"` // oidc
	ClientID string   `yaml:"clientID,omitempty"`    // oidc; aks: log in in a browser, not with az
	Cluster  string   `yaml:"cluster,omitempty"`     // eks; gke: for people only
	Region   string   `yaml:"region,omitempty"`      // eks
	Profile  string   `yaml:"profile,omitempty"`     // eks: a local AWS profile
	Project  string   `yaml:"project,omitempty"`     // gke: for people only
	Location string   `yaml:"location,omitempty"`    // gke: for people only
	TenantID string   `yaml:"tenantID,omitempty"`    // aks
	ServerID string   `yaml:"serverID,omitempty"`    // aks: only aksServerID, which is the default
}

// aksServerID is Microsoft's application for the API servers of AKS, "the same in all
// environments" (https://learn.microsoft.com/en-us/azure/aks/kubelogin-authentication). With
// another ID the cluster would get a token for another service, such as Azure itself.
const aksServerID = "6dae42f8-4368-4678-94ff-3960e28e3630"

// Patterns of the values. No value may begin with "-", so none becomes an option, and
// none that is an argument of aws may look like file://, which aws would read.
var (
	awsClusterRE = regexp.MustCompile(`^[0-9A-Za-z][A-Za-z0-9_-]{0,99}$`)
	regionRE     = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	awsProfileRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@/+=,-]{0,127}$`)
	gcpRE        = regexp.MustCompile(`^[a-z0-9][a-z0-9.:-]{0,99}$`)
	guidRE       = regexp.MustCompile(`^[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}$`)
	tenantRE     = regexp.MustCompile(`^([0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}|([A-Za-z0-9][A-Za-z0-9-]{0,62}\.){1,8}[A-Za-z]{2,63})$`)
	// No comma: the program would make two scopes of one.
	oidcRE   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/:@+~-]{0,254}$`)
	issuerRE = regexp.MustCompile(`^https://[A-Za-z0-9.-]{1,253}(:[0-9]{1,5})?(/[A-Za-z0-9._~%:@+=/-]{0,255})?$`)
)

const maxScopes = 32

type loginField struct {
	name   string
	need   bool
	re     *regexp.Regexp
	values func(*Login) []string
}

func one(get func(*Login) string) func(*Login) []string {
	return func(l *Login) []string {
		if s := get(l); s != "" {
			return []string{s}
		}
		return nil
	}
}

var (
	issuerOf   = one(func(l *Login) string { return l.Issuer })
	clientIDOf = one(func(l *Login) string { return l.ClientID })
	clusterOf  = one(func(l *Login) string { return l.Cluster })
	regionOf   = one(func(l *Login) string { return l.Region })
	profileOf  = one(func(l *Login) string { return l.Profile })
	projectOf  = one(func(l *Login) string { return l.Project })
	locationOf = one(func(l *Login) string { return l.Location })
	tenantIDOf = one(func(l *Login) string { return l.TenantID })
	serverIDOf = one(func(l *Login) string { return l.ServerID })
	scopesOf   = func(l *Login) []string { return l.Scopes }

	loginFields = map[string][]loginField{
		LoginOIDC: {{"issuer", true, issuerRE, issuerOf}, {"clientID", true, oidcRE, clientIDOf}, {"scopes", false, oidcRE, scopesOf}},
		LoginEKS:  {{"cluster", true, awsClusterRE, clusterOf}, {"region", false, regionRE, regionOf}, {"profile", false, awsProfileRE, profileOf}},
		LoginGKE:  {{"project", false, gcpRE, projectOf}, {"location", false, gcpRE, locationOf}, {"cluster", false, gcpRE, clusterOf}},
		LoginAKS:  {{"serverID", false, guidRE, serverIDOf}, {"tenantID", false, tenantRE, tenantIDOf}, {"clientID", false, guidRE, clientIDOf}},
	}
	allLoginFields = []loginField{
		{"issuer", false, nil, issuerOf},
		{"scopes", false, nil, scopesOf},
		{"clientID", false, nil, clientIDOf},
		{"cluster", false, nil, clusterOf},
		{"region", false, nil, regionOf},
		{"profile", false, nil, profileOf},
		{"project", false, nil, projectOf},
		{"location", false, nil, locationOf},
		{"tenantID", false, nil, tenantIDOf},
		{"serverID", false, nil, serverIDOf},
	}
)

func (l *Login) check() error {
	fields, ok := loginFields[l.Method]
	if !ok {
		return fmt.Errorf("invalid login method %q (%s, %s, %s or %s)", clean.Short(l.Method, 40), LoginOIDC, LoginEKS, LoginGKE, LoginAKS)
	}
	for _, f := range allLoginFields {
		if len(f.values(l)) > 0 && !slices.ContainsFunc(fields, func(o loginField) bool { return o.name == f.name }) {
			return fmt.Errorf("%s does not belong to the method %s", f.name, l.Method)
		}
	}
	for _, f := range fields {
		values := f.values(l)
		if f.need && len(values) == 0 {
			return fmt.Errorf("%s is missing (method %s)", f.name, l.Method)
		}
		if len(values) > maxScopes {
			return fmt.Errorf("too many %s", f.name)
		}
		for _, s := range values {
			if f.re.MatchString(s) {
				continue
			}
			if f.name == "issuer" {
				return fmt.Errorf("invalid issuer %q (like https://login.example.com)", clean.Short(s, 100))
			}
			return fmt.Errorf("invalid %s %q", f.name, clean.Short(s, 60))
		}
	}
	if l.ServerID != "" && !strings.EqualFold(l.ServerID, aksServerID) {
		return fmt.Errorf("serverID must be %s, that of all AKS clusters, or left out", aksServerID)
	}
	if l.Method == LoginAKS && l.ClientID != "" && l.TenantID == "" {
		return fmt.Errorf("tenantID is missing (method %s with clientID)", l.Method)
	}
	if l.Issuer != "" {
		if _, err := url.Parse(l.Issuer); err != nil {
			return fmt.Errorf("invalid issuer %q (like https://login.example.com)", clean.Short(l.Issuer, 100))
		}
	}
	return nil
}

// Exec returns the login program for l as its provider documents it. nil if there is no
// login or a value in it is not valid.
func (l *Login) Exec() *kubeconfig.Exec {
	if l == nil || l.check() != nil {
		return nil
	}
	switch l.Method {
	case LoginOIDC:
		e := &kubeconfig.Exec{
			APIVersion: kubeconfig.ExecV1, Command: "kubectl", InteractiveMode: "Never",
			Args:        []string{"oidc-login", "get-token", "--oidc-issuer-url=" + l.Issuer, "--oidc-client-id=" + l.ClientID},
			InstallHint: "Install the kubectl plugin oidc-login: https://github.com/int128/kubelogin",
		}
		for _, s := range l.Scopes {
			e.Args = append(e.Args, "--oidc-extra-scope="+s)
		}
		return e
	case LoginEKS:
		e := &kubeconfig.Exec{APIVersion: kubeconfig.ExecV1beta1, Command: "aws"}
		if l.Region != "" {
			e.Args = []string{"--region", l.Region}
		}
		e.Args = append(e.Args, "eks", "get-token", "--cluster-name", l.Cluster, "--output", "json")
		if l.Profile != "" {
			e.Env = []kubeconfig.ExecVar{{Name: "AWS_PROFILE", Value: l.Profile}}
		}
		return e
	case LoginGKE:
		return &kubeconfig.Exec{
			APIVersion: kubeconfig.ExecV1beta1, Command: "gke-gcloud-auth-plugin", ProvideClusterInfo: true,
			InstallHint: "Install gke-gcloud-auth-plugin: https://cloud.google.com/kubernetes-engine/docs/how-to/cluster-access-for-kubectl",
		}
	}
	e := &kubeconfig.Exec{
		APIVersion: kubeconfig.ExecV1beta1, Command: "kubelogin", Args: []string{"get-token", "--login", "azurecli", "--server-id", aksServerID},
		InstallHint: "Install kubelogin: https://azure.github.io/kubelogin/install.html",
	}
	if l.ClientID != "" {
		e.Args[2] = "interactive"
		e.Args = append(e.Args, "--client-id", l.ClientID)
	}
	if l.TenantID != "" {
		e.Args = append(e.Args, "--tenant-id", l.TenantID)
	}
	return e
}

// LoginOf returns the login that stands for e. ok = false: e has something that a list
// cannot say, such as another option, a variable, a path or a client secret.
func LoginOf(e *kubeconfig.Exec) (l *Login, ok bool) {
	if e == nil || e.APIVersion != kubeconfig.ExecV1 && e.APIVersion != kubeconfig.ExecV1beta1 {
		return nil, false
	}
	l = &Login{}
	words, flags, ok := splitArgs(e.Args)
	if !ok {
		return nil, false
	}
	take := func(name string) string {
		v := flags[name]
		delete(flags, name)
		if len(v) != 1 {
			if len(v) > 1 {
				ok = false
			}
			return ""
		}
		return v[0]
	}
	want := ""
	switch e.Command {
	case "aws":
		want, l.Method, l.Cluster, l.Region = "eks get-token", LoginEKS, take("--cluster-name"), take("--region")
		if o := take("--output"); o != "" && o != "json" {
			return nil, false
		}
	case "gke-gcloud-auth-plugin":
		l.Method = LoginGKE
	case "kubectl":
		want, l.Method, l.Issuer, l.ClientID = "oidc-login get-token", LoginOIDC, take("--oidc-issuer-url"), take("--oidc-client-id")
		for _, s := range flags["--oidc-extra-scope"] {
			l.Scopes = append(l.Scopes, strings.Split(s, ",")...)
		}
		delete(flags, "--oidc-extra-scope")
	case "kubelogin":
		want, l.Method, l.ServerID, l.ClientID, l.TenantID = "get-token", LoginAKS, take("--server-id"), take("--client-id"), take("--tenant-id")
		if l.ServerID == "" {
			return nil, false // kubelogin itself has no default
		}
		mode := take("--login")
		if mode == "azurecli" {
			l.ClientID = "" // not used for this login
		} else if mode != "interactive" || l.ClientID == "" {
			return nil, false
		}
		if env := take("--environment"); env != "" && env != "AzurePublicCloud" {
			return nil, false
		}
	default:
		return nil, false
	}
	for _, v := range e.Env {
		if l.Method != LoginEKS || v.Name != "AWS_PROFILE" || v.Value == "" || l.Profile != "" {
			return nil, false
		}
		l.Profile = v.Value
	}
	if !ok || strings.Join(words, " ") != want || len(flags) > 0 || l.check() != nil {
		return nil, false
	}
	return l, true
}

// splitArgs splits args into words and options, which all have a value (--a v, --a=v).
func splitArgs(args []string) (words []string, flags map[string][]string, ok bool) {
	flags = map[string][]string{}
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") {
			words = append(words, args[i])
			continue
		}
		name, value, eq := strings.Cut(args[i], "=")
		if !eq {
			if i++; i == len(args) {
				return nil, nil, false
			}
			value = args[i]
		}
		if value == "" {
			return nil, nil, false
		}
		flags[name] = append(flags[name], value)
	}
	return words, flags, true
}

// PublicExec returns e as kubewarp writes it if a list could say it, so that it holds no
// secret; otherwise nil.
func PublicExec(e *kubeconfig.Exec) *kubeconfig.Exec {
	if l, ok := LoginOf(e); ok {
		return l.Exec()
	}
	return nil
}
