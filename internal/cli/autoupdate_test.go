// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/selfupdate"
	"github.com/nfp007/kubewarp/internal/testutil"
)

const bin = ".local/bin/kubewarp"

// releases is a stand-in for the release server.
type releases struct {
	dir     string
	looks   atomic.Int32 // requests for checksums.txt: one per look
	all     atomic.Int32
	headers chan http.Header
}

// updating returns a fixture with an installed kubewarp 0.9.0, used in a terminal, and a server
// with the signed release latest. What runs in the background runs at once, before the
// command goes on.
func updating(t *testing.T, latest string) (*fixture, *releases) {
	t.Helper()
	f := newFixture(t)
	f.run("import")
	for _, n := range []string{"dev", "prod"} {
		testutil.SetState(t, f.state, n, "valid")
	}
	installed(t, f, "0.9.0")
	r := &releases{dir: testutil.Release(t, latest, "new binary"), headers: make(chan http.Header, 100)}
	key := selfupdate.PublicKey
	selfupdate.PublicKey = testutil.Sign(t, r.dir)
	files := http.FileServer(http.Dir(r.dir))
	srv := testutil.TLSServerWith(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.all.Add(1)
		r.headers <- req.Header
		if req.URL.Path == "/checksums.txt" {
			r.looks.Add(1)
		}
		files.ServeHTTP(w, req)
	}))
	t.Cleanup(func() { srv.Close(); selfupdate.PublicKey = key })
	f.http = trusting(srv)
	f.h.Setenv("KUBEWARP_BASE_URL", srv.URL)
	f.interactive, f.seen = true, true
	f.background = f.inProcess(nil)
	return f, r
}

func trusting(srv *httptest.Server) *http.Client { return srv.Client() }

// inProcess runs a background command inside the test: at once, or beside it with wg.
func (f *fixture) inProcess(wg *sync.WaitGroup) func([]string) error {
	return func(args []string) error {
		env := f.env()
		env.Stdin, env.Stdout, env.Stderr = strings.NewReader(""), io.Discard, io.Discard
		env.Interactive, env.StderrTerminal, env.Background = false, false, nil
		if wg == nil {
			Run(args, env)
			return nil
		}
		wg.Go(func() { Run(args, env) })
		return nil
	}
}

// at moves the clock.
func at(t *testing.T, d time.Duration) {
	t.Helper()
	now := time.Now().Add(d)
	timeNow = func() time.Time { return now }
	t.Cleanup(func() { timeNow = time.Now })
}

func (f *fixture) kw(args ...string) string {
	f.run(append([]string{"shell", "bash"}, args...)...)
	return f.stderr.String()
}

const hint = "kubewarp 0.10.0 is available: kw update\n"

func TestUpdateNotice(t *testing.T) {
	f, r := updating(t, "0.10.0")
	f.run("shell", "bash", "list")
	if out := f.stderr.String(); !strings.HasSuffix(out, hint) || f.stdout.Len() != 0 || f.h.Read(t, bin) != "old binary" {
		t.Fatalf("kw list: stdout %q\n%s", f.stdout.String(), out)
	}
	if f.kw(); !strings.Contains(f.menuView, strings.TrimSpace(hint)) {
		t.Errorf("menu:\n%s", f.menuView)
	}
	if out := f.kw("prod"); strings.Contains(out, "available") || !strings.HasPrefix(f.stdout.String(), "export KUBECONFIG=") {
		t.Errorf("a switch: %q %q", f.stdout.String(), out)
	}
	if n := r.looks.Load(); n != 1 {
		t.Errorf("%d looks in a day", n)
	}
	close(r.headers)
	for h := range r.headers {
		for k := range h {
			if !slices.Contains([]string{"User-Agent", "Accept-Encoding"}, k) || strings.Contains(h.Get("User-Agent"), "0.9.0") {
				t.Errorf("the request says %s: %s", k, h.Get(k))
			}
		}
	}

	// Installed by other means: the notice goes without another look.
	installed(t, f, "0.10.0")
	if out := f.kw("list"); strings.Contains(out, "available") {
		t.Errorf("still announced:\n%s", out)
	}
}

