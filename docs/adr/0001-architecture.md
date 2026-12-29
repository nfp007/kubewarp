# ADR 0001: Architecture

- Status: accepted
- Date: 2026-11-12

## Context

Engineers who work on many Kubernetes and OpenShift clusters keep one kubeconfig file per
cluster and switch between them many times a day. OpenShift OAuth tokens expire, so a
switch often ends in `Unauthorized` and a manual `oc login`. AI assistants that reach
clusters through MCP servers hit the same expired tokens and stop.

kubewarp grew out of a personal shell tool (fish functions plus bash scripts around fzf,
jq, flock and setsid). That tool works, but it cannot be shared: it needs bash 5, GNU
tools that macOS lacks, a recent fzf, and several hand-edited files in three places.

## Decision

### One Go binary

See [ADR 0003](0003-single-binary.md) for the package layout and why there is no separate
backend or daemon.

kubewarp is a single static Go binary for Linux and macOS (amd64, arm64). It replaces the
shell scripts and their external tools. External programs are used only where
reimplementing them is not worth it: `oc` and `kubectl` for status checks and the OpenShift
browser login, and the MCP server (ADR 0002).

| Concern | Choice |
|---|---|
| Commands and flags | `spf13/cobra` (also generates shell completions) |
| Menus | Bubble Tea v2 and Lip Gloss v2 (`charm.land/bubbletea/v2`, `charm.land/lipgloss/v2`) |
| Kubeconfig parsing | A minimal YAML reader (server, context, user) on `go.yaml.in/yaml/v4`; no client-go |
| Token check | `oc whoami` (OpenShift) and `kubectl get --raw /version` (Kubernetes), run as child processes with `KUBECONFIG` set to the cluster's file. Every authentication method the clients support works without extra code, and the binary stays free of Kubernetes client libraries. `kubewarp doctor` reports missing clients with install commands. |
| Browser login | `oc login -w`, run as a child process |

### Shell integration

A program cannot change environment variables of the shell that started it. kubewarp
follows the pattern of zoxide and direnv: `kubewarp init fish|bash|zsh` prints a small
shell function, the user adds `kubewarp init <shell> | source` (or `eval`) to the shell
config, and that function calls the binary and exports `KUBECONFIG` from its output.

- The function is called `kw` by default; `--name` picks another name.
- The function calls `kubewarp shell <shell> [args]` and evaluates its stdout. stdout carries
  only `KUBECONFIG` and `KUBEWARP_CLUSTER` assignments; the menu draws on `/dev/tty` and
  messages go to stderr.
- New shells start with no cluster selected: `KUBECONFIG` points at a read-only
  placeholder file (`~/.local/state/kubewarp/none.kubeconfig`, server in the `.invalid`
  domain), so `kubectl` and `oc` fail fast instead of acting on a forgotten cluster. A
  child shell inherits its parent's selection (`KUBEWARP_CLUSTER` is set).

### Files

| Path | Content |
|---|---|
| `~/.kube/config.<name>` | One kubeconfig per cluster. kubewarp reads and refreshes them; it never merges them. |
| `~/.config/kubewarp/config.yaml` | Clusters (type, colour, order, accepted certificates and login programs), key bindings, diagnostics. Schema has a `version:` field. |
| `~/.cache/kubewarp/status/<name>.json` | Last known status per cluster: time, state (`valid`, `expired`, `reachable`, `trusted`, `insecure`, `untrusted`, `unreachable`, `broken`), detail. |
| `~/.local/state/kubewarp/none.kubeconfig` | Placeholder kubeconfig for "no cluster selected". |
| `~/.local/state/kubewarp/sync/`, `archive/` | What was last applied of each shared list, and archived kubeconfigs ([ADR 0005](0005-team-sync.md)). |

All paths follow `XDG_CONFIG_HOME`, `XDG_CACHE_HOME` and `XDG_STATE_HOME` on Linux and macOS.
`KUBEWARP_KUBE_DIR` overrides `~/.kube`.

