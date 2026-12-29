// SPDX-License-Identifier: GPL-3.0-or-later

package kubeconfig

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"

	"go.yaml.in/yaml/v4"
)

// Versions of the interface between the clients and a login program.
const (
	ExecV1      = "client.authentication.k8s.io/v1"
	ExecV1beta1 = "client.authentication.k8s.io/v1beta1"
)

// Exec is a login program (exec plugin) as a kubeconfig describes it, with all fields.
type Exec struct {
	APIVersion         string    `yaml:"apiVersion"`
	Command            string    `yaml:"command"`
	Args               []string  `yaml:"args,omitempty"`
	Env                []ExecVar `yaml:"env,omitempty"`
	InstallHint        string    `yaml:"installHint,omitempty"`
	InteractiveMode    string    `yaml:"interactiveMode,omitempty"`
	ProvideClusterInfo bool      `yaml:"provideClusterInfo,omitempty"`
}

// ExecVar is a variable in the environment of a login program.
type ExecVar struct {
	Name  string `yaml:"name"`
	Value string `yaml:"value"`
}

// Same reports whether e and o are the same. Only the text for the case that the program
// is missing may differ. nil is never the same as anything, not even nil.
func (e *Exec) Same(o *Exec) bool {
	mode := func(e *Exec) string {
		if e.InteractiveMode == "" && e.APIVersion == ExecV1beta1 {
			return "IfAvailable" // the default of the clients
		}
		return e.InteractiveMode
	}
	return e != nil && o != nil && e.APIVersion == o.APIVersion && e.Command == o.Command && slices.Equal(e.Args, o.Args) &&
		slices.Equal(e.Env, o.Env) && mode(e) == mode(o) && e.ProvideClusterInfo == o.ProvideClusterInfo
}

// Login is what the user entry of the current context holds.
type Login struct {
	Empty bool // nothing
	// Exec is set if it holds a login program and nothing else that this package knows
	// nothing of. Empty and Exec unset: a token, a certificate, or anything else.
	Exec *Exec
}

// ReadLogin returns the login of the current context in path.
func ReadLogin(path string) (Login, error) {
	data, err := os.ReadFile(path) //nolint:gosec // one of kubewarp's kubeconfigs
	if err != nil {
		return Login{}, err
	}
	info, err := parse(data)
	if err != nil {
		return Login{}, fmt.Errorf("%s: %w", path, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return Login{}, fmt.Errorf("%s: %w", path, err)
	}
	return loginOf(doc.Content[0], info.User), nil
}

func loginOf(root *yaml.Node, user string) Login {
	l := mapValue(root, "users")
	if l == nil {
		return Login{Empty: true}
	}
	for _, e := range l.Content {
		if str(e, "name") != user {
			continue
		}
		body := mapValue(e, "user")
		if body == nil || body.Kind == yaml.ScalarNode && body.Value == "" || body.Kind == yaml.MappingNode && len(body.Content) == 0 {
			return Login{Empty: true}
		}
		return Login{Exec: execOf(body)}
	}
	return Login{Empty: true}
}

// execOf returns the login program in the user entry body, nil if there is anything else
// in it: another login, a field that is not known, or an alias.
func execOf(body *yaml.Node) *Exec {
	n := mapValue(body, "exec")
	if n == nil || n.Kind != yaml.MappingNode || len(body.Content) != 2 || hasAlias(body) {
		return nil
	}
	data, err := yaml.Marshal(n)
	if err != nil {
		return nil
	}
	e := &Exec{}
	if yaml.Load(data, e, yaml.WithKnownFields()) != nil || e.Command == "" {
		return nil
	}
	return e
}

// ErrLoginChanged means that the login in a kubeconfig is not one that may be replaced.
var ErrLoginChanged = errors.New("the login in the file was changed meanwhile")

// SetExec makes e the login of the current context in path, in one write; nil removes the
// login. It replaces only an empty login or one of ours: anything else is the user's, and
// is ErrLoginChanged. server is the one that e is meant for.
func SetExec(path, server string, ours []*Exec, e *Exec) error {
	return editFile(path, func(root *yaml.Node, info Info) error { return replaceExec(root, info, server, ours, e) })
}

// CheckExec returns the error that SetExec would return, without changing the file.
func CheckExec(path, server string, ours []*Exec, e *Exec) error {
	root, info, err := readRoot(path)
	if err != nil {
		return err
	}
	return replaceExec(root, info, server, ours, e)
}

func readRoot(path string) (*yaml.Node, Info, error) {
	data, err := os.ReadFile(path) //nolint:gosec // one of kubewarp's kubeconfigs
	if err != nil {
		return nil, Info{}, err
	}
	info, err := parse(data)
	if err != nil {
		return nil, info, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, info, err
	}
	return doc.Content[0], info, nil
}

func replaceExec(root *yaml.Node, info Info, server string, ours []*Exec, e *Exec) error {
	if !SameServer(info.Server, server) {
		return fmt.Errorf("the file has another server by now: %s", info.Server)
	}
	if err := plainFile(root); err != nil {
		return err
	}
	if have := loginOf(root, info.User); !have.Empty && !slices.ContainsFunc(ours, have.Exec.Same) {
		return ErrLoginChanged
	}
	clusters := entries(root, "clusters", "cluster")
	for _, c := range entries(root, "contexts", "context") {
		if info.User != "" && str(c.body, "user") == info.User && !SameServer(str(find(clusters, str(c.body, "cluster")), "server"), server) {
			return errSharedLogin
		}
	}
	return setExec(root, info, e)
}

var errSharedLogin = errors.New("the login is also used for another cluster in the file")

// plainFile returns why the entries of the file cannot be changed one by one.
func plainFile(root *yaml.Node) error {
	if hasAlias(root) {
		return errors.New("the file uses YAML aliases")
	}
	for _, l := range []string{"clusters", "contexts", "users"} {
		if twice(root, l) {
			return fmt.Errorf("two %s in the file have the same name", l)
		}
	}
	return nil
}

// setExec puts e into the user entry of the current context, which gets one if it has none.
func setExec(root *yaml.Node, info Info, e *Exec) error {
	users := mapValue(root, "users")
	if users == nil || users.Kind != yaml.SequenceNode {
		users = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		setValue(root, "users", users)
	}
	taken := func(name string) int {
		return slices.IndexFunc(users.Content, func(n *yaml.Node) bool { return str(n, "name") == name })
	}
	name := info.User
	if name == "" {
		name = info.Context
		for i := 2; taken(name) >= 0; i++ {
			name = info.Context + "-" + strconv.Itoa(i)
		}
		ctx := find(entries(root, "contexts", "context"), info.Context)
		if ctx == nil {
			return errors.New("the file has no current context")
		}
		setValue(ctx, "user", scalar(name))
	}
	entry := noLogin(name)
	if e != nil {
		body := &yaml.Node{}
		if err := body.Encode(e); err != nil {
			return err
		}
		entry = mapping("name", scalar(name), "user", mapping("exec", body))
	}
	users.Style &^= yaml.FlowStyle
	if i := taken(name); i >= 0 {
		*users.Content[i] = *entry
	} else {
		users.Content = append(users.Content, entry)
	}
	return nil
}
