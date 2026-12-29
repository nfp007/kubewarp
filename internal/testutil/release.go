// SPDX-License-Identifier: GPL-3.0-or-later

package testutil

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Release writes a release directory (archive for linux/amd64 and checksums.txt) whose
// kubewarp binary has the given content.
func Release(t *testing.T, version, binary string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range [][2]string{{"LICENSE", "text"}, {"kubewarp", binary}} {
		if err := tw.WriteHeader(&tar.Header{Name: f[0], Mode: 0o755, Size: int64(len(f[1])), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	platforms := []string{"linux_amd64"}
	if own := runtime.GOOS + "_" + runtime.GOARCH; own != platforms[0] {
		platforms = append(platforms, own)
	}
	files, sums := map[string][]byte{}, ""
	for _, pl := range platforms {
		name := "kubewarp_" + version + "_" + pl + ".tar.gz"
		sums += fmt.Sprintf("%x  %s\n%x  %s.sbom.json\n", sha256.Sum256(buf.Bytes()), name, sha256.Sum256(nil), name)
		files[name] = buf.Bytes()
	}
	files["checksums.txt"] = []byte(sums)
	for file, data := range files {
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// Sign signs checksums.txt of the release in dir with a key made for the test, like the
// release workflow does, and returns the public key.
func Sign(t *testing.T, dir string) (public []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile(filepath.Join(dir, "checksums.txt")) //nolint:gosec // fixture path
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(sums)
	sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "checksums.txt.sig"), sig, 0o600); err != nil { //nolint:gosec // fixture path
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}
