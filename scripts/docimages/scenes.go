// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/nfp007/kubewarp/internal/check"
	"github.com/nfp007/kubewarp/internal/cli"
	"github.com/nfp007/kubewarp/internal/keymap"
	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/shell"
)

// typed is a user who answers one question after the other; the terminal shows the answers.
type typed struct {
	answers []string
	screen  io.Writer
}

func (t *typed) Read(p []byte) (int, error) {
	if len(t.answers) == 0 {
		return 0, io.EOF
	}
	a := t.answers[0] + "\n"
	t.answers = t.answers[1:]
	fmt.Fprint(t.screen, a)
	return copy(p, a), nil
}

// home is a home directory for one picture.
type home struct {
	dir     string
	shown   string // the last menu
	screen  bytes.Buffer
	answers []string
}

func newHome(files map[string]string) (*home, error) {
	dir, err := os.MkdirTemp("", tempName)
	if err != nil {
		return nil, err
	}
	h := &home{dir: dir}
	for name, content := range files {
		if err := h.write(name, content); err != nil {
			h.remove()
			return nil, err
		}
	}
	return h, nil
}

func (h *home) remove() { _ = os.RemoveAll(h.dir) }

func (h *home) write(name, content string) error {
	file := filepath.Join(h.dir, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(content), 0o600)
}

// run runs kubewarp in h and returns what it printed. Menus are drawn 80 columns wide
// and then left without a choice.
func (h *home) run(args ...string) (string, error) {
	h.screen.Reset()
	env := cli.Env{
		// PATH holds nothing but what a picture put there: no program of this computer runs.
		Environ: []string{"HOME=" + h.dir, "PATH=" + filepath.Join(h.dir, ".local/bin"), "SHELL=/bin/bash", "LANG=C.UTF-8", "KUBEWARP_SYNC=off"},
		Stdin:   &typed{answers: h.answers, screen: &h.screen}, Stdout: &h.screen, Stderr: &h.screen,
		RunMenu: func(m menu.Model) (menu.Result, error) {
			next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
			h.shown = next.(menu.Model).Render()
			return menu.Result{}, nil
		},
		GOOS: "linux", GOARCH: "amd64", Interactive: true, Exe: filepath.Join(h.dir, ".local/bin/kubewarp"),
	}
	code := cli.Run(args, env)
	out := h.screen.String()
	if code != cli.ExitOK {
		return "", fmt.Errorf("kubewarp %s: exit code %d: %s", strings.Join(args, " "), code, out)
	}
	return out, nil
}

// kubeconfig returns one with a cluster and, if token is not "", a login.
func kubeconfig(name, server, token string) string {
	user := "{}"
	if token != "" {
		user = "{token: " + token + "}"
	}
	return fmt.Sprintf(`apiVersion: v1
kind: Config
current-context: %[1]s
clusters: [{name: %[1]s, cluster: {server: "%[2]s"}}]
users: [{name: alice, user: %[3]s}]
contexts: [{name: %[1]s, context: {cluster: %[1]s, user: alice}}]
`, name, server, user)
}

// more stands for output that the picture leaves out.
const more = "\x1b[2m…\x1b[0m\n"

func command(s string) string { return "\x1b[2m$\x1b[0m " + s + "\n" }

// promptLines shows both prompt styles before a prompt of the user's own.
func promptLines() (string, error) {
	var b strings.Builder
	for i, style := range []string{shell.PromptPlain, shell.PromptArrow} {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "\x1b[2m# kubewarp setup --prompt %s\x1b[0m\n", style)
		for _, c := range []struct{ name, color string }{{"dev", "green"}, {"prod", "red"}} {
			b.WriteString("\n")
			seg := strings.TrimRight(shell.Segment("", style, c.color, "⎈ "+c.name), " ")
			b.WriteString(seg + " \x1b[38;5;111m~/shop\x1b[0m $ kubectl get pods\n")
		}
	}
	return b.String(), nil
}

