// SPDX-License-Identifier: GPL-3.0-or-later

// Package selfupdate finds, downloads and verifies kubewarp releases. It follows the same
// rules as scripts/install.sh: checksums.txt must carry the signature of the release key,
// and the archive for this OS and CPU, named there, must match its SHA-256.
package selfupdate

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/nfp007/kubewarp/internal/clean"
)

// Repo is where releases are published.
const Repo = "https://github.com/nfp007/kubewarp"

// PublicKey verifies releases. Only the release workflow has the private half, so someone
// who replaces the files of a release still cannot make kubewarp install them.
// scripts/install.sh has a copy; scripts/release-key.sh writes both. A variable for tests.
//
//go:embed release.pub
var PublicKey []byte

// ErrSignature is returned for a release that the release key has not signed.
var ErrSignature = errors.New("the signature is not from kubewarp's release key")

// maxSize bounds downloads and the unpacked binary (today about 5 and 12 MB).
const maxSize = 200 << 20

// Source is where releases come from.
type Source struct {
	Client *http.Client
	Repo   string // GitHub repository URL
	// Base, if set, holds the files of one release and is used instead of the latest
	// one: an https address or a local directory (KUBEWARP_BASE_URL, for mirrors and
	// testing). A local directory needs no signature: it is the user's own build.
	Base string
}

// Release is one release's archive for a platform.
type Release struct {
	Version string // without the leading v
	base    string
	archive string
	sum     string
}

// Latest finds the newest release and its archive for goos/goarch.
func (s Source) Latest(ctx context.Context, goos, goarch string) (Release, error) {
	base, want := strings.TrimSuffix(s.Base, "/"), ""
	switch {
	case s.Base != "" && !strings.Contains(s.Base, "://"):
		dir, err := filepath.Abs(s.Base)
		if err != nil {
			return Release{}, err
		}
		base = dir
	case base == "":
		tag, err := s.latestTag(ctx)
		if err != nil {
			return Release{}, err
		}
		base, want = s.Repo+"/releases/download/"+tag, strings.TrimPrefix(tag, "v")
	}
	sums, err := s.read(ctx, base+"/checksums.txt")
	if err != nil {
		return Release{}, err
	}
	if !filepath.IsAbs(base) {
		sig, err := s.read(ctx, base+"/checksums.txt.sig")
		if err != nil {
			return Release{}, fmt.Errorf("the release has no readable signature: %w", err)
		}
		if err := verify(sums, sig); err != nil {
			return Release{}, fmt.Errorf("%s/checksums.txt: %w", base, err)
		}
	}
	suffix := "_" + goos + "_" + goarch + ".tar.gz"
	for line := range strings.Lines(string(sums)) {
		f := strings.Fields(line)
		if len(f) != 2 || !strings.HasPrefix(f[1], "kubewarp_") || !strings.HasSuffix(f[1], suffix) || strings.Contains(f[1], "/") {
			continue
		}
		v := strings.TrimSuffix(strings.TrimPrefix(f[1], "kubewarp_"), suffix)
		if want != "" && v != want {
			return Release{}, fmt.Errorf("release %s contains the files of version %s", want, v)
		}
		return Release{Version: v, base: base, archive: f[1], sum: strings.ToLower(f[0])}, nil
	}
	return Release{}, fmt.Errorf("no kubewarp archive for %s/%s in %s/checksums.txt", goos, goarch, base)
}

// verify checks the signature of checksums.txt: ECDSA over its SHA-256, as made by
// openssl dgst -sha256 -sign.
func verify(sums, sig []byte) error {
	block, _ := pem.Decode(PublicKey)
	if block == nil {
		return errors.New("this kubewarp has no release key to check the signature with")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return err
	}
	pub, ok := key.(*ecdsa.PublicKey)
	if !ok {
		return fmt.Errorf("unexpected release key %T", key)
	}
	if sum := sha256.Sum256(sums); !ecdsa.VerifyASN1(pub, sum[:], sig) {
		return ErrSignature
	}
	return nil
}

