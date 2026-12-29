// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/nfp007/kubewarp/internal/check"
	"github.com/nfp007/kubewarp/internal/menu"
	"github.com/nfp007/kubewarp/internal/testutil"
)

// team is a fixture that follows Example team on a server; its cluster stage is valid.
type team struct {
	*fixture
	mu    sync.Mutex
	list  string
	reads atomic.Int32
	hang  atomic.Bool // the server answers only when the client gives up
	url   string
}

var teamLive = strings.Replace(teamList2, "name: stage", "name: live", 1)

func newTeam(t *testing.T) *team {
	t.Helper()
	tm := &team{fixture: newFixture(t), list: teamList2}
	srv := testutil.TLSServerWith(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tm.reads.Add(1)
		if tm.hang.Load() {
			<-r.Context().Done()
			return
		}
		tm.mu.Lock()
		defer tm.mu.Unlock()
		_, _ = w.Write([]byte(tm.list))
	}))
	t.Cleanup(srv.Close)
	tm.http, tm.url = srv.Client(), srv.URL+"/clusters.yaml"
	tm.must(t, "", "sync", "add", "--yes", tm.url)
	for _, n := range []string{"stage", "live", "lab"} {
		testutil.SetState(t, tm.state, n, "valid")
	}
	tm.h.Setenv("KUBEWARP_FN", "kw")
	tm.reads.Store(0)
	return tm
}

func (tm *team) publish(list string) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	tm.list = list
}

func (tm *team) selected(name string) {
	tm.h.Setenv("KUBECONFIG", tm.kc(name))
}

func (tm *team) kc(name string) string { return filepath.Join(tm.h.Dir, ".kube/config."+name) }

func (tm *team) config(t *testing.T) string { return tm.h.Read(t, ".config/kubewarp/config.yaml") }

// drive runs a menu as its program does, except for clocks: messages until quiet, then keys.
func drive(keys ...string) func(menu.Model) (menu.Result, error) {
	return func(m menu.Model) (menu.Result, error) {
		var model tea.Model = m
		var run func(cmd tea.Cmd)
		run = func(cmd tea.Cmd) {
			if cmd == nil {
				return
			}
			got := make(chan tea.Msg, 1)
			go func() { got <- cmd() }()
			switch msg := (<-got).(type) {
			case nil:
			case tea.BatchMsg:
				for _, c := range msg {
					run(c)
				}
			default:
				if strings.Contains(fmt.Sprintf("%T", msg), "tick") {
					return // it would turn for ever
				}
				var next tea.Cmd
				model, next = model.Update(msg)
				run(next)
			}
		}
		run(m.Init())
		m = model.(menu.Model)
		for _, k := range keys {
			m = m.Handle(k)
		}
		return m.Result(), nil
	}
}

const waits = "1 change of Example team waiting; to apply: kw sync"

