// SPDX-License-Identifier: GPL-3.0-or-later

package profile

import (
	"strings"
	"testing"
)

// What a list sets up, and what export takes for such a login, never leads to a question.
func TestListLoginsAreUsual(t *testing.T) {
	for name, l := range map[string]*Login{
		"oidc":     {Method: LoginOIDC, Issuer: "https://id.example.com/realms/a", ClientID: "k8s", Scopes: []string{"email", "api://x/.default"}},
		"eks":      {Method: LoginEKS, Cluster: "dev", Region: "eu-west-1", Profile: "team"},
		"gke":      {Method: LoginGKE, Project: "example.com:dev", Location: "europe-west1", Cluster: "dev"},
		"aks":      {Method: LoginAKS, TenantID: "example.com"},
		"aks user": {Method: LoginAKS, TenantID: "example.com", ClientID: aksServerID},
	} {
		e := l.Exec()
		if e == nil || !UsualLogin(e.Command, e.Args) {
			t.Errorf("%s: %+v is not usual", name, e)
		}
	}
	for _, line := range []string{
		"kubectl oidc-login get-token --oidc-issuer-url https://a --oidc-client-id b --oidc-extra-scope=c,d",
		"kubelogin get-token --environment AzurePublicCloud --login azurecli --client-id x --server-id " + aksServerID,
	} {
		if w := strings.Fields(line); !UsualLogin(w[0], w[1:]) {
			t.Errorf("not usual: %s", line)
		}
	}
	for _, line := range []string{"tsh kube", "aws", "kubelogin", "kubectl get-token", "gke-gcloud-auth-plugin x"} {
		if w := strings.Fields(line); UsualLogin(w[0], w[1:]) {
			t.Errorf("usual: %s", line)
		}
	}
}
