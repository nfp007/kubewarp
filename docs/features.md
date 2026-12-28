# Features

kubewarp keeps one kubeconfig per cluster and lets you switch between them from a menu,
with each cluster's login status shown and refreshed live.

Status: **planned** = designed, not built · **in progress** · **done**.

## Switching

| Feature | What you get | Status |
|---|---|---|
| Switch menu | `kw` opens a menu of your clusters in a box: key legend, column headers, `[1]`–`[9]` numbers, name in its colour, status, type, API server. Enter switches. Scrolls when the terminal is too low. | done (status from cache; checks: see below) |
| Number keys | `1`–`9` switch to the first nine clusters directly. | done |
| Direct switch | `kw <name>` switches without the menu; so does `kw <number>`, with the number from the menu or `kw list`. `kw login`, `kw list` and `kw export` take numbers too. A cluster with exactly that name wins over the number. | done |
| No cluster | `n` in the menu, or `kw none`, unselects. New shells start with no cluster selected, so `kubectl` cannot hit a forgotten cluster. | done |
| Current marker | The selected cluster is marked at the start (`▶`) and end (`◀ current`) of its row. | done |
| Search | `/` filters clusters by name as you type; Enter keeps the filter, Esc clears it. | done |
| Prompt segment | `kubewarp prompt`: the selected cluster's name in its colour (`--style arrow` as a Powerline block, `--context` adds the kubeconfig context, `--fields` for theme segments), for fish, bash, zsh and starship. | done |
| Prompt in setup | `kubewarp setup` shows the prompt styles (plain, arrow, none) as they will look and asks for one; `--prompt-right` adds the context on the right; `kubewarp init` wraps the existing prompt (no prompt file is edited), keeps its exit status, joins arrows with oh-my-fish themes. Arrow needs a Powerline or Nerd font (links in the docs; no fonts installed). Powerlevel10k: no hook, a snippet in the docs. | done |
| oc / kubectl guard | While no cluster is selected, `oc` and `kubectl` refuse to run (help, completion, `version --client`, `--kubeconfig` stay allowed). `oc login` / `logout` drop the cached status. `--no-guard` turns it off. | done |

## Login and status

| Feature | What you get | Status |
|---|---|---|
| Status column | `valid`, `expired`, `reachable`, `trusted`, `insecure`, `untrusted`, `unreachable`, `broken` per cluster; the highlighted row shows why. | done |
| Untrusted server certificate | A check, or an `oc login`, that fails on a server certificate (x509) shows `untrusted`, not `unreachable`, and never starts a login (oc would offer to switch certificate checks off). Enter on the row, or `kw <name>` / Test in a terminal, shows the certificates of the API server and, on OpenShift, of the OAuth server that `oc login -w` gets its token from (found through `/.well-known/oauth-authorization-server`, without credentials): state, validity, SHA-256, issuer. Choices: **trust these certificates** (added to `certificate-authority-data`, fingerprints recorded as `trusted:` in the config; the row shows `trusted`), **allow insecure connections** (`insecure-skip-tls-verify: true`, recorded as `insecure: true`; the row shows `insecure` in red), or change nothing (preselected, so a stray Enter accepts nothing). The dialog is the same in the menu and for `kw <name>`, `kw login` and Test; without a terminal nothing is asked. Trust is offered only when no trusted CA signed a certificate (not for an expired one, a wrong host name, a CA file or a `proxy-url`); insecure only when the kubeconfig has no CA of its own. When the servers change their certificates, the cluster is `untrusted` again. The dialog then says that the certificate CHANGED and shows the fingerprint accepted before. Once the system's CAs trust the servers, the dialog offers to remove the accepted certificates (only those kubewarp added) or to switch checks on again (also when `oc` or an edit switched them off). Any of these changes drops the cached state, so the next switch checks again. Reading the certificates sends nothing but TLS handshakes and that one request. | done |
| Unknown login programs | A program that a kubeconfig names and kubewarp does not know is shown on import and run only after you allowed it for that cluster; asked again when the command changes. | done |
| Live refresh | The menu opens instantly from cached status; a turning icon (`⠹`) marks rows with a running check or login; they update as it finishes. | done |
| Login on switch | Switching to an OpenShift cluster with an expired token opens the browser login (`oc login -w`). | done |
| Cloud and OIDC logins | EKS (`aws sso login`, `aws login`), GKE (`gcloud auth login`), AKS (`az login`, `azd auth login`, `kubelogin`) and `kubectl oidc-login`, recognised from the kubeconfig. Programs that open a browser by themselves are called only when you switch, never by a check. The menu, `kw list` and the manage details show the login behind the type (`k8s · eks`); the type itself stays `kubernetes`. | experimental: not tested against real clusters |
| Re-login all expired | `r` in the menu starts the browser logins for every expired cluster at once; results appear as each finishes; quitting the menu cancels them. A login that needs your input (such as a device code) is rerun with the terminal handed over, then the menu returns. | done |
| Diagnosis | When a cluster is unreachable, kubewarp says why: no network, local endpoint down, DNS, or Teleport VNet state (optional, `diagnostics.teleport`). Reports only; never logs in to Teleport. | done |
| `kw list` | Check all (or the named) clusters now and list them with status, type, server and detail. Never logs in. `--names` prints only the names, at once. The exit code is 0 whatever the status is. | done |
| `kw login` | Check the current (or named) cluster and log in if needed; `--nodes` lists nodes after; `--timeout` for scripts and hooks. Exit codes 0 ok / 1 failed / 2 unreachable / 3 wrong usage or unknown cluster. | done |