// Every cell of the table "When it syncs" in the design.
func TestAutosyncTable(t *testing.T) {
	added := teamLive + "  - {id: new-444444, name: extra, server: \"https://extra.example.com\"}\n"
	for _, tt := range []struct {
		mode string
		args []string
		// what happens to the list (stage is now live, extra is new)
		applied, read bool
		code          int
		stdout        string // part of it; "" = empty
		stderr        string
	}{
		{"on", []string{"shell", "bash"}, true, true, 0, "", ""},
		{"notify", []string{"shell", "bash"}, false, true, 0, "", "2 changes of Example team waiting; to apply: kw sync"},
		{"off", []string{"shell", "bash"}, false, false, 0, "", ""},

		{"on", []string{"list"}, true, true, 0, "live", ""},
		{"notify", []string{"list"}, false, true, 0, "stage", "2 changes of Example team waiting; to apply: kw sync"},
		{"off", []string{"list"}, false, false, 0, "stage", ""},
		{"on", []string{"shell", "bash", "ls"}, true, true, 0, "", "live"},

		{"on", []string{"shell", "bash", "stage"}, true, true, 0, "KUBEWARP_CLUSTER='live'", "~ live: renamed from stage\n"},
		{"notify", []string{"shell", "bash", "stage"}, false, true, 0, "KUBEWARP_CLUSTER='stage'", "2 changes of Example team waiting"},
		{"off", []string{"shell", "bash", "stage"}, false, false, 0, "KUBEWARP_CLUSTER='stage'", ""},
		{"on", []string{"login", "stage"}, true, true, 0, "", "~ live: renamed from stage\n"},
		{"notify", []string{"login", "stage"}, false, true, 0, "", "2 changes of Example team waiting"},
		{"off", []string{"login", "stage"}, false, false, 0, "", ""},

		{"on", []string{"shell", "bash", "extra"}, true, true, 2, "KUBEWARP_CLUSTER='extra'", ""},
		{"notify", []string{"shell", "bash", "extra"}, false, true, 3, "", `unknown cluster "extra": Example team (example-team-4m2x8c) has it; to apply its changes: kw sync`},
		{"off", []string{"shell", "bash", "extra"}, false, false, 3, "", `unknown cluster "extra"`},
		{"on", []string{"shell", "bash", "nope"}, true, true, 3, "", `unknown cluster "nope"`},
		{"on", []string{"list", "extra"}, true, true, 0, "extra", ""},
		{"notify", []string{"list", "extra"}, false, true, 3, "", "Example team (example-team-4m2x8c) has it"},
		{"on", []string{"login", "extra"}, true, true, 2, "", ""},
		{"on", []string{"shell", "bash", "9"}, false, false, 3, "", "9"}, // a number of a list that nobody has seen

		{"on", []string{"list", "--names"}, false, false, 0, "stage\nlab\n", ""},
		{"on", []string{"import"}, false, false, 0, "added", ""},
		{"on", []string{"export", "out.yaml", "--yes"}, false, false, 0, "", ""},
		{"on", []string{"prompt"}, false, false, 1, "", ""},
		{"on", []string{"init", "bash"}, false, false, 0, "kw", ""},
		{"on", []string{"config", "check"}, false, false, 0, "", ""},
		{"on", []string{"shell", "complete", "1"}, false, false, 0, "stage", ""},
		{"on", []string{"__complete", "login", ""}, false, false, 0, "", ""},
		{"on", []string{"shell", "bash", "none"}, false, false, 0, "none.kubeconfig", ""},
		{"on", []string{"shell", "bash", "new", "x"}, false, false, 0, "", ""}, // kw new
		{"on", []string{"sync", "list"}, false, false, 0, "autosync  on", ""},
		{"on", []string{"sync", "--dry-run"}, false, true, 0, "", ""},
		{"notify", []string{"sync"}, true, true, 0, "", ""},
		{"off", []string{"sync"}, true, true, 0, "", ""},

		{"on", []string{"list", "--no-sync"}, false, false, 0, "stage", ""},
		{"on", []string{"login", "stage", "--no-sync"}, false, false, 0, "", ""},
		{"on", []string{"shell", "bash", "--no-sync"}, false, false, 0, "", ""},
		{"on", []string{"shell", "bash", "stage", "--no-sync"}, false, false, 0, "'stage'", ""},
		{"on", []string{"shell", "bash", "--no-sync", "stage"}, false, false, 0, "'stage'", ""},
		{"on", []string{"shell", "bash", "list", "--no-sync"}, false, false, 0, "", "stage"},
	} {
		t.Run(tt.mode+" "+strings.Join(tt.args, " "), func(t *testing.T) {
			tm := newTeam(t)
			tm.must(t, "", "sync", tt.mode)
			tm.publish(added)
			tm.menuRun = drive("q")
			if tt.args[0] == "export" {
				tt.args[1] = filepath.Join(tm.h.Dir, "out.yaml")
			}
			// A chosen cluster loses its mark; that is no change of the list.
			config := func() string { return strings.ReplaceAll(tm.config(t), "      unused: true\n", "") }
			before := config()
			code := tm.run(tt.args...)
			out, errs := tm.stdout.String(), tm.stderr.String()
			if code != tt.code || !strings.Contains(out, tt.stdout) || !strings.Contains(errs, tt.stderr) {
				t.Errorf("exit %d, want %d\nstdout %q, want %q\nstderr %q, want %q", code, tt.code, out, tt.stdout, errs, tt.stderr)
			}
			if tt.args[0] == "shell" && tt.args[1] == "bash" && tt.stdout == "" && out != "" {
				t.Errorf("the shell would run %q", out)
			}
			cfg := config()
			if applied := strings.Contains(cfg, "name: live") && strings.Contains(cfg, "new-444444"); applied != tt.applied || !applied && tt.args[0] != "import" && cfg != before {
				t.Errorf("applied %v, want %v:\n%s", applied, tt.applied, cfg)
			}
			if read := tm.reads.Load() > 0; read != tt.read {
				t.Errorf("read %v, want %v", read, tt.read)
			}
		})
	}
}

