// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/nfp007/kubewarp/internal/check"
	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/importer"
	"github.com/nfp007/kubewarp/internal/keymap"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/manage"
	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/paths"
	"github.com/nfp007/kubewarp/internal/status"
)

// reservedNames cannot be cluster names: `kw <name>` would run the subcommand instead.
func reservedNames() []string {
	return append([]string{"none", "help", "manage", "new", "complete"}, ksSubcommands...)
}

func newStore(p paths.Paths) manage.Store {
	return manage.Store{Paths: p, Reserved: reservedNames()}
}

// liveCluster returns the named cluster from the config as it is now on disk (the
// manage screen may have changed it since the menu opened).
func liveCluster(store manage.Store, name string) (config.Cluster, bool) {
	cfg, err := store.Load()
	if err != nil {
		return config.Cluster{}, false
	}
	return cfg.Find(name)
}

// editorCmd returns the user's editor command: $VISUAL, $EDITOR, else vi.
func editorCmd(env Env, file string) *exec.Cmd {
	ed := env.Getenv("VISUAL")
	if ed == "" {
		ed = env.Getenv("EDITOR")
	}
	args := strings.Fields(ed)
	if len(args) == 0 {
		args = []string{"vi"}
	}
	cmd := exec.Command(args[0], append(args[1:], file)...) //nolint:gosec // the user's own editor
	cmd.Env = env.Environ
	return cmd
}

// runAttached runs cmd on the terminal the menu handed over.
func runAttached(cmd *exec.Cmd, in io.Reader, out io.Writer) error {
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, out
	return cmd.Run()
}

// expandHome replaces a leading ~/ with the home directory.
func expandHome(env Env, p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(env.Getenv("HOME"), rest)
	}
	return p
}

// newManager returns the manage screen's operations on store.
func newManager(env Env, p paths.Paths, store manage.Store, chk *check.Checker) *menu.Manager {
	mcp := sync.OnceValue(func() map[string][]string { return mcpServers(env) })
	termEnv := func(in io.Reader, out io.Writer) Env {
		e := env
		e.Stdin, e.Stdout, e.Stderr = in, out, out
		return e
	}
	return &menu.Manager{
		Rows: func() ([]menu.Row, error) {
			cfg, err := store.Load()
			if err != nil {
				return nil, err
			}
			return buildRows(p, cfg), nil
		},
		Details: func(name string) (menu.Details, error) {
			d, err := store.Details(name)
			if err != nil {
				return menu.Details{}, err
			}
			out := menu.Details{
				File: d.File, LinkTarget: d.LinkTarget, Dangling: d.Dangling,
				Type: d.Type, Login: check.Label(d.Type, d.Info), Color: d.Color, Order: d.Order, Of: d.Of,
				Server: clean.Line(d.Info.Server), User: clean.Line(d.Info.User), Context: clean.Line(d.Info.Context), Contexts: d.Info.Contexts,
				Program: d.Info.Program(),
			}
			if servers := mcp(); servers != nil {
				out.MCP = append([]string{}, servers[d.File]...) // empty, not nil: "none"
			}
			if d.HasStatus {
				out.State, out.StateDetail, out.Checked = d.Status.State, d.Status.Detail, d.Status.Checked
			}
			if d.InfoErr != nil && !d.Dangling {
				out.Problem = clean.Line(strings.TrimPrefix(d.InfoErr.Error(), d.File+": "))
			}
			return out, nil
		},
		CheckName: store.CheckNewName,
		SetType:   store.SetType,
		SetColor:  store.SetColor,
		Server: func(name string) string {
			info, _ := kubeconfig.Read(p.KubeConfig(name))
			return info.Server
		},
		SetServer: func(name, server string) error { return setServer(store, chk, name, server) },
		Rename:    store.Rename,
		Delete:    store.Delete,
		Move:      store.Move,
		Clone:     store.Clone,
		CloneName: store.CloneName,
		Dangling:  store.Dangling,
		Relink: func(name, target string) error {
			return store.Relink(name, expandHome(env, target))
		},
		Unlisted: func() []menu.Unlisted { return unlisted(p, store) },
		Add: func(name, typ, color string) error {
			return store.Add(config.Cluster{Name: name, Type: typ, Color: color})
		},
		Test: func(ctx context.Context, name string, in io.Reader, out io.Writer) (string, string) {
			cfg, err := store.Load()
			if err != nil {
				fmt.Fprintln(out, err)
				return "", ""
			}
			cl, ok := cfg.Find(name)
			if !ok {
				return "", ""
			}
			te := termEnv(in, out)
			if cl, err = choose(p, cl); err != nil {
				fmt.Fprintln(out, err)
				return "", ""
			}
			if runLogin(ctx, te, p, cfg, cl, nil) == check.CodeOK {
				fmt.Fprintln(out)
				showNodes(te, p, cl)
			}
			e, _ := status.Read(p.StatusDir(), name)
			return e.State, e.Detail
		},
		Edit: func(_ context.Context, name string, in io.Reader, out io.Writer) error {
			return runAttached(editorCmd(env, p.KubeConfig(name)), in, out)
		},
		Create: func(ctx context.Context, nc menu.NewCluster, in io.Reader, out io.Writer) error {
			return createCluster(ctx, termEnv(in, out), p, store, nc)
		},
	}
}

