<p align="center">
  <img src="docs/images/banner.png" alt="kubewarp: switch between Kubernetes and OpenShift clusters from one menu, with login status at a glance" width="800">
</p>

# kubewarp

Switch between Kubernetes and OpenShift clusters from one menu. Every cluster has its own
colour, you see at a glance where you are still logged in, and an expired OpenShift session
is renewed through the browser when you switch to it.

![kubewarp menu with six example clusters in different states](docs/images/menu.svg)

- **One menu for all clusters:** press a number or Enter and your terminal uses that cluster.
- **Login status up front:** no more finding out from a failed command that a token expired.
- **Each terminal on its own:** switching in one window does not change the others.
- **No accidents on a forgotten cluster:** a new terminal starts with no cluster selected,
  and `oc` / `kubectl` refuse to run until you pick one.
- **The cluster in your prompt,** in its colour, if you want it.

Works on Linux and macOS (amd64 and arm64) in fish, zsh and bash.

> Early development: things can still change between releases.

**Contents:** [Install](#install) · [First steps](#first-steps) · [The menu](#the-menu) ·
[Commands](#commands) · [Cluster status](#cluster-status) ·
[Managing clusters](#managing-clusters) · [Logging in](#logging-in) · [Settings](#settings) ·
[Troubleshooting](#troubleshooting) · [Update and uninstall](#update-and-uninstall)

## Install

**1. Download.** Installs the latest release to `~/.local/bin`:

```sh
curl -fsSL https://raw.githubusercontent.com/nfp007/kubewarp/main/scripts/install.sh | bash
```

**2. Set up your shell.** The installer offers to start this for you. To run it yourself,
or again later:

```sh
~/.local/bin/kubewarp setup
```

**3. Load it.** Run the `exec` command setup prints, or open a new terminal.

**4. Use it.** Run `kw` to pick a cluster. None there yet? See [First steps](#first-steps).

### What setup does

Setup goes through six steps. Each shows what it checked and what it does about it.

| Step | Checks | Then |
|---|---|---|
| 1. Shell | which shell you use, and whether it is set up | nothing yet |
| 2. PATH | whether your shell finds `kubewarp` | asks to add its directory if it does not |
| 3. Prompt | whether your prompt shows the selected cluster | asks how to show it |
| 4. Startup file | whether your shell loads kubewarp | writes the file |
| 5. Clusters | your cluster list and `~/.kube` | if it finds new clusters or the list is empty, asks: add the kubeconfigs it found, pick from [`~/.kube/config`](#one-large-kubeconfig), load a [shared list](#shared-cluster-list), or skip |
| 6. Programs | `oc`, `kubectl`, and login programs your clusters use | tells you how to install what is missing |

**Files setup touches:** only these, all in your home directory and without `sudo`.

| File | Change |
|---|---|
| your shell's startup file: `~/.config/fish/conf.d/kubewarp.fish`, `~/.zshrc`, or `~/.bashrc` (macOS: the first of `~/.bash_profile`, `~/.bash_login`, `~/.profile` that exists) | fish: a new file; zsh and bash: one marked block, the rest of the file stays as it is |
| `~/.config/kubewarp/config.yaml` | your cluster list, only if you add clusters |
| `~/.kube/config.<name>` | one new file per cluster you pick from `~/.kube/config` or a shared list; an existing file changes only if you add or replace its login that way |
| `~/.local/state/kubewarp/none.kubeconfig` | an empty kubeconfig, used while no cluster is selected |

To see all changes first, run `kubewarp setup --dry-run`. [All files kubewarp uses](docs/install.md#files).

You also need the official client for your clusters: `oc` for OpenShift, `kubectl` for
Kubernetes. `kubewarp doctor` tells you what is missing and how to install it.

Other ways to install, all options and prompt styles: [docs/install.md](docs/install.md).

## First steps

kubewarp keeps **one kubeconfig file per cluster**, named `~/.kube/config.<name>`. The part
after the dot is the name in the menu: `~/.kube/config.prod` becomes `prod`.

| You have | Do this |
|---|---|
| files named `~/.kube/config.<name>` | `kw import` (setup offers it too) |
| one `~/.kube/config`, also with many clusters | `kw import ~/.kube/config` ([how](#one-large-kubeconfig)) |
| a cluster list from your team | `kw import <file or https address>` ([how](#shared-cluster-list)) |
| an OpenShift cluster, no file yet | `kw new`: enter the API URL and log in through the browser |

A `config.<name>` file with several contexts counts as one cluster and uses its current context.

Then switch:

```sh
kw            # open the menu, pick a cluster
kw prod       # or go there directly
kw 2          # or by its number in the menu
kubectl get nodes
kw none       # done: no cluster selected
```

## The menu

`kw` opens it. The bar at the top always shows the available keys.

| Key | Does |
|---|---|
| `1`–`9` | switch to that cluster |
| `↑` `↓`, Enter | choose and switch |
| `/` | search by name |
| `r` | log in again to all expired clusters |
| `n` | select no cluster |
| `e` | manage clusters |
| Esc, `q` | leave without switching |

The menu opens at once with the last known status. A turning icon (`⠹`) before the
status means that a check or login is running; the row updates by itself.

## Commands

| Command | Does |
|---|---|
| `kw` | open the menu |
| `kw <name>` | switch directly; logs in first if the session expired |
| `kw <number>` | the same, with the number from the menu or `kw list` |
| `kw none` | select no cluster |
| `kw login [name]` | check the selected (or named) cluster and log in if needed (`--nodes` also lists its nodes) |
| `kw list [name]...` | check all clusters, or the named ones, now and list them; never logs in |
| `kw new [name]` | add a cluster |
| `kw manage` | rename, recolour, reorder, edit or delete clusters |
| `kw import` | add new `~/.kube/config.<name>` files |
| `kw import <kubeconfig>` | add the cluster of a kubeconfig, or pick from a [large one](#one-large-kubeconfig) |
| `kw export <file> [name]...` | write a [cluster list](#shared-cluster-list) for your team |
| `kw import <file or https address>` | add the clusters of a [shared list](#shared-cluster-list) |
| `kw setup` | set up your shell, the prompt and the clusters |
| `kw doctor` | check your setup |
| `kw update` | update kubewarp |
| `kw uninstall` | remove kubewarp |
| `kw version` | show the version |
| `kw help` | list all commands; `kw <command> --help` shows the options of one |

`kw login`, `kw list` and `kw export <file>` take the number of a cluster too. A cluster whose
name is a number, such as `1`, is always found by its name first. New clusters cannot have the name of a command, such as `list`
or `export`; one that already has it can be selected only in the menu.

Tab completes cluster names and commands.

## Cluster status

| Status | Meaning | What to do |
|---|---|---|
| `valid` | logged in | |
| `expired` | not logged in, or the session ended | switch to it, or press `r` in the menu |
| `reachable` | the Kubernetes API answers | |
| `trusted` | works; you accepted its certificate | |
| `insecure` | works, but certificate checks are switched off | once its certificate is valid, press Enter on it to switch them on again |
| `untrusted` | its certificate is not trusted | press Enter on it to decide (see below) |
| `unreachable` | no answer | the highlighted row shows why: no network, DNS, cluster down |
| `broken` | the kubeconfig cannot be read | `kw manage`, then `e` to edit it |

A Kubernetes cluster that is `reachable` answers, but kubewarp cannot tell whether your login
there is still valid. For EKS, GKE and AKS it can in most cases ([Logging in](#logging-in)).

**Untrusted certificates.** A new cluster that is still being set up often has a certificate
your computer does not know. Enter on it shows the certificate and the choices that apply:
trust it, allow insecure connections for this one cluster, or change nothing (preselected).
Trust a certificate only if you know where it comes from.

## Managing clusters

Press `e` in the menu, or run `kw manage`:

| Key | Does |
|---|---|
| `n` | new cluster |
| `t` | test, and log in if needed |
| `l` | log in again to all expired clusters |
| `r` | rename (renames the kubeconfig file too) |
| `c` | colour |
| `y` | type: OpenShift or Kubernetes |
| `s` | API server URL (asks before the saved login goes to another server) |
| `e` | edit the kubeconfig in your editor |
| `k` / `j` | move the cluster up / down in the list |
| `d` | delete (removes the kubeconfig file too) |

Creating or renaming never overwrites an existing file.

### One large kubeconfig

Many people have one `~/.kube/config` with everything in it. kubewarp splits it:

```sh
kw import ~/.kube/config
```

- You see all clusters in the file and tick the ones you want: Space ticks one, `a` all or
  none, `e` edits a name, Enter adds them.
- Each one gets its own `~/.kube/config.<name>` with nothing but its own login. The large file
  is only read, never changed.
- One entry per cluster and login: contexts that differ only in the namespace become one, with
  the namespace of the current context.
- Clusters without a login and servers you already have start unticked, with the reason. Broken
  entries are shown but cannot be ticked.
- Run it again when the large file has new logins. A cluster you already have, with the same
  server and user name, is offered with "replace its login": tick it to take over the login from
  the file. Nothing else of it changes, and `--yes` never replaces a login.
- A cluster you have without a login, for example from a team list, gets the one from the file.
- A kubeconfig with a single cluster works too, from any folder: `kw import ~/Downloads/lab.yaml`.
  A file that is already named `~/.kube/config.<name>` is used as it is, without a copy.
- `kubewarp setup` offers the same for `~/.kube/config`.
- `--dry-run` only shows the list; `--yes` adds what is ticked without asking.

### Shared cluster list

A team can keep its clusters in one file, so nobody has to type them in. Write it from your own
list:

```sh
kw export team.yaml              # pick the clusters
kw export team.yaml prod stage   # or name them
```

`--yes` exports all clusters that others can use; `--force` replaces an existing file.

The file never holds logins or certificates. It looks like this:

```yaml
version: 1
clusters:
  - name: prod
    server: https://api.prod.example.com:6443
    type: openshift    # or kubernetes; guessed from the server if missing
    color: red         # optional
```

```sh
kw import team.yaml
kw import https://example.com/team.yaml
```

- kubewarp shows the clusters and asks before it adds them. It only adds: your clusters and
  existing kubeconfigs stay as they are.
- The file holds no passwords or tokens and cannot switch certificate checks off.
- The address must be readable without a login. Otherwise download the file first.
- Use only lists from people you trust: you will log in to the servers they name.

## Logging in

kubewarp starts the login when you switch to a cluster you are not logged in to. `r` in the
menu does it for all expired clusters.

| Cluster | Login | Status |
|---|---|---|
| OpenShift | browser login (`oc login -w`) | supported |
| Amazon EKS | `aws sso login` or `aws login`, whichever the profile uses | **experimental** |
| Google GKE | `gcloud auth login` | **experimental** |
| Azure AKS | `az login`, or the sign-in of `kubelogin` | **experimental** |
| OIDC (company login) | the sign-in of `kubectl oidc-login` | **experimental** |
| token, certificate or access key | none: get a new one when it expires | |

> **Experimental** means: written from the documentation and source code of these tools and
> tested only with stand-ins, never against a real cluster of that kind. It may not work.
> Please [report](https://github.com/nfp007/kubewarp/issues) what happens, good or bad.

The menu shows the login behind the type, for example `k8s · eks`. It is read from the
kubeconfig; a cluster with a fixed token shows only `k8s`.

How to add such a cluster, and what to know about each:
[docs/install.md](docs/install.md#cloud-and-oidc-clusters-experimental).

## Settings

| To change | Run |
|---|---|
| prompt style | `kubewarp setup --prompt plain` (or `arrow`, `none`) |
| kube context on the right side of the prompt (fish, zsh) | `kubewarp setup --prompt-right` |
| command name, for example `k` instead of `kw` | `kubewarp setup --name k` |
| let `oc` / `kubectl` run with no cluster selected | `kubewarp setup --no-guard` |
| use kubewarp in another shell too | `kubewarp setup` in that shell |

Clusters, colours and your own key bindings are in `~/.config/kubewarp/config.yaml`; see the
[example](docs/features.md#configuration-and-setup).

## Troubleshooting

Start with `kubewarp doctor`: it checks the configuration, `oc`, `kubectl` and your shell.

| Problem | Solution |
|---|---|
| `kubewarp: command not found` | run `~/.local/bin/kubewarp setup`; it offers to fix your `PATH` |
| `kw: command not found` | open a new terminal; if it is still missing, run `kubewarp setup` in this shell |
| `oc` / `kubectl` refuse to run | no cluster is selected: pick one with `kw` |
| the arrow in the prompt is a box or `?` | your terminal's font has no arrow: `kubewarp setup --prompt plain`, or [install a font](docs/install.md#prompt) |
| a cluster is missing from the menu | name its file `~/.kube/config.<name>` and run `kw import`, or run `kw import <file>` |

Still stuck? [Open an issue](https://github.com/nfp007/kubewarp/issues) with the output of
`kubewarp doctor`. Remove names and paths you do not want to publish. For a security problem,
[report it privately](SECURITY.md).

## Update and uninstall

| Command | Does |
|---|---|
| `kubewarp update` | update to the latest release (`--check` only looks) |
| `kubewarp uninstall` | show what will be removed, ask, then remove kubewarp and its shell setup |
| `kubewarp uninstall --purge` | also remove your cluster list, cache and state |

An update is installed only if it is signed with kubewarp's release key. It keeps your
clusters and settings. Your kubeconfig files always stay where they
are. With v0.2.0, which has neither command, run the install command again to update.

## More

- [All features](docs/features.md), including planned ones such as support for AI assistants
  that work on OpenShift clusters
- [Install and setup in detail](docs/install.md)
- [Security](SECURITY.md): report a problem, how releases are signed
- [Contributing](CONTRIBUTING.md): build, test, release, design documents

## License

[Apache-2.0](LICENSE)
