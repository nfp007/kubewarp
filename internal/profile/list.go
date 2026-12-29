// SPDX-License-Identifier: GPL-3.0-or-later

package profile

import (
	"bytes"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/nfp007/kubewarp/internal/clean"
	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/tlscert"
)

// Profile is the whole list.
type Profile struct {
	Version int `yaml:"version"`
	// ID tells this list from others, also after it moved to another address.
	ID   string `yaml:"id,omitempty"`
	Name string `yaml:"name,omitempty"`
	// Requires names features a reader must know to apply the list correctly.
	Requires []string  `yaml:"requires,omitempty,flow"`
	Clusters []Cluster `yaml:"clusters"`
	// Notes are for whoever looks after the list, such as fields this version ignores.
	Notes []string `yaml:"-"`
}

// Cluster is one shared cluster. Version 1 has only name, type, server and colour.
type Cluster struct {
	ID          string            `yaml:"id,omitempty"` // stays the same when the name changes
	Name        string            `yaml:"name,omitempty"`
	Type        string            `yaml:"type,omitempty"` // empty: guessed from the server URL
	Server      string            `yaml:"server,omitempty"`
	Color       string            `yaml:"color,omitempty"`
	Description string            `yaml:"description,omitempty"`
	Labels      map[string]string `yaml:"labels,omitempty,flow"`
	CA          string            `yaml:"ca,omitempty"`       // public certificates, PEM
	Insecure    bool              `yaml:"insecure,omitempty"` // no certificate checks
	State       string            `yaml:"state,omitempty"`    // empty is StateActive
	Login       *Login            `yaml:"login,omitempty"`
}

// States of a cluster.
const (
	StateActive  = "active"
	StateRetired = "retired" // removed on purpose; needs nothing but its ID
)

// Retired reports whether the cluster was removed on purpose.
func (c Cluster) Retired() bool { return c.State == StateRetired }

// features a list can require. None yet: everything in version 2 so far is known.
var features []string

const (
	maxClusters = 2000
	maxName     = 100
	maxText     = 200
	maxLabels   = 32
	maxNotes    = 5
)

// MaxCA is the most a cluster's ca may hold, in bytes.
const MaxCA = 64 << 10