// unlisted returns the kubeconfig files in the kube dir that the cluster list does not
// have, with the server URL or the reason they cannot be added. Nothing on errors.
func unlisted(p paths.Paths, store manage.Store) []menu.Unlisted {
	cfg, err := store.Load()
	if err != nil {
		return nil
	}
	found, err := importer.Scan(cfg, p.KubeDir, store.Reserved)
	if err != nil {
		return nil
	}
	out := make([]menu.Unlisted, 0, len(found))
	for _, f := range found {
		out = append(out, menu.Unlisted{Name: f.Name, Type: f.Type, Color: f.Color, Server: clean.Line(f.Server), Problem: f.Problem})
	}
	return out
}

// mcpServers reads ~/.claude.json (read-only) and returns, per kubeconfig path, the MCP
// servers whose KUBECONFIG lists it; nil when the file has no MCP servers or cannot be
// read.
func mcpServers(env Env) map[string][]string {
	data, err := os.ReadFile(filepath.Join(env.Getenv("HOME"), ".claude.json"))
	if err != nil {
		return nil
	}
	var doc struct {
		MCPServers map[string]struct {
			Env map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if json.Unmarshal(data, &doc) != nil || len(doc.MCPServers) == 0 {
		return nil
	}
	out := map[string][]string{}
	for name, srv := range doc.MCPServers {
		for f := range strings.SplitSeq(srv.Env["KUBECONFIG"], ":") {
			if f != "" {
				out[f] = append(out[f], name)
			}
		}
	}
	for f := range out {
		slices.Sort(out[f])
	}
	return out
}

// createCluster adds a new cluster with its kubeconfig. env is the terminal. If a step
// fails, what this run created is removed again.
func createCluster(ctx context.Context, env Env, p paths.Paths, store manage.Store, nc menu.NewCluster) (err error) {
	out := env.Stderr
	if err := store.CheckNewName(nc.Name); err != nil {
		return err
	}
	file := p.KubeConfig(nc.Name)
	cl := config.Cluster{Name: nc.Name, Type: nc.Type, Color: nc.Color}
	undo := func() error { return nil } // nothing created yet
	defer func() {
		if err != nil {
			if uerr := undo(); uerr != nil {
				err = fmt.Errorf("%w; removing %s failed: %w", err, file, uerr)
			}
		}
	}()
	removeFile := func() error { return store.DiscardFile(nc.Name) }
	switch {
	case nc.Type == config.TypeOpenShift:
		// Listed before the login: an untrusted certificate is then decided in kubewarp's
		// own dialog, which shows the fingerprints, and not in oc's.
		if err := store.AddServer(cl, nc.URL); err != nil {
			return err
		}
		undo = func() error {
			// Not if another process has put a different cluster there meanwhile.
			if info, err := kubeconfig.Read(file); err == nil && info.Server != nc.URL {
				return nil
			}
			return store.Delete(nc.Name)
		}
		cfg, err := store.Load()
		if err != nil {
			return err
		}
		if runLogin(ctx, env, p, cfg, cl, nil) != check.CodeOK {
			return errors.New("the login did not succeed")
		}
		fmt.Fprintf(out, "✓ created %s (%s)\n", menu.ColorStyle(nc.Color).Render(nc.Name), nc.Type)
		return nil
	case nc.CopyFrom != "":
		part, others, err := partToCopy(expandHome(env, nc.CopyFrom))
		if err != nil {
			return err
		}
		if err := store.CreateFile(nc.Name, part.Data); err != nil {
			return err
		}
		undo = removeFile
		if part.Missing != "" {
			fmt.Fprintf(out, "! missing file %s\n", clean.Line(part.Missing))
		}
		if others {
			fmt.Fprintf(out, "! only its current context %s was copied; for the others: kubewarp import <file>\n", clean.Line(part.Info.Context))
		}
	default:
		if err := store.CreateFile(nc.Name, []byte(manage.Template)); err != nil {
			return err
		}
		undo = removeFile
		if err := fillIn(env, file, out); err != nil {
			return err
		}
	}
	if err := store.Add(cl); err != nil {
		return err
	}
	fmt.Fprintf(out, "✓ created %s (%s)\n", menu.ColorStyle(nc.Color).Render(nc.Name), nc.Type)
	return nil
}

// partToCopy takes the cluster of the current context out of the kubeconfig at path, as an
// import does: the files it names are still found from the kube dir. others tells whether
// the kubeconfig has more clusters or logins.
func partToCopy(path string) (part kubeconfig.Part, others bool, err error) {
	parts, err := kubeconfig.Split(path)
	if err != nil {
		return part, false, err
	}
	if len(parts) == 1 {
		part = parts[0]
	} else if part, err = kubeconfig.Current(path); err != nil {
		return part, false, err
	}
	if part.Problem != "" {
		return part, false, fmt.Errorf("%s cannot be used: %s", path, part.Problem)
	}
	return part, len(parts) > 1, nil
}

// errNotFilledIn says that the user left the editor without changing the template.
var errNotFilledIn = errors.New("nothing was filled in, so no cluster was created")

// fillIn opens the template in the editor, again if the user wants to correct a mistake:
// what they typed is removed if the cluster is not created.
func fillIn(env Env, file string, out io.Writer) error {
	for {
		if err := runAttached(editorCmd(env, file), env.Stdin, out); err != nil {
			return fmt.Errorf("editor: %w", err)
		}
		err := filledIn(file)
		if err == nil || errors.Is(err, errNotFilledIn) {
			return err
		}
		fmt.Fprintf(env.Stderr, "✗ the kubeconfig cannot be used: %s\n", clean.Line(err.Error()))
		a := &asker{env: env, in: bufio.NewReader(env.Stdin)}
		if again, _ := a.ask("Open the editor again to correct it?"); !again {
			return fmt.Errorf("the kubeconfig cannot be used, so no cluster was created: %w", err)
		}
	}
}

// filledIn reports why the kubeconfig that the user edited is of no use as a cluster.
func filledIn(file string) error {
	data, err := os.ReadFile(file) //nolint:gosec // the new cluster's kubeconfig
	if err == nil && strings.TrimSpace(string(data)) == strings.TrimSpace(manage.Template) {
		return errNotFilledIn
	}
	if err == nil {
		_, err = kubeconfig.Read(file)
	}
	return err
}

// manageMode says how the menu opens.
type manageMode int

const (
	openSwitch manageMode = iota
	openManage
	openCreate
)

// withManage adds the manage screen to m and opens it as mode asks.
func withManage(env Env, p paths.Paths, cfg *config.Config, chk *check.Checker, m menu.Model, mode manageMode, newName string) menu.Model {
	keys, errs := keymap.Build(keymap.MenuManage, cfg.Keys[keymap.MenuManage])
	for _, e := range errs {
		fmt.Fprintln(env.Stderr, "kubewarp: warning:", e)
	}
	m = m.WithManager(newManager(env, p, newStore(p), chk), keys, menu.ManageTitle)
	switch mode {
	case openManage:
		return m.ManageOnly()
	case openCreate:
		return m.CreateOnly(newName)
	}
	return m
}

// manageArgs parses `manage` and `new [name]` of the shell function.
func manageArgs(args []string) (mode manageMode, name string, ok bool) {
	switch {
	case len(args) == 1 && args[0] == "manage":
		return openManage, "", true
	case len(args) >= 1 && len(args) <= 2 && args[0] == "new":
		if len(args) == 2 {
			name = args[1]
		}
		return openCreate, name, true
	}
	return openSwitch, "", false
}