// largeKubeconfig is what many people have: old, double and broken entries among the rest.
const largeKubeconfig = `apiVersion: v1
kind: Config
current-context: dev
clusters:
- {name: dev, cluster: {server: "https://api.dev.example.com:6443"}}
- {name: stage, cluster: {server: "https://api.stage.example.com:6443"}}
- {name: prod, cluster: {server: "https://api.prod.example.com:6443"}}
- {name: shop, cluster: {server: "https://shop.example.com"}}
- {name: lab, cluster: {server: "https://lab.example.com:6443"}}
- {name: old, cluster: {server: "http://old.example.com:8080"}}
users:
- {name: alice-dev, user: {token: made-up-1}}
- {name: alice-stage, user: {token: made-up-2}}
- {name: prod, user: {token: made-up-3}}
- {name: alice-shop, user: {exec: {apiVersion: client.authentication.k8s.io/v1beta1, command: gke-gcloud-auth-plugin}}}
- {name: alice-lab, user: {}}
- {name: alice-old, user: {token: made-up-4}}
contexts:
- {name: dev, context: {cluster: dev, user: alice-dev}}
- {name: dev-tests, context: {cluster: dev, user: alice-dev, namespace: tests}}
- {name: stage, context: {cluster: stage, user: alice-stage}}
- {name: prod, context: {cluster: prod, user: prod}}
- {name: shop, context: {cluster: shop, user: alice-shop}}
- {name: lab, context: {cluster: lab, user: alice-lab}}
- {name: old, context: {cluster: old, user: alice-old}}
- {name: gone, context: {cluster: gone, user: alice-dev}}
`

func importPicker() (string, error) {
	h, err := newHome(map[string]string{
		".kube/config":                 largeKubeconfig,
		".kube/config.production":      kubeconfig("production", "https://api.prod.example.com:6443", "made-up-5"),
		".config/kubewarp/config.yaml": "version: 1\nclusters:\n  - {name: production, type: openshift, color: red}\n",
	})
	if err != nil {
		return "", err
	}
	defer h.remove()
	if _, err := h.run("import", filepath.Join(h.dir, ".kube/config")); err != nil {
		return "", err
	}
	return h.shown, nil
}

func manageScreen() (string, error) {
	rows := []menu.Row{
		{Name: "dev", Color: "green", Type: "openshift", Server: "https://api.dev.example.com:6443", State: "valid"},
		{Name: "stage", Color: "yellow", Type: "openshift", Server: "https://api.stage.example.com:6443", State: "expired"},
		{Name: "prod", Color: "red", Type: "openshift", Server: "https://api.prod.example.com:6443", State: "valid"},
		{Name: "shop", Color: "white", Type: "kubernetes", Login: "eks", CanLogin: true, Server: "https://shop.example.com", State: "reachable"},
		{Name: "lab", Color: "blue", Type: "openshift", Server: "https://api.lab.example.com:6443", State: "untrusted"},
	}
	keys, errs := keymap.Build(keymap.MenuSwitch, nil)
	mkeys, more := keymap.Build(keymap.MenuManage, nil)
	if err := errors.Join(append(errs, more...)...); err != nil {
		return "", err
	}
	unlisted := func() []menu.Unlisted { return nil }
	mgr := &menu.Manager{Unlisted: unlisted, Details: func(name string) (menu.Details, error) {
		return menu.Details{
			File: "~/.kube/config." + name, State: "valid", StateDetail: "alice", Checked: time.Now().Add(-150 * time.Second),
			Type: "openshift", Color: "red", Server: "https://api." + name + ".example.com:6443", User: "alice", Context: name, Contexts: 1, Order: 3, Of: len(rows),
		}, nil
	}}
	// A stub makes the key list complete; nothing is called while drawing.
	ops := &menu.Ops{Login: func(context.Context, string) (string, string, bool) { return "", "", false }}
	m := menu.New(rows, "prod", keys, ops).WithManager(mgr, mkeys, "kubewarp — manage")
	next, _ := m.Update(tea.WindowSizeMsg{Width: 108, Height: 30})
	return next.(menu.Model).Handle("e").Render(), nil
}