// Each of the three commands looks, and also a failed look is the only one that day.
func TestUpdateLooksOnceADay(t *testing.T) {
	f, r := updating(t, "0.9.0")
	for i, args := range [][]string{{}, {"list"}, {"prod"}, {"ls"}} {
		at(t, time.Duration(i)*25*time.Hour)
		f.kw(args...)
		f.kw(args...)
		if n := int(r.looks.Load()); n != i+1 {
			t.Errorf("kw %v: %d looks after %d days", args, n, i+1)
		}
	}
	for _, args := range [][]string{{"list", "--names"}, {"list", "--help"}, {"help"}, {"none"}, {"version"}, {"doctor"}} {
		at(t, 1000*time.Hour)
		if f.kw(args...); r.looks.Load() != 4 {
			t.Fatalf("kw %v looks", args)
		}
	}
	if err := os.Remove(filepath.Join(r.dir, "checksums.txt")); err != nil {
		t.Fatal(err)
	}
	at(t, 200*time.Hour)
	for range 3 {
		if out := f.kw("list"); strings.Contains(out, "checksums") {
			t.Errorf("a failed look is not silent:\n%s", out)
		}
	}
	if n := r.looks.Load(); n != 5 {
		t.Errorf("%d looks instead of 5", n)
	}
}

func TestUpdateLooksOnceInParallel(t *testing.T) {
	f, r := updating(t, "0.10.0")
	f.run("shell", "bash", "update", "auto")
	var shells, background sync.WaitGroup
	f.background = f.inProcess(&background)
	var said atomic.Int32 // an update can end while some of the shells still list
	list := func() {
		for range 12 {
			env := f.env()
			stderr := &bytes.Buffer{}
			env.Stdin, env.Stdout, env.Stderr = strings.NewReader(""), io.Discard, stderr
			shells.Go(func() {
				if Run([]string{"shell", "bash", "list"}, env); strings.Contains(stderr.String(), "updated kubewarp") {
					said.Add(1)
				}
			})
		}
		shells.Wait()
	}
	list()
	background.Wait()
	if n := r.looks.Load(); n != 1 || f.h.Read(t, bin) != "new binary" {
		t.Errorf("%d looks, binary %q", n, f.h.Read(t, bin))
	}
	installed(t, f, "0.10.0")
	list()
	if n := said.Load(); n != 1 {
		t.Errorf("the update was announced %d times", n)
	}
}

func TestUpdateNoLook(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *fixture){
		"off":             func(_ *testing.T, f *fixture) { f.kw("update", "off") },
		"stdin no term":   func(_ *testing.T, f *fixture) { f.interactive = false },
		"stderr no term":  func(_ *testing.T, f *fixture) { f.seen = false },
		"CI":              func(_ *testing.T, f *fixture) { f.h.Setenv("CI", "true") },
		"dev build":       func(t *testing.T, f *fixture) { installed(t, f, "dev") },
		"snapshot":        func(t *testing.T, f *fixture) { installed(t, f, "0.9.1-SNAPSHOT-abc") },
		"unsigned builds": func(t *testing.T, f *fixture) { f.h.Setenv("KUBEWARP_BASE_URL", testutil.Release(t, "0.10.0", "new")) },
		"config not valid": func(t *testing.T, f *fixture) {
			f.h.Write(t, ".config/kubewarp/config.yaml", "version: 1\nupdate: {mode: yes}\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, r := updating(t, "0.10.0")
			f.kw("update", "auto")
			change(t, f)
			started := false
			do := f.background
			f.background = func(args []string) error { started = true; return do(args) }
			for _, args := range [][]string{{}, {"list"}, {"prod"}} {
				if out := f.kw(args...); strings.Contains(out, "available") {
					t.Errorf("announced:\n%s", out)
				}
			}
			if started || r.all.Load() != 0 || f.h.Read(t, bin) != "old binary" {
				t.Errorf("started %v, %d requests", started, r.all.Load())
			}
		})
	}
	// kubewarp itself is for scripts.
	f, r := updating(t, "0.10.0")
	if f.run("list"); r.all.Load() != 0 || strings.Contains(f.stderr.String(), "available") {
		t.Errorf("kubewarp list looks: %s", f.stderr.String())
	}
}

