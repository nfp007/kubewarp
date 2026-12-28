// Package kubeconfig reads the few fields kubewarp needs from kubeconfig files. It does
// not use client-go: the server URL, context and user are enough for listing and import.
package kubeconfig

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/nfp007/kubewarp/internal/fsutil"
)

// Info is the current context of one kubeconfig.
type Info struct {
	Context  string
	Cluster  string
	User     string
	Server   string
	Contexts int // number of contexts in the file
	// TLS settings of the current cluster.
	CAData        []byte // certificate-authority-data, decoded (PEM)
	CAInvalid     bool   // certificate-authority-data is set but not valid base64
	CAFile        string // certificate-authority
	Insecure      bool   // insecure-skip-tls-verify
	TLSServerName string // tls-server-name
	ProxyURL      string // proxy-url
	// Exec is the program the current user's credentials come from (exec plugin).
	Exec     string
	ExecArgs []string
	ExecEnv  []string // KEY=value
}

type file struct {
	CurrentContext string `yaml:"current-context"`
	Contexts       []struct {
		Name    string `yaml:"name"`
		Context struct {
			Cluster string `yaml:"cluster"`
			User    string `yaml:"user"`
		} `yaml:"context"`
	} `yaml:"contexts"`
	Clusters []struct {
		Name    string `yaml:"name"`
		Cluster struct {
			Server        string `yaml:"server"`
			CAData        string `yaml:"certificate-authority-data"`
			CAFile        string `yaml:"certificate-authority"`
			Insecure      bool   `yaml:"insecure-skip-tls-verify"`
			TLSServerName string `yaml:"tls-server-name"`
			ProxyURL      string `yaml:"proxy-url"`
		} `yaml:"cluster"`
	} `yaml:"clusters"`
	Users []struct {
		Name string `yaml:"name"`
		User struct {
			Exec struct {
				Command string   `yaml:"command"`
				Args    []string `yaml:"args"`
				Env     []struct {
					Name  string `yaml:"name"`
					Value string `yaml:"value"`
				} `yaml:"env"`
			} `yaml:"exec"`
			// The older form, which kubectl up to 1.25 still runs.
			AuthProvider struct {
				Config struct {
					Path string `yaml:"cmd-path"`
					Args string `yaml:"cmd-args"`
				} `yaml:"config"`
			} `yaml:"auth-provider"`
		} `yaml:"user"`
	} `yaml:"users"`
}

// Read parses path and resolves its current context. A file without a current context
// falls back to its only context, if it has exactly one.
func Read(path string) (Info, error) {
	data, err := os.ReadFile(path) //nolint:gosec // caller-chosen kubeconfig path
	if err != nil {
		return Info{}, err
	}
	info, err := parse(data)
	if err != nil {
		return info, fmt.Errorf("%s: %w", path, err)
	}
	if info.CAFile != "" && !filepath.IsAbs(info.CAFile) { // like the clients: next to the kubeconfig
		info.CAFile = filepath.Join(filepath.Dir(path), info.CAFile)
	}
	return info, nil
}

func parse(data []byte) (Info, error) {
	var f file
	if err := yaml.Unmarshal(data, &f); err != nil {
		return Info{}, err
	}
	ctx := f.CurrentContext
	if ctx == "" && len(f.Contexts) == 1 {
		ctx = f.Contexts[0].Name
	}
	info := Info{Context: ctx, Contexts: len(f.Contexts)}
	for _, c := range f.Contexts {
		if c.Name == ctx {
			info.Cluster, info.User = c.Context.Cluster, c.Context.User
		}
	}
	for _, u := range f.Users {
		if u.Name == info.User {
			info.Exec, info.ExecArgs = u.User.Exec.Command, u.User.Exec.Args
			for _, e := range u.User.Exec.Env {
				info.ExecEnv = append(info.ExecEnv, e.Name+"="+e.Value)
			}
			if old := u.User.AuthProvider.Config; info.Exec == "" && old.Path != "" {
				info.Exec, info.ExecArgs = old.Path, strings.Fields(old.Args)
			}
		}
	}
	for _, c := range f.Clusters {
		if c.Name != info.Cluster {
			continue
		}
		info.Server = c.Cluster.Server
		info.CAFile, info.Insecure = c.Cluster.CAFile, c.Cluster.Insecure
		info.TLSServerName, info.ProxyURL = c.Cluster.TLSServerName, c.Cluster.ProxyURL
		if c.Cluster.CAData != "" {
			ca, err := base64.StdEncoding.DecodeString(strings.TrimSpace(c.Cluster.CAData))
			info.CAData, info.CAInvalid = ca, err != nil
			if err != nil {
				info.CAData = nil
			}
		}
	}
	if info.Server == "" {
		return info, fmt.Errorf("no server for context %q", ctx)
	}
	return info, nil
}

