// SPDX-License-Identifier: GPL-3.0-or-later

// Package cli wires kubewarp's commands.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/nfp007/kubewarp/internal/check"
	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/diagnose"
	"github.com/nfp007/kubewarp/internal/fsutil"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/shell"
	"github.com/nfp007/kubewarp/internal/status"
	"github.com/nfp007/kubewarp/internal/tools"
	"github.com/nfp007/kubewarp/internal/version"
)

// Exit codes (ADR 0001).
const (
	ExitOK          = 0
	ExitError       = 1
	ExitUnreachable = 2
	ExitUsage       = 3
)

// Env is everything the commands take from the process, replaceable in tests.
type Env struct {
	Environ []string // KEY=value
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	RunMenu func(menu.Model) (menu.Result, error)
	GOOS    string
	GOARCH  string
	// Diag overrides the diagnoser (tests); nil = real network checks.
	Diag *diagnose.Diagnoser
	// Interactive is true when stdin is a terminal, so questions can be asked.
	Interactive bool
	// StderrTerminal is true when stderr is one: messages of the kw function are seen there.
	StderrTerminal bool
	// Background starts kubewarp with args so that it outlives this command, without
	// waiting for it. nil: nothing runs in the background, so there is no update check.
	Background func(args []string) error
	// ParentShell is the shell kubewarp was started from ("" = unknown).
	ParentShell func() string
	// Exe is the path kubewarp was started by ("" = unknown).
	Exe string
	// HTTP loads shared cluster lists (tests); nil = the default client.
	HTTP *http.Client
}

// OSEnv returns the real process environment.
func OSEnv() Env {
	exe := exePath()
	return Env{
		Environ: os.Environ(), Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		RunMenu: menu.Run, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
		Interactive: term.IsTerminal(int(os.Stdin.Fd())), ParentShell: shell.Parent, Exe: exe,
		StderrTerminal: term.IsTerminal(int(os.Stderr.Fd())), Background: detached(exe),
	}
}

// exePath returns the path kubewarp was called by, typed or found in PATH: os.Executable
// resolves symlinks on Linux.
func exePath() string {
	if p, err := exec.LookPath(os.Args[0]); err == nil {
		if p, err = filepath.Abs(p); err == nil {
			return p
		}
	}
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	return p
}

// Getenv returns the value of key in the environment.
func (e Env) Getenv(key string) string {
	for _, kv := range e.Environ {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

type usageError struct{ error }

func usagef(format string, a ...any) error { return usageError{fmt.Errorf(format, a...)} }

// exitError ends the command with a code; its message was already printed.
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit %d", e.code) }

// Run executes kubewarp with args and returns the exit code.
func Run(args []string, env Env) int {
	root := newRoot(env)
	root.SetArgs(args)
	err := root.ExecuteContext(context.Background())
	if err == nil {
		return ExitOK
	}
	var ee exitError
	if errors.As(err, &ee) {
		return ee.code
	}
	fmt.Fprintln(env.Stderr, "kubewarp:", clean.Text(err.Error()))
	var ue usageError
	if errors.As(err, &ue) || strings.HasPrefix(err.Error(), "unknown command") { // cobra's, not typed
		return ExitUsage
	}
	return ExitError
}

func newRoot(env Env) *cobra.Command {
	root := &cobra.Command{
		Use:           "kubewarp",
		Short:         "Switch kube configs and keep their logins fresh",
		SilenceErrors: true,
		SilenceUsage:  true,
		Version:       version.String(),
		// First run in a terminal: offer the shell setup.
		RunE: func(cmd *cobra.Command, _ []string) error {
			if env.Interactive && needsSetup(env) {
				return firstRun(cmd.Context(), env)
			}
			return cmd.Help()
		},
	}
	root.SetOut(env.Stdout)
	root.SetErr(env.Stderr)
	root.SetVersionTemplate("{{.Version}}\n")
	root.CompletionOptions.HiddenDefaultCmd = true
	root.AddCommand(
		versionCmd(env),
		initCmd(env),
		importCmd(env),
		exportCmd(env),
		syncCmd(env),
		cloneCmd(env),
		listCmd(env),
		loginCmd(env),
		doctorCmd(env),
		shellCmd(env),
		setupCmd(env),
		updateCmd(env),
		uninstallCmd(env),
		promptCmd(env),
		configCmd(env),
	)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError{err} })
	typeArgErrors(root)
	return root
}

