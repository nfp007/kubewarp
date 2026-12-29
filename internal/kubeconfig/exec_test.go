// SPDX-License-Identifier: GPL-3.0-or-later

package kubeconfig

import (
	"errors"
	"os"
	"strings"
	"testing"
)

const twoClusters = `apiVersion: v1
kind: Config
current-context: shop
clusters:
  - name: shop
    cluster: {server: "https://shop.example.com"}
  - name: other
    cluster: {server: "https://other.example.com"}
contexts:
  - name: shop
    context: {cluster: shop, user: me, namespace: web}
  - name: other
    context: {cluster: other, user: bot}
users:
  - name: me
    user: LOGIN
  - name: bot
    user: {token: s3cret-bot}
`

func TestSetExec(t *testing.T) {
	one := &Exec{APIVersion: ExecV1beta1, Command: "aws", Args: []string{"eks", "get-token", "--cluster-name", "0123"}, Env: []ExecVar{{"AWS_PROFILE", "true"}}}
	two := &Exec{APIVersion: ExecV1, Command: "kubectl", Args: []string{"oidc-login"}, InteractiveMode: "Never", InstallHint: "x"}
	const server = "https://shop.example.com"
	file := func(login string) string { return writeFile(t, strings.Replace(twoClusters, "LOGIN", login, 1)) }

	p := file("{}")
	for _, step := range []struct {
		ours []*Exec
		to   *Exec
	}{{nil, one}, {[]*Exec{nil, two, one}, two}, {[]*Exec{two}, nil}, {nil, nil}} {
		if err := CheckExec(p, server, step.ours, step.to); err != nil {
			t.Fatal(err)
		}
		if err := SetExec(p, server, step.ours, step.to); err != nil {
			t.Fatal(err)
		}
		got, err := ReadLogin(p)
		if err != nil || got.Empty != (step.to == nil) || step.to != nil && !got.Exec.Same(step.to) {
			t.Fatalf("%v %+v, want %+v", err, got, step.to)
		}
	}
	data, _ := os.ReadFile(p)
	if !strings.Contains(string(data), "s3cret-bot") || !strings.Contains(string(data), "namespace: web") {
		t.Errorf("the rest changed:\n%s", data)
	}

	for name, body := range map[string]string{
		"token":         "{token: s3cret}",
		"certificate":   "{client-certificate-data: eA==, client-key-data: eA==}",
		"other program": "{exec: {apiVersion: client.authentication.k8s.io/v1beta1, command: aws, args: [eks]}}",
		"with a token":  "{token: s3cret, exec: {apiVersion: client.authentication.k8s.io/v1, command: kubectl, args: [oidc-login], interactiveMode: Never}}",
		"more":          "{exec: {apiVersion: client.authentication.k8s.io/v1, command: kubectl, args: [oidc-login], interactiveMode: Never, later: x}}",
		"other mode":    "{exec: {apiVersion: client.authentication.k8s.io/v1, command: kubectl, args: [oidc-login], interactiveMode: Always}}",
	} {
		p := file(body)
		before, _ := os.ReadFile(p)
		for _, to := range []*Exec{one, nil} {
			if err := SetExec(p, server, []*Exec{nil, two}, to); !errors.Is(err, ErrLoginChanged) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if after, _ := os.ReadFile(p); string(after) != string(before) {
			t.Errorf("%s: the user's login was changed", name)
		}
	}

	for name, body := range map[string]string{
		"text":         strings.Replace(twoClusters, "LOGIN", "s3cret", 1),
		"other server": strings.Replace(twoClusters, server, "https://new.example.com", 1),
		"alias":        strings.Replace(twoClusters, "{cluster: other, user: bot}", "&a {cluster: other, user: bot}", 1) + "x: *a\n",
		"shared user":  strings.Replace(twoClusters, "user: bot}", "user: me}", 1),
		"same names":   strings.Replace(twoClusters, "name: bot", "name: me", 1),
	} {
		p := writeFile(t, strings.Replace(body, "LOGIN", "{}", 1))
		if err := SetExec(p, server, nil, one); err == nil {
			t.Errorf("%s: written", name)
		}
	}

	// A context without a user gets one, and not the login of another.
	p = writeFile(t, strings.NewReplacer("cluster: shop, user: me,", "cluster: shop,", "name: me", "name: shop", "LOGIN", "{token: s3cret}").Replace(twoClusters))
	if err := SetExec(p, server, nil, one); err != nil {
		t.Fatal(err)
	}
	info, _ := Read(p)
	if data, _ := os.ReadFile(p); info.User != "shop-2" || info.Exec != "aws" || strings.Count(string(data), "s3cret") != 2 {
		t.Errorf("%+v\n%s", info, data)
	}
}

func TestMoveServerLogin(t *testing.T) {
	e := &Exec{APIVersion: ExecV1beta1, Command: "aws", Args: []string{"eks"}}
	p := writeFile(t, strings.Replace(twoClusters, "LOGIN", "{token: s3cret-me}", 1))
	if err := CheckMove(p, "https://shop.example.com", e); err != nil {
		t.Fatal(err)
	}
	if err := MoveServer(p, "https://shop.example.com", Connection{Server: "https://new.example.com", Login: e}, keepNone); err != nil {
		t.Fatal(err)
	}
	info, _ := Read(p)
	got, _ := ReadLogin(p)
	if data, _ := os.ReadFile(p); info.Server != "https://new.example.com" || !got.Exec.Same(e) || strings.Contains(string(data), "s3cret-me") || !strings.Contains(string(data), "s3cret-bot") {
		t.Errorf("%+v %+v\n%s", info, got, data)
	}
}

func TestCopyKeepsPublicExec(t *testing.T) {
	public := func(e *Exec) *Exec {
		if e.Command == "aws" {
			return &Exec{APIVersion: ExecV1beta1, Command: "aws", Args: []string{"clean"}}
		}
		return nil
	}
	p := writeFile(t, strings.NewReplacer("LOGIN", "{exec: {apiVersion: v, command: aws, installHint: s3cret-hint}}", "{token: s3cret-bot}", "{exec: {apiVersion: v, command: s3cret-helper}}").Replace(twoClusters))
	data, err := Copy(p, false, public)
	if err != nil || strings.Contains(string(data), "s3cret") {
		t.Fatalf("%v\n%s", err, data)
	}
	if got, _ := ReadLogin(writeFile(t, string(data))); got.Exec == nil || got.Exec.Args[0] != "clean" {
		t.Errorf("%+v\n%s", got.Exec, data)
	}
	data, err = Copy(writeFile(t, strings.Replace(twoClusters, "LOGIN", "{token: s3cret, exec: {apiVersion: v, command: aws}}", 1)), false, public)
	if err != nil || strings.Contains(string(data), "s3cret") || strings.Contains(string(data), "aws") {
		t.Errorf("%v\n%s", err, data)
	}
}
