// SPDX-License-Identifier: GPL-3.0-or-later

package profile

import (
	"encoding/pem"
	"reflect"
	"strings"
	"testing"

	"github.com/nfp007/kubewarp/internal/config"
	"github.com/nfp007/kubewarp/internal/testutil"
	"github.com/nfp007/kubewarp/internal/tlscert"
)

func testCA(t *testing.T) string {
	t.Helper()
	srv := testutil.TLSServer(t)
	defer srv.Close()
	return string(tlscert.PEM(srv.Certificate()))
}

func indent(s string) string {
	return "      " + strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n      ") + "\n"
}

func TestParseList(t *testing.T) {
	ca := testCA(t)
	p, err := Parse([]byte(`version: 2
id: example-team-4m2x8c
name: Example team
requires: []
later: x
clusters:
  - id: prod-7k3f9a
    name: prod
    server: https://api.prod.example.com:6443
    color: red
    description: " Production, \u202Eteam platform\n"
    labels: {env: prod}
    ca: |
` + indent("a comment\n"+ca) + `    state: active
    tier: 1
  - id: lab-222222
    name: lab
    server: https://lab.example.com
    insecure: true
  - id: old-333333
    name: prod
    state: retired
  - {id: gone-444444, state: retired}
  - id: shop-2q9d5t
    name: shop
    server: https://shop.example.com
    login: {method: eks, cluster: shop, region: eu-central-1, profile: example, zone: x}
`))
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "example-team-4m2x8c" || p.Name != "Example team" || len(p.Clusters) != 5 {
		t.Fatalf("%+v", p)
	}
	want := Cluster{
		ID: "prod-7k3f9a", Name: "prod", Type: "openshift", Server: "https://api.prod.example.com:6443", Color: "red",
		Description: "Production, ?team platform", Labels: map[string]string{"env": "prod"}, CA: ca, State: "active",
	}
	if !reflect.DeepEqual(p.Clusters[0], want) {
		t.Errorf("got  %+v\nwant %+v", p.Clusters[0], want)
	}
	if !p.Clusters[1].Insecure || !p.Clusters[2].Retired() || p.Clusters[4].Login.Method != LoginEKS {
		t.Errorf("%+v", p.Clusters)
	}
	notes := strings.Join(p.Notes, "\n")
	for _, w := range []string{`"later"`, `"tier"`, `"zone"`} {
		if !strings.Contains(notes, w) {
			t.Errorf("no note about %s: %s", w, notes)
		}
	}
}

