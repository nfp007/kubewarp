// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/testutil"
)

const teamList2 = `version: 2
id: example-team-4m2x8c
name: Example team
clusters:
  - {id: stage-7k3f9a, name: stage, type: openshift, server: "https://api.stage.example.com:6443", color: green}
  - {id: lab-2q9d5t, name: lab, server: "https://lab.example.com", insecure: true}
`

func (f *fixture) must(t *testing.T, want string, args ...string) {
	t.Helper()
	if code := f.run(args...); code != ExitOK || !strings.Contains(f.stdout.String()+f.stderr.String(), want) {
		t.Fatalf("%v: %d, want %q\n%s%s", args, code, want, f.stdout.String(), f.stderr.String())
	}
}

func TestSyncCommands(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	file := f.h.Write(t, "team/clusters.yaml", teamList2)
	f.must(t, "You follow no shared list", "sync")
	f.must(t, "You follow no shared list", "sync", "list")

	// Without a yes nothing changes.
	before := f.h.Read(t, ".config/kubewarp/config.yaml")
	if code := f.run("sync", "add", file); code != ExitError || !strings.Contains(f.stderr.String(), "use --yes") {
		t.Errorf("no terminal: %d %s", code, f.stderr.String())
	}
	f.interactive, f.stdin = true, "n\n"
	f.must(t, "nothing changed", "sync", "add", file)
	if f.h.Read(t, ".config/kubewarp/config.yaml") != before {
		t.Fatal("changed without a yes")
	}
	f.stdin = "y\n"
	f.must(t, "2 clusters added", "sync", "add", "~/team")
	for _, want := range []string{"Example team (example-team-4m2x8c)", "+ stage", "https://lab.example.com  NO certificate checks", "Whoever can change this list"} {
		if !strings.Contains(f.stderr.String(), want) {
			t.Errorf("lacks %q:\n%s", want, f.stderr.String())
		}
	}
	if code := f.run("sync", "add", file); code != ExitError || !strings.Contains(f.stderr.String(), "follow this list already") {
		t.Errorf("twice: %d %s", code, f.stderr.String())
	}
	f.must(t, "✓ up to date", "sync")

	f.h.Write(t, "team/clusters.yaml", strings.Replace(teamList2, "name: stage", "name: live", 1))
	f.must(t, "would change 1 cluster", "sync", "--dry-run")
	if names(t, f)[2] != "stage" {
		t.Fatal("a dry run changed the list")
	}
	f.must(t, "~ live  renamed from stage", "sync")
	f.must(t, "live: renamed from stage", "sync", "list")
	for _, want := range []string{"Example team\n", "id        example-team-4m2x8c", "from      ~/team", "clusters  2", "autosync  on"} {
		if !strings.Contains(f.stdout.String(), want) {
			t.Errorf("list lacks %q:\n%s", want, f.stdout.String())
		}
	}

	f.must(t, "autosync: off", "sync", "off")
	f.must(t, "autosync of example-team-4m2x8c: notify", "sync", "notify", "example-team")
	f.must(t, "example-team-4m2x8c stays notify", "sync", "on")
	f.must(t, "autosync  notify", "sync", "list")
	if code := f.run("sync", "off", "nope"); code != ExitUsage {
		t.Errorf("unknown list: %d", code)
	}
	if code := f.run("sync", "nope"); code != ExitUsage {
		t.Errorf("unknown command: %d %s", code, f.stderr.String())
	}
	if code := f.run("sync", "add", "http://example.com/team.yaml"); code != ExitUsage || !strings.Contains(f.stderr.String(), "use https or ssh") {
		t.Errorf("address: %d %s", code, f.stderr.String())
	}

	// A list that cannot be read: exit 1, and the reason is kept for sync list.
	f.h.Write(t, "team/clusters.yaml", "oops")
	if code := f.run("sync"); code != ExitError || !strings.Contains(f.stderr.String(), "✗ ") {
		t.Errorf("broken: %d %s", code, f.stderr.String())
	}
	f.must(t, "✗ error", "sync", "list")

	f.h.Write(t, "team/clusters.yaml", strings.SplitAfter(teamList2, "color: green}\n")[0])
	f.must(t, "- lab    no longer in the list", "sync")
	f.must(t, "lab  archived", "sync", "restore")
	f.must(t, "lab is back", "sync", "restore", "lab")
	f.must(t, "nothing to restore", "sync", "restore")
	if code := f.run("sync", "restore", "nope"); code != ExitUsage {
		t.Errorf("restore: %d %s", code, f.stderr.String())
	}

	f.interactive = false
	if code := f.run("sync", "remove", "Example team"); code != ExitError || !strings.Contains(f.stderr.String(), "--keep or --archive") {
		t.Errorf("remove: %d %s", code, f.stderr.String())
	}
	f.interactive, f.stdin = true, ""
	f.must(t, "nothing changed", "sync", "remove", "Example team") // the input ended
	f.stdin = "2\n"
	f.must(t, "you no longer follow", "sync", "remove", "example team")
	if got := strings.Join(names(t, f), ","); got != "dev,prod,lab" {
		t.Errorf("names %s", got)
	}
	if _, err := os.Stat(filepath.Join(f.h.Dir, ".local/state/kubewarp/sync/example-team-4m2x8c.json")); err == nil {
		t.Error("the list is still remembered")
	}
	f.must(t, "✓", "config", "check")
}