## Requirements

kubewarp calls the official clients, so every login method they support (tokens, exec
plugins) works:

| Tool | Needed for |
|---|---|
| `oc` | OpenShift clusters: status check (`oc whoami`) and browser login (`oc login -w`) |
| `kubectl` | Kubernetes clusters: status check (`kubectl get --raw /version`) |
| login programs | only clusters whose kubeconfig names one (`users[].user.exec.command`) |

`kubewarp doctor` shows what is missing and how to install it for your OS and CPU; the menu
warns at the top when a needed tool is missing.

| Feature | What you get | Status |
|---|---|---|
| `kubewarp doctor` | Checks config, `oc`, `kubectl`, the login programs your kubeconfigs name (such as `aws`, `gke-gcloud-auth-plugin`, `kubelogin`), `tsh` (with Teleport diagnosis) and the shell integration; prints install commands for missing tools. | done |

## Managing clusters

| Feature | What you get | Status |
|---|---|---|
| Manage menu | `e` in the menu or `kw manage`: test / login (with node list), type, colour, API server URL (https; another host asks first, and drops accepted certificates), rename, edit raw (`$VISUAL` / `$EDITOR`), delete, reorder (`k` / `j`), re-login expired (`l`). A detail pane shows file, status, server, user, context and order (from files and cache only). Renaming or deleting the selected cluster updates the shell. | done |
| Create | `kw new [name]`, `n` in the manage menu, or the menu on an empty list: name, type, colour; OpenShift: API URL, then the browser login (`oc login -w`), after kubewarp's own certificate dialog if the certificate is not trusted; k8s: copy a kubeconfig or fill in a template in the editor. | done |
| Add existing files | `kw new` and `n` first list the `config.<name>` files in the kube dir that are not in the list (type guessed from the server URL, server or the reason a file cannot be added); picking one asks only the colour. `kw new <name>` of such a file adds it directly. The manage legend counts them: `[n] New (2 not added)`. | done |
| Safe file changes | Delete removes only `config.<name>` (a symlink, never its target); rename and create never replace an existing file or dangling link; names of subcommands (`list`, `new`, …) are refused; a dangling symlink can be relinked. | done |
| MCP entries | Create, rename, delete and type changes do not yet update the Claude MCP kubeconfig lists; that comes with the MCP phase. | planned |
| Shared cluster list | `kubewarp import <file or https address>`, or in the setup: adds a team's clusters (name, type, API server, colour) after showing them and asking. Only adds: clusters in the list and existing kubeconfigs stay as they are. New clusters get a kubeconfig without a login; OpenShift logs in through the browser on the first switch. No credentials and no switched-off certificate checks in the file; https only. | done |
| Import | `kubewarp import` takes over an existing setup of `~/.kube/config.*` files, including type, colour and order from the predecessor tool's side files. Lock files, backup copies, reserved names and files that are no kubeconfig are skipped and named. | done |
| Split a kubeconfig | `kubewarp import ~/.kube/config` lists the clusters of a kubeconfig that holds several. Each one picked gets its own file with only its own login; the original is only read. A file with one cluster works too. Run again, it offers to replace the logins of clusters you have, one by one. The setup offers it for `~/.kube/config`. | done |
| Export | `kubewarp export <file>` writes a shared cluster list from the clusters you pick or name: names, types, API servers, colours, never logins. | done |

