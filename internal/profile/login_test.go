// SPDX-License-Identifier: GPL-3.0-or-later

package profile

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/kubeconfig"
)

const (
	guid1 = "6dae42f8-4368-4678-94ff-3960e28e3630"
	guid2 = "80faf920-1908-4b52-b5ef-a8e7bedfc67a"
	guid3 = "11111111-2222-3333-4444-555555555555"
)

var logins = map[string]struct {
	login Login
	line  string // command and arguments
}{
	"oidc":        {Login{Method: "oidc", Issuer: "https://login.example.com/realms/dev", ClientID: "kube"}, "kubectl oidc-login get-token --oidc-issuer-url=https://login.example.com/realms/dev --oidc-client-id=kube"},
	"oidc scopes": {Login{Method: "oidc", Issuer: "https://login.example.com:8443/", ClientID: "123.apps", Scopes: []string{"email", "api://x/.default"}}, "kubectl oidc-login get-token --oidc-issuer-url=https://login.example.com:8443/ --oidc-client-id=123.apps --oidc-extra-scope=email --oidc-extra-scope=api://x/.default"},
	"eks":         {Login{Method: "eks", Cluster: "shop"}, "aws eks get-token --cluster-name shop --output json"},
	"eks all":     {Login{Method: "eks", Cluster: "shop_1", Region: "eu-central-1", Profile: "example.dev"}, "aws --region eu-central-1 eks get-token --cluster-name shop_1 --output json"},
	"eks numbers": {Login{Method: "eks", Cluster: "0123", Profile: "true"}, "aws eks get-token --cluster-name 0123 --output json"},
	"gke":         {Login{Method: "gke"}, "gke-gcloud-auth-plugin"},
	"aks":         {Login{Method: "aks", ServerID: guid1}, "kubelogin get-token --login azurecli --server-id " + guid1},
	"aks tenant":  {Login{Method: "aks", ServerID: guid1, TenantID: "example.onmicrosoft.com"}, "kubelogin get-token --login azurecli --server-id " + guid1 + " --tenant-id example.onmicrosoft.com"},
	"aks browser": {Login{Method: "aks", ServerID: guid1, TenantID: guid3, ClientID: guid2}, "kubelogin get-token --login interactive --server-id " + guid1 + " --client-id " + guid2 + " --tenant-id " + guid3},
}

func TestLoginExec(t *testing.T) {
	for name, tt := range logins {
		e := tt.login.Exec()
		if e == nil {
			t.Errorf("%s: %v", name, tt.login.check())
			continue
		}
		if got := strings.Join(append([]string{e.Command}, e.Args...), " "); got != tt.line {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, tt.line)
		}
		if v1 := e.APIVersion == kubeconfig.ExecV1; v1 != (tt.login.Method == "oidc") || v1 != (e.InteractiveMode == "Never") || e.ProvideClusterInfo != (tt.login.Method == "gke") {
			t.Errorf("%s: %+v", name, e)
		}
		if tt.login.Profile != "" && !reflect.DeepEqual(e.Env, []kubeconfig.ExecVar{{Name: "AWS_PROFILE", Value: tt.login.Profile}}) {
			t.Errorf("%s: env %+v", name, e.Env)
		}
		// Written to a file and read back, it is the same, and stands for the same login.
		p := filepath.Join(t.TempDir(), "config")
		if err := os.WriteFile(p, kubeconfig.ForCluster("a", kubeconfig.Connection{Server: "https://a.example.com", Login: e}), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := kubeconfig.ReadLogin(p)
		if err != nil || !reflect.DeepEqual(got.Exec, e) {
			t.Errorf("%s: %v\ngot  %+v\nwant %+v", name, err, got.Exec, e)
		}
		if l, ok := LoginOf(got.Exec); !ok || !reflect.DeepEqual(*l, tt.login) {
			t.Errorf("%s: back %+v %v", name, l, ok)
		}
	}
	if gke := (&Login{Method: "gke", Project: "dev-1", Location: "europe-west6", Cluster: "shop"}).Exec(); len(gke.Args) != 0 {
		t.Errorf("the fields of gke are for people: %v", gke.Args)
	}
	if (*Login)(nil).Exec() != nil || (&Login{Method: "eks", Cluster: "--x"}).Exec() != nil {
		t.Error("an invalid login was written")
	}
}

