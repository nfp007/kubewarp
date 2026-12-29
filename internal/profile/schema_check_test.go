// SPDX-License-Identifier: GPL-3.0-or-later

package profile

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"

	"github.com/nfp007/kubewarp/internal/config"
)

// schema is the part of JSON Schema (draft 7) that the published schema uses.
type schema struct {
	t        *testing.T
	root     map[string]any
	patterns map[string]*regexp.Regexp
}

func loadSchema(t *testing.T) schema {
	t.Helper()
	data, err := os.ReadFile("../../docs/cluster-list.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	s := schema{t: t, patterns: map[string]*regexp.Regexp{}}
	if err := json.Unmarshal(data, &s.root); err != nil {
		t.Fatal(err)
	}
	return s
}

// accepts reports whether the schema finds no mistake in the YAML text data.
func (s schema) accepts(data string) bool {
	s.t.Helper()
	var v any
	if err := yaml.Unmarshal([]byte(data), &v); err != nil {
		s.t.Fatalf("%v\n%s", err, data)
	}
	js, err := json.Marshal(v)
	if err != nil {
		s.t.Fatal(err)
	}
	v = nil
	if err := json.Unmarshal(js, &v); err != nil {
		s.t.Fatal(err)
	}
	return s.valid(s.root, v)
}

func (s schema) valid(rule, v any) bool {
	r, ok := rule.(map[string]any)
	if !ok {
		return rule == true
	}
	for k := range r {
		if !s.keyword(r, k, v) {
			return false
		}
	}
	return true
}

func (s schema) keyword(r map[string]any, k string, v any) bool {
	obj, isObj := v.(map[string]any)
	list, isList := v.([]any)
	str, isStr := v.(string)
	size := func() int { return int(r[k].(float64)) }
	each := func(n int, ok func(any) bool) bool {
		found := 0
		for _, o := range r[k].([]any) {
			if ok(o) {
				found++
			}
		}
		return found >= n
	}
	is := func(o any) bool { return s.valid(o, v) }
	switch k {
	case "$schema", "$id", "title", "description", "default", "examples", "definitions", "then", "else":
		return true
	case "$ref":
		return s.valid(s.root["definitions"].(map[string]any)[strings.TrimPrefix(r[k].(string), "#/definitions/")], v)
	case "type":
		kinds, many := r[k].([]any)
		if !many {
			kinds = []any{r[k]}
		}
		kind := map[reflect.Kind]string{reflect.String: "string", reflect.Bool: "boolean", reflect.Float64: "number", reflect.Map: "object", reflect.Slice: "array"}[reflect.ValueOf(v).Kind()]
		return slices.Contains(kinds, any(kind))
	case "const":
		return reflect.DeepEqual(v, r[k])
	case "enum":
		return each(1, func(o any) bool { return reflect.DeepEqual(v, o) })
	case "pattern":
		p := r[k].(string)
		if s.patterns[p] == nil {
			s.patterns[p] = regexp.MustCompile(p)
		}
		return !isStr || s.patterns[p].MatchString(str)
	case "maxLength":
		return !isStr || utf8.RuneCountInString(str) <= size()
	case "minItems":
		return !isList || len(list) >= size()
	case "maxItems":
		return !isList || len(list) <= size()
	case "maxProperties":
		return !isObj || len(obj) <= size()
	case "items":
		return !slices.ContainsFunc(list, func(e any) bool { return !s.valid(r[k], e) })
	case "required":
		return !isObj || each(len(r[k].([]any)), func(o any) bool { _, has := obj[o.(string)]; return has })
	case "dependencies":
		for key, need := range r[k].(map[string]any) {
			if _, has := obj[key]; has && !s.valid(map[string]any{"required": need}, v) {
				return false
			}
		}
		return true
	case "propertyNames":
		for key := range obj {
			if !s.valid(r[k], key) {
				return false
			}
		}
		return true
	case "properties":
		for key, o := range r[k].(map[string]any) {
			if e, has := obj[key]; has && !s.valid(o, e) {
				return false
			}
		}
		return true
	case "additionalProperties":
		known, _ := r["properties"].(map[string]any)
		for key, e := range obj {
			if _, has := known[key]; !has && !s.valid(r[k], e) {
				return false
			}
		}
		return true
	case "allOf":
		return each(len(r[k].([]any)), is)
	case "anyOf":
		return each(1, is)
	case "not":
		return !is(r[k])
	case "if":
		branch := "else"
		if is(r[k]) {
			branch = "then"
		}
		return r[branch] == nil || is(r[branch])
	}
	s.t.Fatalf("this test does not know the schema keyword %q", k)
	return false
}

// The schema and Parse give the same answer. What a schema cannot say, or says on
// purpose in another way, is in docs/teams.md and at the end of this test.
func TestSchemaAnswers(t *testing.T) {
	s := loadSchema(t)
	list := func(cluster string) string {
		return "version: 2\nid: team-222222\nclusters:\n  - {id: a-222222, " + cluster + "}\n"
	}
	named := func(f string) string { return list(`name: a, server: "https://a.example.com", ` + f) }
	openshift := func(f string) string { return list(`name: a, server: "https://api.a.example.com:6443", ` + f) }
	type sample struct {
		data string
		want bool
	}
	samples := map[string]sample{
		"insecure":             {named("insecure: true"), true},
		"insecure false":       {named("insecure: false"), true},
		"insecure word":        {named("insecure: yes"), true},
		"insecure text":        {named(`insecure: "yes"`), true},
		"insecure off":         {named(`insecure: "OFF"`), true},
		"insecure other":       {named("insecure: maybe"), false},
		"insecure quoted true": {named(`insecure: "true"`), false},
		"insecure number":      {named("insecure: 1"), false},
		"insecure and ca":      {named(`insecure: "on", ca: x`), false},
		"no type":              {named("color: red"), true},
		"empty words":          {named(`type: "", color: "", state: ""`), true},
		"type":                 {named("type: k3s"), false},
		"color":                {named("color: Red"), false},
		"state":                {named("state: gone"), false},
		"login":                {named("login: {method: gke}"), true},
		"login, openshift":     {openshift("type: openshift, login: {method: gke}"), false},
		"login, guessed":       {openshift("login: {method: gke}"), false},
		"login, empty type":    {openshift(`type: "", login: {method: gke}`), false},
		"login, kubernetes":    {openshift("type: kubernetes, login: {method: gke}"), true},
		"login, other port":    {list(`name: a, server: "https://api.a.example.com", login: {method: gke}`), true},
		"login, port in path":  {list(`name: a, server: "https://api.a.example.com/x:6443", login: {method: gke}`), true},
		"serverID":             {named("login: {method: aks, serverID: " + aksServerID + "}"), true},
		"serverID capitals":    {named("login: {method: aks, serverID: " + strings.ToUpper(aksServerID) + "}"), true},
		"serverID other":       {named("login: {method: aks, serverID: ce3a7f02-0000-4000-8000-000000000000}"), false},
		"no name":              {list(`server: "https://a"`), false},
		"retired":              {list("state: retired"), true},
	}
	for _, k := range []string{"env", "app/tier", "password-hint", "tokens", "db", "command", "db-password", "API_TOKEN", "tokenfile", "Client-Key-Data", "accesskey", "my.secret", "a b", "-a", ""} {
		samples["label "+k] = sample{named(fmt.Sprintf("labels: {%q: x}", k)), !slices.Contains([]string{"db-password", "API_TOKEN", "tokenfile", "Client-Key-Data", "accesskey", "my.secret", "a b", "-a", ""}, k)}
	}
	for _, n := range []string{"prod", "Prod_1.eu", ".a", "_", "a.lock.b", "block", strings.Repeat("a", maxName)} {
		samples["name "+n] = sample{list(fmt.Sprintf("name: %q, server: \"https://a\"", n)), true}
	}
	for _, n := range []string{"", ".", "..", "-a", "a b", "a/b", "é", "lock", "LOCK", "x.LOCK", "x.lock", strings.Repeat("a", maxName+1)} {
		samples["name "+n] = sample{list(fmt.Sprintf("name: %q, server: \"https://a\"", n)), false}
	}
	for name, c := range samples {
		_, err := Parse([]byte(c.data))
		if strings.Contains(name, "insecure and ca") {
			c.data = strings.ReplaceAll(c.data, `"on"`, "true") // the ca is no certificate: see below
			err = fmt.Errorf("both")
		}
		if got := s.accepts(c.data); got != c.want || (err == nil) != c.want {
			t.Errorf("%s: the schema says %v, kubewarp %v, want %v", name, got, err, c.want)
		}
	}

	// The differences that docs/teams.md names.
	for name, c := range map[string]struct {
		data             string
		schema, kubewarp bool
	}{
		"unknown field":       {named("tier: 1"), false, true},
		"command as name":     {list(`name: List, server: "https://a"`), false, true},
		"number as name":      {list(`name: 1, server: "https://a"`), false, true},
		"no value":            {named("color: "), false, true},
		"empty login field":   {named(`login: {method: eks, cluster: a, region: ""}`), false, true},
		"retired, other name": {list("state: retired, name: a/b"), false, true},
		"name twice":          {list(`name: a, server: "https://a"`) + "  - {id: b-222222, name: a, server: \"https://b\"}\n", true, false},
		"certificate":         {named("ca: x"), true, false},
		"key in a text":       {named(`description: "-----BEGIN PRIVATE KEY-----"`), true, false},
		"IPv6":                {list(`name: a, server: "https://[1:2]"`), true, false},
	} {
		if _, err := Parse([]byte(c.data)); s.accepts(c.data) != c.schema || (err == nil) != c.kubewarp {
			t.Errorf("%s: the schema says %v, kubewarp %v; correct docs/teams.md too", name, s.accepts(c.data), err)
		}
	}
	// "yes" counts as true also where insecure and ca exclude each other.
	for _, v := range []string{"true", "yes", `"ON"`, "y"} {
		if s.accepts(named("ca: x, insecure: " + v)) {
			t.Errorf("ca and insecure: %s accepted", v)
		}
	}
	if !s.accepts(named("ca: x, insecure: no")) {
		t.Error("ca and insecure: no refused")
	}
}

// The patterns for names and servers say what CheckNewName and CheckServer do.
func TestSchemaPatterns(t *testing.T) {
	s := loadSchema(t)
	props := s.root["definitions"].(map[string]any)["cluster"].(map[string]any)["properties"].(map[string]any)
	server := func(v string) {
		t.Helper()
		if got, err := s.valid(props["server"], v), CheckServer(v); got != (err == nil) {
			t.Errorf("server %q: the schema says %v, kubewarp %v", v, got, err)
		}
	}
	for _, v := range []string{
		"https://a", "HTTPS://a", "hTTps://a:6443", "https://a:", "https://:6443", "https://", "https:///x", "https:a", "https:/a", "http://a", " https://a", "https://a ", "https://a\n",
		"https://a/", "https://a/k8s/clusters/c-1", "https://a/x@y", "https://a/x:y", "https://u@a", "https://u:p@a", "https://@a", "https://a?", "https://a#", "https://a?#", "https://a??", "https://a##", "https://a?x", "https://a#x", "https://a/?", "https://a/x?y=z",
		"https://é", "https://a/é", "https://%C3%A9", "https://a%25b", "https://a%41", "https://a%4", "https://a/%41", "https://a/%4", "https://a/%zz", "https://a:b", "https://a:1:2", "https://1.2.3.4:6443",
		"https://[::1]", "https://[::1]:6443", "https://[fe80::1%25eth0]:6443", "https://[::1", "https://::1", "https://[::1]x", "https://a[b]", "https://a]", "https://[]", "https://[g]",
	} {
		server(v)
	}
	for c := range 128 { // every character in the host, the port and the path
		for _, f := range []string{"https://a%cb", "https://a:1%c2", "https://a/b%cc", "https://a%c"} {
			server(strings.ReplaceAll(f, "%c", string(rune(c))))
		}
	}
	rnd := rand.New(rand.NewPCG(1, 2)) // repeatable samples
	pick := func(parts []string, n int) (out string) {
		for range rnd.IntN(n) {
			out += parts[rnd.IntN(len(parts))]
		}
		return out
	}
	for range 5000 {
		server("https://" + pick([]string{"a", "api.", ":", "6443", "/", "?", "#", "@", "%25", "%C3", "%4", "]", "\"", "\\", " ", "~", "&", "é"}, 7))
		name := pick([]string{"a", "Z", "9", ".", "_", "-", "lock", "LOCK", ".lock", " ", "/", "é", "\n"}, 5)
		if got, err := s.valid(props["name"], name), config.CheckNewName(name); got != (err == nil) {
			t.Errorf("name %q: the schema says %v, kubewarp %v", name, got, err)
		}
	}
}
