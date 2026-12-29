// SPDX-License-Identifier: GPL-3.0-or-later

package selfupdate

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/testutil"
)

func TestLatestAndBinary(t *testing.T) {
	dir := testutil.Release(t, "1.2.3", "new binary")
	old := PublicKey
	t.Cleanup(func() { PublicKey = old })
	PublicKey = testutil.Sign(t, dir)
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/releases/tag/v1.2.3", http.StatusFound)
	})
	mux.HandleFunc("/releases/tag/v1.2.3", func(http.ResponseWriter, *http.Request) {})
	mux.Handle("/releases/download/v1.2.3/", http.StripPrefix("/releases/download/v1.2.3/", http.FileServer(http.Dir(dir))))
	srv := httptest.NewTLSServer(mux)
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
	none := httptest.NewTLSServer(http.NotFoundHandler())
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
		{"1.0.0-rc10", "1.0.0-rc9", true, true},
		{"1.0.0-rc9", "1.0.0-rc10", false, true},
		{"1.0.0-rc.10", "1.0.0-rc.9", true, true},
		{"1.0.0-rc2", "1.0.0-beta10", true, true},
		{"1.0.0-rc1", "1.0.0-rc", true, true},
		{"1.0.0-rc2", "1.0.0-rc2", false, true},
		{"1.0.0", "dev", false, false},
		{"1.0", "0.1.0", false, false},
	} {
		if n, ok := Newer(tc.a, tc.b); n != tc.newer || ok != tc.ok {
			t.Errorf("Newer(%s, %s) = %v, %v", tc.a, tc.b, n, ok)
		}
	}
}

// A local directory can be given relative to the current one, as in install.sh.
func TestRelativeDirectory(t *testing.T) {
	dir := testutil.Release(t, "1.2.3", "new binary")
	t.Chdir(filepath.Dir(dir))
	for _, base := range []string{filepath.Base(dir), "./" + filepath.Base(dir) + "/"} {
		s := Source{Base: base}
		rel, err := s.Latest(t.Context(), "linux", "amd64")
		if err != nil {
			t.Errorf("%s: %v", base, err)
			continue
		}
		if bin, err := s.Binary(t.Context(), rel); err != nil || string(bin) != "new binary" {
			t.Errorf("%s: %q %v", base, bin, err)
		}
	}
	for _, base := range []string{"http://example.com/x", "file://" + dir} {
		if _, err := (Source{Client: http.DefaultClient, Base: base}).Latest(t.Context(), "linux", "amd64"); err == nil || !strings.Contains(err.Error(), "only https") {
			t.Errorf("%s: %v", base, err)
		}
	}
}

func TestSignatureRequired(t *testing.T) {
	old := PublicKey
	t.Cleanup(func() { PublicKey = old })
	serve := func(dir, tag string) Source {
		mux := http.NewServeMux()
		mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/releases/tag/"+tag, http.StatusFound)
		})
		mux.HandleFunc("/releases/tag/", func(http.ResponseWriter, *http.Request) {})
		mux.Handle("/releases/download/"+tag+"/", http.StripPrefix("/releases/download/"+tag+"/", http.FileServer(http.Dir(dir))))
		srv := httptest.NewTLSServer(mux)
		t.Cleanup(srv.Close)
		return Source{Client: srv.Client(), Repo: srv.URL}
	}
	refused := func(what, want string, s Source) {
		t.Helper()
		if _, err := s.Latest(t.Context(), "linux", "amd64"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", what, err)
		}
	}
	dir := testutil.Release(t, "1.2.3", "x")
	refused("unsigned", "no readable signature", serve(dir, "v1.2.3"))
	refused("unsigned mirror", "no readable signature", Source{Client: serve(dir, "v1.2.3").Client, Base: serve(dir, "v1.2.3").Repo + "/releases/download/v1.2.3"})
	key := testutil.Sign(t, dir)
	refused("another key", "release key", serve(dir, "v1.2.3"))
	PublicKey = key
	if _, err := serve(dir, "v1.2.3").Latest(t.Context(), "linux", "amd64"); err != nil {
		t.Errorf("signed: %v", err)
	}
	refused("files of an older version", "files of version 1.2.3", serve(dir, "v1.3.0"))
	sums := filepath.Join(dir, "checksums.txt")
	data, err := os.ReadFile(sums)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sums, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	refused("changed", "not from kubewarp's release key", serve(dir, "v1.2.3"))

	// http is refused, as an address and as the target of a redirect.
	plain := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer plain.Close()
	refused("http", "only https", Source{Client: plain.Client(), Base: plain.URL})
	to := httptest.NewTLSServer(http.RedirectHandler(plain.URL, http.StatusFound))
	defer to.Close()
	refused("redirect to http", "without https", Source{Client: to.Client(), Base: to.URL})
}
