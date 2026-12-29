// SPDX-License-Identifier: GPL-3.0-or-later

package importer

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/testutil"
)

func TestImport(t *testing.T) {
	h := testutil.NewHome(t)
	h.Write(t, ".kube/config.prod", testutil.KubeConfig("https://api.prod.example.com:6443"))
	h.Write(t, ".kube/config.dev", testutil.KubeConfig("https://api.dev.example.com:6443"))
	h.Write(t, ".kube/config.local", testutil.KubeConfig("https://127.0.0.1:40000"))
	h.Write(t, ".kube/config.stage", testutil.KubeConfig("https://k8s.stage.example.com"))
	h.Write(t, ".kube/.config_meta", "stage:openshift\nlocal:k8s\n")
	h.Write(t, ".kube/.config_colors", "prod:red\ndev:pink\n")
	h.Write(t, ".kube/.config_order", "prod\ngone\nstage\n")

	cfg := config.New()
	cfg.Clusters = []config.Cluster{{Name: "old", Type: config.TypeKubernetes}}
	res, err := Import(cfg, filepath.Join(h.Dir, ".kube"), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []config.Cluster{
		{Name: "old", Type: config.TypeKubernetes},
		{Name: "prod", Type: config.TypeOpenShift, Color: "red"},
		{Name: "stage", Type: config.TypeOpenShift, Color: "blue"},
		{Name: "dev", Type: config.TypeOpenShift, Color: "blue"},
		{Name: "local", Type: config.TypeKubernetes, Color: "blue"},
	}
	if len(cfg.Clusters) != len(want) {
		t.Fatalf("clusters = %+v", cfg.Clusters)
	}
	for i := range want {
		if !reflect.DeepEqual(cfg.Clusters[i], want[i]) {
			t.Errorf("[%d] = %+v, want %+v", i, cfg.Clusters[i], want[i])
		}
	}
	if len(res.Added) != 4 || len(res.Missing) != 1 || res.Missing[0] != "old" {
		t.Errorf("result = %+v", res)
	}
	if err := cfg.Validate(); err != nil {
		t.Error(err)
	}

	// A second run adds nothing.
	res, err = Import(cfg, filepath.Join(h.Dir, ".kube"), nil)
	if err != nil || len(res.Added) != 0 {
		t.Errorf("second import: %+v %v", res, err)
	}
}

// Files that are no clusters are left out, with the reason.
func TestImportSkips(t *testing.T) {
	h := testutil.NewHome(t)
	ok := testutil.KubeConfig("https://k8s.example.com")
	for name, data := range map[string]string{
		"prod": ok, "old-dc": ok, "bak": ok, "prod.old": ok, "lock": "", "prod.lock": "", "-x": ok, "prod~": ok, "list": ok, "junk": "no kubeconfig",
	} {
		h.Write(t, ".kube/config."+name, data)
	}
	cfg := config.New()
	cfg.Clusters = []config.Cluster{{Name: "prod.old", Type: config.TypeKubernetes}} // listed: stays
	res, err := Import(cfg, filepath.Join(h.Dir, ".kube"), []string{"list"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Added) != 2 || res.Added[0].Name != "old-dc" || res.Added[1].Name != "prod" || len(cfg.Clusters) != 3 || len(res.Missing) != 0 {
		t.Errorf("added %+v, missing %v", res.Added, res.Missing)
	}
	want := map[string]string{"bak": "backup", "lock": "lock file", "prod.lock": "lock file", "-x": "option", "prod~": "invalid name", "list": "reserved", "junk": ""}
	for _, f := range res.Skipped {
		w, ok := want[f.Name]
		if !ok || f.Reason() == "" || !strings.Contains(f.Reason(), w) {
			t.Errorf("%s: %q, want %q", f.Name, f.Reason(), w)
		}
		delete(want, f.Name)
	}
	if len(want) != 0 {
		t.Errorf("not reported: %v", want)
	}
}
