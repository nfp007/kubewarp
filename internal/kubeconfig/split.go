// SPDX-License-Identifier: GPL-3.0-or-later

package kubeconfig

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Part is one cluster with one login, taken out of a kubeconfig that holds several.
type Part struct {
	Name     string // suggestion for a short name; not unique, may be empty
	UserName string // the login's name, shortened, to tell parts of one cluster apart
	Info     Info
	Contexts []string // the contexts it stands for: they differ only in the namespace
	NoLogin  bool     // it has no credentials
	Missing  string   // a file it needs that does not exist
	Problem  string   // why it cannot be used; Data is nil then
	Data     []byte   // a kubeconfig with nothing but this cluster and login

	user  *yaml.Node
	login any // user, decoded: written differently it is still the same
}

const (
	maxSplitSize  = 16 << 20
	maxSplitNodes = 1 << 20 // after aliases are replaced: a small file can hold huge ones
)

// IsKubeconfig reports whether data is a kubeconfig, also one without a kind.
func IsKubeconfig(data []byte) bool {
	var f struct {
		Kind     string    `yaml:"kind"`
		Contexts yaml.Node `yaml:"contexts"`
	}
	return yaml.Unmarshal(data, &f) == nil && (f.Kind == "Config" || f.Contexts.Kind != 0)
}

// Split takes the kubeconfig at path apart: one part per cluster and login, in the order
// of the contexts. It only reads. A context that cannot be used becomes a part with a
// Problem, so one broken entry does not hide the others.
func Split(path string) ([]Part, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > maxSplitSize {
		return nil, fmt.Errorf("%s is too large for a kubeconfig", path)
	}
	data, err := os.ReadFile(path) //nolint:gosec // a file the user chose
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, fmt.Errorf("%s: empty kubeconfig", path)
	}
	budget := maxSplitNodes
	root, err := expand(doc.Content[0], &budget)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(abs)
	clusters, users := entries(root, "clusters", "cluster"), entries(root, "users", "user")
	current := ""
	if n := mapValue(root, "current-context"); n != nil {
		current = n.Value
	}

	// The clients look for relative paths next to the kubeconfig, and the parts go elsewhere.
	for _, e := range slices.Concat(clusters, users) {
		for _, n := range files(e.body, e.body) {
			if !filepath.IsAbs(n.Value) {
				n.Value = filepath.Join(dir, n.Value)
			}
		}
		if n := mapValue(mapValue(e.body, "exec"), "command"); n != nil && !filepath.IsAbs(n.Value) && strings.Contains(n.Value, "/") {
			n.Value = filepath.Join(dir, n.Value)
		}
	}

	var parts []Part
	index := map[string]int{} // cluster and login → parts
	for _, c := range entries(root, "contexts", "context") {
		cname, uname := str(c.body, "cluster"), str(c.body, "user")
		cl, user := find(clusters, cname), find(users, uname)
		if cl == nil {
			parts = append(parts, Part{
				Name: shortName(c.name, ""), Contexts: []string{c.name},
				Problem: fmt.Sprintf("its cluster %q is not in the file", cname),
			})
			continue
		}
		if user == nil {
			user = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		id, err := yaml.Marshal([]*yaml.Node{cl, user})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		i, seen := index[string(id)]
		if seen {
			parts[i].Contexts = append(parts[i].Contexts, c.name)
			if c.name != current { // the current one's namespace wins, else the first's
				continue
			}
		} else {
			i = len(parts)
			index[string(id)] = i
			parts = append(parts, Part{Contexts: []string{c.name}})
		}
		p := newPart(c.name, cname, uname, c.body, cl, user)
		p.Contexts = parts[i].Contexts
		parts[i] = p
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("%s: the kubeconfig has no contexts", path)
	}
	return parts, nil
}

