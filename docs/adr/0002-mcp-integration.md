# ADR 0002: OpenShift MCP integration

- Status: accepted (option A now, option B as the target)
- Date: 2026-11-12

## Context

AI assistants reach clusters through MCP servers such as
[`kubernetes-mcp-server`](https://github.com/containers/kubernetes-mcp-server), which take
a `KUBECONFIG` list and expose Kubernetes and OpenShift tools. Two problems appear in
daily use:

1. **Expired tokens.** An expired OpenShift token turns every tool call into
   `Unauthorized`. The assistant cannot run a browser login, so the session stalls.
2. **Configuration drift.** The MCP server's `KUBECONFIG` list and the list of clusters
   that may be changed (write access) are maintained by hand and fall out of sync with the
   clusters the user actually has.

A common setup uses two servers: a read-only one over all clusters and a write-enabled one
over an allowlist of development clusters.

## Options

| Option | How it works | Pros | Cons |
|---|---|---|---|
| A. Config manager | kubewarp writes the MCP server entries (read-only server + write allowlist) into the client's configuration and installs a client hook that runs `kubewarp login --context <ctx>` on an authentication error | Small; proven in the predecessor tool | Re-login depends on the client supporting hooks (today: Claude Code); needs Node / npx for the MCP server |
| B. MCP proxy | The client's MCP entry runs `kubewarp mcp serve --ro` or `--rw`. kubewarp starts a pinned `kubernetes-mcp-server` as a child process, relays all messages, detects authentication errors in tool results, runs the browser login and retries the call. It adds its own tools: `kubewarp_clusters` (status table) and `kubewarp_login` | Works with any MCP client; no hook; kubewarp enforces the write allowlist itself; the assistant can see cluster status | More code: MCP message handling via the official Go SDK (`github.com/modelcontextprotocol/go-sdk`) |
| B2. Proxy with built-in server | As B, with `kubernetes-mcp-server` (written in Go, public `pkg/` packages) compiled into kubewarp | One binary, no Node | Couples kubewarp to that project's internal API; its changes become kubewarp's work. Stability of its `pkg/` API as a library is not verified |

## Decision

1. Implement **A** first. It turns today's working setup into a supported feature quickly.
   - `kubewarp mcp sync` writes the server entries from the cluster list: the read-only
     server gets every OpenShift config, the write-enabled server only the allowlist from
     the config or profile.
   - `kubewarp mcp install --client claude-code` installs the hook. Other clients follow
     when they offer an equivalent hook.
2. Make **B** the default once it covers A's behaviour. `kubewarp mcp sync` then writes
   `kubewarp mcp serve` entries instead, and the hook is no longer needed.
3. Revisit **B2** after B is stable.

### Rules for both

- The write allowlist lives in kubewarp's config (or profile), not in each client's file.
- Every login triggered by MCP writes the status cache, so the menu and the assistant see
  the same state.
- A login started for MCP has a time limit (default 280 s) and reports one of: re-logged
  in and retry; still unauthorized; cluster unreachable with the diagnosis; timed out.
- kubewarp never logs tokens or tool payloads.
- The `kubernetes-mcp-server` version is pinned by kubewarp and updated with kubewarp
  releases.

## Consequences

- Users get re-login inside AI sessions immediately with A, but only in Claude Code.
- B moves kubewarp into the MCP data path. It must add no noticeable latency and must pass
  every message through unchanged except the retried calls and its own tools.
- MCP clients' configuration formats differ; each supported client needs its own writer
  and tests.