// do sends req, over https only, also when redirected.
func (s Source) do(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" {
		return nil, fmt.Errorf("%s: only https addresses and local directories are allowed", req.URL.Redacted())
	}
	c := *s.Client
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" {
			return errors.New("redirected to an address without https")
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}
	return c.Do(req) //nolint:gosec // the release address: built in, or set by the user
}

// latestTag reads the tag from the URL that releases/latest redirects to, which needs no
// API call (those are limited per address).
func (s Source) latestTag(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, s.Repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	resp, err := s.do(req)
	if err != nil {
		return "", fmt.Errorf("cannot look up the latest release: %w", err)
	}
	_ = resp.Body.Close()
	tag := path.Base(resp.Request.URL.Path)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(tag, "v") {
		return "", fmt.Errorf("no release found at %s (%s)", s.Repo, clean.Short(resp.Status, 100))
	}
	return tag, nil
}

// Binary downloads the archive, checks it and returns the kubewarp binary in it.
func (s Source) Binary(ctx context.Context, r Release) ([]byte, error) {
	data, err := s.read(ctx, r.base+"/"+r.archive)
	if err != nil {
		return nil, err
	}
	if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != r.sum {
		return nil, fmt.Errorf("checksum mismatch for %s (want %s, got %x)", r.archive, r.sum, got)
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", r.archive, err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s contains no kubewarp binary", r.archive)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.archive, err)
		}
		if h.Typeflag == tar.TypeReg && path.Clean(h.Name) == "kubewarp" {
			return readLimited(tr, r.archive)
		}
	}
}

func (s Source) read(ctx context.Context, from string) ([]byte, error) {
	if filepath.IsAbs(from) {
		return os.ReadFile(from) //nolint:gosec // a directory the user chose
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.do(req)
	if err != nil {
		return nil, fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download failed: %s: %s", from, clean.Short(resp.Status, 100))
	}
	return readLimited(resp.Body, from)
}

func readLimited(r io.Reader, name string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxSize+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if len(data) > maxSize {
		return nil, fmt.Errorf("%s is too large", name)
	}
	return data, nil
}

// Newer reports whether version a is newer than b (MAJOR.MINOR.PATCH, a leading v is
// ignored; a pre-release such as 1.0.0-rc1 is older than 1.0.0). ok = false: a or b is
// not a release version.
func Newer(a, b string) (newer, ok bool) {
	va, prea, oka := parse(a)
	vb, preb, okb := parse(b)
	if !oka || !okb {
		return false, false
	}
	for i := range va {
		if va[i] != vb[i] {
			return va[i] > vb[i], true
		}
	}
	if prea == "" || preb == "" {
		return prea == "" && preb != "", true
	}
	return comparePre(prea, preb) > 0, true
}

// Stable reports whether v is the version of a release: no pre-release, no other build.
func Stable(v string) bool {
	_, pre, ok := parse(v)
	return ok && pre == "" && !strings.Contains(v, "+")
}

var preParts = regexp.MustCompile(`[0-9]+|[^0-9]+`)

// comparePre compares pre-release names with the numbers in them as numbers, so that rc10
// comes after rc9.
func comparePre(a, b string) int {
	return slices.CompareFunc(preParts.FindAllString(a, -1), preParts.FindAllString(b, -1), func(x, y string) int {
		if isDigit(x[0]) && isDigit(y[0]) {
			x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
			if c := cmp.Compare(len(x), len(y)); c != 0 {
				return c
			}
		}
		return strings.Compare(x, y)
	})
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

func parse(v string) (n [3]int, pre string, ok bool) {
	v, _, _ = strings.Cut(strings.TrimPrefix(v, "v"), "+")
	v, pre, _ = strings.Cut(v, "-")
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return n, "", false
	}
	for i, p := range parts {
		x, err := strconv.Atoi(p)
		if err != nil || x < 0 {
			return n, "", false
		}
		n[i] = x
	}
	return n, pre, true
}
