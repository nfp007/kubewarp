// SPDX-License-Identifier: GPL-3.0-or-later

//go:build e2e && linux

package e2e

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
)

// TestRandom changes the list, the user's side and the server at random and compares the
// result with a simple model. KUBEWARP_E2E_SEED repeats one run; KUBEWARP_E2E_SEEDS and
// KUBEWARP_E2E_STEPS set how many runs there are and how long they are.
func TestRandom(t *testing.T) {
	t.Parallel()
	number := func(name string, def int) int {
		if n, err := strconv.Atoi(os.Getenv(name)); err == nil {
			return n
		}
		return def
	}
	first := uint64(time.Now().UnixNano()) % 1_000_000_000
	seeds := number("KUBEWARP_E2E_SEEDS", 8)
	if n := number("KUBEWARP_E2E_SEED", -1); n >= 0 {
		first, seeds = uint64(n), 1
	}
	for i := range seeds {
		seed := first + uint64(i)
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, seed)
			steps := number("KUBEWARP_E2E_STEPS", 60)
			for step := range steps {
				w.step()
				if t.Failed() {
					t.Fatalf("step %d; repeat with KUBEWARP_E2E_SEED=%d KUBEWARP_E2E_STEPS=%d mise run e2e; what happened:\n%s",
						step, seed, steps, strings.Join(w.log[max(0, len(w.log)-25):], "\n"))
				}
			}
			t.Logf("seed %d: %d steps, %d changes, %.1f team clusters on average, %d kills in the middle of a write",
				seed, steps, w.changes, float64(w.size)/float64(steps), w.midway)
		})
	}
}

// entry is a cluster of the list.
type entry struct {
	id, name, typ, color, desc, server string
	ca                                 int // 0: none
	insecure                           bool
}

func (e entry) yaml(cas [][]byte) string {
	more := []string{"server: " + e.server, "color: " + e.color}
	if e.desc != "" {
		more = append(more, "description: "+e.desc)
	}
	if e.ca > 0 {
		more = append(more, caField(cas[e.ca-1]))
	}
	if e.insecure {
		more = append(more, "insecure: true")
	}
	return strings.Replace(c(e.id, e.name, more...), "type: kubernetes", "type: "+e.typ, 1)
}

// world is the model: the list, and what the user did.
type world struct {
	*member
	r       *rand.Rand
	cas     [][]byte
	list    []entry
	retired []string
	gone    []entry // for a return
	next    int
	midway  int // kills in the middle of a write
	changes int // clusters that syncs changed
	size    int // clusters of the list, added up over all steps
	log     []string

	// By ID of the cluster. was is what the last applied list said.
	was     map[string]entry
	color   map[string]string // chosen by the user
	named   map[string]string
	edited  map[string]bool // the server, by hand
	deleted map[string]bool
	lostNow bool // the state, since the last sync: what the user chose does not count then
}

var (
	names   = strings.Fields("a b c d e f g h A own1 own2")
	servers = strings.Fields("s1 s2 s3 s4 s5 s6 s7 s8 s9 own1 own2")
)

func pick[T any](r *rand.Rand, from []T) T { return from[r.IntN(len(from))] }

func (w *world) note(format string, a ...any) { w.log = append(w.log, fmt.Sprintf(format, a...)) }

func newWorld(t *testing.T, seed uint64) *world {
	t.Helper()
	w := &world{
		r: rand.New(rand.NewPCG(seed, 1)), was: map[string]entry{},
		color: map[string]string{}, named: map[string]string{}, edited: map[string]bool{}, deleted: map[string]bool{},
	}
	for i := range 2 {
		a, err := newAuthority(fmt.Sprintf("CA %d", i))
		if err != nil {
			t.Fatal(err)
		}
		w.cas = append(w.cas, a.pem)
	}
	w.add()
	w.member = follow(t, w.list[0].yaml(w.cas))
	w.applied()
	return w
}

func (w *world) text() string {
	out := head
	for _, e := range w.list {
		out += e.yaml(w.cas)
	}
	for _, id := range w.retired {
		out += "  - {id: " + id + "-222222, state: retired}\n"
	}
	return out
}

func (w *world) server() string { return "https://" + pick(w.r, servers) + ".example.com" }

// freeName is a name no other cluster of the list has, whatever the case.
func (w *world) freeName() string {
	for {
		n := pick(w.r, names)
		if !slices.ContainsFunc(w.list, func(e entry) bool { return strings.EqualFold(e.name, n) }) {
			return n
		}
	}
}