// KUBEWARP_SYNC=off is --no-sync; the setting of a list goes before that of all.
func TestAutosyncSettings(t *testing.T) {
	tm := newTeam(t)
	tm.publish(teamLive)
	tm.h.Setenv("KUBEWARP_SYNC", "off")
	for _, args := range [][]string{{"list"}, {"shell", "bash", "stage"}, {"login", "stage"}, {"shell", "bash"}} {
		tm.run(args...)
	}
	if tm.reads.Load() != 0 {
		t.Error("KUBEWARP_SYNC=off read the list")
	}
	tm.must(t, "~ live", "sync") // not for the explicit one
	tm.h.Setenv("KUBEWARP_SYNC", "")
	tm.must(t, "", "sync", "off")
	tm.must(t, "", "sync", "notify", "example-team")
	tm.publish(teamList2)
	if tm.run("list"); !strings.Contains(tm.stderr.String(), waits) {
		t.Errorf("%s", tm.stderr.String())
	}
}

// Without a list nothing is started, written or said.
func TestAutosyncNoLists(t *testing.T) {
	f := newFixture(t)
	f.run("import")
	testutil.SetState(t, f.state, "prod", "valid")
	f.http = &http.Client{Transport: failing{t}}
	f.menuRun = func(m menu.Model) (menu.Result, error) {
		if strings.Contains(m.Render(), "syncing") {
			t.Error("the menu says that it syncs")
		}
		return menu.Result{}, nil
	}
	for _, args := range [][]string{{"list"}, {"shell", "bash", "prod"}, {"shell", "bash"}, {"login", "prod"}, {"shell", "bash", "nope"}} {
		if f.run(args...); strings.Contains(f.stderr.String(), "sync") {
			t.Errorf("%v: %s", args, f.stderr.String())
		}
	}
	for _, dir := range []string{".local/state/kubewarp/sync", ".cache/kubewarp/lists"} {
		if _, err := os.Stat(filepath.Join(f.h.Dir, dir)); err == nil {
			t.Errorf("%s was made", dir)
		}
	}
}

type failing struct{ t *testing.T }

func (f failing) RoundTrip(r *http.Request) (*http.Response, error) {
	f.t.Errorf("request to %s", r.URL)
	return nil, http.ErrServerClosed
}

// A number is the cluster that had it before the sync.
func TestAutosyncNumber(t *testing.T) {
	first := "  - {id: first-555555, name: first, server: \"https://first.example.com\"}\n"
	two := strings.Replace(teamList2, "clusters:\n", "clusters:\n"+first, 1)
	for _, args := range [][]string{{"shell", "bash", "2"}, {"list", "2"}, {"login", "2"}} {
		tm := newTeam(t)
		tm.publish(two)
		tm.must(t, "", "sync")
		if got := strings.Join(names(t, tm.fixture), ","); got != "stage,lab,first" {
			t.Fatal(got)
		}
		tm.publish(strings.Replace(two, "  - {id: stage-7k3f9a, name: stage, type: openshift, server: \"https://api.stage.example.com:6443\", color: green}\n", "", 1))
		tm.run(args...)
		if out := tm.stdout.String() + tm.stderr.String(); !strings.Contains(out, "lab") || strings.Contains(out, "first") {
			t.Errorf("%v: %s", args, out)
		}
		if got := strings.Join(names(t, tm.fixture), ","); got != "lab,first" {
			t.Errorf("not synced: %s", got)
		}
	}
}

