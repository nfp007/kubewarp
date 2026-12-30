# ADR 0003: One binary, shared core, no daemon

- Status: accepted
- Date: 2026-11-24

## Context

kubewarp has two kinds of users of the same state: people (menu, `kw` commands) and AI
assistants (the MCP integration, ADR 0002). Both need the cluster list, the status cache
and the login flow. The question is whether to ship them as separate programs, for example
a backend service plus a UI client.

## Decision

1. **One binary.** The menu, the CLI, the MCP proxy (`kubewarp mcp serve`, planned) and the
   login flow are subcommands of `kubewarp`.
2. **Shared core, thin front ends.** Front ends only translate input and output; all logic
   lives in shared packages.

   | Package | Role |
   |---|---|
   | `internal/config` | config file, schema version, validation |
   | `internal/kubeconfig` | reads per-cluster kubeconfigs |
   | `internal/importer` | adopts existing kubeconfig files |
   | `internal/profile` | shared cluster lists |
   | `internal/teamsync` | following shared lists: reading, planning, applying |
   | `internal/manage` | changes to the cluster list and its files |
   | `internal/check` | status checks, logins, certificates, login programs |
   | `internal/tlscert`, `internal/diagnose`, `internal/tools` | certificates, network diagnosis, finding programs |
   | `internal/status` | status cache (files) |
   | `internal/keymap` | named actions → keys |
   | `internal/shell` | shell integration code |
   | `internal/setup` | shell startup files |
   | `internal/selfupdate` | finding and verifying releases, state of the daily look |
   | `internal/clean`, `internal/palette` | safe text, colours |
   | `internal/flock`, `internal/fsutil`, `internal/paths` | locks, atomic writes, file locations |
   | `internal/menu` | menu front end |
   | `internal/cli` | command front end |
   | `internal/mcp` (planned) | MCP front end |

3. **No daemon.** Processes share state through files in the cache directory: one status
   file per cluster, written atomically, with a file lock per cluster for checks and
   logins. The MCP proxy runs for as long as the AI client keeps it running and can refresh
   status while it does; nothing has to be installed as a service. The
   daily look for a new version is a process that ends by itself (ADR 0006).

## Alternatives considered

| Alternative | Why not |
|---|---|
| Separate UI and backend binaries | Two files to install and update in lockstep; the cache format becomes a compatibility contract between them |
| Background daemon with a socket | Needs autostart per platform (systemd, launchd), restart after updates and a "daemon not running" path in every front end |

## When to revisit

- **Live status without polling**, or one login shared by several MCP clients at the same
  moment: add `kubewarp daemon` as a mode of the same binary, not a separate program.
- **ADR 0002 option B2** (compiling `kubernetes-mcp-server` into kubewarp) pulls in large
  Kubernetes client libraries. If it happens, it gets its own `cmd/kubewarp-mcp` in this
  repository, built and versioned by the same release, so the main binary stays small.

## Consequences

- One download, one version, one update path.
- Every front end must keep stdout clean where a caller evaluates it: the `kw` shell
  function evaluates the output of `kubewarp shell`, so menus draw on the terminal device
  and messages go to stderr.
