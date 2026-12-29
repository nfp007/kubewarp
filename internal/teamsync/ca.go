// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/profile"
	"github.com/nfp007/kubewarp/internal/tlscert"
)

// certSet is a list of certificates without duplicates.
type certSet []*x509.Certificate

// certsOf returns the certificates in PEM data; what cannot be read is left out.
func certsOf(pemData []byte) certSet {
	certs, err := tlscert.Parse(pemData)
	if err != nil {
		return nil
	}
	return certSet(nil).with(certs)
}

func (s certSet) has(c *x509.Certificate) bool { return slices.ContainsFunc(s, c.Equal) }

func (s certSet) hasAll(o certSet) bool {
	return !slices.ContainsFunc(o, func(c *x509.Certificate) bool { return !s.has(c) })
}

func (s certSet) hasAny(o certSet) bool { return slices.ContainsFunc(o, s.has) }

func (s certSet) with(o certSet) certSet {
	out := slices.Clone(s)
	for _, c := range o {
		if !out.has(c) {
			out = append(out, c)
		}
	}
	return out
}

func (s certSet) without(o certSet) certSet {
	return slices.DeleteFunc(slices.Clone(s), o.has)
}

// only returns those with one of the fingerprints.
func (s certSet) only(fingerprints []string) certSet {
	return slices.DeleteFunc(slices.Clone(s), func(c *x509.Certificate) bool {
		return !slices.Contains(fingerprints, tlscert.Fingerprint(c))
	})
}

func (s certSet) pem() []byte {
	var out []byte
	for _, c := range s {
		out = append(out, tlscert.PEM(c)...)
	}
	return out
}

// SharedCA returns the CA certificates (PEM) of a kubeconfig that others can use too:
// without those that only this user decided to trust.
func SharedCA(info kubeconfig.Info, trusted []string) (string, error) {
	data := info.CAData
	switch {
	case info.CAInvalid:
		return "", errors.New("certificate-authority-data is not valid base64")
	case len(data) == 0 && info.CAFile != "":
		st, err := os.Stat(info.CAFile)
		if err != nil {
			return "", err
		}
		if !st.Mode().IsRegular() || st.Size() > 1<<20 {
			return "", fmt.Errorf("%s is not a certificate file", info.CAFile)
		}
		if data, err = os.ReadFile(info.CAFile); err != nil {
			return "", err
		}
	case len(data) == 0:
		return "", nil
	}
	certs, err := tlscert.Parse(data)
	if err != nil {
		return "", err
	}
	all := certSet(nil).with(certs)
	out := all.without(all.only(trusted)).pem()
	if len(out) > profile.MaxCA {
		return "", fmt.Errorf("%d certificates are too many for the list", len(all))
	}
	return string(out), nil
}