func setupSteps() (string, error) {
	h, err := newHome(map[string]string{
		".kube/config":        largeKubeconfig,
		".kube/config.dev":    kubeconfig("dev", "https://api.dev.example.com:6443", "made-up-1"),
		".kube/config.stage":  kubeconfig("stage", "https://api.stage.example.com:6443", "made-up-2"),
		".local/bin/kubewarp": "",
	})
	if err != nil {
		return "", err
	}
	defer h.remove()
	h.answers = []string{"y", "2", "1", "4"}
	out, err := h.run("setup")
	if err != nil {
		return "", err
	}
	step := func(n int) string {
		_, s, _ := strings.Cut(out, fmt.Sprintf("[%d/6]", n))
		s, _, _ = strings.Cut(s, fmt.Sprintf("\n[%d/6]", n+1))
		return fmt.Sprintf("[%d/6]", n) + s
	}
	clusters, _, ok := strings.Cut(step(5), "  action  choose where your clusters come from:\n          1) pick")
	if !ok {
		return "", errors.New("setup does not ask again for the rest")
	}
	return command("kubewarp setup") + more + step(3) + more + clusters + more, nil
}

func certificateDialog() (string, error) {
	sum := sha256.Sum256([]byte("a made-up certificate"))
	fp := hex.EncodeToString(sum[:])
	cert := check.Cert{
		Peers: []check.Peer{{
			Role: "API server", URL: "https://api.lab.example.com:6443", Fingerprint: fp,
			Chain: []*x509.Certificate{{
				Issuer:   pkix.Name{CommonName: "Example Internal CA", Organization: []string{"Example"}},
				NotAfter: time.Date(2028, 3, 31, 0, 0, 0, 0, time.UTC),
			}},
		}},
		Actions: []string{check.ActionTrust, check.ActionInsecure},
	}
	m := menu.CertOnly("lab", menu.CertPrompt{Lines: cert.Describe(), Actions: cert.Actions}, func(string) error { return nil })
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	return next.(menu.Model).Render(), nil
}

func syncOutput() (string, error) {
	const head = "version: 2\nid: example-team-4m2x8c\nname: Example team\nclusters:\n"
	cluster := func(id, name string) string {
		return fmt.Sprintf("  - {id: %s, name: %s, type: openshift, server: \"https://api.%s.example.com:6443\"}\n", id, name, strings.Split(id, "-")[0])
	}
	prod, shop := cluster("prod-7k3f9a", "prod"), cluster("shop-2q9d5t", "shop")
	h, err := newHome(map[string]string{
		"team/clusters.yaml":           head + prod + cluster("test-3w8m5c", "test") + cluster("old-8h4w2c", "old"),
		".kube/config.my-shop":         kubeconfig("my-shop", "https://api.shop.example.com:6443", "made-up-1"),
		".config/kubewarp/config.yaml": "version: 1\nclusters:\n  - {name: my-shop, type: openshift, color: white}\n",
	})
	if err != nil {
		return "", err
	}
	defer h.remove()
	if _, err := h.run("sync", "add", filepath.Join(h.dir, "team"), "--yes"); err != nil {
		return "", err
	}
	// Now the team changes the list. It also gets a cluster that the user has already.
	if err := h.write("team/clusters.yaml", head+prod+cluster("test-3w8m5c", "qa")+cluster("edge-5n8r3v", "edge")+shop+"  - {id: old-8h4w2c, state: retired}\n"); err != nil {
		return "", err
	}
	h.answers = []string{"n"}
	out, err := h.run("sync")
	out, _, asked := strings.Cut(out, "Shall the list")
	if err == nil && !asked {
		err = errors.New("no question about the cluster that both have")
	}
	return command("kw sync") + out + more, err
}