// What is said about the selected cluster, and what the shell then gets.
func TestAutosyncSelected(t *testing.T) {
	gone := strings.SplitAfter(teamList2, "clusters:\n")[0] + "  - {id: lab-2q9d5t, name: lab, server: \"https://lab.example.com\", insecure: true}\n"
	server := strings.Replace(teamList2, "api.stage", "api.stage2", 1)
	for _, tt := range []struct {
		name, list, args string
		code             int
		stdout, stderr   string
	}{
		{"removed", gone, "stage", 3, "none.kubeconfig", "stage was removed: no longer in the list, Example team (to bring it back: kw sync restore stage)"},
		{"removed", gone, "list", 0, "none.kubeconfig", "! stage was removed: no longer in the list, Example team"},
		{"removed", gone, "lab", 0, "'lab'", "→ lab"},
		{"renamed", teamLive, "list", 0, "'live'", "The selected cluster is now live."},
		{"renamed", teamLive, "login", 0, "'live'", "~ live: renamed from stage"},
		{"server", server, "list", 0, "", "~ stage: server https://api.stage2.example.com:6443, the old login is removed"},
		{"server", server, "stage", 0, "'stage'", "~ stage: server https://api.stage2.example.com:6443, the old login is removed"},
		{"insecure", strings.Replace(teamList2, "color: green", "color: green, insecure: true", 1), "stage", 0, "'stage'", "NO certificate checks from now on"},
		{"colour", strings.Replace(teamList2, "color: green", "color: blue", 1), "stage", 0, "'stage'", ""},
	} {
		t.Run(tt.name+" "+tt.args, func(t *testing.T) {
			tm := newTeam(t)
			tm.selected("stage")
			tm.publish(tt.list)
			code := tm.run("shell", "bash", tt.args)
			if out := tm.stdout.String(); code != tt.code || !strings.Contains(out, tt.stdout) || strings.Count(out, "\n") > 1 || tt.stdout == "" && out != "" || !strings.Contains(tm.stderr.String(), tt.stderr) {
				t.Errorf("%d %q\n%s", code, out, tm.stderr.String())
			}
			if tt.name == "colour" && (strings.Contains(tm.stderr.String(), "~") || !strings.Contains(tm.config(t), "color: blue")) {
				t.Errorf("%s", tm.stderr.String())
			}
		})
	}
	// Another login of the selected cluster.
	tm := newTeam(t)
	tm.selected("lab")
	eks := strings.Replace(teamList2, "insecure: true", "insecure: true, login: {method: eks, cluster: shop}", 1)
	tm.publish(eks)
	tm.must(t, "~ lab: with login eks", "shell", "bash", "list")
	tm.publish(strings.Replace(eks, "cluster: shop", "cluster: shop, profile: other", 1))
	tm.must(t, "~ lab: with login eks", "shell", "bash", "list")
	tm.publish(teamList2)
	tm.must(t, "~ lab: the login eks is removed", "shell", "bash", "list")

	// Without the function: only a hint.
	tm = newTeam(t)
	tm.h.Setenv("KUBEWARP_FN", "")
	tm.selected("stage")
	tm.publish(teamLive)
	tm.must(t, "! stage, selected in this terminal, is now live: run kw live", "list")
}

// The check of a cluster that the sync has changed does not count: it is made again.
func TestAutosyncChecksAgain(t *testing.T) {
	tm := newTeam(t)
	tm.publish(strings.Replace(teamList2, "api.stage", "api.stage2", 1))
	tm.must(t, "~ stage: server", "shell", "bash", "stage")
	testutil.SetState(t, tm.state, "stage", "valid")
	before := strings.Count(readFile(t, filepath.Join(tm.state, "calls")), "oc stage whoami")
	tm.must(t, "", "shell", "bash", "stage")
	if n := strings.Count(readFile(t, filepath.Join(tm.state, "calls")), "oc stage whoami"); n != before {
		t.Errorf("a fresh result is checked again: %d, %d", before, n)
	}
	if before < 1 {
		t.Error("the new server was not checked")
	}
}