func newPart(context, cluster, user string, ctxBody, clBody, userBody *yaml.Node) Part {
	p := Part{UserName: shortUser(user), NoLogin: len(userBody.Content) == 0, user: userBody}
	_ = userBody.Decode(&p.login) // nil if it is broken
	for _, n := range files(clBody, userBody) {
		if _, err := os.Stat(n.Value); err != nil && p.Missing == "" {
			p.Missing = n.Value
		}
	}
	doc := mapping(
		"apiVersion", scalar("v1"),
		"kind", scalar("Config"),
		"clusters", list(mapping("name", scalar(cluster), "cluster", clBody)),
		"contexts", list(mapping("name", scalar(context), "context", ctxBody)),
		"current-context", scalar(context),
		"users", list(mapping("name", scalar(user), "user", userBody)),
	)
	data, err := yaml.Marshal(doc)
	if err == nil {
		p.Info, err = parse(data)
	}
	p.Name = shortName(context, p.Info.Server)
	if err != nil {
		p.Problem = lineRE.ReplaceAllString(err.Error(), "") // its lines are not those of the file
		return p
	}
	p.Data = data
	return p
}

// SameLogin reports whether p and q have the same credentials.
func (p Part) SameLogin(q Part) bool {
	return p.NoLogin == q.NoLogin && p.login != nil && reflect.DeepEqual(p.login, q.login)
}

// Current returns the part of the kubeconfig at path that its current context uses.
func Current(path string) (Part, error) {
	info, err := Read(path)
	if err != nil {
		return Part{}, err
	}
	parts, err := Split(path)
	if err != nil {
		return Part{}, err
	}
	for _, p := range parts {
		if slices.Contains(p.Contexts, info.Context) {
			return p, nil
		}
	}
	return Part{}, fmt.Errorf("%s: no context %q", path, info.Context)
}

// SetLogin replaces the login of the current context in path by that of p and leaves
// everything else as it is. The server must still be p's: a login goes to no other one.
func SetLogin(path string, p Part) error {
	return editFile(path, func(root *yaml.Node, info Info) error {
		if info.Server != p.Info.Server {
			return fmt.Errorf("%s has another server by now: %s", path, info.Server)
		}
		users := mapValue(root, "users")
		if users == nil || users.Kind != yaml.SequenceNode {
			users = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			setValue(root, "users", users)
		}
		entry := mapping("name", scalar(info.User), "user", p.user)
		i := slices.IndexFunc(users.Content, func(e *yaml.Node) bool { return str(e, "name") == info.User })
		if i < 0 {
			users.Content = append(users.Content, entry)
		} else {
			users.Content[i] = entry
		}
		users.Style &^= yaml.FlowStyle
		// With the name of the login a later import finds it again. A user that other
		// contexts may share keeps its name, and so does one if an unused entry has the new
		// name already: the clients refuse a file with two users of one name.
		name := p.Info.User
		taken := func() bool {
			return slices.ContainsFunc(users.Content, func(e *yaml.Node) bool { return e != entry && str(e, "name") == name })
		}
		if info.Contexts != 1 || name == "" || info.User != "" && taken() {
			return nil
		}
		for i := 2; taken(); i++ { // the context has no user whose name could stay
			name = p.Info.User + "-" + strconv.Itoa(i)
		}
		for _, c := range entries(root, "contexts", "context") {
			setValue(c.body, "user", scalar(name))
		}
		setValue(entry, "name", scalar(name))
		return nil
	})
}

// setValue sets key in the mapping m.
func setValue(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, scalar(key), v)
}

// files returns the values that name files.
func files(cluster, user *yaml.Node) []*yaml.Node {
	var out []*yaml.Node
	for _, n := range []*yaml.Node{
		mapValue(cluster, "certificate-authority"),
		mapValue(user, "client-certificate"), mapValue(user, "client-key"), mapValue(user, "tokenFile"),
	} {
		if n != nil && n.Value != "" {
			out = append(out, n)
		}
	}
	return out
}

