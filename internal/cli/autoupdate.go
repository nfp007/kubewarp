// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/flock"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/selfupdate"
	"github.com/nfp007/kubewarp/internal/version"
)

// Once a day the kw function's menu, list and switch look for a new version. The command
// itself only reads what the last look found: the look, and the update in mode auto, is a
// kubewarp of its own in the background. So it delays nothing, and a command that ends
// early does not end it.

// lookTimeout bounds the look itself, updateTimeout the download too.
const lookTimeout = 20 * time.Second

const backgroundUpdate = "background"

// detached returns an Env.Background that starts exe in a session of its own and without
// the terminal: the shell waits until nobody has kw's output open any more, and Ctrl-C or
// closing the terminal must not end it.
func detached(exe string) func([]string) error {
	if exe == "" {
		return nil
	}
	return func(args []string) error {
		cmd := exec.Command(exe, args...) //nolint:gosec // kubewarp itself
		cmd.Dir = "/"
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return err
		}
		go func() { _ = cmd.Wait() }() // the menu can stay open for days
		return nil
	}
}

func updateSource(env Env) selfupdate.Source {
	c := env.HTTP
	if c == nil {
		c = http.DefaultClient
	}
	return selfupdate.Source{Client: c, Repo: selfupdate.Repo, Base: env.Getenv("KUBEWARP_BASE_URL")}
}

func updateDir(p paths.Paths) selfupdate.Dir { return selfupdate.Dir(p.UpdateDir()) }

// neverLooks says why this kubewarp does not look for new versions, whatever the setting
// is; "" if it does.
func neverLooks(env Env) string {
	if !selfupdate.Stable(version.Version) {
		return "this kubewarp was not installed from a release"
	}
	for _, k := range []string{"CI", "TF_BUILD", "JENKINS_URL", "TEAMCITY_VERSION"} {
		if v := env.Getenv(k); v != "" && v != "false" {
			return "$" + k + " is set, so this is an automated build"
		}
	}
	// Such a directory needs no signature: only a person may install from it.
	if b := env.Getenv("KUBEWARP_BASE_URL"); b != "" && !strings.Contains(b, "://") {
		return "KUBEWARP_BASE_URL is a local directory"
	}
	return ""
}

// packaged are parts of the paths where package managers keep the programs they installed.
var packaged = []string{"/mise/installs/", "/asdf/installs/", "/Cellar/", "/nix/store/", "/snap/"}

// replaceable returns the binary that an automatic update may replace, or why there is none.
func replaceable(env Env) (target, why string) {
	st, err := os.Lstat(env.Exe)
	if env.Exe == "" || err != nil {
		return "", "the kubewarp binary was not found"
	}
	real, err := filepath.EvalSymlinks(env.Exe)
	name := tilde(env, env.Exe)
	switch {
	case err != nil:
		return "", "the kubewarp binary was not found"
	case strings.HasPrefix(real, "/usr/bin/") || slices.ContainsFunc(packaged, func(p string) bool { return strings.Contains(real, p) }):
		return "", name + " was installed with a package manager"
	case st.Mode()&fs.ModeSymlink != 0:
		return "", name + " is a symlink to " + tilde(env, real)
	case !st.Mode().IsRegular():
		return "", name + " is not a regular file"
	case unix.Access(real, unix.W_OK) != nil:
		return "", "you cannot write to " + name
	case unix.Access(filepath.Dir(real), unix.W_OK|unix.X_OK) != nil:
		return "", "you cannot write to " + filepath.Dir(name)
	}
	if s, ok := st.Sys().(*syscall.Stat_t); !ok || int(s.Uid) != os.Geteuid() {
		return "", name + " belongs to another user"
	}
	return real, ""
}

// updateNews is what a command says about new versions of kubewarp.
type updateNews struct {
	dir selfupdate.Dir
	by  string // how to get a newer version; "": it installs itself
}

// lookForUpdate starts the look for a new version if it is due, and returns what is known.
// nil: nothing is to be said here.
func lookForUpdate(env Env) *updateNews {
	if env.Background == nil || !env.Interactive || !env.StderrTerminal || neverLooks(env) != "" {
		return nil
	}
	p, cfg, err := load(env)
	if err != nil || cfg.UpdateMode() == config.UpdateOff {
		return nil
	}
	n := &updateNews{dir: updateDir(p)}
	if n.dir.Read().Due(timeNow()) {
		_ = env.Background([]string{"update", backgroundUpdate})
	}
	if cfg.UpdateMode() == config.UpdateAuto {
		if _, why := replaceable(env); why == "" {
			return n // it installs itself
		}
	}
	n.by = fnName(env) + " update"
	return n
}

