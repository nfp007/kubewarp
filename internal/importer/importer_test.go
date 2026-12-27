package importer

import (
	"path/filepath"
	"reflect"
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
	res, err := Import(cfg, filepath.Join(h.Dir, ".kube"))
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
	res, err = Import(cfg, filepath.Join(h.Dir, ".kube"))
	if err != nil || len(res.Added) != 0 {
		t.Errorf("second import: %+v %v", res, err)
	}
}
