// SPDX-License-Identifier: GPL-3.0-or-later

package check

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/flock"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/tlscert"
)

// What the user can do about the server certificates of a cluster.
const (
	ActionTrust    = "trust"    // add the presented certificates to the kubeconfig
	ActionInsecure = "insecure" // switch certificate checks off (insecure-skip-tls-verify)
	ActionRemove   = "remove"   // the system trusts the servers: drop the accepted certificates
	ActionSecure   = "secure"   // the system trusts the servers: switch certificate checks on again
)

// Peer is one server a client of the cluster talks to: the API server and, on
// OpenShift, the OAuth server that `oc login` gets its token from. Both are checked
// against the kubeconfig's CA list.
type Peer struct {
	Role        string // "API server", "OAuth server"
	URL         string
	Chain       []*x509.Certificate // as presented, leaf first
	Fingerprint string              // SHA-256 of Chain[0]
	OK          bool                // the kubeconfig accepts it as it is
	pin         bool                // trusting adds its certificate
	Problem     string              // unreadable, or failing for a reason trusting does not fix
}

// Cert is what kubewarp found out about the server certificates of a cluster.
type Cert struct {
	Peers   []Peer
	Notes   []string // e.g. the OAuth server could not be found
	Actions []string // possible actions, in the order to offer them
	// Problem says why nothing can be done (no Actions).
	Problem string
	// Replaced: fingerprints the user accepted before; a server now presents another
	// certificate, which is not trusted.
	Replaced []string
	// unchecked: the kubeconfig's CA list cannot be read, so the peers' OK says nothing.
	unchecked bool
	// ID identifies the certificates shown; an action is carried out only for the same.
	ID string
}

// Certificate reads the certificates the servers of cl present and finds out what the
// user can do about them. It sends nothing but TLS handshakes and, on OpenShift, one
// request without credentials for the OAuth server's address.
func (c *Checker) Certificate(ctx context.Context, cl config.Cluster) Cert {
	file := c.Paths.KubeConfig(cl.Name)
	info, err := kubeconfig.Read(file)
	if err != nil {
		return Cert{Problem: "kubeconfig unreadable: " + firstLine(err.Error())}
	}
	if info.ProxyURL != "" {
		return Cert{Problem: "the kubeconfig connects through a proxy (proxy-url); kubewarp cannot read the certificates"}
	}
	if info.CAInvalid {
		return Cert{Problem: "certificate-authority-data in the kubeconfig is not valid base64"}
	}
	var out Cert
	api := c.peer(ctx, "API server", info.Server, info.TLSServerName)
	out.Peers = append(out.Peers, api)
	if cl.Type == config.TypeOpenShift && len(api.Chain) > 0 {
		issuer, err := tlscert.OAuthIssuer(ctx, info.Server, info.TLSServerName, api.Chain[0])
		switch {
		case err != nil:
			out.Notes = append(out.Notes, "OAuth server not found ("+firstLine(err.Error())+"); oc login may still fail")
		case kubeconfig.SameHost(issuer, info.Server):
		default:
			out.Peers = append(out.Peers, c.peer(ctx, "OAuth server", issuer, ""))
		}
	}

	// own: certificates in the kubeconfig that kubewarp did not add.
	var own []*x509.Certificate
	if len(info.CAData) > 0 {
		certs, err := tlscert.Parse(info.CAData)
		if err != nil {
			out.Problem, out.unchecked = "certificate-authority-data unreadable: "+err.Error(), true
			return out
		}
		for _, crt := range certs {
			if !slices.Contains(cl.Trusted, tlscert.Fingerprint(crt)) {
				own = append(own, crt)
			}
		}
	}
	current, base, err := c.rootPools(info, own)
	if err != nil {
		out.Problem, out.unchecked = err.Error(), true
		return out
	}

	baseTrustsAll := true
	for i := range out.Peers {
		p := &out.Peers[i]
		if len(p.Chain) == 0 {
			baseTrustsAll = false
			continue
		}
		host := tlscert.Host(p.URL, "")
		if p.Role == "API server" {
			host = tlscert.Host(info.Server, info.TLSServerName)
		}
		p.OK = info.Insecure || tlscert.Verify(p.Chain, host, current) == nil
		// After trusting, the CA list is own + the pinned certificates; without own
		// ones, the system's CAs no longer apply, so every server needs its pin.
		baseErr := tlscert.Verify(p.Chain, host, base)
		if baseErr != nil {
			baseTrustsAll = false
		}
		switch {
		case baseErr == nil && len(own) > 0:
		case baseErr == nil || tlscert.UnknownAuthority(baseErr):
			p.pin = true
		default:
			p.Problem = firstLine(baseErr.Error())
		}
	}

	allOK := true
	var problems []string
	for _, p := range out.Peers {
		allOK = allOK && p.OK
		if p.Problem != "" {
			problems = append(problems, p.Role+": "+p.Problem)
		}
	}
	if !info.Insecure {
		out.Replaced = replaced(cl.Trusted, out.Peers)
	}
	insecureOK := info.CAFile == "" && len(own) == 0
	switch {
	case info.Insecure:
		// Whoever switched the checks off (kubewarp, oc's prompt, an edit): switching
		// them on again is offered only when that cannot break the connection.
		if baseTrustsAll {
			out.Actions = []string{ActionSecure}
		} else {
			out.Problem = "certificate checks are off (insecure-skip-tls-verify)"
		}
	case len(cl.Trusted) > 0 && baseTrustsAll:
		out.Actions = []string{ActionRemove}
	case allOK:
		out.Problem = "the kubeconfig trusts these certificates; the check failed for another reason"
	default:
		if len(problems) == 0 && info.CAFile == "" {
			out.Actions = append(out.Actions, ActionTrust)
		}
		if insecureOK {
			out.Actions = append(out.Actions, ActionInsecure)
		}
		switch {
		case len(problems) > 0:
			out.Problem = strings.Join(problems, "; ")
		case info.CAFile != "":
			out.Problem = fmt.Sprintf("the kubeconfig takes its CA from %s; add the certificates there", info.CAFile)
		}
	}
	h := sha256.New()
	for _, p := range out.Peers {
		h.Write([]byte(p.URL + "\x00" + p.Fingerprint + "\x00"))
	}
	out.ID = hex.EncodeToString(h.Sum(nil))
	return out
}