// A name that becomes another cluster: said each time, applied only by kw sync.
func TestAutosyncHeld(t *testing.T) {
	tm := newTeam(t)
	swapped := strings.NewReplacer("name: stage", "name: lab", "name: lab", "name: stage").Replace(teamList2)
	tm.publish(swapped)
	for _, args := range [][]string{{"list"}, {"shell", "bash", "stage"}, {"shell", "bash"}, {"login", "stage"}} {
		tm.menuRun = drive("q")
		tm.must(t, "", args...)
		if n := strings.Count(tm.stderr.String(), "! Example team not synced: "); n != 1 || !strings.Contains(tm.stderr.String(), "to apply it: kw sync") {
			t.Errorf("%v: %d\n%s", args, n, tm.stderr.String())
		}
		if got := strings.Join(names(t, tm.fixture), ","); got != "stage,lab" || !strings.Contains(tm.h.Read(t, ".kube/config.stage"), "api.stage.") {
			t.Fatalf("%v applied it: %s", args, got)
		}
	}
	tm.must(t, "", "sync")
	if !strings.Contains(tm.h.Read(t, ".kube/config.lab"), "api.stage.") {
		t.Error("kw sync did not apply it")
	}
	if tm.must(t, "", "list"); tm.stderr.Len() != 0 {
		t.Errorf("%s", tm.stderr.String())
	}
}

// A clash is said once, not before each command.
func TestAutosyncClashOnce(t *testing.T) {
	tm := newTeam(t)
	tm.run("import") // dev and prod
	tm.publish(teamList2 + "  - {id: prod-666666, name: other, server: \"https://api.prod.example.com:6443\"}\n")
	tm.must(t, "! Example team: other: ", "list")
	if tm.must(t, "", "list"); tm.stderr.Len() != 0 {
		t.Errorf("again: %s", tm.stderr.String())
	}
	tm.must(t, "other", "sync", "list")
}

// A source that fails, hangs or is down: one line, the command does its work with the
// same exit code, in limited time.
func TestAutosyncBadSource(t *testing.T) {
	timed := func(limit time.Duration, f func()) time.Duration {
		t.Helper()
		start := time.Now()
		f()
		took := time.Since(start)
		if took > limit {
			t.Errorf("took %v, limit %v", took, limit)
		}
		return took
	}
	one := func(tm *team) {
		t.Helper()
		if s := tm.stderr.String(); strings.Count(s, "! Example team not synced: ") != 1 {
			t.Errorf("want one line:\n%s", s)
		}
	}
	tm := newTeam(t)
	tm.publish("oops")
	for _, args := range [][]string{{"list"}, {"shell", "bash", "stage"}, {"login", "stage"}, {"shell", "bash"}} {
		tm.menuRun = drive("q")
		tm.must(t, "", args...)
		one(tm)
	}
	tm.publish(teamList2)

	fast := timed(2*time.Second, func() { tm.must(t, "", "shell", "bash", "stage", "--no-sync") })
	with := timed(2*time.Second, func() { tm.must(t, "", "shell", "bash", "stage") })
	tm.hang.Store(true)
	first := timed(5*time.Second, func() { tm.must(t, "'stage'", "shell", "bash", "stage") })
	one(tm)
	later := timed(2500*time.Millisecond, func() { tm.must(t, "stage", "list") })
	one(tm)
	t.Logf("switch: no sync %v, fast %v, hanging %v, then %v", fast, with, first, later)
	if first < 2*time.Second {
		t.Errorf("given up after %v", first)
	}
	// Closing the menu does not wait for the list.
	tm.menuRun = func(m menu.Model) (menu.Result, error) { return m.Handle("q").Result(), nil }
	timed(time.Second, func() { tm.must(t, "", "shell", "bash") })
	if tm.stderr.Len() != 0 {
		t.Errorf("%s", tm.stderr.String())
	}
	// Enter in the menu does, for a short time.
	tm.menuRun = func(m menu.Model) (menu.Result, error) { return m.Handle("enter").Result(), nil }
	timed(2500*time.Millisecond, func() { tm.must(t, "'stage'", "shell", "bash") })
	one(tm)
	tm.hang.Store(false)
	tm.must(t, "", "list")
	if tm.stderr.Len() != 0 {
		t.Errorf("after it works again: %s", tm.stderr.String())
	}
}

