// Package selfupdate finds, downloads and verifies kubewarp releases. It follows the same
// rules as scripts/install.sh: the archive for this OS and CPU is named in checksums.txt
// and must match its SHA-256.
package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// Repo is where releases are published.
const Repo = "https://github.com/nfp007/kubewarp"

// maxSize bounds downloads and the unpacked binary (today about 5 and 12 MB).
const maxSize = 200 << 20

// Source is where releases come from.
type Source struct {
	Client *http.Client
	Repo   string // GitHub repository URL
	// Base, if set, holds the files of one release and is used instead of the latest
	// one: a URL or a local directory (KUBEWARP_BASE_URL, for testing and mirrors).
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
	base := strings.TrimSuffix(s.Base, "/")
	if base == "" {
		tag, err := s.latestTag(ctx)
		if err != nil {
			return Release{}, err
		}
		base = s.Repo + "/releases/download/" + tag
	}
	sums, err := s.read(ctx, base+"/checksums.txt")
	if err != nil {
		return Release{}, err
	}
	suffix := "_" + goos + "_" + goarch + ".tar.gz"
	for line := range strings.Lines(string(sums)) {
		f := strings.Fields(line)
		if len(f) != 2 || !strings.HasPrefix(f[1], "kubewarp_") || !strings.HasSuffix(f[1], suffix) || strings.Contains(f[1], "/") {
			continue
		}
		v := strings.TrimSuffix(strings.TrimPrefix(f[1], "kubewarp_"), suffix)
		return Release{Version: v, base: base, archive: f[1], sum: strings.ToLower(f[0])}, nil
	}
	return Release{}, fmt.Errorf("no kubewarp archive for %s/%s in %s/checksums.txt", goos, goarch, base)
}

// latestTag reads the tag from the URL that releases/latest redirects to, which needs no
// API call (those are limited per address).
func (s Source) latestTag(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, s.Repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		return "", fmt.Errorf("cannot look up the latest release: %w", err)
	}
	_ = resp.Body.Close()
	tag := path.Base(resp.Request.URL.Path)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(tag, "v") {
		return "", fmt.Errorf("no release found at %s (%s)", s.Repo, resp.Status)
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
	resp, err := s.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download failed: %s: %s", from, resp.Status)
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
	return prea > preb, true
}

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
