// SPDX-License-Identifier: GPL-3.0-or-later

package kubeconfig

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"go.yaml.in/yaml/v4"
)

// Connection is how a cluster is reached.
type Connection struct {
	Server   string
	CA       []byte // PEM; empty: the system's CAs
	Insecure bool   // no certificate checks
	Login    *Exec  // how users log in; nil: a file without a login
}

// MoveServer points the kubeconfig at path from the server from to the one of c, in one
// write: a login must never reach another server. So it empties the logins of all
// contexts that use the old server, not only of the current one, and what was trusted for
// the old server goes too: its certificates, a CA file, switched-off certificate checks.
// Other clusters in the file stay as they are. The current context gets the login of c,
// which holds no secret. It changes nothing and returns an error if the file cannot be
// taken apart like that. keep gets the file as it was, just before it is written, while no
// client can change it; if keep fails, nothing is written.
func MoveServer(path, from string, c Connection, keep func(old []byte) error) error {
	return editFileThen(path, func(root *yaml.Node, info Info) error { return moveServer(root, info, from, c) }, keep)
}

// CheckMove returns the error that MoveServer would return, without changing the file.
func CheckMove(path, from string, login *Exec) error {
	root, info, err := readRoot(path)
	if err != nil {
		return err
	}
	return moveServer(root, info, from, Connection{Server: from, Login: login})
}

func moveServer(root *yaml.Node, info Info, from string, c Connection) error {
	if !SameServer(info.Server, from) {
		return fmt.Errorf("the file has another server by now: %s", info.Server)
	}
	if err := plainFile(root); err != nil {
		return err
	}
	var moved, users []string
	for _, e := range entries(root, "clusters", "cluster") {
		if SameServer(str(e.body, "server"), from) {
			moved = append(moved, e.name)
			for _, k := range []string{"certificate-authority", "certificate-authority-data", "insecure-skip-tls-verify", "tls-server-name"} {
				dropKey(e.body, k)
			}
			setValue(e.body, "server", scalar(c.Server))
			setCAData(e.body, c.CA)
			if c.Insecure {
				setValue(e.body, "insecure-skip-tls-verify", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
			}
		}
	}
	contexts := entries(root, "contexts", "context")
	for _, e := range contexts {
		if slices.Contains(moved, str(e.body, "cluster")) {
			users = append(users, str(e.body, "user"))
		}
	}
	for _, e := range contexts {
		if u := str(e.body, "user"); u != "" && !slices.Contains(moved, str(e.body, "cluster")) && slices.Contains(users, u) {
			return errSharedLogin
		}
	}
	if l := mapValue(root, "users"); l != nil {
		for _, e := range l.Content {
			if slices.Contains(users, str(e, "name")) {
				*e = *noLogin(str(e, "name"))
			}
		}
	}
	if c.Login != nil {
		return setExec(root, info, c.Login)
	}
	return nil
}

// Copy returns the kubeconfig at path for a new file in the same folder. Without withLogin
// all logins in it are empty, and comments and unknown keys are left out, as they can hold
// one. The exception is a login program for which public returns how to write it without
// a secret; nil: it may have one.
func Copy(path string, withLogin bool, public func(*Exec) *Exec) ([]byte, error) {
	data, err := os.ReadFile(path) //nolint:gosec // one of kubewarp's kubeconfigs
	if err != nil {
		return nil, err
	}
	if _, err := parse(data); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if withLogin {
		return data, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	root := doc.Content[0]
	if hasAlias(root) {
		return nil, fmt.Errorf("%s uses YAML aliases: it can be copied only with its login", path)
	}
	for i := 0; i+1 < len(root.Content); {
		if slices.Contains([]string{"apiVersion", "kind", "preferences", "clusters", "contexts", "current-context", "users", "extensions"}, root.Content[i].Value) {
			i += 2
		} else {
			root.Content = slices.Delete(root.Content, i, i+2)
		}
	}
	if l := mapValue(root, "users"); l != nil {
		for _, e := range l.Content {
			name, exec := str(e, "name"), (*Exec)(nil)
			if body := mapValue(e, "user"); body != nil && body.Kind == yaml.MappingNode {
				if exec = execOf(body); exec != nil {
					exec = public(exec)
				}
			}
			*e = *noLogin(name)
			if exec != nil {
				body := &yaml.Node{}
				if err := body.Encode(exec); err != nil {
					return nil, err
				}
				*e = *mapping("name", scalar(name), "user", mapping("exec", body))
			}
		}
	}
	noComments(&doc)
	return encode(&doc)
}

// noLogin is the entry of a user without a login.
func noLogin(name string) *yaml.Node {
	return mapping("name", scalar(name), "user", &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle})
}

func noComments(n *yaml.Node) {
	n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	for _, c := range n.Content {
		noComments(c)
	}
}

// SetTLS changes the certificate settings of the current context's cluster in path. ca
// gets the certificates in the file (PEM) and returns those it shall have; without
// certificate checks there are none, as clients refuse both together. server is the one
// the settings are meant for.
func SetTLS(path, server string, ca func(have []byte) []byte, insecure bool) error {
	return editCluster(path, func(cl *yaml.Node, info Info) error {
		switch {
		case !SameServer(info.Server, server):
			return fmt.Errorf("%s has another server by now: %s", path, info.Server)
		case info.CAFile != "":
			return fmt.Errorf("the cluster takes its CA from the file %s (certificate-authority)", info.CAFile)
		case info.CAInvalid:
			return errors.New("certificate-authority-data is not valid base64")
		}
		dropKey(cl, "insecure-skip-tls-verify")
		if insecure {
			setCAData(cl, nil)
			setValue(cl, "insecure-skip-tls-verify", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
			return nil
		}
		setCAData(cl, ca(info.CAData))
		return nil
	})
}

func dropKey(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = slices.Delete(m.Content, i, i+2)
			return
		}
	}
}

func hasAlias(n *yaml.Node) bool {
	return n.Kind == yaml.AliasNode || slices.ContainsFunc(n.Content, hasAlias)
}

// twice reports whether two entries of a list have the same name.
func twice(root *yaml.Node, key string) bool {
	seen := map[string]bool{}
	for _, e := range entries(root, key, "") {
		if seen[e.name] {
			return true
		}
		seen[e.name] = true
	}
	return false
}
