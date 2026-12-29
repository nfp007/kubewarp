// SPDX-License-Identifier: GPL-3.0-or-later

package check

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/profile"
)

// Logins that a list sets up are known methods, so they need no approval and log in like
// those of a kubeconfig written by hand.
func TestListLogins(t *testing.T) {
	const id = "6dae42f8-4368-4678-94ff-3960e28e3630"
	f := newFixture(t)
	for _, tt := range []struct {
		login    profile.Login
		provider string
		command  []string
		self     bool
	}{
		{profile.Login{Method: "eks", Cluster: "shop"}, "AWS", []string{"aws", "sso", "login"}, false},
		{profile.Login{Method: "eks", Cluster: "shop", Region: "eu-west-1", Profile: "example"}, "AWS", []string{"aws", "sso", "login", "--profile", "example"}, false},
		{profile.Login{Method: "gke", Project: "dev-1"}, "Google Cloud", []string{"gcloud", "auth", "login"}, false},
		{profile.Login{Method: "aks", ServerID: id}, "Azure", []string{"az", "login"}, false},
		{profile.Login{Method: "aks", ServerID: id, TenantID: "example.com"}, "Azure", []string{"az", "login", "--tenant", "example.com"}, false},
		{profile.Login{Method: "aks", ServerID: id, TenantID: id, ClientID: id}, "Azure", nil, true},
		{profile.Login{Method: "oidc", Issuer: "https://login.example.com", ClientID: "kube", Scopes: []string{"email"}}, "OIDC", nil, true},
	} {
		file := filepath.Join(t.TempDir(), "config.list")
		if err := os.WriteFile(file, kubeconfig.ForCluster("list", kubeconfig.Connection{Server: "https://shop.example.com", Login: tt.login.Exec()}), 0o600); err != nil {
			t.Fatal(err)
		}
		info, err := kubeconfig.Read(file)
		if err != nil {
			t.Fatal(err)
		}
		m, ok := MethodOf(info)
		if !ok || m.Label != tt.login.Method || m.Provider != tt.provider || !slices.Equal(m.Command, tt.command) || m.Self != tt.self || m.Terminal || f.chk.NeedsConsent(dev, info) {
			t.Errorf("%+v: %+v %v", tt.login, m, ok)
		}
	}
}
