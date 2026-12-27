package selfupdate

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/testutil"
)

func TestLatestAndBinary(t *testing.T) {
	dir := testutil.Release(t, "1.2.3", "new binary")
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/releases/tag/v1.2.3", http.StatusFound)
	})
	mux.HandleFunc("/releases/tag/v1.2.3", func(http.ResponseWriter, *http.Request) {})
	mux.Handle("/releases/download/v1.2.3/", http.StripPrefix("/releases/download/v1.2.3/", http.FileServer(http.Dir(dir))))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	for name, s := range map[string]Source{
		"github":    {Client: srv.Client(), Repo: srv.URL},
		"directory": {Base: dir},
	} {
		r, err := s.Latest(t.Context(), "linux", "amd64")
		if err != nil || r.Version != "1.2.3" {
			t.Fatalf("%s: %+v %v", name, r, err)
		}
		if bin, err := s.Binary(t.Context(), r); err != nil || string(bin) != "new binary" {
			t.Errorf("%s: %q %v", name, bin, err)
		}
		r.sum = strings.Repeat("0", 64)
		if _, err := s.Binary(t.Context(), r); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
			t.Errorf("%s: bad checksum: %v", name, err)
		}
		if _, err := s.Latest(t.Context(), "plan9", "amd64"); err == nil {
			t.Errorf("%s: unknown platform accepted", name)
		}
	}
	none := httptest.NewServer(http.NotFoundHandler())
	defer none.Close()
	if _, err := (Source{Client: none.Client(), Repo: none.URL}).Latest(t.Context(), "linux", "amd64"); err == nil {
		t.Error("no release: no error")
	}
}

func TestNewer(t *testing.T) {
	for _, tc := range []struct {
		a, b      string
		newer, ok bool
	}{
		{"0.10.0", "0.9.0", true, true},
		{"v1.0.0", "0.9.9", true, true},
		{"0.2.0", "0.2.0", false, true},
		{"0.2.0", "0.2.1", false, true},
		{"1.0.0", "1.0.0-rc1", true, true},
		{"1.0.0-rc1", "1.0.0", false, true},
		{"1.0.0", "dev", false, false},
		{"1.0", "0.1.0", false, false},
	} {
		if n, ok := Newer(tc.a, tc.b); n != tc.newer || ok != tc.ok {
			t.Errorf("Newer(%s, %s) = %v, %v", tc.a, tc.b, n, ok)
		}
	}
}
