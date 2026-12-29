// SPDX-License-Identifier: GPL-3.0-or-later

package tlscert

import (
	"context"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchVerify(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	chain, err := Fetch(context.Background(), srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if !chain[0].Equal(srv.Certificate()) {
		t.Fatal("fetched chain does not start with the server certificate")
	}
	host := Host(srv.URL, "")
	if err := Verify(chain, host, x509.NewCertPool()); !UnknownAuthority(err) {
		t.Errorf("empty roots: %v, want unknown authority", err)
	}
	pool, err := Pool(PEM(chain[0]))
	if err != nil {
		t.Fatal(err)
	}
	// The leaf itself in the roots is trusted, like oc and kubectl do.
	if err := Verify(chain, host, pool); err != nil {
		t.Errorf("leaf in roots: %v", err)
	}
	// A wrong host name is not an unknown-authority failure.
	if err := Verify(chain, "other.example.org", pool); err == nil || UnknownAuthority(err) {
		t.Errorf("wrong host: %v", err)
	}
	if fp := Fingerprint(chain[0]); len(fp) != 64 || strings.ToLower(fp) != fp {
		t.Errorf("fingerprint %q", fp)
	}
	if got := Pretty("0aff1b"); got != "0A:FF:1B" {
		t.Errorf("Pretty: %q", got)
	}
	if _, err := Fetch(context.Background(), "http://x.example", ""); err == nil {
		t.Error("http URL accepted")
	}
}