// Several lists that are down take the time of one, and one line.
func TestAutosyncParallel(t *testing.T) {
	tm := newTeam(t)
	tm.publish(strings.NewReplacer("example-team-4m2x8c", "second-team-4m2x8d", "Example team", "Second team", "stage", "stage2", "lab", "lab2").Replace(teamList2))
	tm.must(t, "", "sync", "add", "--yes", tm.url+"?2")
	tm.hang.Store(true)
	start := time.Now()
	tm.must(t, "! Example team, Second team not synced: ", "shell", "bash", "stage")
	if took := time.Since(start); took > 5*time.Second || strings.Count(tm.stderr.String(), "not synced") != 1 {
		t.Errorf("%v\n%s", took, tm.stderr.String())
	}
}

// In the menu: the rows follow, Enter takes the cluster that is shown.
func TestAutosyncMenu(t *testing.T) {
	swapped := strings.NewReplacer("name: stage", "name: two", "name: lab", "name: stage").Replace(teamList2)
	for _, tt := range []struct {
		name, list     string
		selected       string
		keys           []string
		code           int
		stdout, stderr string
	}{
		{"renamed", teamLive, "", []string{"enter"}, 0, "'live'", "→ live"},
		{"cancelled", teamLive, "stage", []string{"q"}, 0, "'live'", "The selected cluster is now live."},
		{"removed", strings.Split(teamList2, "  - {id: lab")[0], "", []string{"2", "q"}, 0, "", ""},
		{"selected removed", strings.Split(teamList2, "  - {id: lab")[0], "lab", []string{"q"}, 0, "none.kubeconfig", "! lab was removed: no longer in the list, Example team"},
		{"name moves on", swapped, "stage", []string{"enter"}, 0, "'stage'", "not synced"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tm := newTeam(t)
			if tt.selected != "" {
				tm.selected(tt.selected)
			}
			tm.publish(tt.list)
			tm.menuRun = drive(tt.keys...)
			code := tm.run("shell", "bash")
			if out := tm.stdout.String(); code != tt.code || !strings.Contains(out, tt.stdout) || tt.stdout == "" && out != "" || !strings.Contains(tm.stderr.String(), tt.stderr) {
				t.Errorf("%d %q\n%s", code, out, tm.stderr.String())
			}
		})
	}
	// All are gone: the rows say so, and nothing can be selected.
	all := newTeam(t)
	all.publish(strings.SplitAfter(teamList2, "clusters:\n")[0] + "  - {id: stage-7k3f9a, state: retired}\n  - {id: lab-2q9d5t, state: retired}\n")
	all.menuRun = func(m menu.Model) (menu.Result, error) {
		res, err := drive("1", "2", "enter")(m)
		if res.Kind != "" {
			t.Errorf("selected %+v", res)
		}
		return res, err
	}
	if all.must(t, "", "shell", "bash"); all.stdout.Len() != 0 {
		t.Errorf("%q", all.stdout.String())
	}
	// Enter before the lists are read: the cluster is found again by its ID.
	tm := newTeam(t)
	tm.publish(teamLive)
	tm.menuRun = func(m menu.Model) (menu.Result, error) { return m.Handle("enter").Result(), nil }
	tm.must(t, "'live'", "shell", "bash")
	// Another terminal has swapped the names while the menu was open.
	tm = newTeam(t)
	tm.menuRun = func(m menu.Model) (menu.Result, error) {
		tm.publish(strings.NewReplacer("name: stage", "name: lab", "name: lab", "name: stage").Replace(teamList2))
		out := tm.stdout.String()
		if code := Run([]string{"sync"}, Env{Environ: tm.h.Environ(), Stdin: strings.NewReader(""), Stdout: &strings.Builder{}, Stderr: &strings.Builder{}, HTTP: tm.http, GOOS: "linux", GOARCH: "amd64"}); code != 0 || out != "" {
			t.Fatal(code, out)
		}
		return m.Handle("enter").Result(), nil
	}
	if tm.must(t, "", "shell", "bash"); !strings.Contains(tm.stdout.String(), "KUBECONFIG='"+tm.kc("lab")) {
		t.Errorf("stage is now lab: %q", tm.stdout.String())
	}
}

