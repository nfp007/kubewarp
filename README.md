<p align="center">
  <img src="docs/images/banner.png" alt="kubewarp: all your clusters in one menu, one list for the whole team. For Kubernetes and OpenShift." width="800">
</p>

# kubewarp

Switch between Kubernetes and OpenShift clusters from one menu. Every cluster has its own
colour, you see at a glance where you are still logged in, and an expired OpenShift session
is renewed through the browser when you switch to it. Working in a team? Share one list of
clusters, and kubewarp keeps everyone's menu up to date.

![kubewarp menu with eight example clusters in different states; the key to log in again to the three expired ones is highlighted](docs/images/menu.svg)

Once a cluster is selected, your prompt shows it in its colour. Setup lets you choose plain text or
an arrow (needs a [font that has it](docs/install.md#prompt)), or nothing:

![shell prompts with the clusters dev (green) and prod (red) selected: first as plain coloured text, then as a coloured block that ends in an arrow](docs/images/prompt.svg)

- **One menu for all clusters:** press a number or Enter and your terminal uses that cluster.
- **Login status up front:** no more finding out from a failed command that a token expired.
- **One list for the whole team:** a cluster is added, moved or retired once, and everyone has
  the change the next time they use kubewarp. From Git, https, S3 or a shared folder, never with
  credentials in it. [How it works](#share-clusters-with-your-team).
- **Each terminal on its own:** switching in one window does not change the others.
- **No accidents on a forgotten cluster:** a new terminal starts with no cluster selected,
  and `oc` / `kubectl` refuse to run until you pick one. Only what you start from a shell with a
  selected cluster, such as `tmux`, keeps that cluster.

Works on Linux and macOS (amd64 and arm64) in fish, zsh and bash.

> Early development: things can still change between releases.

| Page | What is in it |
|---|---|
| **This page** | [Install](#install) · [First steps](#first-steps) · [The menu](#the-menu) · [Commands](#commands) · [Teams](#share-clusters-with-your-team) · [Managing clusters](#managing-clusters) · [Logging in](#logging-in) · [Troubleshooting](#troubleshooting) · [Update and uninstall](#update-and-uninstall) |
| [Install and setup](docs/install.md) | all ways to install, what setup does, files, prompt, settings |
| [Clusters](docs/clusters.md) | status, certificates, manage, clone, split a large kubeconfig |
| [Teams](docs/teams.md) | share one cluster list and keep everyone in sync |
| [Logging in](docs/logins.md) | OpenShift, EKS, GKE, AKS, OIDC |
| [Commands](docs/commands.md) | every command with its options and exit codes |
| [All features](docs/features.md) | what is done and what is planned, such as support for AI assistants that work on OpenShift clusters |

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

**3. Open a new terminal.** The `kw` command works only in terminals opened after the setup. To
keep using the current one, restart its shell with `exec fish`, `exec zsh` or `exec bash`,
whichever you use; setup prints the right one at the end.

**4. Use it.** Run `kw` to pick a cluster. None there yet? See [First steps](#first-steps).

Setup checks your shell, `PATH`, prompt and clusters, and asks before it adds anything to your
`PATH` or your cluster list. It writes only to your home directory, without `sudo`;
`kubewarp setup --dry-run` shows all changes first.
[What setup does](docs/install.md#2-set-up-your-shell) · [All files](docs/install.md#files)

You also need the official client for your clusters: `oc` for OpenShift, `kubectl` for
Kubernetes. `kubewarp doctor` tells you what is missing and how to install it.

## First steps

kubewarp keeps **one kubeconfig file per cluster**, named `~/.kube/config.<name>`. The part
after the dot is the name in the menu: `~/.kube/config.prod` becomes `prod`.

| You have | Do this |
|---|---|
| files named `~/.kube/config.<name>` | `kw import` (setup offers it too) |
| one `~/.kube/config`, also with many clusters | `kw import ~/.kube/config` ([how](docs/clusters.md#migrate-from-one-large-kubeconfig)) |
| a cluster list from your team | `kw sync add <address>` ([how](#share-clusters-with-your-team)), or once: `kw import <file or https address>` |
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

![the kubewarp menu: the keys at the top, below them eight example clusters with status, type and server](docs/images/menu.svg)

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

When sessions have expired, `[r] Re-login 3 expired` lights up in orange: one key logs in to all of
them. It then counts the logins that still run (`Logging in 3…`), and is dimmed when there is nothing to do.
A search does not limit it.

## Commands

| Command | Does |
|---|---|
| `kw` | open the menu |
| `kw <name>`, `kw <number>` | switch directly; logs in first if the session expired |
| `kw none` | select no cluster |
| `kw list` | check all clusters now and list them |
| `kw new` | add a cluster |
| `kw import` | add kubeconfigs you have |
| `kw sync` | apply the changes of the team lists you follow |
| `kw doctor` | check your setup |
| `kw help` | list all commands |

Tab completes cluster names and commands. [All commands and options](docs/commands.md).

## Share clusters with your team

The cluster list is managed in one place, such as a Git repository, by everyone who may write there.
Each team member runs one command, once, and has the same clusters from then on.

![one list, clusters.yaml, with the clusters dev, stage and prod; kw sync brings them into the menus of Alice and Bob; Alice's own cluster my-lab is never touched](docs/images/team.svg)

For example, with a file in a folder everyone can open:

```sh
kw export /mnt/team/clusters.yaml      # once: create the list from your clusters
kw sync add /mnt/team/clusters.yaml    # each team member, once: follow the list
```

The file can also be in a Git repository, on a web server (https) or in an S3 bucket. Then put it
there after the export, and give `kw sync add` that address
([examples for each](docs/teams.md#create-and-follow-a-list)). From then on, everyone gets the changes made
to the file the next time they use kubewarp.

Your own clusters are never touched, and names and colours you chose stay.
[Who decides what](docs/teams.md#who-decides-what).

> **Whoever can write to the list decides which servers you log in to,** and whether their
> certificates are checked. A sync does not ask. Protect the list like code: few people with write
> access, and a review of each change. If the list adds a cluster with a login (EKS, GKE, AKS, OIDC), or
> changes its server or login, no login goes there **until you switch or log in to that cluster**; until
> then the menu shows only `reachable`. When you do, these programs often hand out a token without
> asking you again. `kw sync list` shows what the list has changed. With `kw sync notify` nothing
> changes before you run `kw sync`; `kw sync --dry-run` shows the changes.

More: [what a sync changes](docs/teams.md#what-a-sync-changes) · [autosync](docs/teams.md#autosync) ·
[the list file and its schema](docs/teams.md#the-list-file) · [all about teams](docs/teams.md)

## Managing clusters

Press `e` in the menu, or run `kw manage`:

![the manage screen: keys and clusters on the left, the details of the cluster prod on the right](docs/images/manage.svg)

You can rename, recolour, reorder, edit, [clone](docs/clusters.md#clone-a-cluster) and delete
clusters here. Creating or renaming never overwrites an existing file; deleting a cluster deletes
its kubeconfig file too. [All keys](docs/clusters.md#manage-clusters).

What `expired`, `untrusted` or `reachable` mean: [cluster status](docs/clusters.md#cluster-status).

**Trust a certificate only if you know where it comes from.** Enter on an `untrusted` cluster shows
it and asks; "change nothing" is preselected. [Untrusted certificates](docs/clusters.md#untrusted-certificates).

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

How to add such a cluster, and what to know about each: [docs/logins.md](docs/logins.md).

## Troubleshooting

Start with `kubewarp doctor`: it checks the configuration, the programs your
clusters need, the lists you follow and your shell. It changes nothing.

| Problem | Solution |
|---|---|
| `kubewarp: command not found` | run `~/.local/bin/kubewarp setup`; it offers to fix your `PATH` |
| `kw: command not found` | open a new terminal; if it is still missing, run `kubewarp setup` in this shell |
| `oc` / `kubectl` refuse to run | no cluster is selected: pick one with `kw` |
| the arrow in the prompt is a box or `?` | your terminal's font has no arrow: `kubewarp setup --prompt plain`, or [install a font](docs/install.md#prompt) |
| a list is not synced | `kubewarp doctor` shows the reason and what to do |
| a cluster is missing from the menu | name its file `~/.kube/config.<name>` and run `kw import`, or run `kw import <file>` |

Still stuck? [Open an issue](https://github.com/nfp007/kubewarp/issues) with the output of
`kubewarp doctor`. Remove names and paths you do not want to publish. For a security problem,
[report it privately](SECURITY.md).

## Update and uninstall

```sh
kubewarp update       # install the latest release; it must be signed with kubewarp's release key
kubewarp update auto  # from now on, install new releases automatically
kubewarp uninstall    # show what will be removed, ask, then remove kubewarp and its shell setup
```

Your kubeconfig files always stay. An update also keeps your clusters and settings.
Once a day kubewarp looks for a new version and tells you; it sends nothing about you or your
clusters, and `kubewarp update off` stops it.
More about [updates](docs/install.md#update) and [uninstalling](docs/install.md#uninstall).

[Security](SECURITY.md): report a problem, how releases are signed.
[Contributing](CONTRIBUTING.md): build, test, release, design documents.
[Changelog](CHANGELOG.md): what is new in each version.

## License

Copyright (C) 2026 Radovan Makovsky

kubewarp is free software under the [GNU General Public License](LICENSE), version 3 or later
(GPL-3.0-or-later): you may use it, share it and change it. Whoever passes on a changed version must
offer its source code under the same licence. It comes without any warranty. Versions up to 0.8.0
were released under Apache-2.0.

The libraries in it have licences of their own: [list](docs/licenses.md).