func TestUpdateAuto(t *testing.T) {
	f, r := updating(t, "0.10.0")
	if out := f.kw("update", "auto"); !strings.Contains(out, "✓ updates: auto") || !strings.Contains(f.h.Read(t, ".config/kubewarp/config.yaml"), "mode: auto") {
		t.Fatalf("kw update auto: %s", out)
	}
	hold := f.background
	f.background = func([]string) error { return nil }
	if out := f.kw("list"); strings.Contains(out, "0.10.0") {
		t.Errorf("announced too early:\n%s", out)
	}
	f.background = hold
	if out := f.kw("prod"); !strings.Contains(out, "updated kubewarp 0.9.0 → 0.10.0\n") || strings.Contains(out, "available") {
		t.Errorf("not announced:\n%s", out)
	}
	if st, err := os.Stat(f.exe); err != nil || st.Mode().Perm() != 0o755 || f.h.Read(t, bin) != "new binary" {
		t.Errorf("not updated: %v %v", st, err)
	}
	installed(t, f, "0.10.0")
	at(t, 25*time.Hour)
	for _, args := range [][]string{{"list"}, {"prod"}, {}} {
		if out := f.kw(args...); strings.Contains(out+f.menuView, "updated kubewarp") || f.h.Read(t, bin) != "old binary" {
			t.Errorf("again: %s", out)
		}
	}
	if n := r.looks.Load(); n != 2 {
		t.Errorf("%d looks", n)
	}
}

// The menu shows the message of an update too.
func TestUpdateAutoInMenu(t *testing.T) {
	f, _ := updating(t, "0.10.0")
	f.kw("update", "auto")
	f.menuResult = menu.Result{Kind: menu.Cancelled}
	if f.kw(); !strings.Contains(f.menuView, "updated kubewarp 0.9.0 → 0.10.0") {
		t.Errorf("menu:\n%s", f.menuView)
	}
	if f.kw(); strings.Contains(f.menuView, "updated kubewarp") {
		t.Errorf("shown twice:\n%s", f.menuView)
	}
}

func TestUpdateAutoFails(t *testing.T) {
	for name, damage := range map[string]func(*testing.T, *releases){
		"signature": func(t *testing.T, r *releases) { testutil.Sign(t, r.dir) }, // by another key
		"checksum": func(t *testing.T, r *releases) {
			archives, _ := filepath.Glob(filepath.Join(r.dir, "*.tar.gz"))
			for _, a := range archives {
				if err := os.WriteFile(a, []byte("damaged"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, r := updating(t, "0.10.0")
			f.kw("update", "auto")
			damage(t, r)
			if out := f.kw("list"); strings.Count(out, "automatic update failed") != 1 || !strings.Contains(out, name) || strings.Contains(out, "available") {
				t.Errorf("not said:\n%s", out)
			}
			n := r.all.Load()
			if out := f.kw("list"); strings.Contains(out, "fail") || r.all.Load() != n {
				t.Errorf("said or tried again the same day:\n%s", out)
			}
			if f.h.Read(t, bin) != "old binary" {
				t.Error("the old program is gone")
			}
			if f.run("doctor"); !strings.Contains(f.stdout.String(), name) {
				t.Errorf("doctor:\n%s", f.stdout.String())
			}
			at(t, 25*time.Hour)
			if f.kw("list"); r.all.Load() == n {
				t.Error("not tried again the next day")
			}
		})
	}
}

func TestUpdateAutoNotPossible(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*testing.T, *fixture)
		why    string
	}{
		"directory": {func(t *testing.T, f *fixture) { chmod(t, filepath.Dir(f.exe), 0o500) }, "cannot write to ~/.local/bin"},
		"file":      {func(t *testing.T, f *fixture) { chmod(t, f.exe, 0o500) }, "cannot write to ~/.local/bin/kubewarp"},
		"symlink": {func(t *testing.T, f *fixture) {
			link := filepath.Join(f.h.Dir, "kubewarp")
			if err := os.Symlink(f.exe, link); err != nil {
				t.Fatal(err)
			}
			f.exe = link
		}, "~/kubewarp is a symlink"},
		"mise": {func(t *testing.T, f *fixture) {
			f.exe = f.h.Write(t, ".local/share/mise/installs/kubewarp/0.9.0/kubewarp", "old binary")
		}, "installed with a package manager"},
	} {
		t.Run(name, func(t *testing.T) {
			if os.Geteuid() == 0 && (name == "directory" || name == "file") {
				t.Skip("root can write everywhere")
			}
			f, r := updating(t, "0.10.0")
			f.kw("update", "auto")
			c.change(t, f)
			out := f.kw("list")
			if want := "kubewarp 0.10.0 is available: "; strings.Count(out, want) != 1 || strings.Contains(out, "fail") || f.h.Read(t, bin) != "old binary" {
				t.Errorf("no notice instead:\n%s", out)
			}
			if r.all.Load() != 2 { // checksums and signature
				t.Errorf("%d requests: downloaded for nothing", r.all.Load())
			}
			if f.run("doctor"); !strings.Contains(f.stdout.String(), c.why) {
				t.Errorf("doctor does not say why:\n%s", f.stdout.String())
			}
			if out := f.kw("update", "auto"); !strings.Contains(out, c.why) {
				t.Errorf("kw update auto does not say why:\n%s", out)
			}
		})
	}
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
}