func (w *world) add() {
	e := entry{typ: "kubernetes", color: pick(w.r, config.Colors), server: w.server()}
	if len(w.gone) > 0 && w.r.IntN(2) == 0 { // back again
		i := w.r.IntN(len(w.gone))
		e = w.gone[i]
		w.gone = slices.Delete(w.gone, i, i+1)
		w.retired = slices.DeleteFunc(w.retired, func(id string) bool { return id == e.id })
	} else {
		w.next++
		e.id = fmt.Sprintf("n%d", w.next)
	}
	e.name = w.freeName()
	w.list = append(w.list, e)
	w.note("list: add %s %s %s", e.id, e.name, e.server)
}

func (w *world) changeList() {
	if len(w.list) < 2 || len(w.list) < 6 && w.r.IntN(4) == 0 {
		w.add()
		return
	}
	i := w.r.IntN(len(w.list))
	e := &w.list[i]
	switch w.r.IntN(12) {
	case 0, 1:
		if w.r.IntN(2) == 0 {
			w.retired = append(w.retired, e.id)
		}
		w.note("list: remove %s %s", e.id, e.name)
		w.gone = append(w.gone, *e)
		w.list = slices.Delete(w.list, i, i+1)
	case 2, 3:
		j := (i + 1 + w.r.IntN(len(w.list)-1)) % len(w.list)
		e.name, w.list[j].name = w.list[j].name, e.name
		w.note("list: swap the names of %s and %s", e.id, w.list[j].id)
	case 4, 5:
		e.name = w.freeName()
		w.note("list: %s is called %s", e.id, e.name)
	case 6, 7:
		e.server = w.server()
		w.note("list: %s is at %s", e.id, e.server)
	case 8:
		e.color = pick(w.r, config.Colors)
		w.note("list: %s is %s", e.id, e.color)
	case 9:
		if e.ca = w.r.IntN(3); e.ca > 0 {
			e.insecure = false
		}
		w.note("list: %s has CA %d", e.id, e.ca)
	case 10:
		if e.insecure = !e.insecure; e.insecure {
			e.ca = 0
		}
		w.note("list: %s insecure %v", e.id, e.insecure)
	case 11:
		e.desc = pick(w.r, []string{"", "one", "two"})
		e.typ = pick(w.r, config.Types)
		w.r.Shuffle(len(w.list), func(a, b int) { w.list[a], w.list[b] = w.list[b], w.list[a] })
		w.note("list: other order, type and description")
	}
}

func short(id string) string { return strings.TrimSuffix(id, "-222222") }

