// Package scripts_test tests the install and uninstall scripts.
package scripts_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/setup"
	"github.com/nfp007/kubewarp/internal/testutil"
)

const bash = "/bin/bash" // on macOS the 3.2 that users have

func read(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func write(t *testing.T, file, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

var keyRE = regexp.MustCompile(`(?s)\npublic_key='([^']*)'\n`)

// installer is install.sh run in a home of its own, with a curl that takes the files from
// a local directory.
type installer struct {
	key     string   // public key put into the script
	served  string   // what curl finds ("": every download fails)
	dir     string   // current directory
	base    string   // KUBEWARP_BASE_URL
	version string   // --version
	hide    []string // programs that are not installed
}

func (i installer) run(t *testing.T) (out, installed string) {
	t.Helper()
	home, bin := t.TempDir(), t.TempDir()
	script := read(t, "install.sh")
	if i.key != "" {
		script = keyRE.ReplaceAllLiteralString(script, "\npublic_key='"+strings.TrimSpace(i.key)+"'\n")
	}
	write(t, filepath.Join(home, "install.sh"), script, 0o600)
	for _, p := range []string{"tar", "awk", "install", "uname", "mktemp", "rm", "mkdir", "cp", "head", "cat", "openssl", "sha256sum", "shasum", "gzip", "dirname"} {
		if path, err := exec.LookPath(p); err == nil && !strings.Contains(" "+strings.Join(i.hide, " ")+" ", " "+p+" ") {
			if err := os.Symlink(path, filepath.Join(bin, p)); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(t, filepath.Join(bin, "curl"), `#!/bin/bash
echo "curl $*" >&2
while [ $# -gt 1 ]; do [ "$1" = -o ] && out=$2; shift; done
[ -n "$SERVED" ] && [ -f "$SERVED/${1##*/}" ] && exec cp "$SERVED/${1##*/}" "$out"
exit 7
`, 0o700)
	if i.version == "" {
		i.version = "v9.9.9"
	}
	if i.dir == "" {
		i.dir = t.TempDir()
	}
	cmd := exec.Command(bash, filepath.Join(home, "install.sh"), "--version", i.version, "--no-setup")
	cmd.Dir = i.dir
	cmd.Env = []string{"HOME=" + home, "PATH=" + bin, "KUBEWARP_BASE_URL=" + i.base, "SERVED=" + i.served}
	b, _ := cmd.CombinedOutput()
	data, _ := os.ReadFile(filepath.Join(home, ".local/bin/kubewarp"))
	return string(b), string(data)
}

const binary = "#!/bin/sh\necho kubewarp 9.9.9\n"

func TestInstallSources(t *testing.T) {
	rel := testutil.Release(t, "9.9.9", binary)
	if out, got := (installer{base: rel}).run(t); got != binary {
		t.Errorf("local directory:\n%s", out)
	}
	// Files in the current directory that look like the address are not used.
	cwd := t.TempDir()
	planted := filepath.Join(cwd, "https:", "github.com/nfp007/kubewarp/releases/download/v9.9.9")
	if err := os.MkdirAll(filepath.Dir(planted), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(planted, os.DirFS(rel)); err != nil {
		t.Fatal(err)
	}
	if out, got := (installer{dir: cwd}).run(t); got != "" || !strings.Contains(out, "download failed") {
		t.Errorf("planted files were used:\n%s", out)
	}
	if out, got := (installer{base: "http://example.com/x"}).run(t); got != "" || !strings.Contains(out, "must be an https address") {
		t.Errorf("http:\n%s", out)
	}
	if out, _ := (installer{base: "nope"}).run(t); !strings.Contains(out, "no such directory") {
		t.Errorf("missing directory:\n%s", out)
	}
}

func TestInstallSignature(t *testing.T) {
	rel := testutil.Release(t, "9.9.9", binary)
	refused := func(what, want string, i installer) {
		t.Helper()
		if out, got := i.run(t); got != "" || !strings.Contains(out, want) {
			t.Errorf("%s:\n%s", what, out)
		}
	}
	refused("no signature", "download failed", installer{served: rel})
	key := string(testutil.Sign(t, rel))
	for _, base := range []string{"", "https://mirror.example.com/kubewarp"} {
		if out, got := (installer{served: rel, key: key, base: base}).run(t); got != binary || !strings.Contains(out, "is signed with") {
			t.Errorf("signed, %q:\n%s", base, out)
		}
	}
	refused("no openssl", "openssl is needed", installer{served: rel, key: key, hide: []string{"openssl"}})
	refused("no key in the script", "not signed with", installer{served: rel, key: "not set"})
	refused("another key", "not signed with", installer{served: rel, key: string(testutil.Sign(t, testutil.Release(t, "1.0.0", "x")))})
	refused("files of another version", "another version", installer{served: rel, key: key, version: "v9.9.8"})
	// A release from before signing is known by its checksums; others are not it.
	refused("changed old release", "not the published one", installer{served: rel, key: key, version: "v0.4.0"})
	write(t, filepath.Join(rel, "checksums.txt"), read(t, filepath.Join(rel, "checksums.txt"))+"\n", 0o600)
	refused("changed checksums", "not signed with", installer{served: rel, key: key})
}

// install.sh and kubewarp update must check with the same key.
func TestSameReleaseKey(t *testing.T) {
	m := keyRE.FindStringSubmatch(read(t, "install.sh"))
	if m == nil || m[1] != strings.TrimSpace(read(t, "../internal/selfupdate/release.pub")) {
		t.Error("install.sh and release.pub differ; run scripts/release-key.sh")
	}
}

func TestHelpThroughPipe(t *testing.T) {
	for script, want := range map[string]string{"install.sh": "--no-setup", "uninstall.sh": "--purge"} {
		cmd := exec.Command(bash, "-s", "--", "--help")
		cmd.Stdin = strings.NewReader(read(t, script))
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), want) {
			t.Errorf("%s: %v\n%s", script, err, out)
		}
	}
}

// uninstall.sh removes what kubewarp setup wrote, also when the binary is gone.
func TestUninstallWithoutBinary(t *testing.T) {
	home := t.TempDir()
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "ZDOTDIR=" + filepath.Join(home, "zsh")}
	run := func() string {
		cmd := exec.Command(bash, "uninstall.sh")
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return string(out)
	}
	files := map[string]setup.Target{
		"zsh/.zshrc":    {Shell: "zsh"},
		"dotfiles/bash": {Shell: "bash"},
		".profile":      {Shell: "bash"},
	}
	block := func(tg setup.Target, old string) string {
		return string(setup.Content(tg, []byte(old), setup.Options{Name: "kw", Path: "$HOME/.local/bin"}, false))
	}
	for name, tg := range files {
		tg.File = filepath.Join(home, name)
		write(t, tg.File, block(tg, "export A=1\n")+"export B=2\n", 0o640)
	}
	if err := os.Symlink("dotfiles/bash", filepath.Join(home, ".bashrc")); err != nil {
		t.Fatal(err)
	}
	fish := filepath.Join(home, ".config/fish/conf.d/kubewarp.fish")
	write(t, fish, "x\n", 0o600)
	broken := setup.BeginMarker + "\nexport KEEP=1\n"
	write(t, filepath.Join(home, ".bash_login"), broken, 0o600)

	out := run()
	for name := range files {
		file := filepath.Join(home, name)
		if got := read(t, file); got != "export A=1\n\nexport B=2\n" {
			t.Errorf("%s: %q\n%s", name, got, out)
		}
		if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o640 {
			t.Errorf("%s: mode %v %v", name, st.Mode(), err)
		}
	}
	if st, err := os.Lstat(filepath.Join(home, ".bashrc")); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Error("the symlink was replaced")
	}
	if _, err := os.Stat(fish); err == nil {
		t.Error("the fish file is still there")
	}
	if got := read(t, filepath.Join(home, ".bash_login")); got != broken || !strings.Contains(out, "not complete") {
		t.Errorf("incomplete block: %q\n%s", got, out)
	}
	if out := run(); strings.Contains(out, "removed") {
		t.Errorf("second run:\n%s", out)
	}
}

// release-key.sh puts the public half of an existing key into both files, again and again.
func TestReleaseKeyScript(t *testing.T) {
	repo := t.TempDir()
	for _, f := range []string{"scripts/install.sh", "scripts/release-key.sh", "internal/selfupdate/release.pub"} {
		write(t, filepath.Join(repo, f), read(t, filepath.Join("..", f)), 0o700)
	}
	var last string
	for range 2 {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(repo, "test.key")
		write(t, file, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), 0o600)
		if out, err := exec.Command(bash, filepath.Join(repo, "scripts/release-key.sh"), file).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		script, pub := read(t, filepath.Join(repo, "scripts/install.sh")), read(t, filepath.Join(repo, "internal/selfupdate/release.pub"))
		m := keyRE.FindStringSubmatch(script)
		if m == nil || m[1] != strings.TrimSpace(pub) || !strings.HasPrefix(pub, "-----BEGIN PUBLIC KEY-----\n") || pub == last {
			t.Fatalf("key in install.sh:\n%v\nrelease.pub:\n%s", m, pub)
		}
		if keyRE.ReplaceAllString(script, "") != keyRE.ReplaceAllString(read(t, "install.sh"), "") {
			t.Error("the rest of install.sh changed")
		}
		last = pub
	}
}
