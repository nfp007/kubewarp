// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/profile"
	"github.com/nfp007/kubewarp/internal/tools"
)

var branchRE = regexp.MustCompile(`^[^-\x00-\x20\x7f~^:?*\[\\][^\x00-\x20\x7f~^:?*\[\\]*$`)

func checkGit(src config.Source) error {
	if b := src.Branch; b != "" && (!branchRE.MatchString(b) || strings.Contains(b, "..") || strings.Contains(b, "@{") ||
		strings.Contains(b, "//") || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") || len(b) > 250) {
		return errors.New("invalid branch name")
	}
	p := src.Path
	if p == "" {
		return nil
	}
	if strings.HasPrefix(p, "-") || strings.HasPrefix(p, "/") || strings.ContainsFunc(p, func(r rune) bool { return r < ' ' || r == 0x7f }) ||
		slices.Contains(strings.Split(p, "/"), "..") {
		return errors.New("invalid path: it is that of the list in the repository, like team/clusters.yaml")
	}
	return nil
}

// errNeedsLogin is a failure that a question in the terminal could solve.
var errNeedsLogin = errors.New("git needs a login")

// needsLoginRE matches what git and ssh say when they were not allowed to ask.
var needsLoginRE = regexp.MustCompile(`(?i)terminal prompts disabled|could not read (username|password)|authentication failed|permission denied \(|host key verification failed`)

type loginError struct{ error }

func (e loginError) Unwrap() []error { return []error{e.error, errNeedsLogin} }

// dropEnv are variables that point git to another repository, such as that of a hook which
// runs kubewarp, or decide what it may ask or run.
var dropEnv = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_NAMESPACE", "GIT_SHALLOW_FILE", "GIT_PREFIX", "GIT_CONFIG", "GIT_TEMPLATE_DIR", "GIT_EXTERNAL_DIFF",
	"GIT_ALLOW_PROTOCOL", "GIT_PROTOCOL_FROM_USER", "GIT_TERMINAL_PROMPT", "GIT_LITERAL_PATHSPECS",
	"GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS", "LC_ALL",
}

// prompting makes sure that only one git at a time asks.
var prompting sync.Mutex

// gitAsking reads once more, and git may ask in the terminal.
func (a Access) gitAsking(ctx context.Context, src config.Source) ([]byte, error) {
	prompting.Lock()
	defer prompting.Unlock()
	fmt.Fprintf(a.Prompt, "%s needs a login:\n", clean.Line(Shown(src)))
	return a.within(ctx, promptTimeout, src, func(ctx context.Context, src config.Source) ([]byte, error) {
		return a.gitRead(ctx, src, true)
	})
}

func (a Access) git(ctx context.Context, src config.Source) ([]byte, error) {
	data, err := a.gitRead(ctx, src, false)
	var pe programError
	if errors.As(err, &pe) && needsLoginRE.MatchString(pe.all) {
		return nil, loginError{err}
	}
	return data, err
}

// gitRead reads the list from a repository. The commit of the branch is asked for first;
// only a new one is fetched, without its history, into a repository that exists just for
// that. Nothing is checked out and only one file is taken out of it, so hooks, filters,
// submodules and symlinks in it have no effect, and an interruption leaves nothing that
// could be damaged.
func (a Access) gitRead(ctx context.Context, src config.Source, ask bool) ([]byte, error) {
	// file://… of kindOf, or with git+ to tell it from other addresses.
	url := strings.TrimPrefix(src.From, "git+")
	ref := "HEAD"
	if src.Branch != "" {
		ref = "refs/heads/" + src.Branch
	}
	g := git{a: a, ask: ask, dir: os.DevNull} // no repository: that of the current folder does not count
	if err := g.ssh(ctx); err != nil {
		return nil, err
	}
	out, err := g.run(ctx, 1<<20, "ls-remote", "--quiet", "--", url, ref)
	if err != nil {
		return nil, err
	}
	commit := ""
	for line := range strings.Lines(string(out)) {
		if hash, name, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok && name == ref { // the pattern matches more
			commit = hash
		}
	}
	switch {
	case !commitRE.MatchString(commit) && src.Branch != "":
		return nil, fmt.Errorf("the repository has no branch %s", src.Branch)
	case !commitRE.MatchString(commit):
		return nil, errors.New("the repository is empty")
	}
	if c := a.cached(src); c.Mark == commit {
		return c.Data, nil
	}

	parent := a.CacheDir
	if parent != "" {
		if err := os.MkdirAll(parent, 0o700); err != nil {
			return nil, err
		}
		tidyClones(parent)
	}
	if g.dir, err = os.MkdirTemp(parent, clonePrefix+"*"); err != nil {
		return nil, err
	}
	defer os.RemoveAll(g.dir)
	init := []string{"init", "--quiet", "--bare", "--template="}
	if len(commit) == 64 {
		init = append(init, "--object-format=sha256")
	}
	const here = "refs/kubewarp/list"
	if _, err := g.run(ctx, 1<<10, append(init, g.dir)...); err != nil {
		return nil, err
	}
	if _, err := g.run(ctx, 1<<10, "fetch", "--quiet", "--depth=1", "--no-tags", "--no-recurse-submodules", "--", url, "+"+ref+":"+here); err != nil {
		return nil, err
	}
	// The branch may have moved on since ls-remote.
	if out, err = g.run(ctx, 1<<10, "rev-parse", "--verify", here+"^{commit}"); err != nil {
		return nil, err
	}
	data, err := g.file(ctx, here, src.Path)
	if err != nil {
		return nil, err
	}
	a.remember(src, strings.TrimSpace(string(out)), data)
	return data, nil
}

