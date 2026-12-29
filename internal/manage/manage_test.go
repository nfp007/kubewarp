// SPDX-License-Identifier: GPL-3.0-or-later

package manage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/flock"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/status"
	"github.com/nfp007/kubewarp/internal/testutil"
)

func newStore(t *testing.T, names ...string) (Store, *testutil.Home) {
	t.Helper()
	h := testutil.NewHome(t)
	p, err := paths.FromEnv(h.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.New()
	for _, n := range names {
		h.Write(t, ".kube/config."+n, testutil.KubeConfig("https://api."+n+".example.com:6443"))
		cfg.Clusters = append(cfg.Clusters, config.Cluster{Name: n, Type: config.TypeOpenShift})
	}
	if err := cfg.Save(p.ConfigFile()); err != nil {
		t.Fatal(err)
	}
	return Store{Paths: p, Reserved: []string{"none", "list"}}, h
}

func names(t *testing.T, s Store) string {
	t.Helper()
	cfg, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range cfg.Clusters {
		out = append(out, c.Name)
	}
	return strings.Join(out, ",")
}

func TestTypeColorMove(t *testing.T) {
	s, _ := newStore(t, "prod", "stage", "dev")
	if err := s.SetType("dev", config.TypeKubernetes); err != nil {
		t.Fatal(err)
	}
	if err := s.SetColor("dev", "green"); err != nil {
		t.Fatal(err)
	}
	if s.SetType("dev", "k3s") == nil || s.SetColor("dev", "pink") == nil || s.SetColor("nope", "red") == nil {
		t.Error("invalid values accepted")
	}
	cfg, _ := s.Load()
	if c, _ := cfg.Find("dev"); c.Type != config.TypeKubernetes || c.Color != "green" {
		t.Errorf("dev = %+v", c)
	}
	for _, step := range []struct {
		name  string
		delta int
		want  string
	}{
		{"dev", -1, "prod,dev,stage"},
		{"dev", -1, "dev,prod,stage"},
		{"dev", -1, "dev,prod,stage"}, // top: no change
		{"stage", 1, "dev,prod,stage"},
		{"prod", 1, "dev,stage,prod"},
	} {
		if err := s.Move(step.name, step.delta); err != nil {
			t.Fatal(err)
		}
		if got := names(t, s); got != step.want {
			t.Errorf("move %s %+d: %s, want %s", step.name, step.delta, got, step.want)
		}
	}
}

func TestRename(t *testing.T) {
	s, h := newStore(t, "prod", "stage")
	if err := status.Write(s.Paths.StatusDir(), "stage", status.Entry{State: "valid", Checked: time.Now()}); err != nil {
		t.Fatal(err)
	}
	// stage is a symlink: the link is renamed, its target stays.
	target := h.Write(t, "elsewhere/stage.yaml", testutil.KubeConfig("https://api.stage.example.com:6443"))
	if err := os.Remove(s.Paths.KubeConfig("stage")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, s.Paths.KubeConfig("stage")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"prod", "none", "list", "a/b", ""} {
		if err := s.Rename("stage", bad); err == nil {
			t.Errorf("rename to %q accepted", bad)
		}
	}
	if err := s.Rename("stage", "test"); err != nil {
		t.Fatal(err)
	}
	if got := names(t, s); got != "prod,test" {
		t.Errorf("names %s", got)
	}
	if l, err := os.Readlink(s.Paths.KubeConfig("test")); err != nil || l != target {
		t.Errorf("link: %q %v", l, err)
	}
	if _, err := os.Lstat(s.Paths.KubeConfig("stage")); err == nil {
		t.Error("old file still there")
	}
	if _, ok := status.Read(s.Paths.StatusDir(), "test"); !ok {
		t.Error("status not moved")
	}
	if _, ok := status.Read(s.Paths.StatusDir(), "stage"); ok {
		t.Error("old status kept")
	}

	// A dangling symlink with the new name blocks the rename.
	if err := os.Symlink("/nonexistent", s.Paths.KubeConfig("ghost")); err != nil {
		t.Fatal(err)
	}
	if err := s.Rename("prod", "ghost"); err == nil {
		t.Error("rename over a dangling symlink accepted")
	}
	// A failing save moves the file back.
	if err := os.WriteFile(s.Paths.ConfigFile(), []byte("version: 99\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Rename("prod", "prod2"); err == nil {
		t.Error("rename with broken config accepted")
	}
	if _, err := os.Stat(s.Paths.KubeConfig("prod")); err != nil {
		t.Error("prod not moved back")
	}
}

func TestDeleteKeepsLinkTarget(t *testing.T) {
	s, h := newStore(t, "prod", "stage")
	target := h.Write(t, "elsewhere/stage.yaml", testutil.KubeConfig("https://api.stage.example.com:6443"))
	if err := os.Remove(s.Paths.KubeConfig("stage")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, s.Paths.KubeConfig("stage")); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("stage"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Error("link target deleted")
	}
	if _, err := os.Lstat(s.Paths.KubeConfig("stage")); err == nil {
		t.Error("link kept")
	}
	if got := names(t, s); got != "prod" {
		t.Errorf("names %s", got)
	}
	if err := s.Delete("stage"); err == nil {
		t.Error("second delete succeeded")
	}
}

func TestRelinkAndDetails(t *testing.T) {
	s, h := newStore(t, "prod")
	if s.Relink("prod", "/x") == nil {
		t.Error("relink of a regular file accepted")
	}
	p := s.Paths.KubeConfig("prod")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(h.Dir, "gone.yaml"), p); err != nil {
		t.Fatal(err)
	}
	d, err := s.Details("prod")
	if err != nil || !d.Dangling || d.InfoErr == nil || d.Order != 1 || d.Of != 1 || d.Color != config.DefaultColor {
		t.Fatalf("details %+v %v", d, err)
	}
	target := h.Write(t, "new.yaml", testutil.KubeConfig("https://api.prod.example.com:6443"))
	if err := s.Relink("prod", target); err != nil {
		t.Fatal(err)
	}
	d, _ = s.Details("prod")
	if d.Dangling || d.LinkTarget != target || d.Info.Server != "https://api.prod.example.com:6443" {
		t.Errorf("after relink %+v", d)
	}
}

func TestCreateAndAdd(t *testing.T) {
	s, _ := newStore(t, "prod")
	if err := s.Add(config.Cluster{Name: "lab", Type: config.TypeKubernetes}); err == nil {
		t.Error("add without a file accepted")
	}
	if err := s.CreateFile("lab", []byte(Template)); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateFile("lab", []byte(Template)); err == nil {
		t.Error("CreateFile replaced a file")
	}
	if fi, _ := os.Stat(s.Paths.KubeConfig("lab")); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	if err := s.Add(config.Cluster{Name: "lab", Type: config.TypeKubernetes, Color: "cyan"}); err != nil {
		t.Fatal(err)
	}
	if got := names(t, s); got != "prod,lab" {
		t.Errorf("names %s", got)
	}
	if err := s.CheckNewName("lab"); err == nil {
		t.Error("existing name accepted")
	}
}

// Import works on the list as it is on disk and adds only what was asked for.
func TestImportNames(t *testing.T) {
	h := testutil.NewHome(t)
	for _, n := range []string{"a", "b", "c"} {
		h.Write(t, ".kube/config."+n, testutil.KubeConfig("https://"+n+".example.com"))
	}
	p, err := paths.FromEnv(h.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	s := Store{Paths: p}
	if err := s.Add(config.Cluster{Name: "a", Type: config.TypeKubernetes, Color: "red"}); err != nil {
		t.Fatal(err)
	}
	res, err := s.Import([]string{"a", "b"})
	if err != nil || len(res.Added) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	cfg, _ := s.Load()
	if a, _ := cfg.Find("a"); len(cfg.Clusters) != 2 || a.Color != "red" {
		t.Errorf("%+v", cfg.Clusters)
	}
	if res, err := s.Import(nil); err != nil || len(res.Added) != 1 || res.Added[0].Name != "c" {
		t.Errorf("all: %+v %v", res, err)
	}
	before := h.Read(t, ".config/kubewarp/config.yaml") + "# note\n"
	h.Write(t, ".config/kubewarp/config.yaml", before)
	if _, err := s.Import(nil); err != nil || h.Read(t, ".config/kubewarp/config.yaml") != before {
		t.Errorf("nothing to import, but written: %v", err)
	}
}

// Several kubewarp processes change the list at once: no change is lost. Every Store
// opens the lock file itself, as separate processes do.
func TestParallelChanges(t *testing.T) {
	h := testutil.NewHome(t)
	p, err := paths.FromEnv(h.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	const n = 12
	for i := range n {
		h.Write(t, fmt.Sprintf(".kube/config.c%d", i), testutil.KubeConfig("https://a.example.com"))
	}
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			name, s := fmt.Sprintf("c%d", i), Store{Paths: p}
			if _, err := s.Import([]string{name}); err != nil {
				t.Error(err)
			}
			if err := s.SetColor(name, "red"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	cfg, err := Store{Paths: p}.Load()
	if err != nil || len(cfg.Clusters) != n {
		t.Fatalf("%d clusters, want %d: %v", len(cfg.Clusters), n, err)
	}
	for _, c := range cfg.Clusters {
		if c.Color != "red" {
			t.Errorf("%s: colour lost", c.Name)
		}
	}
}

// A deleted cluster of a shared list is noted, or the next sync would add it again.
func TestDeleteNotesTeamCluster(t *testing.T) {
	s, _ := newStore(t, "prod", "dev")
	if err := s.Update(func(cfg *config.Config) error {
		cfg.Sources = []config.Source{{ID: "team-222222", From: "/x"}}
		cfg.Clusters[0].ID, cfg.Clusters[0].Source = "prod-222222", "team-222222"
		cfg.Clusters[1].ID = "dev-222222" // the user's own
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"prod", "dev"} {
		if err := s.Delete(n); err != nil {
			t.Fatal(err)
		}
	}
	cfg, _ := s.Load()
	if got := cfg.Sources[0].Deleted; len(got) != 1 || got[0] != (config.Deleted{ID: "prod-222222", Name: "prod"}) {
		t.Errorf("deleted: %+v", got)
	}
}

// Names that differ only in case can be one file; an existing cluster is never taken over.
// A hard link stands for such a file system.
func TestNamesOfOneFile(t *testing.T) {
	s, h := newStore(t, "prod")
	one, two := s.Paths.KubeConfig("prod"), s.Paths.KubeConfig("Prod")
	before := h.Read(t, ".kube/config.prod")
	if err := os.Link(one, two); err != nil && !errors.Is(err, fs.ErrExist) {
		t.Fatal(err)
	}
	for what, err := range map[string]error{
		"new name": s.CheckNewName("Prod"), "rename": s.Rename("prod", "Prod"), "clone": s.Clone("prod", "Prod", true),
		"add": s.Add(config.Cluster{Name: "Prod", Type: "kubernetes"}), "server": s.AddServer(config.Cluster{Name: "Prod", Type: "kubernetes"}, "https://x.example.com"),
	} {
		if err == nil {
			t.Errorf("%s: no error", what)
		}
	}
	res, err := s.Import(nil)
	if err != nil || len(res.Added)+len(res.Missing)+len(res.Skipped) != 0 {
		t.Errorf("import: %+v %v", res, err)
	}
	if names(t, s) != "prod" || h.Read(t, ".kube/config.prod") != before {
		t.Errorf("%s\n%s", names(t, s), h.Read(t, ".kube/config.prod"))
	}
	// Without its file nobody can tell.
	_ = os.Remove(one)
	_ = os.Remove(two)
	if err := s.CheckNewName("PROD"); err == nil {
		t.Error("PROD is accepted beside prod without a file")
	}
}

// oc writes the token to the path it started with: while a login runs, the file must
// neither move nor go away.
func TestRunningLoginBlocks(t *testing.T) {
	s, _ := newStore(t, "prod", "stage")
	for name, change := range map[string]func() error{
		"rename":    func() error { return s.Rename("prod", "live") },
		"rename to": func() error { return s.Rename("stage", "prod2") },
		"delete":    func() error { return s.Delete("prod") },
	} {
		login := "prod"
		if name == "rename to" { // a login that waits for a cluster of the new name
			login = "prod2"
		}
		unlock, err := flock.Lock(context.Background(), s.Paths.LockFile("login", login))
		if err != nil {
			t.Fatal(err)
		}
		began := time.Now()
		err = change()
		if err == nil || !strings.Contains(err.Error(), "a login of "+login+" is running") || time.Since(began) > 3*time.Second {
			t.Errorf("%s: %v after %s", name, err, time.Since(began))
		}
		unlock()
		if got := names(t, s); got != "prod,stage" || !exists(s.Paths.KubeConfig("prod")) || !exists(s.Paths.KubeConfig("stage")) {
			t.Fatalf("%s changed something: %s", name, got)
		}
	}
	// Afterwards both work, and a login of another cluster does not matter.
	unlock, err := flock.Lock(context.Background(), s.Paths.LockFile("login", "stage"))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err := errors.Join(s.Rename("prod", "live"), s.Delete("live")); err != nil || names(t, s) != "stage" {
		t.Errorf("%v, names %s", err, names(t, s))
	}
}

// A symlink such as ~/.kube/config would lead nowhere: as in a sync, the cluster stays.
func TestLinkedKubeconfigStays(t *testing.T) {
	for _, link := range []string{"config", "config.other"} {
		s, _ := newStore(t, "prod", "stage")
		path := filepath.Join(s.Paths.KubeDir, link)
		// Over a second link, with a relative target.
		if err := errors.Join(os.Symlink("config.prod", filepath.Join(s.Paths.KubeDir, "between")), os.Symlink("between", path)); err != nil {
			t.Fatal(err)
		}
		for name, err := range map[string]error{"rename": s.Rename("prod", "live"), "delete": s.Delete("prod")} {
			if err == nil || !strings.Contains(err.Error(), path+" is a symlink to") {
				t.Errorf("%s with %s: %v", name, link, err)
			}
		}
		if _, err := os.Stat(path); err != nil || names(t, s) != "prod,stage" {
			t.Fatalf("%s: %v, names %s", link, err, names(t, s))
		}
		if err := s.Rename("stage", "test"); err != nil {
			t.Errorf("a cluster without a link: %v", err)
		}
		if err := errors.Join(os.Remove(path), s.Rename("prod", "live"), s.Delete("live")); err != nil {
			t.Errorf("without the link: %v", err)
		}
	}
}