func TestSyncDeletedAndRestore(t *testing.T) {
	f := newFixture(t)
	file := f.h.Write(t, "team.yaml", teamList2)
	f.must(t, "", "sync", "add", "--yes", file)
	if err := newStore(mustPaths(t, f)).Delete("stage"); err != nil {
		t.Fatal(err)
	}
	f.must(t, "up to date", "sync")
	f.must(t, "deleted   stage", "sync", "list")
	f.must(t, "+ stage", "sync", "restore", "stage")
	if got := strings.Join(names(t, f), ","); got != "lab,stage" {
		t.Errorf("names %s", got)
	}
}

func TestSyncLinks(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	list := strings.Replace(teamList2, "https://api.stage.example.com:6443", "https://api.prod.example.com:6443", 1)
	file := f.h.Write(t, "team.yaml", list)
	f.must(t, "! stage: your own cluster prod has this server already", "sync", "add", "--yes", file)
	if !strings.Contains(f.stderr.String(), "sync in a terminal") || strings.Contains(f.h.Read(t, ".config/kubewarp/config.yaml"), "stage-7k3f9a") {
		t.Fatalf("linked without asking:\n%s", f.stderr.String())
	}
	f.interactive, f.stdin = true, "\n"
	f.must(t, "remove it when the list does? Its login, name and colour stay. [y/N]", "sync")
	if strings.Contains(f.h.Read(t, ".config/kubewarp/config.yaml"), "id: stage-7k3f9a") {
		t.Error("linked by just pressing Enter")
	}
	f.stdin = "y\n"
	f.must(t, "keep your cluster prod up to date", "sync")
	if !strings.Contains(f.h.Read(t, ".config/kubewarp/config.yaml"), "id: stage-7k3f9a") {
		t.Error("not linked")
	}
	f.must(t, "✓ up to date", "sync")
}

// The kw function follows the selected cluster to its new name, also when names are
// swapped, and selects none when it is gone.
func TestSyncFollowsSelection(t *testing.T) {
	f := newFixture(t)
	file := f.h.Write(t, "team.yaml", teamList2)
	f.must(t, "", "sync", "add", "--yes", file)
	kc := func(name string) string { return filepath.Join(f.h.Dir, ".kube/config."+name) }
	f.h.Setenv("KUBECONFIG", kc("stage"))
	f.h.Setenv("KUBEWARP_FN", "kw")
	if code := f.run("shell", "bash", "sync"); code != ExitOK || f.stdout.Len() != 0 {
		t.Errorf("nothing changed: %d %q", code, f.stdout.String())
	}
	swapped := strings.NewReplacer("name: stage", "name: lab", "name: lab", "name: stage").Replace(teamList2)
	f.h.Write(t, "team.yaml", swapped)
	want := "export KUBECONFIG='" + kc("lab") + "' KUBEWARP_CLUSTER='lab'\n"
	if code := f.run("shell", "bash", "sync"); code != ExitOK || f.stdout.String() != want || !strings.Contains(f.stderr.String(), "is now lab") {
		t.Errorf("swap: %d %q\n%s", code, f.stdout.String(), f.stderr.String())
	}
	// Without the function kubewarp can only say it.
	f.h.Setenv("KUBEWARP_FN", "")
	f.h.Write(t, "team.yaml", teamList2)
	f.h.Setenv("KUBECONFIG", kc("lab"))
	f.must(t, "run kw stage", "sync")
	f.h.Setenv("KUBEWARP_FN", "kw")
	f.h.Setenv("KUBECONFIG", kc("stage"))
	if code := f.run("shell", "fish", "sync", "remove", "example-team", "--archive"); code != ExitOK || !strings.Contains(f.stdout.String(), "KUBEWARP_CLUSTER ''") {
		t.Errorf("removed: %d %q", code, f.stdout.String())
	}
}

