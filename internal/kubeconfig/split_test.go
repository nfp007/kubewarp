package kubeconfig_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/testutil"
)

func TestSplitMessy(t *testing.T) {
	h := testutil.NewHome(t)
	path := h.Messy(t, "old")
	before, _ := os.ReadFile(path)
	parts, err := kubeconfig.Split(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ name, user, server, problem string }{
		{"prod", "alice", "https://api.prod.example.com:6443", ""},
		{"prod", "kube-admin", "https://api.prod.example.com:6443", ""},
		{"web", "arn-aws-eks-eu-west-1-111122223333-cluster", "https://ABCDEF.gr7.eu-west-1.eks.example.com", ""},
		{"data", "gke_my-project_europe-west1-b_data", "https://192.0.2.10", ""},
		{"kubernetes", "kubernetes-admin", "https://192.0.2.20:6443", ""},
		{"My-Lab-old", "lab", "https://lab.example.com:6443", ""},
		{"stage", "shared", "https://api.stage.example.com:6443", ""},
		{"gone", "", "", `cluster "gone" is not in the file`},
		{"nologin", "deleted-user", "https://nologin.example.com:6443", ""},
		{"typo", "lab", "", "cannot construct"},
		{"nocert", "nocert", "https://nocert.example.com:6443", ""},
		{"proxy", "lab", "http://127.0.0.1:8001", ""},
	}
	if len(parts) != len(want) {
		t.Fatalf("%d parts, want %d: %+v", len(parts), len(want), parts)
	}
	by := map[string]kubeconfig.Part{}
	for i, w := range want {
		p := parts[i]
		by[w.name+"/"+w.user] = p
		if p.Name != w.name || p.UserName != w.user || p.Info.Server != w.server ||
			(w.problem == "") != (p.Problem == "") || !strings.Contains(p.Problem, w.problem) || (p.Data == nil) != (w.problem != "") {
			t.Errorf("part %d = %q %q %q problem %q, want %+v", i, p.Name, p.UserName, p.Info.Server, p.Problem, w)
		}
		// Every part stands on its own and holds no other login.
		if p.Data == nil {
			continue
		}
		file := h.Write(t, "part", string(p.Data))
		if info, err := kubeconfig.Read(file); err != nil || info.Server != w.server || info.Contexts != 1 {
			t.Errorf("%s: %+v %v", w.name, info, err)
		}
	}
	alice := by["prod/alice"]
	if len(alice.Contexts) != 3 || !strings.Contains(string(alice.Data), "namespace: shop") {
		t.Errorf("not merged, or not the current namespace: %v\n%s", alice.Contexts, alice.Data)
	}
	if s := string(alice.Data); !strings.Contains(s, "alice-token") || strings.Contains(s, "admin-token") || strings.Contains(s, "lab-password") {
		t.Errorf("wrong logins:\n%s", s)
	}
	if s := string(by["stage/shared"].Data); !strings.Contains(s, "lab-password") || strings.ContainsAny(s, "&*") {
		t.Errorf("the YAML alias is not replaced:\n%s", s)
	}
	dir := filepath.Dir(path)
	for _, f := range []string{"ca.crt", "admin.crt", "admin.key"} {
		if s := string(by["kubernetes/kubernetes-admin"].Data); !strings.Contains(s, filepath.Join(dir, "certs", f)) {
			t.Errorf("%s is not an absolute path:\n%s", f, s)
		}
	}
	if p := by["nocert/nocert"]; p.Missing != filepath.Join(dir, "certs/lost.crt") {
		t.Errorf("missing = %q", p.Missing)
	}
	if !by["nologin/deleted-user"].NoLogin || alice.NoLogin {
		t.Error("NoLogin is wrong")
	}
	if i := by["web/arn-aws-eks-eu-west-1-111122223333-cluster"].Info; i.Exec != "aws" || len(i.ExecEnv) != 1 || string(i.CAData) != "ca-eks" {
		t.Errorf("exec or CA lost: %+v", i)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("the file was changed")
	}
}

// Two contexts of one cluster and login with relative files are still one part.
func TestSplitMergesRelativeFiles(t *testing.T) {
	h := testutil.NewHome(t)
	parts, err := kubeconfig.Split(h.Write(t, "c", `contexts:
- {name: a, context: {cluster: c, user: u, namespace: a}}
- {name: b, context: {cluster: c, user: u, namespace: b}}
clusters: [{name: c, cluster: {server: "https://c.example.com", certificate-authority: ca}}]
users: [{name: u, user: {tokenFile: t}}]
`))
	if err != nil || len(parts) != 1 || len(parts[0].Contexts) != 2 || !strings.Contains(string(parts[0].Data), "namespace: a") {
		t.Errorf("%+v %v", parts, err)
	}
}

func TestSplitRefuses(t *testing.T) {
	h := testutil.NewHome(t)
	bomb := "a0: &a0 [x, x, x, x, x, x, x, x, x, x]\n"
	for i := 1; i < 9; i++ {
		r := strings.Repeat("*a"+string(rune('0'+i-1))+", ", 10)
		bomb += "a" + string(rune('0'+i)) + ": &a" + string(rune('0'+i)) + " [" + strings.TrimSuffix(r, ", ") + "]\n"
	}
	for what, data := range map[string]string{
		"empty": "", "no contexts": "kind: Config\n", "not YAML": "a: [", "aliases": bomb,
	} {
		if parts, err := kubeconfig.Split(h.Write(t, "c", data)); err == nil {
			t.Errorf("%s: %+v", what, parts)
		}
	}
}

func TestSetLogin(t *testing.T) {
	h := testutil.NewHome(t)
	parts, err := kubeconfig.Split(h.Messy(t, "old"))
	if err != nil {
		t.Fatal(err)
	}
	const two = `# mine
apiVersion: v1
contexts:
- {name: a, context: {cluster: c, user: shared, namespace: mine}}
- {name: b, context: {cluster: d, user: shared}}
current-context: a
clusters:
- {name: c, cluster: {server: "https://api.prod.example.com:6443"}}
- {name: d, cluster: {server: "https://d.example.com"}}
users: [{name: shared, user: {token: old}}]
`
	path := h.Write(t, "c", two)
	if err := kubeconfig.SetLogin(path, parts[0]); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	for s, want := range map[string]bool{"# mine": true, "namespace: mine": true, "alice-token": true, "token: old": false, "d.example.com": true, "alice/": false} {
		if strings.Contains(string(data), s) != want {
			t.Errorf("%q present: %v\n%s", s, !want, data)
		}
	}
	other := h.Write(t, "o", testutil.KubeConfig("https://other.example.com"))
	if err := kubeconfig.SetLogin(other, parts[0]); err == nil {
		t.Error("the login was given to another server")
	}
	// Without a list of users.
	none := h.Write(t, "n", "contexts: [{name: a, context: {cluster: c}}]\ncurrent-context: a\nclusters: [{name: c, cluster: {server: \"https://api.prod.example.com:6443\"}}]\n")
	if err := kubeconfig.SetLogin(none, parts[0]); err != nil {
		t.Fatal(err)
	}
	if p, err := kubeconfig.Current(none); err != nil || !p.SameLogin(parts[0]) || p.SameLogin(parts[1]) {
		t.Errorf("%+v %v", p, err)
	}
}