var commitRE = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

const clonePrefix = "clone-"

// tidyClones deletes what killed readings left.
func tidyClones(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if st, err := e.Info(); err == nil && e.IsDir() && strings.HasPrefix(e.Name(), clonePrefix) && time.Since(st.ModTime()) > time.Hour {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

// git calls the installed git with one repository.
type git struct {
	a   Access
	ask bool
	dir string // GIT_DIR
	cmd string // GIT_SSH_COMMAND, "" leaves it to git
}

func (g git) run(ctx context.Context, limit int, args ...string) ([]byte, error) {
	a := g.a
	a.Environ = slices.DeleteFunc(slices.Clone(a.Environ), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains(dropEnv, k)
	})
	p := program{
		name: tools.Git, what: "a list in a Git repository", max: limit,
		// The folder kubewarp runs in may be gone; and it is not looked at for a repository.
		dir: "/",
		env: []string{
			"GIT_DIR=" + g.dir,
			"GIT_ALLOW_PROTOCOL=https:ssh:file", // also for what the user's insteadOf makes of an address
			"GIT_LITERAL_PATHSPECS=1", "LC_ALL=C",
		},
		// Slow connections end by themselves, also if kubewarp was killed.
		args: append([]string{
			"-c", "core.hooksPath=" + os.DevNull, "-c", "gc.auto=0", "-c", "maintenance.auto=false",
			"-c", "http.lowSpeedLimit=1", "-c", "http.lowSpeedTime=30",
		}, args...),
	}
	if g.ask {
		p.tty = a.Prompt
	} else {
		// No question in the terminal, in a window or by a credential helper.
		p.args = append([]string{"-c", "credential.interactive=false"}, p.args...)
		p.env = append(p.env, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never")
	}
	if g.cmd != "" {
		p.env = append(p.env, "GIT_SSH_COMMAND="+g.cmd)
	}
	return a.run(ctx, p)
}

// ssh makes OpenSSH fail instead of asking. The user's own command for it is kept, with
// that option added. Another program is left as it is: it has no terminal to ask in.
func (g *git) ssh(ctx context.Context) error {
	if g.ask {
		return nil
	}
	cmd := getenv(g.a.Environ, "GIT_SSH_COMMAND")
	if cmd == "" {
		out, err := g.run(ctx, 1<<16, "config", "--get", "--default=", "core.sshCommand")
		if err != nil {
			return err
		}
		cmd = strings.TrimSpace(string(out))
	}
	if cmd == "" && getenv(g.a.Environ, "GIT_SSH") != "" {
		return nil
	}
	if cmd == "" {
		cmd = "ssh"
	}
	if first, _, _ := strings.Cut(cmd, " "); path.Base(first) == "ssh" {
		g.cmd = cmd + " -oBatchMode=yes"
	}
	return nil
}

// file returns the list at name in ref. It must be a regular file: a symlink could point
// out of the repository, and its text would be taken for the list.
func (g git) file(ctx context.Context, ref, name string) ([]byte, error) {
	name = path.Clean("/" + name)[1:]
	for range 2 {
		if name == "" {
			name = FileName
		}
		out, err := g.run(ctx, 1<<16, "ls-tree", "--full-tree", "--long", "-z", ref, "--", name)
		if err != nil {
			return nil, err
		}
		info, at, _ := strings.Cut(strings.TrimSuffix(string(out), "\x00"), "\t")
		f := strings.Fields(info) // mode, type, hash, size
		switch {
		case len(f) != 4 || at != name:
			return nil, fmt.Errorf("the repository has no file %s: %w", name, fs.ErrNotExist)
		case f[1] == "tree":
			name = path.Join(name, FileName)
			continue
		case f[1] != "blob" || !strings.HasPrefix(f[0], "100"):
			return nil, fmt.Errorf("%s in the repository is a link, not a file", name)
		}
		if size, err := strconv.Atoi(f[3]); err != nil || size > profile.MaxSize {
			return nil, fmt.Errorf("%s in the repository is %w", name, errTooMuch)
		}
		return g.run(ctx, profile.MaxSize, "cat-file", "blob", f[2])
	}
	return nil, fmt.Errorf("%s in the repository is a folder", name)
}
