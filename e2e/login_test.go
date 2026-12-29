// SPDX-License-Identifier: GPL-3.0-or-later

//go:build e2e && linux

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	eks  = "login: {method: eks, cluster: shop, region: eu-central-1}"
	oidc = "login: {method: oidc, issuer: \"https://login.example.com\", clientID: kube}"
	aks  = "login: {method: aks, serverID: 6dae42f8-4368-4678-94ff-3960e28e3630}"
)

func (m *member) program(name, want string) {
	m.t.Helper()
	if got := m.info(name).Program(); !strings.HasPrefix(got, want) || want == "" && got != "" {
		m.t.Errorf("the login program of %s is %q, want %q\n%s", name, got, want, m.out)
	}
}

// The list says how to log in. A login of the user's own is never replaced by it, except
// when the server changes: then it goes to the archive.
func TestLogins(t *testing.T) {
	t.Parallel()
	m := follow(t, c("shop", "shop", eks)+c("dev", "dev")+c("lab", "lab"))
	m.program("shop", "aws --region eu-central-1 eks get-token --cluster-name shop --output json")
	m.must([]string{"list", "--no-sync"}, "eks")
	m.login("lab")
	const state = mine + "shop kubernetes red shop.example.com\ndev kubernetes red dev.example.com\nlab kubernetes red lab.example.com"

	m.publish(head + c("shop", "shop", oidc) + c("dev", "dev", aks) + c("lab", "lab", eks))
	m.sync(state+" login", "~ shop  with login oidc, was eks", "~ dev   with login aks", "! lab: it has a login of your own")
	m.program("shop", "kubectl oidc-login get-token --oidc-issuer-url=https://login.example.com")
	m.program("dev", "kubelogin get-token --login azurecli")
	m.program("lab", "")
	m.up("shop", "dev", "lab")
	m.auto(state+" login", "list")
	m.silent("! ") // the clash was said already

	// Autosync applies a change, and says it for the cluster in use only.
	m.publish(head + c("shop", "shop") + c("dev", "dev", oidc) + c("lab", "lab", eks))
	m.auto(state+" login", "shell", "bash", "shop")
	m.printed("~ shop: the login oidc is removed")
	m.silent("dev")
	m.program("shop", "")
	m.program("dev", "kubectl oidc-login")

	// Another server: the token goes to the archive, the list's login is set up.
	m.publish(head + c("shop", "shop") + c("dev", "dev", oidc) + c("lab", "lab", "server: https://new.example.com", eks))
	m.sync(mine+"shop kubernetes red shop.example.com\ndev kubernetes red dev.example.com\nlab kubernetes red new.example.com", "the old login is removed, with login eks")
	m.program("lab", "aws")

	// A list that tries to run something else changes nothing.
	for _, bad := range []string{
		"login: {method: eks, cluster: \"--profile\"}", "login: {method: eks, cluster: \"file:///etc/passwd\"}", "login: {method: gke, command: rm}",
		"login: {method: oidc, issuer: \"http://login.example.com\", clientID: kube}", "login: {method: oidc, issuer: \"https://login.example.com\", clientID: kube, clientSecret: x}",
	} {
		m.publish(head + c("shop", "shop", bad))
		m.fails("")
	}

	// Killed at some point while logins change: the next sync finishes it.
	m.publish(head + c("shop", "shop", eks) + c("dev", "dev", eks) + c("lab", "lab", "server: https://third.example.com", oidc))
	m.killed(0)
	m.sync(mine + "shop kubernetes red shop.example.com\ndev kubernetes red dev.example.com\nlab kubernetes red third.example.com")
	m.program("shop", "aws")
	m.program("dev", "aws")
	m.program("lab", "kubectl oidc-login")

	// Exported and followed by someone else, it is the same login.
	file := filepath.Join(m.h.Dir, "team.yaml")
	m.must([]string{"export", file, "shop", "lab"})
	list, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := newMember(t)
	o.publish(string(list))
	o.must([]string{"import", "--yes", strings.Replace(o.url(srv.addr), "?token="+secret, "", 1)}, "with login eks", "with login oidc")
	o.program("shop", "aws --region eu-central-1 eks get-token --cluster-name shop")
	o.program("lab", "kubectl oidc-login")
}

// Setup in a terminal follows the list on the server; doctor reads it and changes nothing.
func TestSetup(t *testing.T) {
	t.Parallel()
	m := newMember(t)
	m.publish(head + c("shop", "shop", eks) + c("dev", "dev"))
	s := m.menu("setup", "--shell", "bash")
	s.wait("Add it?") // the PATH
	s.keys("n\n")
	s.wait("choose how to show it")
	s.keys("3\n")
	s.wait("follow a team list")
	s.keys("2\n")
	s.wait("Address of the list")
	s.keys("http://" + srv.addr + "/x\n")
	s.wait("use https or ssh")
	s.keys(strings.Replace(m.url(srv.addr), "?token="+secret, "", 1) + "\n")
	s.wait("Follow it?")
	s.keys("y\n")
	s.wait("Done")
	if code := s.end(); code != 0 {
		t.Fatalf("exit %d\n%s", code, s.text())
	}
	m.check()
	if got := m.state(); got != "shop kubernetes red shop.example.com\ndev kubernetes red dev.example.com" {
		t.Errorf("clusters:\n%s\n%s", got, s.text())
	}
	m.publish(head + c("dev", "live"))
	m.sync("live kubernetes red dev.example.com")

	doctor := func(want ...string) {
		t.Helper()
		before := m.snapshot()
		m.run("doctor")
		m.printed(want...)
		if m.snapshot() != before {
			t.Error("doctor changed something")
		}
	}
	doctor("✓ list     Example team (" + listID + "), 1 cluster, autosync on")
	m.publish("oops")
	doctor("✗ list     Example team (" + listID + "), autosync on")
	m.h.Setenv("SSL_CERT_FILE", filepath.Join(m.h.Dir, "none.pem"))
	doctor("✗ list", "SSL_CERT_FILE")
}