func TestUpdateIgnoresOldAndPreReleases(t *testing.T) {
	for _, latest := range []string{"0.8.0", "0.9.0", "0.10.0-rc1", "1.0.0-beta"} {
		t.Run(latest, func(t *testing.T) {
			f, r := updating(t, latest)
			for i, mode := range []string{"notify", "auto"} {
				f.kw("update", mode)
				at(t, time.Duration(i)*25*time.Hour)
				if out := f.kw("list"); strings.Contains(out, latest) || f.h.Read(t, bin) != "old binary" || int(r.looks.Load()) != i+1 {
					t.Errorf("%s:\n%s", mode, out)
				}
			}
		})
	}
}

func TestUpdateOffline(t *testing.T) {
	f, _ := updating(t, "0.10.0")
	f.kw("update", "auto")
	f.h.Setenv("KUBEWARP_BASE_URL", "https://127.0.0.1:1")
	without := func() string { f.background = nil; return f.kw("list") }()
	f.background = f.inProcess(nil)
	if out := f.kw("list"); out != without {
		t.Errorf("not silent:\n%s\nwant:\n%s", out, without)
	}
	if f.run("doctor"); !strings.Contains(f.stdout.String(), "last check") || !strings.Contains(f.stdout.String(), "failed") {
		t.Errorf("doctor:\n%s", f.stdout.String())
	}
}

// Two updates never run at once, and one by hand counts for the day.
func TestUpdateByHand(t *testing.T) {
	f, r := updating(t, "0.10.0")
	f.kw("update", "auto")
	dir := selfupdate.Dir(filepath.Join(f.h.Dir, ".local/state/kubewarp/update"))
	unlock, _, err := dir.Lock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if f.kw("list"); r.all.Load() != 0 {
		t.Error("looks while another one runs")
	}
	// Meanwhile the other one replaces the program.
	exe, released := f.exe, make(chan struct{})
	f.h.Write(t, bin+".new", "other binary")
	time.AfterFunc(300*time.Millisecond, func() {
		_ = os.Rename(exe+".new", exe)
		unlock()
		close(released)
	})
	defer func() { <-released }()
	if code := f.run("update"); code != ExitOK || !strings.Contains(f.stdout.String(), "updated meanwhile") || f.h.Read(t, bin) != "other binary" {
		t.Errorf("%d %s%s", code, f.stdout.String(), f.stderr.String())
	}
	_ = dir.Leave("automatic update failed")
	if code := f.run("update"); code != ExitOK || f.h.Read(t, bin) != "new binary" {
		t.Errorf("%d %s%s", code, f.stdout.String(), f.stderr.String())
	}
	installed(t, f, "0.10.0")
	n := r.all.Load()
	if out := f.kw("list"); r.all.Load() != n || strings.Contains(out, "failed") {
		t.Errorf("looks again or shows an old message:\n%s", out)
	}
}