// typeArgErrors makes wrong arguments, and options that exclude each other, usage errors for
// c and below.
func typeArgErrors(c *cobra.Command) {
	if check := c.Args; check != nil {
		c.Args = func(c *cobra.Command, args []string) error {
			if err := check(c, args); err != nil {
				return usageError{err}
			}
			if err := c.ValidateFlagGroups(); err != nil { // cobra checks them later, untyped
				return usageError{err}
			}
			return nil
		}
	}
	for _, sub := range c.Commands() {
		typeArgErrors(sub)
	}
}

func versionCmd(env Env) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Long: `Print the version.

kubewarp is free software: Copyright (C) 2026 Radovan Makovsky, under the GNU General
Public License, version 3 or later. It comes without any warranty. The licence texts, also
those of the libraries in it, are in every release archive and on
https://github.com/nfp007/kubewarp/blob/main/docs/licenses.md`,
		Args: cobra.NoArgs,
		Run: func(*cobra.Command, []string) {
			fmt.Fprintln(env.Stdout, version.String())
		},
	}
}

func ensureNone(p paths.Paths) error {
	if data, err := os.ReadFile(p.NoneFile()); err == nil && string(data) == kubeconfig.None {
		return nil
	}
	return fsutil.WriteAtomic(p.NoneFile(), []byte(kubeconfig.None), 0o444)
}

func load(env Env) (paths.Paths, *config.Config, error) {
	p, err := paths.FromEnv(env.Getenv)
	if err != nil {
		return p, nil, err
	}
	cfg, _, err := config.Load(p.ConfigFile())
	return p, cfg, err
}

func newChecker(env Env, p paths.Paths, cfg *config.Config) *check.Checker {
	diag := env.Diag
	if diag == nil {
		tsh, _ := tools.LookPath("tsh", env.Getenv("PATH"))
		diag = diagnose.New(cfg.Diagnostics.ProbeURL, cfg.Diagnostics.Teleport, tsh)
	}
	return check.New(p, env.Environ, diag)
}

// current returns the selected cluster: the one whose kubeconfig KUBECONFIG points at.
func current(env Env, p paths.Paths, cfg *config.Config) string {
	kc := env.Getenv("KUBECONFIG")
	for _, cl := range cfg.Clusters {
		if kc == p.KubeConfig(cl.Name) {
			return cl.Name
		}
	}
	return ""
}

// timeNow is replaceable in tests.
var timeNow = time.Now

func buildRows(p paths.Paths, cfg *config.Config) []menu.Row {
	out := make([]menu.Row, 0, len(cfg.Clusters))
	for _, cl := range cfg.Clusters {
		r := menu.Row{Name: cl.Name, Color: cl.ColorOf(), Type: cl.Type, Stale: true}
		if ofList(cl) {
			r.ID = cl.Source + "/" + cl.ID
		}
		info, err := kubeconfig.Read(p.KubeConfig(cl.Name))
		if err == nil {
			r.Server = clean.Line(info.Server)
			if m, ok := check.MethodOf(info); ok && cl.Type != config.TypeOpenShift {
				r.CanLogin, r.Login = m.CanLogin(), m.Label
			}
		}
		if e, ok := status.Read(p.StatusDir(), cl.Name); ok {
			r.State, r.Detail = e.State, e.Detail
			r.Stale = check.Stale(e, ok, timeNow())
		}
		if err != nil {
			r.State, r.Detail, r.Stale = status.Broken, clean.Line(err.Error()), false
		}
		out = append(out, r)
	}
	return out
}

// missingTools returns the tools needed by cfg's cluster types that are not in PATH.
func missingTools(env Env, cfg *config.Config) []string {
	var need []string
	for _, cl := range cfg.Clusters {
		t := check.Tool(cl.Type)
		if !slices.Contains(need, t) {
			need = append(need, t)
		}
	}
	var missing []string
	for _, t := range need {
		if _, ok := tools.LookPath(t, env.Getenv("PATH")); !ok {
			missing = append(missing, t)
		}
	}
	return missing
}
