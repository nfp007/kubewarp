// SPDX-License-Identifier: GPL-3.0-or-later

// Package tlscert reads the certificate chain an API server presents and checks it
// against a set of trusted certificates. Reading the chain does not verify it and sends
// nothing after the TLS handshake: no token, no client certificate, no request.
package tlscert

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Fetch returns the certificate chain the server at serverURL presents, leaf first.
// serverName overrides the host name sent in the handshake (kubeconfig tls-server-name).
func Fetch(ctx context.Context, serverURL, serverName string) ([]*x509.Certificate, error) {
	u, err := url.Parse(serverURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil, fmt.Errorf("not an https server URL: %q", serverURL)
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	if serverName == "" {
		serverName = u.Hostname()
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	d := tls.Dialer{Config: &tls.Config{
		ServerName: serverName,
		// The chain is only read here, never trusted: Verify decides, and the
		// connection is closed right after the handshake.
		InsecureSkipVerify: true, //nolint:gosec // read-only inspection, see above
		MinVersion:         tls.VersionTLS12,
	}}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	tc, ok := conn.(*tls.Conn)
	if !ok {
		return nil, errors.New("no TLS connection")
	}
	chain := tc.ConnectionState().PeerCertificates
	if len(chain) == 0 {
		return nil, errors.New("the server sent no certificate")
	}
	return chain, nil
}

// OAuthIssuer asks the API server at apiURL where its OAuth server is (OpenShift:
// /.well-known/oauth-authorization-server, no credentials needed). The connection
// trusts exactly apiCert, the certificate the API server presented. Returns the issuer
// URL.
func OAuthIssuer(ctx context.Context, apiURL, serverName string, apiCert *x509.Certificate) (string, error) {
	pool := x509.NewCertPool()
	pool.AddCert(apiCert)
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			Proxy:           nil,
			TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: serverName, MinVersion: tls.VersionTLS12},
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(apiURL, "/")+"/.well-known/oauth-authorization-server", http.NoBody)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("oauth-authorization-server: %s", resp.Status)
	}
	var doc struct {
		Issuer string `json:"issuer"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return "", fmt.Errorf("oauth-authorization-server: %w", err)
	}
	if u, err := url.Parse(doc.Issuer); err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return "", fmt.Errorf("oauth-authorization-server: no https issuer (%q)", doc.Issuer)
	}
	return doc.Issuer, nil
}

// Host is the name a chain from serverURL must be valid for.
func Host(serverURL, serverName string) string {
	if serverName != "" {
		return serverName
	}
	u, err := url.Parse(serverURL)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// Verify checks chain for host against roots; nil roots means the system's CAs. Like
// Go clients (oc, kubectl), a certificate in roots is trusted as it is, even if it is
// not a CA.
func Verify(chain []*x509.Certificate, host string, roots *x509.CertPool) error {
	if len(chain) == 0 {
		return errors.New("no certificate")
	}
	inter := x509.NewCertPool()
	for _, c := range chain[1:] {
		inter.AddCert(c)
	}
	_, err := chain[0].Verify(x509.VerifyOptions{DNSName: host, Roots: roots, Intermediates: inter})
	return err
}

// UnknownAuthority reports whether err means "no trusted certificate signed this", the
// only failure that trusting the presented certificate fixes.
func UnknownAuthority(err error) bool {
	var ua x509.UnknownAuthorityError
	return errors.As(err, &ua)
}

// Pool parses PEM data (a kubeconfig's certificate-authority-data) into a pool.
func Pool(pemData []byte) (*x509.CertPool, error) {
	certs, err := Parse(pemData)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	for _, c := range certs {
		pool.AddCert(c)
	}
	return pool, nil
}

// Parse returns the certificates in PEM data.
func Parse(pemData []byte) ([]*x509.Certificate, error) {
	var out []*x509.Certificate
	for rest := pemData; ; {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		if b.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, errors.New("no certificate in the PEM data")
	}
	return out, nil
}

// PEM encodes one certificate.
func PEM(c *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
}

// Fingerprint is the SHA-256 of the certificate, lower-case hex.
func Fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return hex.EncodeToString(sum[:])
}

// Pretty formats a fingerprint as colon-separated upper-case pairs.
func Pretty(fp string) string {
	var b strings.Builder
	for i := 0; i < len(fp); i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(strings.ToUpper(fp[i:min(i+2, len(fp))]))
	}
	return b.String()
}