New files holding tokens or settings get mode 0600; an existing `config.yaml` keeps its mode,
unless the address of a list in it holds a login. All are replaced atomically (write to a temp
file, then rename).

### Status model

The menu never waits on the network. It draws every row from the status cache, then
re-checks stale entries in parallel and updates each row as its result arrives.

- `valid`, `reachable`, `trusted` and `insecure` entries are used for 60 seconds.
- Every other state is re-checked each time a menu opens.
- Every login, from any entry point, writes its result to the cache.
- One check with `oc` or `kubectl` per cluster at a time, across processes (file lock). The
  credential-free check of [ADR 0004](0004-login-programs.md) takes no lock.

### Login flow

1. Check the token (see above).
2. On an authentication error, if the network is up, run `oc login -w` and check again.
3. On a network error, run diagnostics and report the most likely cause: no network,
   local endpoint down, DNS, or an optional Teleport VNet check (interface, daemon,
   session expiry).

Exit codes for scripting: 0 ok, 1 authentication failed, 2 cluster unreachable or its
certificate not trusted, 3 wrong usage or unknown cluster.

### Key bindings

Every menu action has a name (`switch`, `relogin-expired`, `search`, …). Defaults are
built in; `config.yaml` maps any action to one or more keys. The menu help line is
generated from the active bindings. `kubewarp config check` reports unknown actions and
keys bound twice in one menu.

### Profiles

A profile is a YAML file with the shared part of a team's setup: cluster list with API
URLs, types and colours, the MCP write allowlist, and which diagnostics are on.
`kubewarp setup --profile <file or URL>` applies it idempotently and records its source,
so later updates re-apply it. Organisations keep their profile in their own repository;
kubewarp itself ships no organisation-specific data.

Built so far: the cluster list (`kubewarp import <file or URL>` and `setup --profile`). It
only adds clusters. The recorded source became `kubewarp sync`
([ADR 0005](0005-team-sync.md)). The allowlist and diagnostics follow.

### Updates

Planned, not built:

- At most once a day, kubewarp checks the latest GitHub release in the background
  (2 s timeout, cached) and prints one line when a newer version exists. Off with
  `update.check: false` or `KUBEWARP_NO_UPDATE_CHECK=1`.
- After an update: migrate the config and re-sync MCP entries.

Built:

- `kubewarp update` downloads the release, verifies its signature and checksum and replaces
  the binary atomically. The shell setup calls the binary, so it needs no refresh.
- When installed by a package manager, kubewarp does not replace itself and names the
  package manager command instead.

### Build and release

- Tool versions pinned in `mise.toml`; CI uses the same file.
- goreleaser builds archives, `checksums.txt` and SBOMs, and signs `checksums.txt` with an
  ECDSA P-256 key. Not cosign or GitHub attestations: users would need another program to
  check them, while this needs only Go's standard library and `openssl`.
- Conventional Commits. `CHANGELOG.md` and the release notes are written by hand.

## Alternatives considered

| Alternative | Why not |
|---|---|
| Keep the shell scripts and add an installer | macOS ships bash 3.2 and lacks `flock` and `setsid`; fzf version drift; no tests |
| Use fzf as the menu from Go | Keeps an external dependency; live updates need fzf's socket API |
| Merge all clusters into one kubeconfig | One expired or broken entry affects all; per-cluster files are what users already have |
| Full client-go | Larger binary; exec credential plugins (e.g. Teleport, cloud CLIs) would need extra handling that `oc` and `kubectl` already do |

## Consequences

- One download. Runtime dependencies: `oc` for OpenShift clusters, `kubectl` for Kubernetes
  clusters (`oc` can stand in for `kubectl`).
- The menu, search and live refresh become ordinary, testable Go code.
- Behaviour of the original tool has to be re-verified feature by feature
  ([features.md](../features.md) tracks it).