func TestCompleteSync(t *testing.T) {
	f := newFixture(t)
	file := f.h.Write(t, "team.yaml", teamList2)
	f.must(t, "", "sync", "add", "--yes", file)
	if err := newStore(mustPaths(t, f)).Delete("lab"); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, "remove\tstop"},
		{[]string{"remove"}, "example-team-4m2x8c\tExample team\n"},
		{[]string{"off", "--zsh"}, "example-team-4m2x8c:Example team\n"},
		{[]string{"restore"}, "lab\tdeleted by you\n"},
	} {
		if f.run(append([]string{"shell", "complete", "sync"}, tt.args...)...); !strings.Contains(f.stdout.String(), tt.want) {
			t.Errorf("%v: %q", tt.args, f.stdout.String())
		}
	}
	for _, args := range [][]string{{"add"}, {"list"}, {"remove", "x"}} {
		if f.run(append([]string{"shell", "complete", "sync"}, args...)...); f.stdout.Len() != 0 {
			t.Errorf("%v: %q", args, f.stdout.String())
		}
	}
	if f.run("__complete", "sync", "remove", ""); !strings.Contains(f.stdout.String(), "example-team-4m2x8c\tExample team") {
		t.Errorf("kubewarp: %q", f.stdout.String())
	}
}

// Version 2 in import: shown before the question, and the clusters are the user's own.
func TestImportVersion2(t *testing.T) {
	f := newFixture(t)
	file := f.h.Write(t, "team.yaml", teamList2+"    # end\n  - {id: shop-333333, name: shop, server: \"https://shop.example.com\", login: {method: eks, cluster: shop}}\n  - {id: old-333333, state: retired}\n")
	f.must(t, "WITHOUT certificate checks", "import", "--yes", file)
	if !strings.Contains(f.stderr.String(), "new, with login eks") || !strings.Contains(f.stderr.String(), "3 clusters added") || !strings.Contains(f.stderr.String(), "lab: no login yet") {
		t.Errorf("%s", f.stderr.String())
	}
	cfg := f.h.Read(t, ".config/kubewarp/config.yaml")
	if !strings.Contains(cfg, "id: stage-7k3f9a") || strings.Contains(cfg, "source") {
		t.Errorf("config:\n%s", cfg)
	}
	if !strings.Contains(f.h.Read(t, ".kube/config.lab"), "insecure-skip-tls-verify: true") {
		t.Error("lab is not insecure")
	}
	if !strings.Contains(f.h.Read(t, ".kube/config.shop"), "command: aws") {
		t.Error("shop has no login")
	}
}