// Nothing in a list may become an option, a file that is read, or another scope.
func TestLoginRejects(t *testing.T) {
	bad := []string{
		"-x", "--x", "a b", "a\tb", "a\nb", "a\x1b[2J", "a\x00", "a\u202Eb", "$(id)", "`id`", "$HOME", "a;b", "a|b", "a&b", "a'b", `a"b`, `a\b`, "é",
		strings.Repeat("a", 600), " a", "a ", "a\n",
	}
	set := map[string]func(l *Login, v string){
		"oidc issuer": func(l *Login, v string) { l.Issuer = v }, "oidc clientID": func(l *Login, v string) { l.ClientID = v },
		"oidc scopes": func(l *Login, v string) { l.Scopes = []string{v} },
		"eks cluster": func(l *Login, v string) { l.Cluster = v }, "eks region": func(l *Login, v string) { l.Region = v },
		"eks profile": func(l *Login, v string) { l.Profile = v },
		"gke project": func(l *Login, v string) { l.Project = v }, "gke location": func(l *Login, v string) { l.Location = v },
		"gke cluster":  func(l *Login, v string) { l.Cluster = v },
		"aks serverID": func(l *Login, v string) { l.ServerID = v }, "aks tenantID": func(l *Login, v string) { l.TenantID = v },
		"aks clientID": func(l *Login, v string) { l.ClientID = v },
	}
	more := map[string][]string{
		"oidc issuer": {
			"http://login.example.com", "https://", "https://u:p@login.example.com", "https://u@login.example.com", "https://login.example.com?a=b",
			"https://login.example.com#a", "HTTPS://login.example.com", "file:///etc/passwd", "login.example.com", "https://login.example.com/%zz", "https://-x@y",
		},
		"oidc scopes":  {"a,b", "a=b"},
		"eks cluster":  {"file://x", "fileb://x", "a/b", "a.b", strings.Repeat("a", 101)},
		"eks region":   {"file://x", "EU", "a/b"},
		"eks profile":  {"file://x"},
		"aks serverID": {"example.com", guid1 + "a"}, "aks clientID": {"example.com"}, "aks tenantID": {"tenant", "a..b", "file://x"},
	}
	for name, f := range set {
		method, _, _ := strings.Cut(name, " ")
		for _, v := range append(bad, more[name]...) {
			l := map[string]Login{
				"oidc": logins["oidc"].login, "eks": logins["eks"].login, "gke": {Method: "gke"}, "aks": logins["aks browser"].login,
			}[method]
			f(&l, v)
			if err := l.check(); err == nil || strings.ContainsAny(err.Error(), "\x1b\x00\n") {
				t.Errorf("%s %q: %v", name, v, err)
			}
			if l.Exec() != nil {
				t.Errorf("%s %q was written", name, v)
			}
		}
	}
	if err := (&Login{Method: "aks", ServerID: guid1, ClientID: guid2}).check(); err == nil {
		t.Error("aks: a client without a tenant")
	}
	if err := (&Login{Method: "oidc", Issuer: "https://a", ClientID: "a", Scopes: make([]string, 33)}).check(); err == nil {
		t.Error("33 scopes")
	}
}

func TestLoginOf(t *testing.T) {
	exec := func(line string, env ...kubeconfig.ExecVar) *kubeconfig.Exec {
		f := strings.Fields(line)
		return &kubeconfig.Exec{APIVersion: kubeconfig.ExecV1beta1, Command: f[0], Args: f[1:], Env: env}
	}
	for line, want := range map[string]Login{
		"aws eks get-token --cluster-name=shop --region=eu-west-1":                                               {Method: "eks", Cluster: "shop", Region: "eu-west-1"},
		"kubectl oidc-login get-token --oidc-issuer-url https://a --oidc-client-id b --oidc-extra-scope=c,d":     {Method: "oidc", Issuer: "https://a", ClientID: "b", Scopes: []string{"c", "d"}},
		"kubelogin get-token --environment AzurePublicCloud --login azurecli --client-id x --server-id " + guid1: {Method: "aks", ServerID: guid1},
	} {
		if l, ok := LoginOf(exec(line)); !ok || !reflect.DeepEqual(*l, want) {
			t.Errorf("%s: %+v %v", line, l, ok)
		}
	}
	oidc := logins["oidc"].line
	for _, e := range []*kubeconfig.Exec{
		nil,
		exec("/usr/bin/aws eks get-token --cluster-name shop"),
		exec("aws eks get-token --cluster-name shop --role-arn arn:x"),
		exec("aws eks get-token --cluster-name shop --cluster-name other"),
		exec("aws eks get-token --cluster-name"),
		exec("aws eks get-token"),
		exec("aws eks get-token more --cluster-name shop"),
		exec("aws sso login --cluster-name shop"),
		exec("aws eks get-token --cluster-name shop --output text"),
		exec("aws eks get-token --cluster-name shop", kubeconfig.ExecVar{Name: "AWS_CONFIG_FILE", Value: "/x"}),
		exec("aws eks get-token --cluster-name shop", kubeconfig.ExecVar{Name: "AWS_PROFILE", Value: "a"}, kubeconfig.ExecVar{Name: "AWS_PROFILE", Value: "b"}),
		exec("gke-gcloud-auth-plugin --use_application_default_credentials"),
		exec("gke-gcloud-auth-plugin", kubeconfig.ExecVar{Name: "AWS_PROFILE", Value: "a"}),
		exec(oidc + " --oidc-client-secret=s3cret"),
		exec(oidc + " --grant-type=device-code"),
		exec(oidc + " -v1"),
		exec(strings.Replace(oidc, "https:", "http:", 1)),
		exec("kubelogin get-token --login devicecode --server-id " + guid1 + " --client-id " + guid2 + " --tenant-id " + guid3),
		exec("kubelogin get-token --login spn --server-id " + guid1 + " --client-id " + guid2 + " --client-secret s3cret"),
		exec("kubelogin get-token --server-id " + guid1),
		exec("kubelogin get-token --login azurecli --environment AzureChinaCloud --server-id " + guid1),
		exec("helper --x y"),
		{APIVersion: "client.authentication.k8s.io/v1alpha1", Command: "gke-gcloud-auth-plugin"},
	} {
		if l, ok := LoginOf(e); ok {
			t.Errorf("%+v is %+v", e, l)
		}
	}
}