func TestUpdateSetting(t *testing.T) {
	f, _ := updating(t, "0.9.0")
	f.background = nil
	if f.run("doctor"); !strings.Contains(f.stdout.String(), "✓ updates  notify") || !strings.Contains(f.stdout.String(), "not checked yet") {
		t.Errorf("default:\n%s", f.stdout.String())
	}
	for _, mode := range []string{"off", "auto", "notify"} {
		if code := f.run("update", mode); code != ExitOK {
			t.Fatal(f.stderr.String())
		}
		if f.run("doctor"); !strings.Contains(f.stdout.String(), " updates  "+mode) {
			t.Errorf("doctor:\n%s", f.stdout.String())
		}
		if code := f.run("config", "check"); code != ExitOK {
			t.Errorf("config check: %s", f.stderr.String())
		}
	}
	if f.run("shell", "complete", "update"); !strings.HasPrefix(f.stdout.String(), "notify\t") || strings.Contains(f.stdout.String(), "prod") {
		t.Errorf("completion: %q", f.stdout.String())
	}
	if code := f.run("update", "sometimes"); code != ExitUsage {
		t.Errorf("unknown mode: %d", code)
	}
	f.h.Write(t, ".config/kubewarp/config.yaml", f.h.Read(t, ".config/kubewarp/config.yaml")+"\n")
	f.h.Write(t, ".config/kubewarp/config.yaml", strings.ReplaceAll(f.h.Read(t, ".config/kubewarp/config.yaml"), "mode: notify", "mode: daily"))
	if code := f.run("config", "check"); code != ExitError || !strings.Contains(f.stdout.String()+f.stderr.String(), `update: invalid mode "daily"`) {
		t.Errorf("config check: %d %s%s", code, f.stdout.String(), f.stderr.String())
	}
}

func TestSetupUpdates(t *testing.T) {
	config := func(f *fixture) string {
		data, _ := os.ReadFile(filepath.Join(f.h.Dir, ".config/kubewarp/config.yaml"))
		return string(data)
	}
	for answer, want := range map[string]string{"": "", "1\n": "", "2\n": "mode: auto", "3\n": "mode: \"off\""} {
		f, _ := updating(t, "0.9.0")
		f.parent, f.stdin = "bash", "n\n\n"+answer // PATH, prompt
		if code := f.run("setup"); code != ExitOK || !strings.Contains(f.stderr.String(), "[7/7] Updates") || !strings.Contains(f.stderr.String(), "Choice [1]: ") {
			t.Fatalf("%q: %d %s", answer, code, f.stderr.String())
		}
		if got := config(f); want == "" && strings.Contains(got, "update") || !strings.Contains(strings.ReplaceAll(got, "'", `"`), want) && !strings.Contains(got, strings.ReplaceAll(want, `"`, "")) {
			t.Errorf("%q: %s", answer, got)
		}
	}
	f, _ := updating(t, "0.9.0")
	f.parent = "bash"
	if f.run("setup", "--yes"); strings.Contains(config(f), "update") || !strings.Contains(f.stderr.String(), "[7/7] Updates") {
		t.Errorf("--yes: %s\n%s", config(f), f.stderr.String())
	}
	f.run("update", "auto")
	f.stdin = "\n\n\n"
	if f.run("setup"); !strings.Contains(config(f), "mode: auto") || !strings.Contains(f.stderr.String(), "Choice [2]: ") {
		t.Errorf("a re-run changes the setting: %s\n%s", config(f), f.stderr.String())
	}
	if f.run("setup", "--yes"); !strings.Contains(config(f), "mode: auto") {
		t.Errorf("--yes changes the setting: %s", config(f))
	}
}

// An uninstall waits for an update, which would bring the program back.
func TestUninstallWaitsForUpdate(t *testing.T) {
	f, _ := updating(t, "0.10.0")
	dir := selfupdate.Dir(filepath.Join(f.h.Dir, ".local/state/kubewarp/update"))
	unlock, _, err := dir.Lock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var done atomic.Bool
	time.AfterFunc(300*time.Millisecond, func() { done.Store(true); unlock() })
	if code := f.run("uninstall", "--yes", "--purge"); code != ExitOK || !done.Load() {
		t.Errorf("%d %v %s", code, done.Load(), f.stderr.String())
	}
	if _, err := os.Stat(filepath.Join(f.h.Dir, ".local/state/kubewarp")); err == nil {
		t.Error("state left")
	}
}

func TestUpdateState(t *testing.T) {
	d := selfupdate.Dir(t.TempDir())
	now := time.Now()
	if !d.Read().Due(now) {
		t.Error("nothing known, but not due")
	}
	for ago, due := range map[time.Duration]bool{0: false, 23 * time.Hour: false, 24 * time.Hour: true, -time.Hour: true} {
		if got := (selfupdate.State{Checked: now.Add(-ago)}).Due(now); got != due {
			t.Errorf("%s ago: due %v", ago, got)
		}
	}
	if err := os.WriteFile(filepath.Join(string(d), "state.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !d.Read().Due(now) || json.Valid([]byte("{")) {
		t.Error("a damaged state blocks the check")
	}
}