// With no clusters but a list, the menu waits for the list.
func TestAutosyncEmptyMenu(t *testing.T) {
	tm := newTeam(t)
	tm.publish(strings.SplitAfter(teamList2, "clusters:\n")[0] + "  - {id: stage-7k3f9a, state: retired}\n  - {id: lab-2q9d5t, state: retired}\n")
	tm.must(t, "", "sync")
	if n := names(t, tm.fixture); len(n) != 0 && n[0] != "" {
		t.Fatal(n)
	}
	tm.publish(teamList2 + "  - {id: new-444444, name: extra, server: \"https://extra.example.com\"}\n")
	tm.menuRun = drive("q")
	tm.must(t, "", "shell", "bash")
	if !strings.Contains(tm.menuFirst, "extra") || strings.Contains(tm.menuFirst, "New cluster") {
		t.Errorf("%s", tm.menuFirst)
	}
}

// Two terminals at once: both end well and the config stays whole.
func TestAutosyncTwoTerminals(t *testing.T) {
	tm := newTeam(t)
	for i := range 5 {
		list := teamList2
		if i%2 == 0 {
			list = teamLive
		}
		tm.publish(list + fmt.Sprintf("  - {id: more-44444%d, name: more%d, server: \"https://more%d.example.com\"}\n", i+2, i, i))
		testutil.SetState(t, tm.state, fmt.Sprintf("more%d", i), "valid") // else its network is diagnosed
		var wg sync.WaitGroup
		for _, args := range [][]string{{"list"}, {"shell", "bash", "lab"}, {"login", "lab"}, {"sync"}} {
			wg.Go(func() {
				var out, errs strings.Builder
				env := Env{Environ: tm.h.Environ(), Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs, HTTP: tm.http, GOOS: "linux", GOARCH: "amd64"}
				if code := Run(args, env); code != 0 {
					t.Errorf("%v: %d %s%s", args, code, out.String(), errs.String())
				}
			})
		}
		wg.Wait()
		if got := strings.Join(names(t, tm.fixture), ","); !strings.HasSuffix(got, fmt.Sprintf("more%d", i)) || strings.Count(got, ",") != 2 {
			t.Errorf("names %s", got)
		}
	}
	tm.must(t, "✓", "config", "check")
}

