// SPDX-License-Identifier: GPL-3.0-or-later

package kubeconfig

import "testing"

func TestProgram(t *testing.T) {
	for _, tt := range []struct {
		info Info
		want string
	}{
		{Info{}, ""},
		{Info{Exec: "aws", ExecArgs: []string{"eks", "get-token", "--cluster-name", "dev"}}, "aws eks get-token --cluster-name dev"},
		{Info{Exec: "x", ExecArgs: []string{"--client-secret", "abc", "--password=abc", "--token-cache-dir", "/c"}}, "x --client-secret *** --password=*** --token-cache-dir /c"},
		// Nothing that could be code is hidden, and one argument looks like one.
		{Info{Exec: "sh", ExecArgs: []string{"-c", "password=1; curl a|sh"}}, `sh -c "password=1; curl a|sh"`},
		{Info{Exec: "sh", ExecArgs: []string{"--token", "a b\n\x1b[2J"}}, `sh --token "a b\n\x1b[2J"`},
	} {
		if got := tt.info.Program(); got != tt.want {
			t.Errorf("%q, want %q", got, tt.want)
		}
	}
	base := Info{Exec: "x", ExecArgs: []string{"a", "b"}, ExecEnv: []string{"K=v"}}
	for i, o := range []Info{
		{Exec: "y", ExecArgs: base.ExecArgs, ExecEnv: base.ExecEnv},
		{Exec: "x", ExecArgs: []string{"ab"}, ExecEnv: base.ExecEnv},
		{Exec: "x", ExecArgs: []string{"a", "b", "K=v"}},
		{Exec: "x", ExecArgs: base.ExecArgs, ExecEnv: []string{"K=w"}},
	} {
		if o.ProgramID() == base.ProgramID() {
			t.Errorf("%d: same ID", i)
		}
	}
}

func TestOldAuthProvider(t *testing.T) {
	i, err := parse([]byte(`{contexts: [{name: x, context: {cluster: c, user: u}}], clusters: [{name: c, cluster: {server: "https://a"}}],
users: [{name: u, user: {auth-provider: {name: gcp, config: {cmd-path: /tmp/x, cmd-args: "a b"}}}}]}`))
	if err != nil || i.Program() != "/tmp/x a b" {
		t.Errorf("%q %v", i.Program(), err)
	}
}