## AI assistants (MCP)

| Feature | What you get | Status |
|---|---|---|
| MCP sync | Read-only MCP server over all OpenShift clusters, write-enabled server over an allowlist; kept in sync with your cluster list. | planned |
| Re-login from AI sessions | An expired token during an AI session triggers the browser login and the call is retried (Claude Code hook first, any client later). | planned |
| Cluster status for the assistant | `kubewarp_clusters` and `kubewarp_login` tools via the kubewarp MCP proxy. | planned |

See [ADR 0002](adr/0002-mcp-integration.md).

## Configuration and setup

Example `config.yaml`:

```yaml
version: 1
clusters:
  - name: prod
    type: openshift
    color: red
  - name: dev
    type: kubernetes
    color: green
keys:
  switch:            # menu
    quit: [q]        # action: keys (replaces the defaults; Ctrl-C always quits)
    none: []         # unbind
diagnostics:
  probeURL: https://1.1.1.1   # fetched to tell "no network" from "cluster down"
  teleport: false             # check Teleport VNet and tsh session for VNet hosts
```

Switch menu actions (`keys.switch`): `up`, `down`, `switch`, `none`, `search`, `quit`,
`relogin-expired`, `manage`, `jump-1` … `jump-9`.

Manage menu actions (`keys.manage`): `up`, `down`, `open`, `test`, `type`, `color`,
`server`, `rename`, `edit`, `delete`, `new`, `relogin-expired`, `move-up`, `move-down`,
`search`, `back`, `quit`. As in the predecessor, `k` / `j` move the highlighted cluster
here; the arrow keys navigate.

| Feature | What you get | Status |
|---|---|---|
| Config file | `~/.config/kubewarp/config.yaml` for clusters and preferences; versioned schema. | done (clusters, keys) |
| Key bindings | Every menu action can be bound to your own keys. | done (switch and manage menus) |
| Config check | `kubewarp config check` (also run by `doctor`): unknown keys, invalid values, missing kubeconfigs, unknown key actions. Normal loading ignores unknown keys so an older kubewarp reads a newer config. | done |
| Setup | The install script offers it; `kubewarp setup` sets up the shell it is run from (fish, zsh, bash). Six steps (shell, `PATH`, prompt, startup file, clusters, programs), each showing what was checked and what is done. At most three questions: add the install directory to `PATH` (only if missing), prompt style, where the clusters come from (only if there are new ones or the list is empty). Safe to re-run; `--shell` for another shell, `--name` for another command name than `kw`, `--yes` for scripts, `--remove` to undo in every shell. MCP registration follows with the MCP phase. | done (shells) |
| Profiles | `kubewarp setup --profile <file or https address>` sets up the shell and adds a team's shared cluster list. Shared settings and re-applying from a recorded source are planned. | done (cluster list) |
| Shells | fish, bash, zsh via `kubewarp init <shell> [--name kw]`. | done (menu verified in fish and bash; all three shells by automated end-to-end tests) |
| Completions | `kw <TAB>`: clusters with API server, `none`, subcommands; cluster names after `login`/`list`, file names after `import`/`export`. `kubewarp <TAB>`: all commands and flags. fish, bash, zsh. | done |

## Updates

| Feature | What you get | Status |
|---|---|---|
| Update notice | One line when a newer release exists; checked at most daily, never slows you down. | planned |
| `kubewarp update` | Download the latest release, verify its signature and checksum and replace the binary; `--check` only looks. Points to `mise upgrade` for mise installs. | done |
| `kubewarp uninstall` | Shows what will be removed and asks; removes the shell setup from every shell and the binary; `--purge` also config, cache and state. Kubeconfigs are never touched. | done |
| Install script | `scripts/install.sh`: download, signature and checksum check, install to `~/.local/bin`. | done |
| Uninstall script | `scripts/uninstall.sh`: also when the binary is gone; `--purge` removes config, cache and state. | done |