// The name was typed before the list named another server: no login goes there, and nothing
// is selected, until it is chosen again.
func TestAutosyncNewServerNotUsed(t *testing.T) {
	gke := strings.Replace(teamList2, "server: \"https://lab.example.com\", insecure: true", "server: \"https://127.0.0.1:1\", login: {method: gke}", 1)
	for _, args := range [][]string{{"shell", "bash", "lab"}, {"login", "lab"}} {
		tm := newTeam(t)
		tm.tools(t, "oc", "kubectl", "gke-gcloud-auth-plugin", "gcloud")
		testutil.SetState(t, tm.state, "lab", "valid")
		tm.publish(gke)
		tm.must(t, "", "sync")
		calls := func() string { b, _ := os.ReadFile(filepath.Join(tm.state, "calls")); return string(b) }
		tm.must(t, "lab", "list")
		tm.must(t, "", "list", "lab")
		if strings.Contains(calls(), "lab") || !tm.cluster(t, "lab").Unused {
			t.Fatalf("list used it:\n%s", calls())
		}
		tm.must(t, "", args...)
		if !strings.Contains(calls(), "kubectl lab get") || tm.cluster(t, "lab").Unused {
			t.Fatalf("not chosen:\n%s", tm.config(t))
		}
		if err := os.Remove(filepath.Join(tm.state, "calls")); err != nil {
			t.Fatal(err)
		}
		tm.publish(strings.Replace(gke, "127.0.0.1:1", "127.0.0.1:2", 1))
		code := tm.run(args...)
		errs := tm.stderr.String()
		if code != check.CodeAuth || tm.stdout.String() != "" || !strings.Contains(errs, "~ lab: server https://127.0.0.1:2") || !strings.Contains(errs, "! lab: no login was sent there, and nothing was selected; to use it: kw lab") {
			t.Errorf("%v: %d %q\n%s", args, code, tm.stdout.String(), errs)
		}
		// A login checks the old server while the list is read; that one was chosen.
		if n := strings.Count(calls(), "kubectl lab"); n > 1 || n == 1 && args[0] != "login" || !tm.cluster(t, "lab").Unused {
			t.Errorf("%v: used:\n%s", args, calls())
		}
		tm.must(t, "", args...)
		if !strings.Contains(calls(), "kubectl lab get") {
			t.Errorf("%v: the second time it is not used", args)
		}
	}
}

// Removing clusters shifts the numbers of the others: that is said, once for each.
func TestAutosyncSaysRemoved(t *testing.T) {
	tm := newTeam(t)
	tm.publish(teamList2 + "  - {id: live-444444, name: live, server: \"https://live.example.com\"}\n")
	tm.must(t, "", "sync")
	tm.publish(strings.SplitAfter(teamList2, "clusters:\n")[0] + "  - {id: live-444444, name: live, server: \"https://live.example.com\"}\n")
	tm.selected("stage")
	tm.must(t, "", "list")
	errs := tm.stderr.String()
	if !strings.Contains(errs, "- removed by Example team: lab (numbers may have changed)") || strings.Count(errs, "stage was removed") != 1 {
		t.Errorf("%s", errs)
	}
	if tm.must(t, "", "list", "live"); strings.Contains(tm.stderr.String(), "removed") {
		t.Errorf("again: %s", tm.stderr.String())
	}
	tm.must(t, "removed", "sync", "list")
}

// An import of a list is no choice of its clusters either; a kubeconfig that was there is
// the user's.
func TestImportListUnused(t *testing.T) {
	f := newFixture(t)
	f.h.Write(t, ".kube/config.lab", testutil.KubeConfig("https://lab.example.com"))
	f.must(t, "", "import", "--yes", f.h.Write(t, "team.yaml", teamList2))
	if !f.cluster(t, "stage").Unused || f.cluster(t, "lab").Unused {
		t.Errorf("%s", f.h.Read(t, ".config/kubewarp/config.yaml"))
	}
	if code := f.run("sync", "add", "--yes", "https://t0ken@git.example.com/lists.git"); code == ExitOK || !strings.Contains(f.stderr.String(), "credential helper") || strings.Contains(f.stderr.String(), "t0ken") {
		t.Errorf("%d %s", code, f.stderr.String())
	}
	// An AKS login for another service is not exported.
	f.h.Write(t, ".kube/config.aks", strings.Replace(testutil.KubeConfig("https://aks.example.com"), "user: {}", "user: {exec: {apiVersion: client.authentication.k8s.io/v1beta1, command: kubelogin, args: [get-token, --login, azurecli, --server-id, 797f4846-ba00-4fd7-ba43-dac1f8f63013]}}", 1))
	f.run("import")
	file := filepath.Join(f.h.Dir, "out.yaml")
	f.must(t, "! aks: its login is not in the list: a list can hold only the plain form of an AKS login", "export", file, "aks")
	if !strings.Contains(f.stderr.String(), "sync add") || strings.Contains(readFile(t, file), "login") {
		t.Errorf("%s\n%s", f.stderr.String(), readFile(t, file))
	}
}