func (w *world) must0(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

// changeLocal does something that users do.
func (w *world) changeLocal() {
	if !w.whole() { // the user deleted a file a moment ago
		return
	}
	var team []config.Cluster
	all := w.cfg().Clusters
	for _, cl := range all {
		if cl.Source != "" {
			team = append(team, cl)
		}
	}
	op := w.r.IntN(12)
	if len(w.deleted) > 0 && (len(team) == 0 || len(w.deleted) > 2 || op == 7) {
		w.restore()
		return
	}
	if len(w.locals) < 4 && (op < 2 || len(team) == 0) {
		name, server := pick(w.r, names), pick(w.r, servers)+".example.com"
		if w.store.CheckNewName(name) == nil {
			w.note("user: own cluster %s at %s", name, server)
			w.local(name, server)
		}
		return
	}
	if op < 2 || op == 10 || len(team) == 0 {
		own := slices.Sorted(maps.Keys(w.locals))
		if len(own) > 1 {
			name := pick(w.r, own)
			w.note("user: delete the own cluster %s", name)
			w.lost(name)
			w.must0(w.store.Delete(name))
			delete(w.locals, name)
		}
		return
	}
	cl := pick(w.r, team)
	id := short(cl.ID)
	switch op {
	case 2, 3, 4:
		if w.login(cl.Name) {
			w.note("user: login to %s", cl.Name)
		}
	case 5:
		color := pick(w.r, config.Colors)
		w.note("user: %s is %s", cl.Name, color)
		w.must0(w.store.SetColor(cl.Name, color))
		if delete(w.color, id); color != w.was[id].color && !w.lostNow {
			w.color[id] = color
		}
	case 6:
		name := pick(w.r, names)
		if w.store.CheckNewName(name) != nil {
			return
		}
		w.note("user: rename %s to %s", cl.Name, name)
		w.must0(w.store.Rename(cl.Name, name))
		if delete(w.named, id); name != w.was[id].name && !w.lostNow {
			w.named[id] = name
		}
	case 7:
		w.note("user: delete %s", cl.Name)
		w.lost(cl.Name)
		w.must0(w.store.Delete(cl.Name))
		w.deleted[id] = true
		w.forget(id)
	case 8:
		server := w.server()
		data, was := w.file(cl.Name), w.info(cl.Name).Server
		if server == was {
			return
		}
		w.note("user: edit %s to %s", cl.Name, server)
		w.lost(cl.Name)
		data = loginRE.ReplaceAllString(strings.Replace(data, was, server, 1), "x")
		data = strings.Replace(data, "user: {token: x}", "user: {}", 1)
		w.h.Write(w.t, ".kube/config."+cl.Name, data)
		w.edited[id] = true
	case 9:
		w.note("user: delete the file of %s", cl.Name)
		w.lost(cl.Name)
		w.must0(os.Remove(w.p.KubeConfig(cl.Name)))
	case 11:
		w.note("the state is lost")
		w.must0(os.RemoveAll(w.p.SyncDir()))
		clear(w.color) // without it, the list applies again
		clear(w.named)
		w.lostNow = true
	}
}

// restore brings back a cluster of the list that the user had deleted.
func (w *world) restore() {
	w.t.Helper()
	id := pick(w.r, slices.Sorted(maps.Keys(w.deleted)))
	w.note("user: restore %s", id)
	w.publish(w.text())
	w.must([]string{"sync", "restore", id + "-222222"})
	delete(w.deleted, id)
	w.applied()
}

func (w *world) forget(id string) {
	delete(w.color, id)
	delete(w.named, id)
	delete(w.edited, id)
}

func (w *world) step() {
	w.t.Helper()
	for range 1 + w.r.IntN(3) {
		w.changeLocal()
	}
	for range w.r.IntN(4) {
		w.changeList()
	}
	w.publish(w.text())
	switch w.r.IntN(10) {
	case 0: // the server has a bad day
		if !w.whole() {
			break
		}
		bad := pick(w.r, []string{"401", "403", "404", "500", "http", "", "", ""})
		w.note("server: bad answer %q", bad)
		if w.mode(bad); bad == "" {
			w.publish(pick(w.r, []string{"", "<html>", w.text() + "  - {", w.text() + w.list[0].yaml(w.cas), head}))
		}
		w.fails("✗ ")
		w.mode("")
		w.publish(w.text())
	case 1, 2:
		if w.killed(time.Duration(w.r.IntN(1500)) * time.Microsecond) {
			w.midway++
			w.note("killed in the middle of a sync")
		}
		// And then the list changes again; what the user chose makes that too much for the model.
		if len(w.color)+len(w.named)+len(w.edited) == 0 && w.r.IntN(2) == 0 {
			w.changeList()
			w.publish(w.text())
		}
	case 3:
		w.note("three syncs at once")
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() {
				if out, err := w.cmd("sync").CombinedOutput(); err != nil {
					w.t.Errorf("%v\n%s", err, out)
				}
			})
		}
		wg.Wait()
	}
	before := w.snapshot()
	w.must([]string{"sync", "--dry-run"})
	if w.snapshot() != before {
		w.t.Error("a dry run changed something")
	}
	promised := strings.ReplaceAll(w.out, "would change", "✓ changed")
	w.must([]string{"sync"})
	w.note("%s", w.out)
	if got, want := changesIn(w.out), changesIn(promised); got != want {
		w.t.Errorf("the dry run said\n%s\nthe sync did\n%s", want, got)
	}
	w.changes += len(regexp.MustCompile(`(?m)^  [+~-] `).FindAllString(w.out, -1))
	w.check()
	w.applied()
	for _, cl := range w.cfg().Clusters {
		if cl.Source != "" {
			w.size++
		}
	}
	if w.r.IntN(3) == 0 {
		before = w.snapshot()
		w.must([]string{"sync"})
		if w.snapshot() != before || changesIn(w.out) != changesIn(clashesOnly(w.out)) {
			w.t.Errorf("a second sync changed something:\n%s", w.out)
		}
	}
}