// untrustedPeer returns a server of an OpenShift cluster whose certificate the kubeconfig
// does not accept (read before a browser login).
func (c *Checker) untrustedPeer(ctx context.Context, cl config.Cluster) (Peer, bool) {
	if cl.Type != config.TypeOpenShift {
		return Peer{}, false
	}
	cert := c.Certificate(ctx, cl)
	if cert.unchecked {
		return Peer{}, false // oc says what is wrong with the CA list
	}
	for _, p := range cert.Peers {
		if len(p.Chain) > 0 && !p.OK {
			return p, true
		}
	}
	return Peer{}, false
}

func (c *Checker) peer(ctx context.Context, role, serverURL, serverName string) Peer {
	p := Peer{Role: role, URL: serverURL}
	chain, err := tlscert.Fetch(ctx, serverURL, serverName)
	if err != nil {
		p.Problem = "cannot read the certificate: " + firstLine(err.Error())
		return p
	}
	p.Chain, p.Fingerprint = chain, tlscert.Fingerprint(chain[0])
	return p
}

// rootPools returns the CA pools a client uses now (current) and would use without the
// certificates kubewarp added (base). nil means the system's CAs.
func (c *Checker) rootPools(info kubeconfig.Info, own []*x509.Certificate) (current, base *x509.CertPool, err error) {
	current, base = c.SystemRoots, c.SystemRoots
	switch {
	case len(info.CAData) > 0:
		if current, err = tlscert.Pool(info.CAData); err != nil {
			return nil, nil, fmt.Errorf("certificate-authority-data unreadable: %w", err)
		}
		if len(own) > 0 {
			base = x509.NewCertPool()
			for _, crt := range own {
				base.AddCert(crt)
			}
		}
	case info.CAFile != "":
		data, err := os.ReadFile(info.CAFile)
		if err == nil {
			current, err = tlscert.Pool(data)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("CA file %s unreadable: %w", info.CAFile, err)
		}
		base = current
	}
	return current, base, nil
}

// lock takes the login lock of name: oc login rewrites the same kubeconfig.
func (c *Checker) lock(ctx context.Context, name string) (func(), error) {
	unlock, err := flock.Lock(ctx, c.lockFile("login", name))
	if err != nil {
		return nil, fmt.Errorf("%s: a login is running: %w", name, err)
	}
	return unlock, nil
}

// Trust adds the presented certificates to the kubeconfig of cl, replacing those the
// user accepted before (cl.Trusted). It returns the fingerprints now accepted; the
// caller records them in the config.
func (c *Checker) Trust(ctx context.Context, cl config.Cluster, cert Cert) ([]string, error) {
	if !slices.Contains(cert.Actions, ActionTrust) {
		return nil, fmt.Errorf("%s: the certificates cannot be accepted: %s", cl.Name, cert.Problem)
	}
	unlock, err := c.lock(ctx, cl.Name)
	if err != nil {
		return nil, err
	}
	defer unlock()
	file := c.Paths.KubeConfig(cl.Name)
	if err := removePins(file, cl.Trusted); err != nil {
		return nil, err
	}
	var fps []string
	for _, p := range cert.Peers {
		if !p.pin || slices.Contains(fps, p.Fingerprint) {
			continue
		}
		if err := kubeconfig.AddCA(file, tlscert.PEM(p.Chain[0])); err != nil {
			return nil, err
		}
		fps = append(fps, p.Fingerprint)
	}
	return fps, nil
}