// lines returns what to say: the message of an update, which only one command gets, and with
// notice that a newer version exists.
func (n *updateNews) lines(notice bool) []string {
	if n == nil {
		return nil
	}
	var out []string
	if m := clean.Line(n.dir.Take()); m != "" {
		out = append(out, m)
	}
	if v := newerSeen(n.dir.Read()); notice && n.by != "" && v != "" {
		out = append(out, fmt.Sprintf("kubewarp %s is available: %s", v, n.by))
	}
	return out
}

// newerSeen returns the release that the last look found, if it is newer than this kubewarp.
func newerSeen(st selfupdate.State) string {
	if newer, ok := selfupdate.Newer(st.Latest, version.Version); ok && newer && selfupdate.Stable(st.Latest) {
		return st.Latest
	}
	return ""
}

// withNews runs a command of the kw function and then says on stderr what is new.
func withNews(env Env, notice bool, run func() error) error {
	n := lookForUpdate(env)
	if err := run(); err != nil {
		return err
	}
	for _, l := range n.lines(notice) {
		fmt.Fprintln(env.Stderr, l)
	}
	return nil
}

func updateBackgroundCmd(env Env) *cobra.Command {
	return &cobra.Command{
		Use:    backgroundUpdate,
		Short:  "Look for a new version once a day; started by kubewarp itself",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), updateTimeout)
			defer cancel()
			runBackgroundUpdate(ctx, env)
			return nil
		},
	}
}

// runBackgroundUpdate looks for a new version if that is due, and in mode auto installs it.
// It says nothing: the next command does.
func runBackgroundUpdate(ctx context.Context, env Env) {
	p, cfg, err := load(env)
	if err != nil || cfg.UpdateMode() == config.UpdateOff || neverLooks(env) != "" {
		return
	}
	dir := updateDir(p)
	once, cancel := context.WithCancel(ctx)
	cancel()
	unlock, _, err := dir.Lock(once)
	if err != nil {
		return // another one is at it
	}
	defer unlock()
	st := dir.Read()
	if !st.Due(timeNow()) {
		return
	}
	// Before the request: one that fails, or is killed, counts for the day too.
	st.Checked, st.Problem = timeNow(), ""
	if dir.Write(st) != nil {
		return
	}
	auto := cfg.UpdateMode() == config.UpdateAuto
	failed := func(err error) {
		st.Problem = clean.Short(err.Error(), 300)
		_ = dir.Write(st)
	}
	tell := func(err error) {
		_ = dir.Leave(fmt.Sprintf("automatic update failed, kubewarp %s stays: %s", version.Version, clean.Short(err.Error(), 200)))
	}

	src := updateSource(env)
	look, cancel := context.WithTimeout(ctx, lookTimeout)
	defer cancel()
	rel, err := src.Latest(look, env.GOOS, env.GOARCH)
	if err != nil {
		if failed(err); auto && errors.Is(err, selfupdate.ErrSignature) { // not just offline
			tell(err)
		}
		return
	}
	st.Latest = rel.Version
	_ = dir.Write(st)
	if !auto || newerSeen(st) == "" {
		return
	}
	target, why := replaceable(env)
	if why != "" {
		return
	}
	if err := installRelease(ctx, src, rel, target); err != nil {
		failed(err)
		tell(err)
		return
	}
	_ = dir.Leave(fmt.Sprintf("updated kubewarp %s → %s", version.Version, rel.Version))
}

// lockUpdate waits until no other update runs. Without a state directory there is none.
func lockUpdate(ctx context.Context, env Env, dir selfupdate.Dir) (unlock func(), waited bool, err error) {
	once, cancel := context.WithCancel(ctx)
	cancel()
	unlock, _, err = dir.Lock(once)
	if errors.Is(err, flock.ErrTimeout) {
		fmt.Fprintln(env.Stderr, "Waiting for another update of kubewarp to end ...")
		if unlock, _, err = dir.Lock(ctx); errors.Is(err, flock.ErrTimeout) {
			return nil, true, errors.New("another update of kubewarp is still running; try again later")
		}
		waited = true
	}
	if err != nil {
		return func() {}, waited, nil //nolint:nilerr // see above
	}
	return unlock, waited, nil
}