var (
	labelRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,62}$`)
	valueRE = regexp.MustCompile(`^[A-Za-z0-9 ._/:@+-]{0,63}$`)

	secretKeyRE = regexp.MustCompile(`(?i)(secret|password|passwd|token|token[-_]?file|access[-_]?key|private[-_]?key|client[-_]?key|client[-_]?key[-_]?data)$`)
	commandRE   = regexp.MustCompile(`(?i)^(exec|command|cmd|auth[-_]?provider)$`)
)

// parseList reads version 2.
func parseList(data []byte) (*Profile, error) {
	docs, err := documents(data)
	if err != nil {
		return nil, err
	}
	// First what must never be shared: also in fields this version does not know.
	if strings.Contains(string(data), "PRIVATE KEY-----") {
		return nil, errPrivateKey
	}
	for _, d := range docs {
		if err := checkSecrets(d, false); err != nil {
			return nil, err
		}
	}
	if err := oneDocument(docs); err != nil {
		return nil, err
	}
	p := &Profile{}
	if err := yaml.Unmarshal(data, p); err != nil {
		return nil, fmt.Errorf("not a valid cluster list: %s", clean.Text(err.Error()))
	}
	for _, f := range p.Requires {
		if !slices.Contains(features, f) {
			return nil, fmt.Errorf("the list needs a newer kubewarp (%s); run kubewarp update", clean.Short(f, 60))
		}
	}
	p.Name = clean.Short(strings.TrimSpace(p.Name), maxName)
	switch {
	case p.ID == "":
		return nil, fmt.Errorf("the list has no id: add a line like \"id: %s\" at the top and never change it", NewID(orElse(p.Name, "team")))
	case !config.ValidID(p.ID):
		return nil, idError(p.ID)
	case len(p.Clusters) == 0:
		return nil, errors.New("the list has no clusters")
	case len(p.Clusters) > maxClusters:
		return nil, fmt.Errorf("the list has more than %d clusters", maxClusters)
	}
	var errs []error
	ids, names := map[string]bool{}, map[string]bool{}
	for i := range p.Clusters {
		c := &p.Clusters[i]
		switch {
		case c.ID == "":
			errs = append(errs, fmt.Errorf("cluster %q has no id: add a line like \"id: %s\" to it and never change it", clean.Short(c.Name, maxName), NewID(c.Name)))
		case !config.ValidID(c.ID):
			errs = append(errs, idError(c.ID))
		case ids[c.ID]:
			errs = append(errs, fmt.Errorf("the id %q is used twice", c.ID))
		}
		ids[c.ID] = true
		if c.Retired() { // its name may be in use again
			continue
		}
		if len(c.Name) > maxName {
			errs = append(errs, fmt.Errorf("clusters[%d]: the name %q is longer than %d characters", i, clean.Short(c.Name, maxName), maxName))
			continue
		}
		if err := config.CheckNewName(c.Name); err != nil {
			errs = append(errs, fmt.Errorf("clusters[%d]: %w", i, err))
			continue
		}
		// Names become file names, and some file systems do not tell a from A.
		if low := strings.ToLower(c.Name); names[low] {
			errs = append(errs, fmt.Errorf("cluster %q is listed twice", c.Name))
		} else {
			names[low] = true
		}
		errs = append(errs, c.check()...)
		errs = append(errs, c.checkMore()...)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	p.Notes = unknown(docs[0].Content[0])
	return p, nil
}

// documents returns the YAML documents in data. The usual reading takes only the first one.
func documents(data []byte) (docs []*yaml.Node, err error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var d yaml.Node
		err := dec.Decode(&d)
		if errors.Is(err, io.EOF) {
			return docs, nil
		}
		if err != nil {
			return nil, fmt.Errorf("not a valid cluster list: %s", clean.Text(err.Error()))
		}
		docs = append(docs, &d)
	}
}

// oneDocument refuses what follows the first document, which would be ignored without a
// word. A mark (---) with nothing after it is fine.
func oneDocument(docs []*yaml.Node) error {
	for _, d := range docs[min(1, len(docs)):] {
		if len(d.Content) > 0 && d.Content[0].Tag != "!!null" {
			return fmt.Errorf("the file has more than one YAML document (line %d): a cluster list is only one, remove the line --- or make two files", d.Content[0].Line)
		}
	}
	return nil
}

func idError(id string) error {
	return fmt.Errorf("invalid id %q (a-z 0-9 and - in between, at most %d)", clean.Short(id, 60), config.MaxID)
}

func orElse(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// checkMore checks the fields version 1 does not have.
func (c *Cluster) checkMore() (errs []error) {
	bad := func(format string, a ...any) {
		errs = append(errs, fmt.Errorf("cluster %q: "+format, append([]any{c.Name}, a...)...))
	}
	if c.State != "" && c.State != StateActive {
		bad("invalid state %q (%s or %s)", clean.Short(c.State, 60), StateActive, StateRetired)
	}
	c.Description = clean.Short(strings.TrimSpace(c.Description), maxText)
	if len(c.Labels) > maxLabels {
		bad("more than %d labels", maxLabels)
	}
	for k, v := range c.Labels {
		if !labelRE.MatchString(k) || !valueRE.MatchString(v) {
			bad("invalid label %s: %s", clean.Short(k, 63), clean.Short(v, 63))
		}
	}
	if strings.TrimSpace(c.CA) == "" {
		c.CA = ""
	} else if ca, err := checkCA(c.CA); err != nil {
		bad("ca: %w", err)
	} else {
		c.CA = ca
	}
	if c.CA != "" && c.Insecure {
		bad("ca and insecure: true exclude each other")
	}
	if c.Login != nil {
		if err := c.Login.check(); err != nil {
			bad("login: %w", err)
		} else if c.Type == config.TypeOpenShift {
			bad("login: only for Kubernetes clusters, and this one is openshift; if that is wrong, write type: kubernetes")
		}
	}
	return errs
}

var errPrivateKey = errors.New("the list holds a private key: remove it and replace the key, everyone who can read the list has it")

// checkCA returns the certificates in s, without the text between them.
func checkCA(s string) (string, error) {
	if len(s) > MaxCA {
		return "", errors.New("too large")
	}
	var out strings.Builder
	rest := []byte(s)
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		if strings.Contains(b.Type, "PRIVATE KEY") {
			return "", errPrivateKey
		}
		if b.Type != "CERTIFICATE" {
			return "", fmt.Errorf("only CERTIFICATE blocks are allowed, not %s", clean.Short(b.Type, 40))
		}
		certs, err := tlscert.Parse(pem.EncodeToMemory(b))
		if err != nil {
			return "", errors.New("a certificate cannot be read")
		}
		out.Write(tlscert.PEM(certs[0]))
	}
	if strings.Count(s, "-----BEGIN") != strings.Count(out.String(), "-----BEGIN") {
		return "", errors.New("a certificate is cut off or damaged")
	}
	if out.Len() == 0 {
		return "", errors.New("no certificate in it (PEM, -----BEGIN CERTIFICATE-----)")
	}
	return out.String(), nil
}

// checkSecrets refuses credentials and commands anywhere in the document. label: n is a
// map of labels, where any word is fine that does not name a secret.
func checkSecrets(n *yaml.Node, label bool) error {
	if n.Kind == yaml.ScalarNode && strings.Contains(n.Value, "PRIVATE KEY-----") {
		return errPrivateKey
	}
	if n.Kind != yaml.MappingNode {
		for _, c := range n.Content {
			if err := checkSecrets(c, false); err != nil {
				return err
			}
		}
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i].Value
		if secretKeyRE.MatchString(k) || !label && commandRE.MatchString(k) {
			return fmt.Errorf("a cluster list must not hold %q: no credentials, no commands (line %d)", clean.Short(k, 60), n.Content[i].Line)
		}
		if err := checkSecrets(n.Content[i+1], k == "labels"); err != nil {
			return err
		}
	}
	return nil
}

// unknown returns notes about the fields that this version ignores.
func unknown(root *yaml.Node) []string {
	var out []string
	add := func(where string, m *yaml.Node, t reflect.Type) {
		if m.Kind != yaml.MappingNode {
			return
		}
		known := yamlKeys(t)
		for i := 0; i+1 < len(m.Content); i += 2 {
			if k := m.Content[i].Value; k != "<<" && !slices.Contains(known, k) {
				out = append(out, fmt.Sprintf("%sthe field %q is not known to this kubewarp and ignored", where, clean.Short(k, 60)))
			}
		}
	}
	add("", root, reflect.TypeFor[Profile]())
	for _, c := range field(root, "clusters").Content {
		where := "cluster " + clean.Short(field(c, "id").Value, 60) + ": "
		add(where, c, reflect.TypeFor[Cluster]())
		add(where+"login: ", field(c, "login"), reflect.TypeFor[Login]())
	}
	if n := len(out); n > maxNotes {
		out = append(out[:maxNotes], fmt.Sprintf("%d more fields are ignored", n-maxNotes))
	}
	return out
}

// field returns the value of key in m, an empty node if there is none.
func field(m *yaml.Node, key string) *yaml.Node {
	if m.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(m.Content); i += 2 {
			if m.Content[i].Value == key {
				return m.Content[i+1]
			}
		}
	}
	return &yaml.Node{}
}

// yamlKeys returns the keys of the struct t in the order of its fields.
func yamlKeys(t reflect.Type) []string {
	var out []string
	for i := range t.NumField() {
		k, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		out = append(out, k)
	}
	return out
}

// Encode writes p as a list of the current version, which Parse must accept.
func Encode(p Profile) ([]byte, error) {
	p.Version = CurrentVersion
	body, err := yaml.Marshal(p)
	if err != nil {
		return nil, err
	}
	data := append([]byte("# Cluster list for kubewarp, without credentials. The ids tell clusters apart when names\n"+
		"# change: never edit them. Add the clusters with: kw import <this file>, or keep them\n"+
		"# up to date with: kw sync add <this file>\n"), body...)
	if _, err := Parse(data); err != nil {
		return nil, err
	}
	return data, nil
}

// idChars has no characters that are easily taken for others (0 o, 1 i l).
const idChars = "23456789abcdefghjkmnpqrstuvwxyz"

var notIDRE = regexp.MustCompile(`[^a-z0-9]+`)

// NewID makes an ID: name in small letters, so that people recognise it, and a random part.
func NewID(name string) string {
	s := strings.Trim(notIDRE.ReplaceAllString(strings.ToLower(name), "-"), "-")
	s = strings.Trim(s[:min(len(s), 40)], "-")
	s = orElse(s, "cluster") + "-"
	for range 6 {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(idChars))))
		if err != nil {
			panic(err) // the system has no random numbers
		}
		s += string(idChars[n.Int64()])
	}
	return s
}

// HasID reports whether data looks like a list with an ID, also if Parse refuses it.
func HasID(data []byte) bool {
	var head struct {
		ID       string    `yaml:"id"`
		Clusters yaml.Node `yaml:"clusters"`
	}
	return yaml.Unmarshal(data, &head) == nil && head.ID != "" && head.Clusters.Kind != 0
}
