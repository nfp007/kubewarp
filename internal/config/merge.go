// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"bytes"
	"slices"

	"go.yaml.in/yaml/v4"
)

// Keys this version writes. One that is missing in the new config was removed; any other
// key in the file belongs to the user or a newer version and stays.
var (
	rootKeys    = []string{"version", "clusters", "keys", "diagnostics", "sync", "sources"}
	clusterKeys = []string{"name", "type", "color", "trusted", "insecure", "program", "id", "source", "clone", "unused", "description", "labels"}
	sourceKeys  = []string{"id", "from", "branch", "path", "profile", "endpoint", "mode", "deleted"}
	syncKeys    = []string{"mode"}
	diagKeys    = []string{"probeURL", "teleport"}
)

// merge changes the config file old so that it says the same as data, a config as
// marshalled, and leaves everything else in it alone. ok is false if that does not work
// out; the caller then writes data as it is.
func merge(old, data []byte) (merged []byte, ok bool) {
	var was, now yaml.Node
	if yaml.Unmarshal(old, &was) != nil || yaml.Unmarshal(data, &now) != nil ||
		len(was.Content) == 0 || was.Content[0].Kind != yaml.MappingNode {
		return nil, false
	}
	from, to := was.Content[0], now.Content[0]
	keys := slices.Clone(rootKeys)
	for list, known := range map[string][]string{"clusters": clusterKeys, "sources": sourceKeys} {
		a, b := value(from, list), value(to, list)
		if a == nil || b == nil || a.Kind != yaml.SequenceNode {
			continue
		}
		mergeList(a, b, known)
		remove(to, list)
		keys = slices.DeleteFunc(keys, func(k string) bool { return k == list })
	}
	mergeMap(from, to, keys)
	merged, err := yaml.Marshal(&was)
	if err != nil {
		return nil, false
	}
	// Whatever the file looked like (anchors, …), it must now read as the new config.
	c := &Config{}
	if yaml.Unmarshal(merged, c) != nil {
		return nil, false
	}
	check, err := yaml.Marshal(c)
	return merged, err == nil && bytes.Equal(normal(check), normal(data))
}

// normal is a marshalled config as this version writes it.
func normal(data []byte) []byte {
	c := &Config{}
	if yaml.Unmarshal(data, c) != nil {
		return nil
	}
	out, _ := yaml.Marshal(c)
	return out
}

// mergeList makes the list was equal to now. Entries are found by their ID, which stays
// when names change or are swapped, else by name; one with a new name is taken for the one
// it replaces at the same place (renamed).
func mergeList(was, now *yaml.Node, known []string) {
	entries := slices.Clone(was.Content)
	str := func(n *yaml.Node, key string) string {
		if v := value(n, key); v != nil {
			return v.Value
		}
		return ""
	}
	find := func(list []*yaml.Node, n *yaml.Node) *yaml.Node {
		if id := str(n, "id"); id != "" {
			if i := slices.IndexFunc(list, func(e *yaml.Node) bool {
				return str(e, "id") == id && str(e, "source") == str(n, "source")
			}); i >= 0 {
				return list[i]
			}
		}
		// By name only if the IDs do not say that it is another one.
		i := slices.IndexFunc(list, func(e *yaml.Node) bool {
			return str(e, "name") == str(n, "name") && (str(e, "id") == "" || str(n, "id") == "" || str(e, "id") == str(n, "id"))
		})
		if i < 0 {
			return nil
		}
		return list[i]
	}
	if len(entries) == 0 {
		was.Style = now.Style // [] is written in flow style
	}
	out := make([]*yaml.Node, 0, len(now.Content))
	for i, n := range now.Content {
		e := find(entries, n)
		if e == nil && str(n, "id") == "" && len(entries) == len(now.Content) && find(now.Content, entries[i]) == nil {
			e = entries[i]
		}
		if e == nil || e.Kind != yaml.MappingNode {
			out = append(out, n)
			continue
		}
		mergeMap(e, n, known)
		out = append(out, e)
	}
	was.Content = out
}

// mergeMap sets the values of now in was and removes the keys in known that now lacks.
func mergeMap(was, now *yaml.Node, known []string) {
	for _, k := range known {
		v := value(now, k)
		o := value(was, k)
		if v == nil {
			if o != nil && !empty(o) { // an empty one may hold the user's comments
				remove(was, k)
			}
			continue
		}
		if o == nil {
			was.Content = append(was.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: k}, v)
			continue
		}
		if same(o, v) {
			continue
		}
		if k == "diagnostics" && o.Kind == yaml.MappingNode {
			mergeMap(o, v, diagKeys)
			continue
		}
		if k == "sync" && o.Kind == yaml.MappingNode {
			mergeMap(o, v, syncKeys)
			continue
		}
		v.HeadComment, v.LineComment, v.FootComment = o.HeadComment, o.LineComment, o.FootComment
		*o = *v
	}
}

func empty(n *yaml.Node) bool {
	return len(n.Content) == 0 && (n.Value == "" || n.Tag == "!!null" || n.Value == "false")
}

func same(a, b *yaml.Node) bool {
	var x, y any
	if a.Decode(&x) != nil || b.Decode(&y) != nil {
		return false
	}
	p, err1 := yaml.Marshal(x)
	q, err2 := yaml.Marshal(y)
	return err1 == nil && err2 == nil && bytes.Equal(p, q)
}

// value returns the value of key in the mapping n, nil if it has none.
func value(n *yaml.Node, key string) *yaml.Node {
	if i := indexOf(n, key); i >= 0 {
		return n.Content[i+1]
	}
	return nil
}

func remove(n *yaml.Node, key string) {
	if i := indexOf(n, key); i >= 0 {
		n.Content = slices.Delete(n.Content, i, i+2)
	}
}

func indexOf(n *yaml.Node, key string) int {
	if n.Kind != yaml.MappingNode {
		return -1
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return i
		}
	}
	return -1
}