// A login goes into the list only if the list can say all of it, and never a secret.
func TestExportLogin(t *testing.T) {
	f := newFixture(t)
	add := func(name, user string) {
		f.h.Write(t, ".kube/config."+name, strings.Replace(testutil.KubeConfig("https://"+name+".example.com"), "user: {}", "user: "+user, 1))
	}
	exec := func(more string) string {
		return "{exec: {apiVersion: client.authentication.k8s.io/v1beta1, command: " + more + "}}"
	}
	add("aws1", exec("aws, args: [eks, get-token, --cluster-name, shop, --region, eu-west-1], env: [{name: AWS_PROFILE, value: example}]"))
	add("aws2", exec("aws, args: [eks, get-token, --cluster-name, shop, --role-arn, s3cret-role]"))
	add("oidc", exec("kubectl, args: [oidc-login, get-token, --oidc-issuer-url=https://login.example.com, --oidc-client-id=kube, --oidc-client-secret=s3cret]"))
	add("gke1", exec("gke-gcloud-auth-plugin, provideClusterInfo: true"))
	add("token", "{token: s3cret-token}")
	f.run("import")
	file := filepath.Join(f.h.Dir, "clusters.yaml")
	f.must(t, "", "export", file, "aws1", "aws2", "oidc", "gke1", "token")
	out, list := f.stderr.String(), readFile(t, file)
	for _, w := range []string{"! aws1: everyone needs an AWS profile named example", "! aws2: its login is not in the list", "! oidc: its login is not in the list"} {
		if !strings.Contains(out, w) {
			t.Errorf("no %q:\n%s", w, out)
		}
	}
	if strings.Contains(out+list, "s3cret") || strings.Count(list, "method:") != 2 || !strings.Contains(list, "profile: example") || strings.Contains(out, "! token") {
		t.Errorf("%s\n%s", out, list)
	}
	// What only the file says about a login stays, as long as it is the same login.
	f.h.Write(t, "clusters.yaml", strings.Replace(strings.Replace(list, "method: gke", "method: gke\n        project: dev-1", 1), "server: https://token.example.com", "server: https://token.example.com\n      login: {method: aks, serverID: 6dae42f8-4368-4678-94ff-3960e28e3630}", 1))
	// A profile that the team has taken out does not come back.
	f.h.Write(t, "clusters.yaml", strings.Replace(readFile(t, file), "profile: example", "", 1))
	f.must(t, "! no longer in the list: aws2, oidc", "export", file, "--force", "--drop", "aws1", "gke1", "token")
	if list = readFile(t, file); strings.Contains(list, "profile:") || strings.Contains(f.stderr.String(), "AWS profile") {
		t.Errorf("%s\n%s", f.stderr.String(), list)
	}
	add("aws1", "{}")
	f.must(t, "! token: the login (aks) in the list stays", "export", file, "--force", "aws1", "gke1", "token")
	if list = readFile(t, file); !strings.Contains(list, "project: dev-1") || !strings.Contains(list, "serverID:") || !strings.Contains(list, "method: eks") {
		t.Errorf("%s", list)
	}
}

func TestExportVersion2(t *testing.T) {
	f := newFixture(t)
	f.h.Write(t, ".kube/config.dev", strings.Replace(testutil.KubeConfig("https://dev.example.com"), "    server:", "    insecure-skip-tls-verify: true\n    server:", 1))
	f.run("import")
	file := filepath.Join(f.h.Dir, "clusters.yaml")
	f.must(t, "certificate checks are off", "export", file, "--yes", "--name", "Example team")
	first := readFile(t, file)
	if !strings.Contains(first, "version: 2\nid: example-team-") || !strings.Contains(first, "name: Example team") || strings.Contains(first, "insecure") {
		t.Errorf("list:\n%s", first)
	}
	// Again: the same IDs. What only the file has stays; a renamed cluster keeps its ID.
	f.h.Write(t, "clusters.yaml", strings.Replace(first, "server: https://dev.example.com\n", "server: https://dev.example.com\n      insecure: true\n      login: {method: gke}\n", 1))
	if err := newStore(mustPaths(t, f)).Rename("prod", "live"); err != nil {
		t.Fatal(err)
	}
	f.must(t, "", "export", file, "--yes", "--force")
	second := readFile(t, file)
	want := strings.Replace(first, "name: prod", "name: live", 1)
	got := strings.Replace(strings.Replace(second, "      insecure: true\n", "", 1), "      login:\n        method: gke\n", "", 1)
	if got != want || got == second {
		t.Errorf("second export:\n%s\nwant (with insecure and login):\n%s", second, want)
	}
	// Leaving clusters out takes them from everyone: never without a clear yes.
	for _, args := range [][]string{{"dev"}, {"dev", "--yes"}} {
		if code := f.run(append([]string{"export", file, "--force"}, args...)...); code != ExitError || !strings.Contains(f.stderr.String(), "live would leave the list") || !strings.Contains(f.stderr.String(), "--drop") {
			t.Errorf("%v: %d %s", args, code, f.stderr.String())
		}
	}
	f.interactive, f.stdin = true, "\n"
	f.must(t, "Take live out of the list?", "export", file, "--force", "dev")
	if readFile(t, file) != second {
		t.Error("written without a yes")
	}
	f.stdin = "y\n"
	f.must(t, "! no longer in the list: live", "export", file, "--force", "dev")
	if strings.Contains(readFile(t, file), "live") {
		t.Error("not written")
	}
	f.h.Write(t, "clusters.yaml", second)
	f.interactive = false
	f.must(t, "! no longer in the list: live", "export", file, "--force", "dev", "--drop")
	// A damaged list would lose its ID.
	f.h.Write(t, "clusters.yaml", strings.Replace(second, "server: https://dev", "server: http://dev", 1))
	if code := f.run("export", file, "--yes", "--force"); code != ExitError || !strings.Contains(f.stderr.String(), "ID would be lost") {
		t.Errorf("damaged: %d %s", code, f.stderr.String())
	}
}

