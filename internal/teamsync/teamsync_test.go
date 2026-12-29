// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/flock"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/manage"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/status"
	"github.com/nfp007/kubewarp/internal/testutil"
	"github.com/nfp007/kubewarp/internal/tlscert"
)

type team struct {
	t *testing.T
	h *testutil.Home
	p paths.Paths
	s Syncer
}

const src = "team-222222"

// head starts a list; c adds a cluster to it.
const head = "version: 2\nid: team-222222\nname: Example team\nclusters:\n"

func c(id, name string, more ...string) string {
	out := fmt.Sprintf("  - id: %s-222222\n    name: %s\n", id, name)
	if !strings.Contains(strings.Join(more, ""), "server:") {
		out += fmt.Sprintf("    server: https://%s.example.com\n", id)
	}
	for _, m := range more {
		out += "    " + m + "\n"
	}
	return out
}

func pemField(pem string) string {
	return "ca: |\n      " + strings.ReplaceAll(strings.TrimSpace(pem), "\n", "\n      ")
}

func newCA(t *testing.T) string {
	t.Helper()
	srv := testutil.TLSServer(t)
	defer srv.Close()
	return string(tlscert.PEM(srv.Certificate()))
}

func fingerprint(pem string) string { return tlscert.Fingerprint(certsOf([]byte(pem))[0]) }