// SameHost reports whether the addresses a and b have the same host and port.
func SameHost(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	return err1 == nil && err2 == nil && strings.EqualFold(ua.Host, ub.Host)
}

// SetServer changes the server URL of the current context's cluster in path and leaves
// everything else as it is. A symlink is written through (the link stays), the file
// mode is kept.
func SetServer(path, server string) error {
	return editCluster(path, func(cl *yaml.Node, _ Info) error {
		node := mapValue(cl, "server")
		if node == nil {
			node = &yaml.Node{Kind: yaml.ScalarNode}
			cl.Content = append(cl.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "server"}, node)
		}
		node.Kind, node.Tag, node.Style, node.Value = yaml.ScalarNode, "!!str", 0, server
		return nil
	})
}

// AddCA adds cert (PEM) to the certificate-authority-data of the current context's
// cluster in path; certificates already there stay. Written like SetServer.
func AddCA(path string, cert []byte) error {
	return editCluster(path, func(cl *yaml.Node, info Info) error {
		if info.CAFile != "" {
			return fmt.Errorf("the cluster takes its CA from the file %s (certificate-authority)", info.CAFile)
		}
		if info.CAInvalid {
			return errors.New("certificate-authority-data is not valid base64")
		}
		data := info.CAData
		if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
			data = append(data, '\n')
		}
		setCAData(cl, append(data, cert...))
		return nil
	})
}

// RemoveCA removes the certificates whose SHA-256 (lower-case hex of the DER) is
// fingerprint from the certificate-authority-data of the current context's cluster; the
// key goes when nothing is left. removed is false when no certificate matched.
func RemoveCA(path, fingerprint string) (removed bool, err error) {
	err = editCluster(path, func(cl *yaml.Node, info Info) error {
		var keep []byte
		for rest := info.CAData; ; {
			var b *pem.Block
			b, rest = pem.Decode(rest)
			if b == nil {
				break
			}
			sum := sha256.Sum256(b.Bytes)
			if b.Type == "CERTIFICATE" && hex.EncodeToString(sum[:]) == fingerprint {
				removed = true
				continue
			}
			keep = append(keep, pem.EncodeToMemory(b)...)
		}
		if !removed {
			return errNoChange
		}
		setCAData(cl, keep)
		return nil
	})
	if errors.Is(err, errNoChange) {
		return false, nil
	}
	return removed, err
}

var errNoChange = errors.New("no change")

// SetInsecure switches certificate checks of the current context's cluster off
// (insecure-skip-tls-verify: true) or on again (key removed). Switching them off also
// removes certificate-authority-data, which clients refuse together with the flag; the
// caller makes sure it held nothing but certificates kubewarp added. A CA file
// (certificate-authority) is never touched: switching off is refused then.
func SetInsecure(path string, on bool) error {
	return editCluster(path, func(cl *yaml.Node, info Info) error {
		if !on {
			for i := 0; i+1 < len(cl.Content); i += 2 {
				if cl.Content[i].Value == "insecure-skip-tls-verify" {
					cl.Content = slices.Delete(cl.Content, i, i+2)
					return nil
				}
			}
			return nil
		}
		if info.CAFile != "" {
			return fmt.Errorf("the cluster takes its CA from the file %s (certificate-authority); remove it first", info.CAFile)
		}
		setCAData(cl, nil)
		if v := mapValue(cl, "insecure-skip-tls-verify"); v != nil {
			v.Kind, v.Tag, v.Style, v.Value = yaml.ScalarNode, "!!bool", 0, "true"
			return nil
		}
		cl.Content = append(cl.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "insecure-skip-tls-verify"},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
		return nil
	})
}

// setCAData sets certificate-authority-data to data (base64), or removes it when data is
// empty.
func setCAData(cl *yaml.Node, data []byte) {
	for i := 0; i+1 < len(cl.Content); i += 2 {
		if cl.Content[i].Value != "certificate-authority-data" {
			continue
		}
		if len(data) == 0 {
			cl.Content = slices.Delete(cl.Content, i, i+2)
			return
		}
		v := cl.Content[i+1]
		v.Kind, v.Tag, v.Style, v.Value = yaml.ScalarNode, "!!str", 0, base64.StdEncoding.EncodeToString(data)
		return
	}
	if len(data) > 0 {
		cl.Content = append(cl.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "certificate-authority-data"},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: base64.StdEncoding.EncodeToString(data)})
	}
}

