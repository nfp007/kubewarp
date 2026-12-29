// SPDX-License-Identifier: GPL-3.0-or-later

package teamsync

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/profile"
)

// Reader returns the list of src as it is now.
type Reader func(ctx context.Context, src config.Source) ([]byte, error)

// FileName is the list in a folder, a repository or below an S3 prefix.
const FileName = "clusters.yaml"

// Access reads lists from where they are. Its zero value reads files and folders only.
type Access struct {
	HTTP    *http.Client
	Environ []string // KEY=value, for git and aws
	// CacheDir keeps lists as last read; "" keeps none.
	CacheDir string
	// Prompt lets git ask for a password or an unknown host in the terminal, if it cannot
	// do without. What it says goes there too. nil: it never asks.
	Prompt io.Writer
	// Timeout ends each reading; 0 is the default of the kind of address.
	Timeout time.Duration
}

// The most that reading may take in all. With questions the user needs time to answer.
const (
	httpsTimeout  = 20 * time.Second
	gitTimeout    = time.Minute
	s3Timeout     = time.Minute
	promptTimeout = 5 * time.Minute
)

type kind int

const (
	kindFile kind = iota
	kindHTTPS
	kindGit
	kindS3
)

var (
	schemeRE = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*)://`)
	// helperRE matches Git's <program>::<address>, which runs git-remote-<program>.
	helperRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+.-]*::`)
	// scpRE matches the short form of Git, [user@]host:path.
	scpRE = regexp.MustCompile(`^(?:[^/:@\s]+@)?(\[[0-9A-Fa-f:.]+\]|[^/:@\s\[\]]+):(.+)$`)
)

const kinds = "a file, a folder, https://…, a Git repository (git@host:path, ssh://…, https://….git, git+https://…) or s3://…"

// kindOf tells what is at an address as kept in the config, and refuses those that no
// list may come from. Only the text decides, so an address always means the same.
func kindOf(from string) (kind, error) {
	bad := strings.ContainsFunc(from, func(r rune) bool { return r < ' ' || r == 0x7f })
	switch {
	case from == "":
		return 0, errors.New("the address is empty")
	case bad:
		return 0, errors.New("the address has control characters")
	case strings.HasPrefix(from, "-"):
		return 0, errors.New("the address must not start with -")
	case helperRE.MatchString(from):
		return 0, errors.New("addresses that name a program (name::address) are not allowed")
	case filepath.IsAbs(from):
		return kindFile, nil
	}
	m := schemeRE.FindStringSubmatch(from)
	if m == nil {
		if scp := scpRE.FindStringSubmatch(from); scp != nil {
			if strings.HasPrefix(scp[1], "-") || strings.HasPrefix(scp[2], "-") {
				return 0, errors.New("host and path of the address must not start with -")
			}
			return kindGit, nil
		}
		return 0, fmt.Errorf("%q is not an absolute path", clean.Short(from, 200))
	}
	u, err := url.Parse(from)
	if err != nil || strings.ContainsAny(from, " \\") {
		return 0, errors.New("not a valid address") // err holds all of it
	}
	scheme := strings.TrimPrefix(m[1], "git+")
	switch {
	case scheme != "file" && u.Host == "":
		return 0, errors.New("not a valid address")
	case strings.HasPrefix(u.Host, "-") || u.User != nil && strings.HasPrefix(u.User.Username(), "-"):
		return 0, errors.New("host and user of the address must not start with -")
	case u.Fragment != "":
		return 0, errors.New("the address must not have a # part")
	case scheme == "http" || scheme == "git" || scheme == "ftp":
		return 0, fmt.Errorf("%s:// is not encrypted, so others in the network could change the list; use https or ssh", scheme)
	}
	switch m[1] {
	case "https":
		if strings.HasSuffix(strings.TrimRight(u.Path, "/"), ".git") {
			return kindGit, nil
		}
		return kindHTTPS, nil
	case "ssh", "file", "git+https", "git+ssh", "git+file":
		return kindGit, nil
	case "s3":
		if u.User != nil || u.RawQuery != "" {
			return 0, errors.New("like s3://bucket/path/clusters.yaml; the login comes from the AWS CLI")
		}
		return kindS3, nil
	}
	return 0, fmt.Errorf("%s:// is not supported: %s", clean.Short(m[1], 40), kinds)
}

// Address checks what the user typed, address and options, and returns it as it is kept:
// paths become absolute, as a sync can start in any directory. With a branch or path, a
// folder and an https address are a Git repository.
func Address(typed config.Source) (config.Source, error) {
	src := typed
	_, statErr := os.Stat(src.From)
	isScheme := schemeRE.MatchString(src.From)
	if src.From != "" && !strings.HasPrefix(src.From, "-") && !isScheme && !helperRE.MatchString(src.From) &&
		(statErr == nil || !scpRE.MatchString(src.From)) {
		abs, err := filepath.Abs(src.From)
		if err != nil {
			return src, err
		}
		src.From = abs
	}
	k, err := kindOf(src.From)
	if err != nil {
		return src, err
	}
	git := src.Branch != "" || src.Path != ""
	switch {
	case k == kindHTTPS && git:
		src.From = "git+" + src.From
	case k == kindFile && (git || bareRepository(src.From)):
		src.From = "file://" + strings.NewReplacer("%", "%25", " ", "%20", `\`, "%5C", "?", "%3F", "#", "%23").Replace(src.From)
	}
	_, err = check(src)
	return src, err
}

func bareRepository(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "objects"))
	return err == nil && st.IsDir() && exists(filepath.Join(dir, "HEAD")) && !exists(filepath.Join(dir, FileName))
}

// check checks a source as kept in the config, which the user can edit.
func check(src config.Source) (kind, error) {
	k, err := kindOf(src.From)
	switch {
	case err != nil:
		return 0, err
	case k != kindGit && (src.Branch != "" || src.Path != ""):
		return 0, errors.New("a branch and a path belong only to a Git repository")
	case k != kindS3 && (src.Profile != "" || src.Endpoint != ""):
		return 0, errors.New("a profile and an endpoint belong only to an s3:// address")
	case k == kindGit && holdsPassword(src):
		return 0, errors.New("a login must not be in the address of a Git repository, where other users of this computer can see it while git runs: leave it out, and use a credential helper of git, or ssh")
	case k == kindGit:
		return k, checkGit(src)
	case k == kindS3:
		return k, checkS3(src)
	}
	return k, nil
}

// holdsPassword reports whether the address of a Git repository has more than a user for ssh.
// With https also a user name alone can be a token.
func holdsPassword(src config.Source) bool {
	src.From = strings.TrimPrefix(src.From, "git+")
	return schemeRE.MatchString(src.From) && src.HoldsLogin()
}

// Shown returns the address of src for messages, without what may be a login.
func Shown(src config.Source) string {
	if !src.HoldsLogin() {
		return src.From
	}
	u, err := url.Parse(src.From)
	if err != nil {
		return "the address"
	}
	out := u.Scheme + "://" + u.Host + u.EscapedPath()
	return out + " (its login is hidden)"
}

// scrub removes from text what the address of src holds of a login. Programs like git
// repeat the address in their messages.
func scrub(text string, src config.Source) string {
	if !src.HoldsLogin() {
		return text
	}
	bare := strings.TrimPrefix(src.From, "git+")
	text = strings.ReplaceAll(text, bare, "the address")
	u, err := url.Parse(src.From)
	if err != nil {
		return text
	}
	hide := []string{u.User.String(), u.RawQuery}
	if pass, ok := u.User.Password(); ok {
		_, raw, _ := strings.Cut(u.User.String(), ":")
		hide = append(hide, pass, raw)
	} else {
		hide = append(hide, u.User.Username())
	}
	for _, values := range u.Query() {
		hide = append(hide, values...)
	}
	for _, h := range hide {
		if len(h) > 2 { // shorter ones are no secret, and would tear words apart
			text = strings.ReplaceAll(text, h, "…")
		}
	}
	return text
}

// Read reads the list of src. It asks nothing, except git with Prompt. Errors have one
// line and never hold a login.
func (a Access) Read(ctx context.Context, src config.Source) ([]byte, error) {
	k, err := check(src)
	if err != nil {
		return nil, err
	}
	read, limit := readLocal, time.Duration(0)
	switch k {
	case kindFile:
	case kindHTTPS:
		read, limit = a.https, httpsTimeout
	case kindGit:
		read, limit = a.git, gitTimeout
	case kindS3:
		read, limit = a.s3, s3Timeout
	}
	data, err := a.within(ctx, limit, src, read)
	if k == kindGit && a.Prompt != nil && errors.Is(err, errNeedsLogin) {
		data, err = a.gitAsking(ctx, src)
	}
	return data, err
}

func (a Access) within(ctx context.Context, limit time.Duration, src config.Source, read Reader) ([]byte, error) {
	if limit > 0 {
		if a.Timeout > 0 {
			limit = a.Timeout
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	data, err := read(ctx, src)
	switch {
	case err == nil:
		return data, nil
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, fmt.Errorf("cannot load %s: no complete answer in time", Shown(src))
	case ctx.Err() != nil:
		return nil, ctx.Err()
	}
	line := clean.Line(strings.ReplaceAll(scrub(err.Error(), src), "\n", "; "))
	return nil, sourceError{line, err}
}

// sourceError is an error with a text that is safe to show.
type sourceError struct {
	text string
	err  error
}

func (e sourceError) Error() string { return e.text }
func (e sourceError) Unwrap() error { return e.err }

// readLocal reads lists in files and folders.
func readLocal(_ context.Context, src config.Source) ([]byte, error) {
	file := src.From
	st, err := os.Stat(file)
	if err == nil && st.IsDir() {
		file = filepath.Join(file, FileName)
		st, err = os.Stat(file)
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() { // reading a pipe could wait forever
		return nil, fmt.Errorf("%s is not a file", file)
	}
	return profile.ReadFile(file)
}

// maxCacheAge is how long an unchanged ETag is believed. Some servers make it from the
// time and size of the file, which can be the same for another list.
const maxCacheAge = 24 * time.Hour

func (a Access) https(ctx context.Context, src config.Source) ([]byte, error) {
	client := a.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	c := a.cached(src)
	if age := time.Since(c.Read); age < 0 || age > maxCacheAge {
		c = cached{}
	}
	ans, err := profile.Fetch(ctx, client, src.From, c.Mark)
	switch {
	case err != nil:
		return nil, err
	case ans.Unchanged:
		return c.Data, nil
	case ans.Unsized:
		return nil, fmt.Errorf("%s: the server does not say how long the list is (Content-Length), so a cut-off one could not be noticed", profile.ShownAddress(src.From))
	}
	a.remember(src, ans.ETag, ans.Data)
	return ans.Data, nil
}