// newTeam has one cluster of its own, mine, and follows a list.
func newTeam(t *testing.T, list string) *team {
	t.Helper()
	h := testutil.NewHome(t)
	p, err := paths.FromEnv(h.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	tm := &team{t: t, h: h, p: p, s: New(manage.Store{Paths: p, Reserved: []string{"list", "sync"}}, Access{CacheDir: p.ListCacheDir()})}
	h.Write(t, ".kube/config.mine", withToken(testutil.KubeConfig("https://mine.example.com")))
	cfg := config.New()
	cfg.Clusters = []config.Cluster{{Name: "mine", Type: "kubernetes", Color: "cyan"}}
	cfg.Sources = []config.Source{{ID: src, From: filepath.Join(h.Dir, "team.yaml")}}
	if err := cfg.Save(p.ConfigFile()); err != nil {
		t.Fatal(err)
	}
	if list != "" {
		tm.list(list)
		tm.ok()
	}
	return tm
}

func withToken(kc string) string {
	return strings.Replace(kc, "user: {}", "user: {token: s3cret}", 1)
}

func (tm *team) list(clusters string) { tm.h.Write(tm.t, "team.yaml", head+clusters) }

func (tm *team) sync() Result {
	tm.t.Helper()
	res, err := tm.s.Sync(context.Background(), false)
	if err != nil {
		tm.t.Fatal(err)
	}
	return res[0]
}

// ok syncs without errors and clashes and returns the changes.
func (tm *team) ok() string {
	tm.t.Helper()
	res := tm.sync()
	if res.Err != nil || len(res.Clashes) > 0 {
		tm.t.Fatalf("err %v, clashes %+v", res.Err, res.Clashes)
	}
	return changes(res)
}

// clashes syncs and expects one clash with text.
func (tm *team) clashes(text string) {
	tm.t.Helper()
	res := tm.sync()
	if res.Err != nil || len(res.Clashes) != 1 || !strings.Contains(res.Clashes[0].Name+": "+res.Clashes[0].Text, text) {
		tm.t.Errorf("err %v, clashes %+v, want %q", res.Err, res.Clashes, text)
	}
}

func changes(res Result) string {
	var out []string
	for _, c := range res.Changes {
		out = append(out, c.String())
	}
	return strings.Join(out, "\n")
}

func (tm *team) cfg() *config.Config {
	tm.t.Helper()
	cfg, err := tm.s.Store.Load()
	if err != nil {
		tm.t.Fatal(err)
	}
	return cfg
}

func (tm *team) names() string {
	var out []string
	for _, cl := range tm.cfg().Clusters {
		out = append(out, cl.Name)
	}
	return strings.Join(out, ",")
}

func (tm *team) get(name string) config.Cluster {
	tm.t.Helper()
	cl, ok := tm.cfg().Find(name)
	if !ok {
		tm.t.Fatalf("no cluster %s, have %s", name, tm.names())
	}
	return cl
}

func (tm *team) info(name string) kubeconfig.Info {
	tm.t.Helper()
	info, err := kubeconfig.Read(tm.p.KubeConfig(name))
	if err != nil {
		tm.t.Fatal(err)
	}
	return info
}

func (tm *team) file(name string) string { return tm.h.Read(tm.t, ".kube/config."+name) }

func (tm *team) login(name string) { tm.edit(name, "user: {}", "user: {token: s3cret-"+name+"}") }

func (tm *team) edit(name, old, new string) {
	tm.t.Helper()
	was := tm.file(name)
	now := strings.Replace(was, old, new, 1)
	if now == was {
		tm.t.Fatalf("%q is not in\n%s", old, was)
	}
	tm.h.Write(tm.t, ".kube/config."+name, now)
}

// snapshot is everything a sync could change for the user.
func (tm *team) snapshot() string {
	tm.t.Helper()
	out := tm.h.Read(tm.t, ".config/kubewarp/config.yaml")
	entries, _ := os.ReadDir(tm.p.KubeDir)
	for _, e := range entries {
		out += "\n--- " + e.Name() + "\n" + tm.h.Read(tm.t, ".kube/"+e.Name())
	}
	return out
}

func TestSyncAdds(t *testing.T) {
	ca := newCA(t)
	tm := newTeam(t, "")
	tm.list(c("prod", "prod", "color: red", "type: openshift", "description: The shop", "labels: {env: prod}", pemField(ca)) + c("lab", "lab", "insecure: true"))
	mine := tm.file("mine")
	got := tm.ok()
	if !strings.Contains(got, "prod: added, https://prod.example.com, with its CA certificate") || !strings.Contains(got, "NO certificate checks") {
		t.Errorf("changes:\n%s", got)
	}
	if tm.names() != "mine,prod,lab" || tm.file("mine") != mine {
		t.Errorf("names %s", tm.names())
	}
	cl := tm.get("prod")
	if cl.ID != "prod-222222" || cl.Source != src || cl.Color != "red" || cl.Type != "openshift" || cl.Description != "The shop" || cl.Labels["env"] != "prod" {
		t.Errorf("%+v", cl)
	}
	if info := tm.info("prod"); info.Server != "https://prod.example.com" || string(info.CAData) != ca {
		t.Errorf("%+v", info)
	}
	if !tm.info("lab").Insecure || !tm.get("lab").Insecure {
		t.Error("lab is not insecure")
	}
	if st, _ := os.Stat(tm.p.KubeConfig("prod")); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	before := tm.snapshot()
	if got := tm.ok(); got != "" || tm.snapshot() != before {
		t.Errorf("a second sync changes: %s", got)
	}
}

func TestSyncFields(t *testing.T) {
	tm := newTeam(t, c("prod", "prod", "color: red")+c("dev", "dev", "color: red"))
	tm.login("prod")
	if err := tm.s.Store.SetColor("dev", "green"); err != nil {
		t.Fatal(err)
	}
	tm.list(c("prod", "live", "color: blue", "type: openshift", "description: x") + c("dev", "dev", "color: blue"))
	got := tm.ok()
	if !strings.Contains(got, "live: renamed from prod, type openshift, colour blue, description") {
		t.Errorf("changes: %s", got)
	}
	if tm.names() != "mine,live,dev" || !strings.Contains(tm.file("live"), "s3cret-prod") || exists(tm.p.KubeConfig("prod")) {
		t.Errorf("rename: %s\n%s", tm.names(), tm.file("live"))
	}
	if tm.get("live").Color != "blue" || tm.get("dev").Color != "green" {
		t.Errorf("colours: %+v", tm.cfg().Clusters)
	}

	// The user's own name stays, whatever the list says later.
	if err := tm.s.Store.Rename("live", "shop"); err != nil {
		t.Fatal(err)
	}
	tm.ok()
	tm.list(c("prod", "production") + c("dev", "dev"))
	tm.ok()
	if tm.names() != "mine,shop,dev" {
		t.Errorf("names %s", tm.names())
	}
}

func TestSyncSwapsNames(t *testing.T) {
	tm := newTeam(t, c("one", "a")+c("two", "b")+c("three", "c"))
	tm.login("a")
	tm.login("b")
	tm.list(c("one", "b") + c("two", "c") + c("three", "a") + c("four", "d"))
	tm.ok()
	for name, want := range map[string]string{"b": "s3cret-a", "c": "s3cret-b", "a": "three.example.com", "d": "four.example.com"} {
		if !strings.Contains(tm.file(name), want) {
			t.Errorf("%s lacks %s:\n%s", name, want, tm.file(name))
		}
	}
}

func TestSyncServerChange(t *testing.T) {
	ca, pin := newCA(t), newCA(t)
	tm := newTeam(t, c("prod", "prod", "server: https://old.example.com"))
	tm.login("prod")
	if err := kubeconfig.AddCA(tm.p.KubeConfig("prod"), []byte(pin)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(tm.s.Store.SetCertState("prod", []string{fingerprint(pin)}, false), tm.s.Store.AllowProgram("prod", "x")); err != nil {
		t.Fatal(err)
	}
	tm.h.Write(t, ".cache/kubewarp/status/prod.json", `{"state":"valid"}`)
	tm.list(c("prod", "prod", "server: https://new.example.com", pemField(ca)))
	res := tm.sync()
	if res.Err != nil || len(res.Changes) != 1 || !res.Changes[0].ServerChanged {
		t.Fatalf("%+v", res)
	}
	if s := tm.file("prod"); strings.Contains(s, "s3cret") || strings.Contains(s, "old.example.com") {
		t.Errorf("the old login is still there:\n%s", s)
	}
	if info := tm.info("prod"); info.Server != "https://new.example.com" || string(info.CAData) != ca {
		t.Errorf("%+v", info)
	}
	if cl := tm.get("prod"); cl.Trusted != nil || cl.Program != "" {
		t.Errorf("approvals of the old server stay: %+v", cl)
	}
	if exists(filepath.Join(tm.p.StatusDir(), "prod.json")) {
		t.Error("status of the old server stays")
	}
	// Nothing is lost: the old file is in the archive.
	got := Archive(tm.p)
	if len(got) != 1 || got[0].Reason != ReasonServer {
		t.Fatalf("archive: %+v", got)
	}
	if _, err := tm.s.Restore("prod", ""); err == nil || !strings.Contains(err.Error(), "--as") {
		t.Errorf("restore over the cluster: %v", err)
	}
	if _, err := tm.s.Restore("prod", "prod-old"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tm.file("prod-old"), "s3cret") || tm.get("prod-old").Source != "" {
		t.Error("not restored")
	}
}

// The allowed login program was for the old server, and is not allowed for the new one.
func TestSyncServerChangeEndsProgram(t *testing.T) {
	tm := newTeam(t, c("prod", "prod", "server: https://old.example.com"))
	tm.edit("prod", "user: {}", "user: {exec: {apiVersion: client.authentication.k8s.io/v1, command: my-login, interactiveMode: Never}}")
	if err := tm.s.Store.AllowProgram("prod", "x"); err != nil {
		t.Fatal(err)
	}
	if tm.ok(); tm.get("prod").Program == "" {
		t.Error("approval lost without a server change")
	}
	tm.list(c("prod", "prod", "server: https://new.example.com"))
	tm.ok()
	if tm.get("prod").Program != "" || strings.Contains(tm.file("prod"), "my-login") {
		t.Errorf("%+v\n%s", tm.get("prod"), tm.file("prod"))
	}
}

func TestMoveKeptNeverOverwrites(t *testing.T) {
	h := testutil.NewHome(t)
	a, b := h.Write(t, "a", "a"), h.Write(t, "b", "b")
	if err := moveKept(a, b); err == nil || h.Read(t, "a") != "a" || h.Read(t, "b") != "b" {
		t.Error("a file was overwritten")
	}
}

// oc's own prompt switches certificate checks off without telling kubewarp.
func TestSyncServerChangeDropsInsecure(t *testing.T) {
	tm := newTeam(t, c("prod", "prod", "server: https://old.example.com"))
	if err := os.RemoveAll(tm.p.SyncDir()); err != nil { // else it is a clash
		t.Fatal(err)
	}
	tm.edit("prod", "    server: \"https://old.example.com\"\n", "    server: \"https://old.example.com\"\n    insecure-skip-tls-verify: true\n")
	tm.list(c("prod", "prod", "server: https://new.example.com"))
	tm.ok()
	if tm.info("prod").Insecure || tm.get("prod").Insecure {
		t.Error("the new server is used without certificate checks")
	}
}

func TestSyncTLS(t *testing.T) {
	ca1, ca2, pin, own := newCA(t), newCA(t), newCA(t), newCA(t)
	tm := newTeam(t, c("prod", "prod", pemField(ca1)))
	tm.login("prod")
	file := tm.p.KubeConfig("prod")
	// A pinned certificate and one the user added: no clash, and both stay.
	for _, x := range []string{pin, own} {
		if err := kubeconfig.AddCA(file, []byte(x)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tm.s.Store.SetCertState("prod", []string{fingerprint(pin)}, false); err != nil {
		t.Fatal(err)
	}
	if got := tm.ok(); got != "" {
		t.Errorf("changes: %s", got)
	}
	check := func(want ...string) {
		t.Helper()
		have := certsOf(tm.info("prod").CAData)
		if len(have) != len(want) || !have.hasAll(certsOf([]byte(strings.Join(want, "")))) {
			t.Errorf("%d certificates, want %d", len(have), len(want))
		}
		if !strings.Contains(tm.file("prod"), "s3cret") {
			t.Error("login lost")
		}
	}
	tm.list(c("prod", "prod", pemField(ca2)))
	tm.ok()
	check(ca2, pin, own)
	tm.list(c("prod", "prod"))
	tm.ok()
	check(pin, own)
	if len(tm.get("prod").Trusted) != 1 {
		t.Error("accepted certificate forgotten")
	}
	tm.list(c("prod", "prod", "insecure: true"))
	tm.ok()
	check()
	if !tm.info("prod").Insecure || !tm.get("prod").Insecure || tm.get("prod").Trusted != nil {
		t.Errorf("insecure: %+v", tm.get("prod"))
	}
	tm.list(c("prod", "prod", pemField(ca1)))
	tm.ok()
	check(ca1)
	if tm.info("prod").Insecure || tm.get("prod").Insecure {
		t.Error("still insecure")
	}
}

// What the user decided in kubewarp's certificate dialog is no clash and stays until the
// list changes these settings.
func TestSyncKeepsDialogDecisions(t *testing.T) {
	ca := newCA(t)
	tm := newTeam(t, c("a", "a")+c("b", "b", "insecure: true"))
	if err := errors.Join(
		kubeconfig.SetInsecure(tm.p.KubeConfig("a"), true), tm.s.Store.SetCertState("a", nil, true),
		kubeconfig.SetInsecure(tm.p.KubeConfig("b"), false), tm.s.Store.SetCertState("b", nil, false),
	); err != nil {
		t.Fatal(err)
	}
	if got := tm.ok(); got != "" || !tm.info("a").Insecure || tm.info("b").Insecure {
		t.Errorf("decisions undone: %s", got)
	}
	tm.list(c("a", "a", pemField(ca)) + c("b", "b", "insecure: true"))
	if tm.ok(); tm.info("a").Insecure || string(tm.info("a").CAData) != ca {
		t.Error("the list's new certificate was not applied")
	}
}

func TestSyncRemoves(t *testing.T) {
	list := c("prod", "prod") + c("dev", "dev") + c("lab", "lab")
	tm := newTeam(t, list)
	tm.login("prod")
	tm.list(c("lab", "lab") + "  - {id: prod-222222, state: retired}\n")
	got := tm.ok()
	if !strings.Contains(got, "prod: removed, retired") || !strings.Contains(got, "dev: removed, no longer in the list") {
		t.Errorf("changes: %s", got)
	}
	if tm.names() != "mine,lab" || exists(tm.p.KubeConfig("prod")) {
		t.Errorf("names %s", tm.names())
	}
	if st, _ := os.Stat(tm.p.ArchiveDir()); st.Mode().Perm() != 0o700 {
		t.Errorf("archive mode %v", st.Mode())
	}
	a := Archive(tm.p)
	if len(a) != 2 {
		t.Fatalf("archive: %+v", a)
	}
	for _, f := range a {
		if st, _ := os.Stat(f.file()); st.Mode().Perm() != 0o600 {
			t.Errorf("mode %v", st.Mode())
		}
	}
	// Its name and server can be used again, by a cluster with another ID.
	tm.list(c("new", "prod", "server: https://prod.example.com") + c("lab", "lab"))
	tm.ok()
	if strings.Contains(tm.file("prod"), "s3cret") {
		t.Error("the new cluster got the old login")
	}
	tm.list(c("lab", "lab"))
	tm.ok()
	if n := len(Archive(tm.p)); n != 3 {
		t.Errorf("%d files in the archive, want 3", n)
	}
	// Restored as the user's own: no sync touches it again.
	r, err := tm.s.Restore("prod", "")
	if err != nil || r.Name != "prod" || r.List != "" || tm.get("prod").Source != "" {
		t.Errorf("restore: %+v %v", r, err)
	}
	before := tm.snapshot()
	if tm.ok(); tm.snapshot() != before {
		t.Error("the restored cluster changed")
	}
	if _, err := tm.s.Restore("nope", ""); !errors.Is(err, ErrNothing) {
		t.Error(err)
	}
}

func TestSyncDeletedStaysDeleted(t *testing.T) {
	tm := newTeam(t, c("prod", "prod")+c("dev", "dev"))
	if err := tm.s.Store.Delete("prod"); err != nil {
		t.Fatal(err)
	}
	if tm.ok(); tm.names() != "mine,dev" {
		t.Fatalf("names %s", tm.names())
	}
	r, err := tm.s.Restore("prod", "")
	if err != nil || r.List != src {
		t.Fatalf("%+v %v", r, err)
	}
	if tm.ok(); tm.names() != "mine,dev,prod" {
		t.Errorf("names %s", tm.names())
	}
}

// A list that cannot be read or is wrong changes nothing.
func TestSyncErrors(t *testing.T) {
	tm := newTeam(t, c("prod", "prod")+c("dev", "dev"))
	tm.login("prod")
	good := head + c("prod", "prod")
	before := tm.snapshot()
	for name, data := range map[string]string{
		"empty file":    "",
		"no clusters":   head + "  []\n",
		"cut off":       good[:len(good)-20],
		"half a line":   head + "  - id: prod-222222\n    na",
		"not a list":    "hello",
		"web page":      "<html>",
		"no id":         head + "  - {name: x, server: \"https://x\"}\n",
		"other list":    strings.Replace(good, src, "other-222222", 1),
		"version 1":     "version: 1\nclusters: [{name: prod, server: \"https://prod.example.com\"}]\n",
		"newer":         "version: 3\n",
		"requires":      strings.Replace(good, "clusters:", "requires: [later]\nclusters:", 1),
		"one bad entry": good + c("bad", "bad", "server: http://x"),
	} {
		tm.h.Write(t, "team.yaml", data)
		if res := tm.sync(); res.Err == nil || len(res.Changes) > 0 {
			t.Errorf("%s: %+v", name, res)
		}
		if tm.snapshot() != before {
			t.Fatalf("%s: something changed", name)
		}
	}
	if err := os.Remove(filepath.Join(tm.h.Dir, "team.yaml")); err != nil {
		t.Fatal(err)
	}
	if res := tm.sync(); res.Err == nil || res.Title != "Example team" || tm.snapshot() != before {
		t.Errorf("missing file: %+v", res)
	}
	if m := Recall(tm.p, src); m.Error == "" || len(m.Clusters) != 2 {
		t.Errorf("memory: %+v", m)
	}
}

func TestSyncNameClashes(t *testing.T) {
	tm := newTeam(t, c("prod", "prod"))
	mine, cfgMine := tm.file("mine"), tm.get("mine")
	tm.list(c("prod", "prod") + c("x", "mine"))
	tm.clashes("mine: not added: the name mine belongs to another of your clusters")
	tm.list(c("prod", "prod") + c("x", "Mine"))
	tm.clashes("belongs to another of your clusters")
	tm.list(c("prod", "mine", "color: red"))
	tm.clashes("the list calls it mine now")
	if tm.get("prod").Color != "red" {
		t.Error("the other changes were not applied")
	}
	tm.h.Write(t, ".kube/config.extra", "x")
	tm.list(c("prod", "prod") + c("x", "extra"))
	tm.clashes("exists, but is not in your cluster list")
	if tm.file("extra") != "x" {
		t.Error("unlisted file changed")
	}
	tm.list(c("prod", "prod") + c("x", "list"))
	tm.clashes("the name list is a command")
	// One blocked rename blocks the one that waits for its name.
	tm.list(c("prod", "prod") + c("dev", "dev"))
	tm.ok()
	tm.list(c("prod", "mine") + c("dev", "prod"))
	if res := tm.sync(); len(res.Clashes) != 2 || tm.names() != "mine,prod,dev" {
		t.Errorf("%+v %s", res.Clashes, tm.names())
	}
	// Later the name is free.
	if err := tm.s.Store.Rename("mine", "own"); err != nil {
		t.Fatal(err)
	}
	if tm.ok(); tm.names() != "own,mine,prod" {
		t.Errorf("names %s", tm.names())
	}
	if tm.file("own") != mine || tm.get("own").Color != cfgMine.Color {
		t.Error("the user's cluster changed")
	}
}

func TestSyncUserChangedConnection(t *testing.T) {
	ca := newCA(t)
	for name, tc := range map[string]struct{ field, old, new string }{
		"server":   {"color: red", "https://prod.example.com", "https://proxy.example.com"},
		"insecure": {"color: red", "    server:", "    insecure-skip-tls-verify: true\n    server:"},
		"ca":       {pemField(ca), "certificate-authority-data", "x-data"},
	} {
		tm := newTeam(t, c("prod", "prod", tc.field))
		tm.login("prod")
		tm.edit("prod", tc.old, tc.new)
		file := tm.file("prod")
		tm.clashes("prod: you changed its server or certificate settings")
		tm.list(c("prod", "prod", tc.field, "server: https://new.example.com", "description: x"))
		tm.clashes("the list has https://new.example.com")
		if tm.file("prod") != file || tm.get("prod").Description != "x" {
			t.Errorf("%s: the user's side did not stay", name)
		}
		// Undone: the list applies again.
		tm.edit("prod", tc.new, tc.old)
		tm.ok()
		if tm.info("prod").Server != "https://new.example.com" {
			t.Errorf("%s: not applied", name)
		}
	}
}

// The line about a clash names the file as it is called after the sync.
func TestClashOfRenamed(t *testing.T) {
	tm := newTeam(t, c("prod", "prod"))
	tm.edit("prod", "https://prod.example.com", "https://edited.example.com")
	tm.list(c("prod", "live", "server: https://new.example.com"))
	tm.clashes("live: you changed its server or certificate settings in " + tm.p.KubeConfig("live"))
}

// The archive describes a cluster as it was before its server changed.
func TestArchiveKeepsOldDescription(t *testing.T) {
	tm := newTeam(t, c("prod", "prod", "color: yellow", "description: The shop"))
	tm.list(c("prod", "prod", "color: red", "description: New", "server: https://new.example.com"))
	tm.ok()
	if a := Archive(tm.p); len(a) != 1 || a[0].Color != "yellow" || a[0].Description != "The shop" {
		t.Errorf("%+v", a)
	}
	if cl := tm.get("prod"); cl.Color != "red" || cl.Description != "New" {
		t.Errorf("%+v", cl)
	}
}

// An interrupted rename leaves files under a name of kubewarp's own. Clashes never show it.
func TestClashAfterInterruption(t *testing.T) {
	parked := 0
	for steps := 0; ; steps++ {
		tm := newTeam(t, c("one", "a")+c("two", "b"))
		tm.edit("a", "https://one.example.com", "https://mine.example.com")
		tm.list(c("one", "b", "server: https://new.example.com") + c("two", "a"))
		n, stopped := steps, false
		tm.s.written = func(string) error {
			if n--; n < 0 {
				stopped = true
				return errors.New("crash")
			}
			return nil
		}
		tm.sync()
		tm.s.written = nil
		if !stopped {
			break
		}
		if left, _ := filepath.Glob(filepath.Join(tm.p.KubeDir, ".kubewarp-move.*")); len(left) > 0 {
			parked++
		}
		dry, err := tm.s.Sync(context.Background(), true)
		if err != nil {
			t.Fatal(err)
		}
		res := tm.sync()
		said, did := fmt.Sprint(dry[0].Clashes), fmt.Sprint(res.Clashes)
		if said != did || len(res.Clashes) != 1 || strings.Contains(said, "kubewarp-move") || !strings.Contains(said, "config.b") {
			t.Errorf("after write %d: the dry run said\n%s\nthe sync did\n%s", steps+1, said, did)
		}
	}
	if parked == 0 {
		t.Error("never interrupted while renaming")
	}
}

func TestSyncUnsafeFiles(t *testing.T) {
	tm := newTeam(t, c("prod", "prod")+c("dev", "dev"))
	// A symlink to the file of another cluster: the other one would change too.
	if err := errors.Join(os.Remove(tm.p.KubeConfig("prod")), os.Symlink("config.mine", tm.p.KubeConfig("prod")), os.RemoveAll(tm.p.SyncDir())); err != nil {
		t.Fatal(err)
	}
	mine := tm.file("mine")
	tm.clashes("also used by mine")
	if tm.file("mine") != mine {
		t.Error("the user's cluster changed")
	}
	// Removing the cluster removes only the link.
	tm.list(c("dev", "dev"))
	tm.ok()
	if tm.file("mine") != mine || exists(tm.p.KubeConfig("prod")) {
		t.Error("link not archived")
	}
	if l, err := os.Readlink(Archive(tm.p)[0].file()); err != nil || l != "config.mine" {
		t.Errorf("archived %q %v", l, err)
	}
	tm.h.Write(t, ".kube/config.dev", "{")
	tm.clashes("cannot be read")
	// A symlink to a file of its own is written through.
	real := tm.h.Write(t, "real/dev", withToken(testutil.KubeConfig("https://dev.example.com")))
	if err := errors.Join(os.Remove(tm.p.KubeConfig("dev")), os.Symlink(real, tm.p.KubeConfig("dev"))); err != nil {
		t.Fatal(err)
	}
	tm.ok()
	tm.list(c("dev", "dev2", "server: https://dev2.example.com"))
	tm.ok()
	if l, _ := os.Readlink(tm.p.KubeConfig("dev2")); l != real || strings.Contains(tm.h.Read(t, "real/dev"), "s3cret") {
		t.Errorf("link %q", l)
	}
	if a := Archive(tm.p)[0]; !strings.Contains(readFile(t, a.file()), "s3cret") {
		t.Error("no copy of the old file")
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestLink(t *testing.T) {
	ca := newCA(t)
	tm := newTeam(t, "")
	tm.list(c("m", "main", "server: https://MINE.example.com:443/", "color: red", "description: x", pemField(ca)))
	res := tm.sync()
	if len(res.Clashes) != 1 || res.Clashes[0].Link == nil || res.Clashes[0].Link.Local != "mine" || tm.names() != "mine" {
		t.Fatalf("%+v", res)
	}
	if err := tm.s.Link(src, res.Clashes[0].ID, *res.Clashes[0].Link); err != nil {
		t.Fatal(err)
	}
	tm.ok()
	cl := tm.get("mine")
	if cl.ID != "m-222222" || cl.Source != src || cl.Color != "cyan" || cl.Description != "x" || string(tm.info("mine").CAData) != ca || !strings.Contains(tm.file("mine"), "s3cret") {
		t.Errorf("%+v\n%s", cl, tm.file("mine"))
	}
	if err := tm.s.Link(src, "m-222222", *res.Clashes[0].Link); err == nil {
		t.Error("linked twice")
	}
}

func TestTwoLists(t *testing.T) {
	tm := newTeam(t, c("prod", "prod"))
	two := tm.h.Write(t, "two.yaml", strings.ReplaceAll(head, src, "two-222222")+c("x", "prod")+c("y", "y", "server: https://prod.example.com")+c("z", "z"))
	o, err := tm.s.Look(context.Background(), config.Source{From: two})
	if err != nil || len(o.Changes) != 1 || len(o.Clashes) != 2 {
		t.Fatalf("%+v %v", o, err)
	}
	if len(tm.cfg().Sources) != 1 || exists(tm.p.KubeConfig("z")) {
		t.Error("looking changed something")
	}
	if _, err := tm.s.Add(o); err != nil {
		t.Fatal(err)
	}
	if tm.names() != "mine,prod,z" || tm.get("prod").Source != src {
		t.Errorf("names %s", tm.names())
	}
	if _, err := tm.s.Look(context.Background(), config.Source{From: two}); err == nil {
		t.Error("added twice")
	}
	tm.login("z")
	for _, archive := range []bool{false, true} {
		id, name := src, "prod"
		if archive {
			id, name = "two-222222", "z"
		}
		names, err := tm.s.Remove(id, archive)
		if err != nil || !slices.Equal(names, []string{name}) {
			t.Errorf("remove: %v %v", names, err)
		}
	}
	if tm.names() != "mine,prod" || tm.get("prod").Source != "" || len(tm.cfg().Sources) != 0 || len(Archive(tm.p)) != 1 {
		t.Errorf("after remove: %s %+v", tm.names(), Archive(tm.p))
	}
}

const (
	eks  = "login: {method: eks, cluster: shop, region: eu-central-1}"
	eks2 = "login: {method: eks, cluster: shop, region: eu-central-1, profile: other}"
	oidc = "login: {method: oidc, issuer: \"https://login.example.com\", clientID: kube}"
	gke  = "login: {method: gke}"
)

// setUser writes a login of the user's own.
func (tm *team) setUser(name, body string) {
	tm.t.Helper()
	tm.h.Write(tm.t, ".kube/config."+name, strings.Replace(testutil.KubeConfig(tm.info(name).Server), "user: {}", "user: "+body, 1))
}

func (tm *team) program(name string) string { return tm.info(name).Program() }

func TestSyncLogin(t *testing.T) {
	tm := newTeam(t, c("new", "new", eks)+c("shop", "shop"))
	if got := tm.program("new"); got != "aws --region eu-central-1 eks get-token --cluster-name shop --output json" {
		t.Errorf("new: %s", got)
	}
	for _, tt := range []struct{ list, change, program string }{
		{eks, "shop: with login eks", "aws"},
		{eks, "", "aws"},
		{eks2, "shop: login eks changed", "aws"},
		{oidc, "shop: with login oidc, was eks", "kubectl oidc-login"},
		{gke, "with login gke, was oidc", "gke-gcloud-auth-plugin"},
		{"login: {method: gke, project: dev-1}", "", "gke-gcloud-auth-plugin"},
		{"insecure: false", "shop: the login gke is removed", ""},
		{"insecure: false", "", ""},
	} {
		if err := status.Write(tm.p.StatusDir(), "shop", status.Entry{State: status.Valid}); err != nil {
			t.Fatal(err)
		}
		tm.list(c("new", "new", eks) + c("shop", "shop", tt.list))
		got := tm.ok()
		_, checked := status.Read(tm.p.StatusDir(), "shop")
		if !strings.Contains(got, tt.change) || tt.change == "" && got != "" || !strings.HasPrefix(tm.program("shop"), tt.program) || tt.program == "" && tm.program("shop") != "" || checked == (tt.change != "") {
			t.Errorf("%s: %q, %s, checked %v", tt.list, got, tm.program("shop"), checked)
		}
	}
	if len(Archive(tm.p)) != 0 {
		t.Error("a login without a secret was archived")
	}
}

// Whatever the user has put there stays until they remove it.
func TestSyncLoginOfTheUser(t *testing.T) {
	aws := "{exec: {apiVersion: client.authentication.k8s.io/v1beta1, command: aws, args: [--region, eu-central-1, eks, get-token, --cluster-name, shop, --output, json, --role-arn, mine]}}"
	for name, body := range map[string]string{
		"token": "{token: s3cret}", "certificate": "{client-certificate-data: czNjcmV0, client-key-data: czNjcmV0}", "edited": aws,
		"program": "{exec: {apiVersion: client.authentication.k8s.io/v1, command: my-login, interactiveMode: Never}}",
	} {
		for _, first := range []string{"", eks} { // the list had none, or one that the user replaced
			tm := newTeam(t, c("shop", "shop", orNothing(first)))
			tm.setUser("shop", body)
			mine := tm.file("shop")
			for _, l := range []string{eks, eks2, oidc} {
				tm.list(c("shop", "shop", l, "color: red"))
				tm.clashes("shop: it has a login of your own")
				if tm.file("shop") != mine || tm.get("shop").Color != "red" {
					t.Errorf("%s, first %q: changed to\n%s", name, first, tm.file("shop"))
				}
			}
			if res := tm.sync(); !res.Clashes[0].Known {
				t.Errorf("%s: the same clash is new again", name)
			}
			tm.list(c("shop", "shop")) // the list gives up
			if tm.ok(); tm.file("shop") != mine {
				t.Errorf("%s, first %q: removed", name, first)
			}
			tm.list(c("shop", "shop", eks))
			tm.clashes("a login of your own")
			tm.setUser("shop", "{}")
			if got := tm.ok(); got != "shop: with login eks" {
				t.Errorf("%s: %q", name, got)
			}
		}
	}

	// The same login, written in another way, is no clash.
	tm := newTeam(t, c("shop", "shop"))
	tm.setUser("shop", "{exec: {apiVersion: client.authentication.k8s.io/v1, interactiveMode: Never, command: aws, args: [eks, get-token, --region=eu-central-1, --cluster-name=shop]}}")
	mine := tm.file("shop")
	tm.list(c("shop", "shop", eks))
	if got := tm.ok(); got != "" || tm.file("shop") != mine {
		t.Errorf("%q\n%s", got, tm.file("shop"))
	}
	tm.list(c("shop", "shop", oidc))
	tm.clashes("a login of your own")

	// Without the state file, what is there counts as the user's, if it is not the list's.
	tm = newTeam(t, c("shop", "shop", eks))
	if err := os.RemoveAll(tm.p.SyncDir()); err != nil {
		t.Fatal(err)
	}
	if got := tm.ok(); got != "" {
		t.Errorf("%q", got)
	}
}

func orNothing(s string) string {
	if s == "" {
		return "insecure: false"
	}
	return s
}

func TestSyncLoginServerChange(t *testing.T) {
	tm := newTeam(t, c("one", "one")+c("two", "two", eks)+c("three", "three", eks))
	tm.login("one")
	tm.setUser("three", "{token: s3cret-three}")
	const to = "server: https://new.example.com"
	tm.list(c("one", "one", to, oidc) + c("two", "two", to, eks) + c("three", "three", to))
	got := tm.ok()
	if !strings.Contains(got, "the old login is removed, with login oidc") {
		t.Errorf("%s", got)
	}
	if !strings.HasPrefix(tm.program("one"), "kubectl") || !strings.HasPrefix(tm.program("two"), "aws") || tm.program("three") != "" {
		t.Errorf("%s, %s, %s", tm.program("one"), tm.program("two"), tm.program("three"))
	}
	for _, n := range []string{"one", "two", "three"} {
		if strings.Contains(tm.file(n), "s3cret") || tm.info(n).Server != "https://new.example.com" {
			t.Errorf("%s:\n%s", n, tm.file(n))
		}
	}
	kept := ""
	for _, a := range Archive(tm.p) {
		kept += readFile(t, a.file())
	}
	if !strings.Contains(kept, "s3cret-one") || !strings.Contains(kept, "s3cret-three") {
		t.Error("the logins of the old servers are lost")
	}
}

func TestSyncLoginUnsafeFile(t *testing.T) {
	tm := newTeam(t, c("shop", "shop")+c("two", "two"))
	tm.edit("two", "users:", "x: &a {}\ny: *a\nusers:")
	real := tm.p.KubeConfig("mine") // two files, one kubeconfig
	if err := errors.Join(os.Remove(tm.p.KubeConfig("shop")), os.Symlink(real, tm.p.KubeConfig("shop"))); err != nil {
		t.Fatal(err)
	}
	tm.h.Write(t, ".kube/config.mine", testutil.KubeConfig("https://shop.example.com"))
	before := tm.snapshot()
	tm.list(c("shop", "shop", eks) + c("two", "two", eks))
	res := tm.sync()
	if len(res.Clashes) != 2 || !strings.Contains(res.Clashes[0].Text, "is also used by mine") || !strings.Contains(res.Clashes[1].Text, "YAML aliases") || tm.snapshot() != before {
		t.Errorf("%+v", res)
	}
}

func TestDryRun(t *testing.T) {
	tm := newTeam(t, c("prod", "prod")+c("dev", "dev"))
	tm.list(c("prod", "live", "server: https://new.example.com") + c("x", "x"))
	before := tm.snapshot()
	res, err := tm.s.Sync(context.Background(), true)
	if err != nil || len(res) != 1 || len(res[0].Changes) != 3 {
		t.Fatalf("%+v %v", res, err)
	}
	if tm.snapshot() != before || len(Archive(tm.p)) != 0 {
		t.Error("a dry run changed something")
	}
}

// The second list is looked at as if the first had been applied.
func TestDryRunOfTwoLists(t *testing.T) {
	tm := newTeam(t, c("one", "a")+c("two", "b")+c("three", "c")+c("four", "d"))
	tm.login("a")
	cfg := tm.cfg()
	cfg.Sources = append(cfg.Sources, config.Source{ID: "other-222222", From: filepath.Join(tm.h.Dir, "other.yaml")})
	if err := cfg.Save(tm.p.ConfigFile()); err != nil {
		t.Fatal(err)
	}
	tm.list(c("one", "b") + c("two", "a") + c("three", "x", "server: https://new.example.com") + c("five", "e"))
	tm.h.Write(t, "other.yaml", strings.Replace(head, src, "other-222222", 1)+c("o1", "c")+c("o2", "d")+c("o3", "x")+
		c("o4", "o4", "server: https://new.example.com")+c("o5", "o5", "server: https://five.example.com")+c("o6", "o6", "server: https://one.example.com")+c("o7", "o7"))
	text := func(dry bool) string {
		res, err := tm.s.Sync(context.Background(), dry)
		if err != nil || res[0].Err != nil || res[1].Err != nil {
			t.Fatalf("%+v %v", res, err)
		}
		out := ""
		for _, r := range res {
			out += changes(r) + "\n"
			for _, c := range r.Clashes {
				out += "! " + c.Name + ": " + c.Text + "\n"
			}
		}
		return out
	}
	if dry, did := text(true), text(false); dry != did || strings.Count(did, "! ") != 4 {
		t.Errorf("the dry run said\n%s\nthe sync did\n%s", dry, did)
	}
}

// A lost state file: the list applies again, and what is not the list's stays.
func TestSyncWithoutMemory(t *testing.T) {
	tm := newTeam(t, c("prod", "prod", "color: red"))
	tm.login("prod")
	if err := errors.Join(tm.s.Store.SetColor("prod", "green"), os.RemoveAll(tm.p.SyncDir())); err != nil {
		t.Fatal(err)
	}
	mine := tm.file("mine")
	tm.ok()
	if tm.get("prod").Color != "red" || !strings.Contains(tm.file("prod"), "s3cret") || tm.file("mine") != mine || tm.names() != "mine,prod" {
		t.Errorf("%+v", tm.get("prod"))
	}
}

// A sync that is interrupted after any of its writes is finished by the next one, also if
// the list changed meanwhile or that one is interrupted too.
func TestSyncInterrupted(t *testing.T) {
	ca, pin := newCA(t), newCA(t)
	start := c("log", "log", eks) + c("one", "a") + c("two", "b") + c("srv", "srv") + c("gone", "gone") + c("tls", "tls") + c("ren", "ren")
	next := c("log", "log", oidc) + c("one", "b") + c("two", "a", "color: red") + c("srv", "srv", "server: https://new.example.com", gke) + c("tls", "tls", pemField(ca)) + c("ren", "ren2") + c("add", "add")
	last := c("log", "log", eks2) + c("one", "b") + c("two", "a", "color: red") + c("srv", "srv", "server: https://third.example.com", gke) + c("tls", "tls", pemField(ca)) + c("ren", "ren3") + c("add", "add")
	crash := errors.New("crash")
	verify := func(t *testing.T, tm *team, server, ren string) {
		t.Helper()
		if got := tm.ok(); got != "" {
			t.Errorf("not finished: %s", got)
		}
		if got := tm.names(); got != "mine,log,b,a,srv,tls,"+ren+",add" {
			t.Errorf("names %s", got)
		}
		for name, want := range map[string]string{"b": "s3cret-a", "a": "s3cret-b", "tls": "s3cret-tls", ren: "s3cret-ren", "add": "add.example.com", "mine": "s3cret"} {
			if !strings.Contains(tm.file(name), want) {
				t.Errorf("%s lacks %s:\n%s", name, want, tm.file(name))
			}
		}
		if info := tm.info("srv"); info.Server != server || strings.Contains(tm.file("srv"), "s3cret") {
			t.Errorf("srv: %s\n%s", info.Server, tm.file("srv"))
		}
		if cl := tm.get("srv"); cl.Program != "" || cl.Trusted != nil {
			t.Errorf("approvals of the old server: %+v", cl)
		}
		if log := tm.program("log"); log == "" || strings.HasPrefix(log, "aws") != (ren == "ren3") || tm.program("srv") != "gke-gcloud-auth-plugin" {
			t.Errorf("logins: %s, %s", log, tm.program("srv"))
		}
		if string(tm.info("tls").CAData) != ca {
			t.Error("tls: no CA")
		}
		found := false
		for _, a := range Archive(tm.p) {
			found = found || a.Name == "gone" && strings.Contains(readFile(t, a.file()), "s3cret-gone")
		}
		if !found {
			t.Error("the kubeconfig of the removed cluster is lost")
		}
		entries, _ := os.ReadDir(tm.p.KubeDir)
		if len(entries) != 8 {
			t.Errorf("files: %v", entries)
		}
	}
	stopAfter := func(tm *team, n int) (stopped bool) {
		tm.s.written = func(string) error {
			if n--; n < 0 {
				stopped = true
				return crash
			}
			return nil
		}
		res := tm.sync()
		tm.s.written = nil
		if stopped != errors.Is(res.Err, crash) {
			t.Fatalf("%v", res.Err)
		}
		return stopped
	}
	setup := func(t *testing.T) *team {
		tm := newTeam(t, start)
		for _, n := range []string{"a", "b", "srv", "gone", "tls", "ren"} {
			tm.login(n)
		}
		if err := errors.Join(
			kubeconfig.AddCA(tm.p.KubeConfig("srv"), []byte(pin)),
			tm.s.Store.SetCertState("srv", []string{fingerprint(pin)}, false), tm.s.Store.AllowProgram("srv", "x"),
		); err != nil {
			t.Fatal(err)
		}
		tm.list(next)
		return tm
	}
	steps := 0
	for ; ; steps++ {
		tm := setup(t)
		if !stopAfter(tm, steps) {
			break
		}
		t.Run(fmt.Sprintf("after write %d", steps+1), func(t *testing.T) {
			tm.t = t
			// A dry run shows what is left to do, and leaves it to the sync.
			before := tm.snapshot()
			dry, err := tm.s.Sync(context.Background(), true)
			if err != nil || dry[0].Err != nil || len(dry[0].Clashes) > 0 || tm.snapshot() != before {
				t.Errorf("dry run: %+v %v", dry, err)
			}
			if got := tm.ok(); got != changes(dry[0]) {
				t.Errorf("the dry run said\n%s\nthe sync did\n%s", changes(dry[0]), got)
			}
			verify(t, tm, "https://new.example.com", "ren2")
		})
		for second := 0; ; second++ {
			tm := setup(t)
			stopAfter(tm, steps)
			tm.list(last)
			more := stopAfter(tm, second)
			t.Run(fmt.Sprintf("after write %d, new list, after write %d", steps+1, second+1), func(t *testing.T) {
				tm.t = t
				tm.ok()
				verify(t, tm, "https://third.example.com", "ren3")
			})
			if !more {
				break
			}
		}
	}
	if steps < 12 {
		t.Errorf("only %d writes", steps)
	}
}

// Killed while a kubeconfig goes into the archive: between its description and the file, in
// the middle of a copy, or between copying and removing.
func TestInterruptedArchive(t *testing.T) {
	kill := func(tm *team) {
		defer func() { _ = recover() }()
		tm.sync()
		tm.t.Fatal("not interrupted")
	}
	logins := func(tm *team, name string) (n int) {
		for _, a := range Archive(tm.p) {
			if a.Name == name && strings.Contains(readFile(tm.t, a.file()), "s3cret-"+name) {
				n++
			}
		}
		return n
	}
	defer func() { rename = os.Rename }()
	for name, crash := range map[string]func(from, to string) error{
		"before the move": func(string, string) error { panic("killed") },
		"after the move":  func(from, to string) error { _ = os.Rename(from, to); panic("killed") },
		"after a copy to another file system": func(from, to string) error {
			data, _ := os.ReadFile(from)
			_ = os.WriteFile(to, data, 0o600)
			panic("killed")
		},
		"in the middle of that copy": func(_, to string) error { _ = os.WriteFile(to, []byte("apiV"), 0o600); panic("killed") },
	} {
		t.Run(name, func(t *testing.T) {
			tm := newTeam(t, c("gone", "gone")+c("prod", "prod"))
			tm.login("gone")
			tm.list(c("prod", "prod"))
			rename = crash
			kill(tm)
			rename = os.Rename
			tm.ok()
			if logins(tm, "gone") == 0 || exists(tm.p.KubeConfig("gone")) || tm.names() != "mine,prod" {
				t.Errorf("logins %d, names %s", logins(tm, "gone"), tm.names())
			}
			if got := tm.ok(); got != "" {
				t.Errorf("again: %s", got)
			}
			if _, err := tm.s.Restore("gone", ""); err != nil || !strings.Contains(tm.file("gone"), "s3cret-gone") {
				t.Errorf("restore: %v", err)
			}
		})
	}
	t.Run("copy before a server change", func(t *testing.T) {
		tm := newTeam(t, c("prod", "prod"))
		tm.login("prod")
		// The next copy finds what a killed one left.
		cl := tm.get("prod")
		if _, err := archiveCopy(tm.p, cl, []byte(tm.file("prod")), ReasonServer, time.Now().Add(-time.Second)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(Archive(tm.p)[0].file(), []byte("apiV"), 0o600); err != nil {
			t.Fatal(err)
		}
		tm.list(c("prod", "prod", "server: https://new.example.com"))
		tm.ok()
		if logins(tm, "prod") != 1 || strings.Contains(tm.file("prod"), "s3cret") {
			t.Errorf("logins %d", logins(tm, "prod"))
		}
		if _, err := tm.s.Restore("prod", "old"); err != nil || !strings.Contains(tm.file("old"), "s3cret-prod") {
			t.Errorf("restore: %v", err)
		}
	})
}

func TestTwoSyncsAtOnce(t *testing.T) {
	tm := newTeam(t, c("one", "a")+c("two", "b"))
	tm.login("a")
	tm.login("b")
	tm.list(c("one", "b") + c("two", "a") + c("x", "x") + c("y", "y"))
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			res, err := tm.s.Sync(context.Background(), false)
			if err != nil || len(res[0].Clashes) > 0 || res[0].Err != nil && !strings.Contains(res[0].Err.Error(), "login") {
				t.Errorf("%+v %v", res, err)
			}
		})
	}
	wg.Wait()
	if tm.names() != "mine,b,a,x,y" || !strings.Contains(tm.file("b"), "s3cret-a") || !strings.Contains(tm.file("a"), "s3cret-b") {
		t.Errorf("names %s", tm.names())
	}
}

// A list read before a newer one was applied is not applied after it.
func TestOldReadIsNotApplied(t *testing.T) {
	tm := newTeam(t, c("prod", "prod"))
	slow := tm.s
	slow.Read = func(ctx context.Context, src config.Source) ([]byte, error) {
		data, err := tm.s.Read(ctx, src)
		time.Sleep(2 * time.Millisecond)
		tm.list(c("prod", "live"))
		tm.ok()
		return data, err
	}
	if _, err := slow.Sync(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if tm.names() != "mine,live" {
		t.Errorf("names %s", tm.names())
	}
}

func TestSyncWaitsForLogin(t *testing.T) {
	tm := newTeam(t, c("prod", "prod"))
	unlock, err := flock.Lock(context.Background(), tm.p.LockFile("login", "prod"))
	if err != nil {
		t.Fatal(err)
	}
	tm.list(c("prod", "live") + c("x", "x"))
	before := tm.snapshot()
	if res := tm.sync(); res.Err == nil || !strings.Contains(res.Err.Error(), "a login of prod is running") || tm.snapshot() != before {
		t.Errorf("%+v", res)
	}
	unlock()
	if tm.ok(); tm.names() != "mine,live,x" {
		t.Errorf("names %s", tm.names())
	}
}

func TestArchiveTidy(t *testing.T) {
	tm := newTeam(t, c("a", "a")+c("b", "b"))
	old := time.Now().Add(-200 * 24 * time.Hour)
	for _, n := range []string{"a", "b"} { // the age of the file does not count
		if err := os.Chtimes(tm.p.KubeConfig(n), old, old); err != nil {
			t.Fatal(err)
		}
	}
	tm.list(c("a", "a"))
	tm.ok()
	foreign := []string{"notes.txt", "x.json", "old@20200101T000000Z-ABCDEFGH.kubeconfig"}
	for _, n := range foreign {
		if err := os.Chtimes(tm.h.Write(t, ".local/state/kubewarp/archive/"+n, "{}"), old, old); err != nil {
			t.Fatal(err)
		}
	}
	tm.s.Now = func() time.Time { return time.Now().Add(89 * 24 * time.Hour) }
	if tm.ok(); len(Archive(tm.p)) != 1 {
		t.Error("deleted too early")
	}
	tm.s.Now = func() time.Time { return time.Now().Add(91 * 24 * time.Hour) }
	tm.ok()
	entries, _ := os.ReadDir(tm.p.ArchiveDir())
	if len(Archive(tm.p)) != 0 || len(entries) != len(foreign) {
		t.Errorf("left: %v", entries)
	}
}

func TestArchiveOnAnotherFileSystem(t *testing.T) {
	rename = func(string, string) error { return &os.LinkError{Err: syscall.EXDEV} }
	defer func() { rename = os.Rename }()
	tm := newTeam(t, c("a", "a")+c("b", "b"))
	tm.login("b")
	tm.list(c("a", "a"))
	tm.ok()
	a := Archive(tm.p)
	if len(a) != 1 || exists(tm.p.KubeConfig("b")) || !strings.Contains(readFile(t, a[0].file()), "s3cret-b") {
		t.Errorf("%+v", a)
	}
}
