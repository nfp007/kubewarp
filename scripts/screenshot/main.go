// SPDX-License-Identifier: GPL-3.0-or-later

// Command screenshot prints the kubewarp menu with made-up clusters, for the image in
// the README (`mise run screenshot`). It touches no kubeconfig, config or cluster.
package main

import (
	"context"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"

	"github.com/nfp007/kubewarp/internal/keymap"
	"github.com/nfp007/kubewarp/internal/menu"
)

func main() {
	rows := []menu.Row{
		{Name: "dev", Color: "green", Type: "openshift", Server: "https://api.dev.example.com:6443", State: "valid", Detail: "alice"},
		{Name: "stage", Color: "yellow", Type: "openshift", Server: "https://api.stage.example.com:6443", State: "expired", Detail: "token expired"},
		{Name: "prod", Color: "red", Type: "openshift", Server: "https://api.prod.example.com:6443", State: "valid", Detail: "alice"},
		{Name: "test", Color: "orange", Type: "openshift", Server: "https://api.test.example.com:6443", State: "expired", Detail: "token expired"},
		{Name: "shop", Color: "white", Type: "kubernetes", Login: "eks", CanLogin: true, Server: "https://shop.example.com", State: "expired", Detail: "token expired"},
		{Name: "lab", Color: "blue", Type: "openshift", Server: "https://api.lab.example.com:6443", State: "untrusted", Detail: "x509: certificate signed by unknown authority"},
		{Name: "kind", Color: "cyan", Type: "kubernetes", Server: "https://127.0.0.1:6443", State: "reachable"},
		{Name: "edge", Color: "magenta", Type: "kubernetes", Server: "https://edge.example.org:6443", State: "unreachable", Detail: "dial tcp: i/o timeout"},
	}
	keys, errs := keymap.Build(keymap.MenuSwitch, nil)
	if len(errs) > 0 {
		fmt.Fprintln(os.Stderr, errs)
		os.Exit(1)
	}
	mkeys, _ := keymap.Build(keymap.MenuManage, nil)
	// Stubs only make the legend complete; nothing is called while rendering.
	ops := &menu.Ops{Login: func(context.Context, string) (string, string, bool) { return "", "", false }}
	m := menu.New(rows, "prod", keys, ops).WithManager(&menu.Manager{}, mkeys, "kubewarp — manage")
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24}) // a classic terminal
	fmt.Println(next.(menu.Model).Render())
}
