package testutil

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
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
	name := "kubewarp_" + version + "_linux_amd64.tar.gz"
	sums := fmt.Sprintf("%x  %s\n%x  %s.sbom.json\n", sha256.Sum256(buf.Bytes()), name, sha256.Sum256(nil), name)
	for file, data := range map[string][]byte{name: buf.Bytes(), "checksums.txt": []byte(sums)} {
		if err := os.WriteFile(filepath.Join(dir, file), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