func mustPaths(t *testing.T, f *fixture) paths.Paths {
	t.Helper()
	p, err := paths.FromEnv(f.h.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSyncOverHTTPS(t *testing.T) {
	const token = "t0ken-s3cret"
	f := newFixture(t)
	list, code := teamList2, http.StatusOK
	srv := testutil.TLSServerWith(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		_, _ = w.Write([]byte(list))
	}))
	defer srv.Close()
	f.http = srv.Client()
	cfgFile := f.h.Write(t, ".config/kubewarp/config.yaml", "version: 1\nclusters: []\n")
	if err := os.Chmod(cfgFile, 0o644); err != nil {
		t.Fatal(err)
	}
	from := srv.URL + "/clusters.yaml?token=" + token
	all := ""
	must := func(want string, args ...string) {
		t.Helper()
		f.must(t, want, args...)
		all += f.stdout.String() + f.stderr.String()
	}
	must("The address holds a login. It is kept in ~/.config/kubewarp/config.yaml", "sync", "add", "--yes", from)
	if st, _ := os.Stat(cfgFile); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	if !strings.Contains(f.h.Read(t, ".config/kubewarp/config.yaml"), token) {
		t.Error("the token is not kept")
	}
	if c := f.run("sync", "add", from); c != ExitError || !strings.Contains(f.stderr.String(), "follow this list already") {
		t.Errorf("twice: %d %s", c, f.stderr.String())
	}
	all += f.stderr.String()
	list = strings.Replace(strings.Replace(teamList2, "name: stage", "name: x", 1), "name: lab", "name: stage", 1)
	must("! stage would stand for another cluster", "sync", "--dry-run")
	must("! stage now stands for another cluster: in every other terminal", "sync")
	must("✓ up to date", "sync")
	code = http.StatusForbidden
	if c := f.run("sync"); c != ExitError || !strings.Contains(f.stderr.String(), "/clusters.yaml: the server answered 403") {
		t.Errorf("403: %d %s", c, f.stderr.String())
	}
	all += f.stderr.String()
	must(srv.URL+"/clusters.yaml (its login is hidden)", "sync", "list")
	must("", "config", "check")
	f.run("doctor")
	all += f.stdout.String() + f.stderr.String()
	if strings.Contains(all, token) {
		t.Errorf("the token is shown:\n%s", all)
	}
}

func TestSyncAddOptions(t *testing.T) {
	f := newFixture(t)
	for _, args := range [][]string{
		{"team.yaml", "--profile", "x"},
		{"s3://team-bucket/x", "--branch", "x"},
		{"git@git.example.com:x", "--path", "../x"},
		{"s3://team-bucket/x", "--endpoint", "http://s3.example.com"},
		{"--", "-x"},
	} {
		if code := f.run(append([]string{"sync", "add", "--yes"}, args...)...); code != ExitUsage {
			t.Errorf("%v: %d %s", args, code, f.stderr.String())
		}
	}
	// The programs come from the user's PATH; there is no git and no aws in this one.
	for _, args := range [][]string{{"git@git.example.com:x"}, {"s3://team-bucket/x"}} {
		if code := f.run("sync", "add", "--yes", args[0]); code != ExitError || !strings.Contains(f.stderr.String(), "not in your PATH; install it: https://") {
			t.Errorf("%v: %d %s", args, code, f.stderr.String())
		}
	}
}

func TestUninstallNamesArchive(t *testing.T) {
	f := newFixture(t)
	file := f.h.Write(t, "team.yaml", teamList2)
	f.must(t, "", "sync", "add", "--yes", file)
	f.h.Write(t, "team.yaml", strings.SplitAfter(teamList2, "color: green}\n")[0])
	f.must(t, "- lab", "sync")
	f.h.Write(t, ".local/state/kubewarp/archive/lost.kubeconfig", "x") // counts too
	f.interactive, f.stdin = true, "n\n"
	f.must(t, "Remove kubewarp and 2 archived kubeconfigs, logins included? [y/N] Nothing removed.", "uninstall", "--purge")
	f.must(t, "with 2 archived kubeconfigs of clusters that a sync removed or moved. They can hold logins", "uninstall", "--purge")
	f.must(t, "Remove kubewarp? [y/N]", "uninstall")
	f.stdin = ""
	f.must(t, "They can hold logins", "uninstall", "--purge", "--yes")
}