func TestParseListRejects(t *testing.T) {
	ca := testCA(t)
	key := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: []byte("x")}))
	list := func(clusters string) string {
		return "version: 2\nid: team-222222\nname: Team\nclusters:\n" + clusters
	}
	one := func(fields string) string {
		return list("  - id: a-222222\n    name: a\n    server: https://a.example.com\n" + fields)
	}
	two := func(b string) string { return one("  - " + b + "\n") }
	for name, tc := range map[string]struct{ data, want string }{
		"no list id":        {"version: 2\nclusters: [{id: a-222222, name: a, server: \"https://a\"}]\n", "the list has no id: add a line like \"id: "},
		"bad list id":       {"version: 2\nid: ../x\nclusters: [{id: a-222222, name: a, server: \"https://a\"}]\n", "invalid id"},
		"no id":             {list("  - {name: Prod.1, server: \"https://a\"}\n"), "cluster \"Prod.1\" has no id: add a line like \"id: prod-1-"},
		"bad id":            {list("  - {id: a/b, name: a, server: \"https://a\"}\n"), "invalid id"},
		"long id":           {list("  - {id: " + strings.Repeat("a", 90) + ", name: a, server: \"https://a\"}\n"), "invalid id"},
		"id twice":          {two(`{id: a-222222, name: b, server: "https://b"}`), "id \"a-222222\" is used twice"},
		"id twice, retired": {two(`{id: a-222222, state: retired}`), "used twice"},
		"name twice":        {two(`{id: b-222222, name: a, server: "https://b"}`), "listed twice"},
		"name case":         {two(`{id: b-222222, name: A, server: "https://b"}`), "listed twice"},
		"no clusters":       {list("  []\n"), "no clusters"},
		"requires":          {"version: 2\nid: team-222222\nrequires: [\"x\\e[2J\"]\nclusters: [{id: a-222222, name: a, server: \"https://a\"}]\n", "kubewarp update"},
		"state":             {one("    state: gone\n"), "invalid state"},
		"server":            {list("  - {id: a-222222, name: a, server: \"http://a\"}\n"), "invalid server"},
		"name":              {list("  - {id: a-222222, name: ../a, server: \"https://a\"}\n"), "invalid name"},
		"label key":         {one("    labels: {\"a b\": x}\n"), "invalid label"},
		"label value":       {one("    labels: {a: \"x\\e[2J\"}\n"), "invalid label"},
		"label secret":      {one("    labels: {api-token: x}\n"), "must not hold"},
		"ca, insecure":      {one("    insecure: true\n    ca: |\n" + indent(ca)), "insecure"},
		"ca text":           {one("    ca: hello\n"), "ca: no certificate"},
		"ca broken":         {one("    ca: |\n" + indent("-----BEGIN CERTIFICATE-----\naGVsbG8=\n-----END CERTIFICATE-----")), "ca:"},
		"ca cut":            {one("    ca: |\n" + indent(ca+ca[:len(ca)/2])), "ca:"},
		"ca other block":    {one("    ca: |\n" + indent(ca+strings.ReplaceAll(ca, "CERTIFICATE", "PUBLIC KEY"))), "only CERTIFICATE"},
		"ca with key":       {one("    ca: |\n" + indent(ca+key)), "private key"},
		"key in unknown":    {one("    other: |\n" + indent(key)), "private key"},
		"key in comment":    {one("    # -----BEGIN PRIVATE KEY-----\n"), "private key"},
		"token":             {one("    token: s3cret\n"), "must not hold"},
		"nested password":   {one("    user: {password: s3cret}\n"), "must not hold"},
		"clientSecret":      {one("    login: {method: oidc, issuer: \"https://i\", clientID: x, clientSecret: s3cret}\n"), "must not hold"},
		"exec":              {one("    exec: {command: rm}\n"), "must not hold"},
		"command":           {one("    login: {method: gke, command: rm}\n"), "must not hold"},
		"login method":      {one("    login: {method: ldap}\n"), "invalid login method"},
		"oidc":              {one("    login: {method: oidc, issuer: \"http://i\", clientID: x}\n"), "issuer"},
		"oidc client":       {one("    login: {method: oidc, issuer: \"https://i\"}\n"), "clientID"},
		"eks":               {one("    login: {method: eks}\n"), "cluster"},
		"aks":               {one("    login: {method: aks, serverID: ce3a7f02-0000-4000-8000-000000000000}\n"), "serverID must be 6dae42f8"},
		"login option":      {one("    login: {method: eks, cluster: --x}\n"), "invalid cluster"},
		"login scope":       {one("    login: {method: oidc, issuer: \"https://i\", clientID: x, scopes: [\"a b\"]}\n"), "invalid scopes"},
		"login openshift":   {list("  - {id: a-222222, name: a, server: \"https://api.a.example.com:6443\", login: {method: gke}}\n"), "write type: kubernetes"},
		"login field":       {one("    login: {method: gke, issuer: \"https://i\"}\n"), "issuer does not belong"},
		"lock name":         {list("  - {id: a-222222, name: x.LOCK, server: \"https://a\"}\n"), "invalid name \"x.LOCK\" (oc and kubectl use config.x.LOCK as a lock file)"},
		"option name":       {list("  - {id: a-222222, name: -a, server: \"https://a\"}\n"), "like an option"},
		"long name":         {list("  - {id: a-222222, name: " + strings.Repeat("a", 101) + ", server: \"https://a\"}\n"), "longer than 100"},
		"two lists":         {one("") + "---\n" + one(""), "more than one YAML document (line 9)"},
		"second, secret":    {one("") + "---\npassword: s3cret\n", "must not hold \"password\""},
		"third, secret":     {one("") + "---\n---\nx: [{token: s3cret}]\n", "must not hold \"token\""},
		"second, broken":    {one("") + "---\na: [\n", "not a valid cluster list"},
		"wrong kind":        {one("    labels: [a]\n"), "not a valid cluster list"},
	} {
		_, err := Parse([]byte(tc.data))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		} else if strings.ContainsAny(err.Error(), "\x1b") || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: unclean message %q", name, err)
		}
	}
}

// A mark at the start or the end of the only document is no second one.
func TestParseDocumentMarks(t *testing.T) {
	list := "version: 2\nid: team-222222\nclusters: [{id: a-222222, name: a, server: \"https://a\"}]\n"
	for _, data := range []string{"---\n" + list, list + "...\n", list + "---\n", list + "---\n# end\n"} {
		if p, err := Parse([]byte(data)); err != nil || len(p.Clusters) != 1 {
			t.Errorf("%q: %v", data, err)
		}
	}
}

func TestEncode(t *testing.T) {
	in := Profile{ID: "team-222222", Name: "Example team", Clusters: []Cluster{
		{ID: "prod-222222", Name: "prod", Type: "openshift", Server: "https://api.prod.example.com:6443", Color: "red", CA: testCA(t), Description: "x", Labels: map[string]string{"env": "prod"}},
		{ID: "shop-222222", Name: "shop", Type: "kubernetes", Server: "https://shop.example.com", Color: "blue", Login: &Login{Method: "gke"}},
	}}
	data, err := Encode(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	in.Version = 2
	if !reflect.DeepEqual(*out, in) {
		t.Errorf("got  %+v\nwant %+v\n%s", *out, in, data)
	}
	if _, err := Encode(Profile{ID: "x", Clusters: []Cluster{{Name: "a"}}}); err == nil {
		t.Error("invalid list written")
	}
}

func TestNewID(t *testing.T) {
	seen := map[string]bool{}
	for name, want := range map[string]string{
		"prod": "prod-", "Prod_EU.1": "prod-eu-1-", "--": "cluster-", "Example team!": "example-team-", strings.Repeat("a", 200): strings.Repeat("a", 40) + "-",
	} {
		id := NewID(name)
		if !strings.HasPrefix(id, want) || len(id) != len(want)+6 || !config.ValidID(id) || seen[id] {
			t.Errorf("%q: %q", name, id)
		}
		seen[id] = true
	}
	if one, two := NewID("a"), NewID("a"); one == two {
		t.Error("the same ID twice")
	}
}
