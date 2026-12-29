// SPDX-License-Identifier: GPL-3.0-or-later

package profile

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/config"
)

// The published schema must say what this package checks: same fields, values and limits.
func TestSchema(t *testing.T) {
	data, err := os.ReadFile("../../docs/cluster-list.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	type object = map[string]any
	var root object
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	at := func(o object, path ...string) any {
		t.Helper()
		var v any = o
		for _, k := range path {
			m, ok := v.(object)
			if !ok || m[k] == nil {
				t.Fatalf("the schema has no %v", path)
			}
			v = m[k]
		}
		return v
	}
	obj := func(o object, path ...string) object {
		t.Helper()
		m, ok := at(o, path...).(object)
		if !ok {
			t.Fatalf("%v is not an object", path)
		}
		return m
	}
	words := func(v any) (out []string) {
		list, _ := v.([]any)
		for _, w := range list {
			s, _ := w.(string)
			out = append(out, s)
		}
		return out
	}
	same := func(what string, got, want []string) {
		t.Helper()
		got, want = slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))
		if !slices.Equal(got, want) {
			t.Errorf("%s: the schema has %v, the code %v", what, got, want)
		}
	}
	keys := func(m object) (out []string) {
		for k := range m {
			out = append(out, k)
		}
		return out
	}
	number := func(what string, got any, want int) {
		t.Helper()
		if got != float64(want) {
			t.Errorf("%s: the schema has %v, the code %d", what, got, want)
		}
	}
	pattern := func(what string, got any, want *regexp.Regexp) {
		t.Helper()
		if got != want.String() {
			t.Errorf("%s: the schema has %v, the code %s", what, got, want)
		}
	}

	cluster, login := obj(root, "definitions", "cluster"), obj(root, "definitions", "login")
	listFields := yamlKeys(reflect.TypeFor[Profile]())
	same("list", keys(obj(root, "properties")), slices.DeleteFunc(listFields, func(k string) bool { return k == "-" }))
	same("cluster", keys(obj(cluster, "properties")), yamlKeys(reflect.TypeFor[Cluster]()))
	same("type", words(at(cluster, "properties", "type", "enum")), append([]string{""}, config.Types...))
	same("color", words(at(cluster, "properties", "color", "enum")), append([]string{""}, config.Colors...))
	same("state", words(at(cluster, "properties", "state", "enum")), []string{"", StateActive, StateRetired})

	number("version", at(root, "properties", "version", "const"), CurrentVersion)
	number("clusters", at(root, "properties", "clusters", "maxItems"), maxClusters)
	number("requires", at(root, "properties", "requires", "maxItems"), len(features))
	number("list id", at(root, "properties", "id", "maxLength"), config.MaxID)
	number("id", at(cluster, "properties", "id", "maxLength"), config.MaxID)
	number("name", at(cluster, "properties", "name", "maxLength"), maxName)
	number("labels", at(cluster, "properties", "labels", "maxProperties"), maxLabels)
	number("ca", at(cluster, "properties", "ca", "maxLength"), MaxCA)
	pattern("label", at(cluster, "properties", "labels", "propertyNames", "pattern"), labelRE)
	pattern("label value", at(cluster, "properties", "labels", "additionalProperties", "pattern"), valueRE)

	pattern("label secret", at(cluster, "properties", "labels", "propertyNames", "not", "pattern"),
		regexp.MustCompile(anyCase(strings.TrimPrefix(secretKeyRE.String(), "(?i)"))))

	var methods []string
	rules, _ := at(login, "allOf").([]any)
	for _, r := range rules {
		rule, _ := r.(object)
		m, _ := at(rule, "if", "properties", "method", "const").(string)
		methods = append(methods, m)
		props := obj(rule, "then", "properties")
		names, need := []string{"method"}, []string{"method"}
		for _, f := range loginFields[m] {
			names = append(names, f.name)
			if f.need {
				need = append(need, f.name)
			}
			switch f.name {
			case "serverID": // one value only
				pattern(f.name, at(props, f.name, "pattern"), regexp.MustCompile("^"+anyCase(aksServerID)+"$"))
				if at(props, f.name, "default") != aksServerID {
					t.Errorf("%s: wrong serverID", m)
				}
			case "scopes":
				number("scopes", at(props, f.name, "maxItems"), maxScopes)
				pattern("scopes", at(props, f.name, "items", "pattern"), f.re)
			default:
				pattern(m+" "+f.name, at(props, f.name, "pattern"), f.re)
			}
		}
		same(m, keys(props), names)
		same(m+" required", words(at(rule, "then", "required")), need)
	}
	var known []string
	for m := range loginFields {
		known = append(known, m)
	}
	same("methods", methods, known)
	same("method", words(at(login, "properties", "method", "enum")), known)
}

// anyCase returns the pattern s for small and capital letters: the patterns of JSON Schema
// have no (?i).
func anyCase(s string) string {
	return regexp.MustCompile("[a-z]").ReplaceAllStringFunc(s, func(c string) string { return "[" + strings.ToUpper(c) + c + "]" })
}