// Untrust removes the certificates the user accepted (cl.Trusted) from the kubeconfig of
// cl. Other certificates there stay.
func (c *Checker) Untrust(ctx context.Context, cl config.Cluster) error {
	if len(cl.Trusted) == 0 {
		return nil
	}
	unlock, err := c.lock(ctx, cl.Name)
	if err != nil {
		return err
	}
	defer unlock()
	return removePins(c.Paths.KubeConfig(cl.Name), cl.Trusted)
}

// Insecure switches certificate checks off for cl. The certificates the user accepted
// go with certificate-authority-data; the caller clears cl.Trusted.
func (c *Checker) Insecure(ctx context.Context, cl config.Cluster, cert Cert) error {
	if !slices.Contains(cert.Actions, ActionInsecure) {
		return fmt.Errorf("%s: certificate checks cannot be switched off here: %s", cl.Name, cert.Problem)
	}
	unlock, err := c.lock(ctx, cl.Name)
	if err != nil {
		return err
	}
	defer unlock()
	return kubeconfig.SetInsecure(c.Paths.KubeConfig(cl.Name), true)
}

// Secure switches certificate checks on again for cl.
func (c *Checker) Secure(ctx context.Context, cl config.Cluster) error {
	unlock, err := c.lock(ctx, cl.Name)
	if err != nil {
		return err
	}
	defer unlock()
	return kubeconfig.SetInsecure(c.Paths.KubeConfig(cl.Name), false)
}

func removePins(file string, fps []string) error {
	for _, fp := range fps {
		if _, err := kubeconfig.RemoveCA(file, fp); err != nil {
			return err
		}
	}
	return nil
}

// Describe returns the lines that show the certificates to the user: five per server. The
// names in a certificate are chosen by whoever made it, so they come last and filtered.
func (c Cert) Describe() []string {
	var out []string
	pretty := func(label, fingerprint string) []string { // 95 characters: two lines of 16 bytes
		fp := tlscert.Pretty(fingerprint)
		return []string{"  " + label + "  " + fp[:min(len(fp), 47)], "          " + fp[min(len(fp), 48):]}
	}
	if len(c.Replaced) > 0 {
		out = append(out,
			"This is not the certificate you accepted. It may have been renewed, or",
			"someone may be intercepting the connection. Ask the cluster's administrator.")
		for _, fp := range c.Replaced {
			out = append(out, pretty("before", fp)...)
		}
	}
	installer := false
	for _, p := range c.Peers {
		if len(p.Chain) == 0 {
			out = append(out, p.Role+" · "+p.Problem, "  "+clean.Short(p.URL, 200))
			continue
		}
		state := "not trusted"
		switch {
		case p.OK:
			state = "trusted"
		case p.Problem != "":
			state = p.Problem
		}
		leaf := p.Chain[0]
		installer = installer || (!p.OK && installerSigner(leaf.Issuer.CommonName))
		out = append(out, p.Role+" · "+state+" · until "+leaf.NotAfter.Format("2006-01-02"), "  "+clean.Short(p.URL, 200))
		out = append(out, pretty("sha256", p.Fingerprint)...)
		out = append(out, "  issuer  "+clean.Short(leaf.Issuer.String(), 100))
	}
	if installer && len(c.Replaced) == 0 {
		out = append(out, "The issuer is named like that of a new OpenShift cluster, but anyone can use",
			"that name: compare the sha256.")
	}
	return append(out, c.Notes...)
}

// installerSigner reports whether cn is a signer name OpenShift uses for itself while it
// is set up (kube-apiserver-lb-signer, …, ingress-operator@<time>).
func installerSigner(cn string) bool {
	return strings.HasPrefix(cn, "kube-apiserver-") && strings.HasSuffix(cn, "-signer") ||
		strings.HasPrefix(cn, "ingress-operator@")
}

// replaced returns the accepted certificates that no server presents any more, if one
// presents a certificate that is not trusted instead. A server that is new (such as an
// OAuth server found only now) replaces nothing.
func replaced(trusted []string, peers []Peer) []string {
	gone, unknown := slices.Clone(trusted), false
	for _, p := range peers {
		gone = slices.DeleteFunc(gone, func(fp string) bool { return fp == p.Fingerprint })
		unknown = unknown || (len(p.Chain) > 0 && !p.OK)
	}
	if !unknown {
		return nil
	}
	return gone
}