// lockWait is how long an edit waits for another program that is writing the file.
var lockWait = 3 * time.Second

// lock takes the lock of oc and kubectl for the kubeconfig path, <path>.lock, so that an
// edit does not undo a token they write at the same moment. They fail at once if it is
// taken, so it is held only for reading and writing the file.
func lock(path string) (unlock func(), err error) {
	name := path + ".lock"
	for end := time.Now().Add(lockWait); ; time.Sleep(20 * time.Millisecond) {
		f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // next to the kubeconfig
		if err == nil {
			_ = f.Close()
			return func() { _ = os.Remove(name) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
		if time.Now().After(end) {
			return nil, fmt.Errorf("another program is changing %s; if none is running, delete %s", path, name)
		}
	}
}

// editCluster applies fn to the cluster mapping of the current context in path and
// writes the file back atomically (through a symlink, keeping the mode). An error from
// fn leaves the file unchanged.
func editCluster(path string, fn func(cluster *yaml.Node, info Info) error) error {
	return editFile(path, func(root *yaml.Node, info Info) error {
		cl := clusterNode(root, info.Cluster)
		if cl == nil {
			return fmt.Errorf("%s: no cluster %q", path, info.Cluster)
		}
		return fn(cl, info)
	})
}

// editFile applies fn to the document in path, holding the clients' lock.
func editFile(path string, fn func(root *yaml.Node, info Info) error) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	unlock, err := lock(path)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := os.Stat(real)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return err
	}
	info, err := parse(data)
	if err != nil && info.Cluster == "" {
		return fmt.Errorf("%s: %w", path, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return fmt.Errorf("%s: empty kubeconfig", path)
	}
	if err := fn(doc.Content[0], info); err != nil {
		return err
	}
	var buf strings.Builder
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	enc.CompactSeqIndent()
	if err := enc.Encode(&doc); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	return fsutil.WriteAtomic(real, []byte(buf.String()), st.Mode().Perm())
}

// clusterNode returns the cluster mapping of the named cluster entry.
func clusterNode(root *yaml.Node, name string) *yaml.Node {
	clusters := mapValue(root, "clusters")
	if clusters == nil {
		return nil
	}
	for _, item := range clusters.Content {
		if n := mapValue(item, "name"); n == nil || n.Value != name {
			continue
		}
		if cl := mapValue(item, "cluster"); cl != nil && cl.Kind == yaml.MappingNode {
			return cl
		}
		return nil
	}
	return nil
}

// mapValue returns the value of key in a mapping node; nil if absent or m is no mapping.
func mapValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// Discover lists the names of all config.<name> files (or symlinks to files) in dir,
// sorted. Names that valid reports as invalid are skipped.
func Discover(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		name, ok := strings.CutPrefix(e.Name(), "config.")
		if !ok {
			continue
		}
		st, err := os.Stat(filepath.Join(dir, e.Name())) // follows symlinks
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}

// LooksLikeOpenShift guesses the cluster type from the server URL: OpenShift API servers
// conventionally live at https://api.<cluster domain>:6443.
func LooksLikeOpenShift(server string) bool {
	u, err := url.Parse(server)
	if err != nil {
		return false
	}
	return strings.HasPrefix(u.Hostname(), "api.") && u.Port() == "6443"
}

// ForServer returns a kubeconfig for server without credentials. name is the name of its
// cluster, context and user.
func ForServer(name, server string) []byte {
	return fmt.Appendf(nil, `apiVersion: v1
kind: Config
clusters:
- name: %[1]q
  cluster:
    server: %[2]q
contexts:
- name: %[1]q
  context:
    cluster: %[1]q
    user: %[1]q
current-context: %[1]q
users:
- name: %[1]q
  user: {}
`, name, server)
}

// None is the placeholder kubeconfig used when no cluster is selected. Its server is in
// the reserved .invalid domain, so kubectl and oc fail fast with a name that says why.
const None = `# kubewarp: no cluster selected. Run kw to select one.
apiVersion: v1
kind: Config
clusters:
- name: kubewarp-no-cluster
  cluster:
    server: https://no-cluster-selected.invalid
contexts:
- name: NO-CLUSTER-SELECTED--run-kw
  context:
    cluster: kubewarp-no-cluster
    user: none
current-context: NO-CLUSTER-SELECTED--run-kw
users:
- name: none
  user: {}
`