func updateModeCmd(env Env, mode string) *cobra.Command {
	short := map[string]string{
		config.UpdateNotify: "Look once a day for a new version and say so (default)",
		config.UpdateAuto:   "Look once a day for a new version and install it",
		config.UpdateOff:    "Never look for a new version",
	}[mode]
	return &cobra.Command{
		Use:   mode,
		Short: short,
		Long:  short + ".\n\n" + updateModesHelp,
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			p, err := paths.FromEnv(env.Getenv)
			if err != nil {
				return err
			}
			if err := setUpdateMode(p, mode); err != nil {
				return err
			}
			fmt.Fprintf(env.Stderr, "✓ updates: %s\n", mode)
			if mode == config.UpdateOff {
				return nil
			}
			why := neverLooks(env)
			if _, not := replaceable(env); why == "" && not != "" && mode == config.UpdateAuto {
				why = not + "; you get a notice instead"
			}
			if why != "" {
				fmt.Fprintf(env.Stderr, "  not possible here: %s\n", why)
			} else if v := newerSeen(updateDir(p).Read()); v != "" {
				fmt.Fprintf(env.Stderr, "  kubewarp %s is available; to install it now: %s update\n", v, fnName(env))
			}
			return nil
		},
	}
}

func setUpdateMode(p paths.Paths, mode string) error {
	return newStore(p).Update(func(cfg *config.Config) error {
		cfg.Update.Mode = mode
		return nil
	})
}

// doctorUpdates prints the setting, the last look, and why nothing is looked for or installed.
func doctorUpdates(env Env, p paths.Paths, cfg *config.Config) {
	mode, never := cfg.UpdateMode(), neverLooks(env)
	line := func(mark, format string, a ...any) {
		fmt.Fprintf(env.Stdout, mark+" updates  "+format+"\n", a...)
	}
	st := updateDir(p).Read()
	last := "not checked yet"
	if !st.Checked.IsZero() {
		last = "last check " + st.Checked.Local().Format("2006-01-02 15:04")
	}
	what := map[string]string{
		config.UpdateNotify: "notify: says when there is a new version",
		config.UpdateAuto:   "auto: installs new versions",
		config.UpdateOff:    "off: never looks for new versions",
	}[mode]
	switch {
	case mode == config.UpdateOff:
		line("-", "%s", what)
		return
	case never != "":
		line("-", "%s; does not check: %s", mode, never)
		return
	}
	line("✓", "%s; %s", what, last)
	if v := newerSeen(st); v != "" {
		line("-", "kubewarp %s is available: %s update", v, fnName(env))
	}
	if st.Problem != "" {
		line("-", "the last check or update failed: %s", clean.Line(st.Problem))
	}
	if _, why := replaceable(env); why != "" && mode == config.UpdateAuto {
		line("-", "cannot update by itself: %s; you get a notice instead", why)
	}
}

// updatesStep asks what to do about new versions. The setting that is there is preselected.
func updatesStep(env Env, a *asker, st *steps, p paths.Paths, quiet bool) error {
	st.next("Updates")
	cfg, _, err := config.Load(p.ConfigFile())
	never := neverLooks(env)
	change := "change it with: kubewarp update " + strings.Join(config.UpdateModes, "|")
	switch {
	case err != nil:
		st.check("✗ the setting cannot be read; see step 5")
		st.action("none")
		return nil
	case never != "":
		st.check("- no check for new versions: %s", never)
		st.action("none")
		return nil
	}
	mode := cfg.UpdateMode()
	st.check("%s", map[string]string{
		config.UpdateNotify: "kubewarp looks once a day for a new version and tells you (notify)",
		config.UpdateAuto:   "kubewarp looks once a day for a new version and installs it (auto)",
		config.UpdateOff:    "kubewarp never looks for a new version (off)",
	}[mode])
	if a.yes || !env.Interactive || quiet {
		st.action("none; %s", change)
		return nil
	}
	st.more("it asks GitHub and sends nothing about you or your clusters")
	st.action("choose what happens when there is a new version:")
	st.more("1) tell me; I install it with kubewarp update")
	st.more("2) install it automatically, after checking its signature")
	st.more("3) nothing; never look for one")
	picked := config.UpdateModes[a.choice(len(config.UpdateModes), slices.Index(config.UpdateModes, mode)+1)-1]
	if picked == mode {
		return nil
	}
	if err := setUpdateMode(p, picked); err != nil {
		return err
	}
	st.more("✓ %s; %s", picked, change)
	return nil
}