// changesIn returns the lines about clusters.
func changesIn(out string) string {
	var lines []string
	for l := range strings.Lines(out) {
		if t := strings.TrimSpace(l); strings.HasPrefix(l, "  ") && strings.ContainsAny(t[:1], "+-~!") {
			lines = append(lines, t)
		}
	}
	return strings.Join(lines, "\n")
}

func clashesOnly(out string) string {
	var lines []string
	for l := range strings.Lines(out) {
		if strings.HasPrefix(l, "  ! ") {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "")
}

// applied compares the clusters with the list. Where they differ, the user must have done
// something, and a line must say so.
func (w *world) applied() {
	w.t.Helper()
	if w.t.Failed() {
		return
	}
	bad := func(format string, a ...any) { w.t.Helper(); w.t.Errorf(format+"\n%s", append(a, w.out)...) }
	clash := func(name string) bool { return strings.Contains(w.out, "\n  ! "+name+": ") }
	cfg := w.cfg()
	have := map[string]config.Cluster{}
	for _, cl := range cfg.Clusters {
		if cl.Source != "" {
			have[short(cl.ID)] = cl
		}
	}
	for id, cl := range have {
		if !slices.ContainsFunc(w.list, func(e entry) bool { return e.id == id }) {
			bad("%s (%s) is not in the list any more", cl.Name, id)
		}
	}
	// taken: another cluster has the name.
	taken := func(name, id string) bool {
		return slices.ContainsFunc(cfg.Clusters, func(cl config.Cluster) bool {
			return strings.EqualFold(cl.Name, name) && (cl.Source == "" || short(cl.ID) != id)
		})
	}
	for _, chosen := range []map[string]string{w.color, w.named} {
		maps.DeleteFunc(chosen, func(id, _ string) bool {
			return !slices.ContainsFunc(w.list, func(e entry) bool { return e.id == id })
		})
	}
	maps.DeleteFunc(w.edited, func(id string, _ bool) bool {
		return !slices.ContainsFunc(w.list, func(e entry) bool { return e.id == id })
	})
	now := map[string]entry{}
	for _, e := range w.list {
		cl, ok := have[e.id]
		if !ok {
			ownServer := slices.ContainsFunc(cfg.Clusters, func(cl config.Cluster) bool {
				return cl.Source == "" && kubeconfig.SameServer(w.info(cl.Name).Server, e.server)
			})
			if !w.deleted[e.id] && (!clash(e.name) || !ownServer && !taken(e.name, e.id)) {
				bad("%s (%s) is missing", e.name, e.id)
			}
			w.forget(e.id)
			continue
		}
		if w.deleted[e.id] {
			bad("%s was deleted by the user and is back", e.name)
		}
		info := w.info(cl.Name)
		if cl.Type != e.typ || cl.Description != e.desc {
			bad("%s: %+v, the list has %+v", cl.Name, cl, e)
		}
		if want := w.color[e.id]; want != "" && cl.ColorOf() != want || want == "" && cl.ColorOf() != e.color {
			bad("%s is %s, the list has %s, the user chose %q", cl.Name, cl.ColorOf(), e.color, want)
		}
		if w.color[e.id] == e.color {
			delete(w.color, e.id)
		}
		switch want := w.named[e.id]; {
		case want != "" && cl.Name != want:
			bad("%s is no longer called %s, which the user chose", cl.Name, want)
		case want == "" && cl.Name != e.name && (!clash(cl.Name) || !taken(e.name, e.id)):
			bad("%s is not called %s", cl.Name, e.name)
		case want == "" && cl.Name != e.name:
			e.name = cl.Name // tried again until the name is free
		case want == e.name:
			delete(w.named, e.id)
		}
		same := kubeconfig.SameServer(info.Server, e.server) && info.Insecure == e.insecure && (e.ca == 0 || strings.Contains(string(info.CAData), string(w.cas[e.ca-1])))
		if !same && (!w.edited[e.id] || !clash(cl.Name)) {
			bad("%s: server %s insecure %v, the list has %+v", cl.Name, info.Server, info.Insecure, e)
		}
		if same {
			delete(w.edited, e.id)
		}
		now[e.id] = e
	}
	w.was, w.lostNow = now, false
}

// whole reports whether every cluster has its kubeconfig.
func (w *world) whole() bool {
	return !slices.ContainsFunc(w.cfg().Clusters, func(cl config.Cluster) bool {
		_, err := os.Stat(w.p.KubeConfig(cl.Name))
		return err != nil
	})
}