// expand copies n with every alias replaced by what it stands for, so that parts of the
// document can be written on their own.
func expand(n *yaml.Node, budget *int) (*yaml.Node, error) {
	if *budget--; *budget < 0 {
		return nil, errors.New("too many YAML aliases")
	}
	if n.Kind == yaml.AliasNode {
		return expand(n.Alias, budget)
	}
	out := *n
	out.Anchor, out.Content = "", nil
	out.HeadComment, out.LineComment, out.FootComment = "", "", ""
	for _, c := range n.Content {
		e, err := expand(c, budget)
		if err != nil {
			return nil, err
		}
		out.Content = append(out.Content, e)
	}
	return &out, nil
}

type namedEntry struct {
	name string
	body *yaml.Node
}

// entries reads a list of {name: …, <key>: {…}}. A missing body is an empty one.
func entries(root *yaml.Node, listKey, key string) []namedEntry {
	l := mapValue(root, listKey)
	if l == nil || l.Kind != yaml.SequenceNode {
		return nil
	}
	var out []namedEntry
	for _, e := range l.Content {
		body := mapValue(e, key)
		if body == nil || body.Kind != yaml.MappingNode {
			body = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		out = append(out, namedEntry{str(e, "name"), body})
	}
	return out
}

func find(list []namedEntry, name string) *yaml.Node {
	i := slices.IndexFunc(list, func(e namedEntry) bool { return e.name == name })
	if i < 0 {
		return nil
	}
	return list[i].body
}

func str(m *yaml.Node, key string) string {
	if n := mapValue(m, key); n != nil && n.Kind == yaml.ScalarNode && n.Tag != "!!null" {
		return n.Value
	}
	return ""
}

func scalar(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
}

func list(n *yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{n}}
}

// mapping takes keys (string) and values (*yaml.Node) in turn.
func mapping(kv ...any) *yaml.Node {
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, v := range kv {
		switch v := v.(type) {
		case string:
			m.Content = append(m.Content, scalar(v))
		case *yaml.Node:
			m.Content = append(m.Content, v)
		}
	}
	return m
}

var (
	lineRE   = regexp.MustCompile(`^yaml: .*?line \d+: `)
	eksctlRE = regexp.MustCompile(`^(.+)\.[a-z]+(-[a-z]+)+-\d+\.eksctl\.io$`)
	otherRE  = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// shortName makes a cluster name out of what the tools of the providers generate.
func shortName(context, server string) string {
	name := context
	switch {
	case strings.HasPrefix(name, "arn:"): // arn:aws:eks:<region>:<account>:cluster/<name>
		name = name[strings.LastIndexByte(name, '/')+1:]
	case strings.HasPrefix(name, "gke_"): // gke_<project>_<zone>_<name>
		name = name[strings.LastIndexByte(name, '_')+1:]
	case strings.Count(name, "/") >= 2: // oc login: <namespace>/<host with dashes>:<port>/<user>
		if n := hostName(server); n != "" {
			name = n
		} else {
			name = strings.Split(name, "/")[1]
		}
	case strings.Contains(name, "@"): // <user>@<cluster>
		name = name[strings.LastIndexByte(name, '@')+1:]
	}
	if m := eksctlRE.FindStringSubmatch(name); m != nil {
		name = m[1]
	}
	return tidy(name)
}

// hostName is the part of an API server's host that names the cluster:
// api.<name>.<domain>.
func hostName(server string) string {
	u, err := url.Parse(server)
	if err != nil {
		return ""
	}
	h := u.Hostname()
	if net.ParseIP(h) != nil {
		return h
	}
	h = strings.TrimPrefix(h, "api.")
	h, _, _ = strings.Cut(h, ".")
	return h
}

// shortUser drops the cluster that oc and others add to a user name.
func shortUser(s string) string {
	s, _, _ = strings.Cut(s, "/")
	s, _, _ = strings.Cut(s, "@")
	return tidy(s)
}

func tidy(s string) string { return strings.Trim(otherRE.ReplaceAllString(s, "-"), "-.") }
