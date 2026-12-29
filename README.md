<p align="center">
  <img src="docs/images/banner.png" alt="kubewarp: all your clusters in one menu, one list for the whole team. For Kubernetes and OpenShift." width="800">
</p>

# kubewarp

Switch between Kubernetes and OpenShift clusters from one menu. Every cluster has its own
colour, you see at a glance where you are still logged in, and an expired OpenShift session
is renewed through the browser when you switch to it. Working in a team? Share one list of
clusters, and kubewarp keeps everyone's menu up to date.

![kubewarp menu with eight example clusters in different states; the key to log in again to the three expired ones is highlighted](docs/images/menu.svg)

- **One menu for all clusters:** press a number or Enter and your terminal uses that cluster.
- **Login status up front:** no more finding out from a failed command that a token expired.
- **One list for the whole team:** a cluster is added, moved or retired once, and everyone has
  the change the next time they use kubewarp. From Git, https, S3 or a shared folder, never with
  credentials in it. [How it works](#share-clusters-with-your-team).
- **Each terminal on its own:** switching in one window does not change the others.
- **No accidents on a forgotten cluster:** a new terminal starts with no cluster selected,
  and `oc` / `kubectl` refuse to run until you pick one.
- **The cluster in your prompt,** in its colour, if you want it.

Works on Linux and macOS (amd64 and arm64) in fish, zsh and bash.

> Early development: things can still change between releases.

**Contents:** [Install](#install) · [First steps](#first-steps) · [The menu](#the-menu) ·
[Commands](#commands) · [Cluster status](#cluster-status) ·
[Managing clusters](#managing-clusters) ·
[Share clusters with your team](#share-clusters-with-your-team) · [Logging in](#logging-in) ·
[Settings](#settings) · [Troubleshooting](#troubleshooting) · [Update and uninstall](#update-and-uninstall)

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

### For teams

Once kubewarp is installed, two commands give everyone the same clusters:

```sh
kw export clusters.yaml                                # create the list, then push it to Git
kw sync add git@git.example.com:team/clusters.git      # each team member: once
```

Your own clusters are never touched, and names and colours you chose stay.
[More about team lists](#share-clusters-with-your-team).

### What setup does

Setup goes through six steps and shows the result of each. It asks before it adds anything to
your `PATH` or your cluster list. If something is fine already, it says so and goes on.

| Step | What it looks at | What it does |
|---|---|---|
| 1. Shell | Do you use fish, zsh or bash? Is kubewarp set up there already? | Only shows the answer. The next steps apply to this shell |
| 2. PATH | Can you start `kubewarp` by its name, without typing the whole path? | If not, asks "Add it?". With yes, step 4 adds kubewarp's folder (normally `~/.local/bin`) to your `PATH` |
| 3. Prompt | Does the line where you type commands show which cluster is selected? | Shows samples and lets you choose: plain text (`⎈ prod`), a coloured arrow, or nothing |
| 4. Startup file | Does your shell load kubewarp in every new terminal? | If not, writes a few lines to your shell's startup file (listed below), with your answers from steps 2 and 3. From then on `kw` works in new terminals |
| 5. Clusters | Which clusters are in kubewarp's list? Are there others in `~/.kube`? | If there are new ones, or your list is empty, asks where to get clusters from (see below). You can skip this and add them later |
| 6. Programs | Are `oc`, `kubectl` and the login programs of your clusters installed? | Shows how to install what is missing. It installs nothing itself |

**Choices in step 5.** The first two appear only if setup finds something there:

- add the `~/.kube/config.<name>` files it found; the files are not changed
- pick clusters from [one large `~/.kube/config`](#migrate-from-one-large-kubeconfig)
- load a kubeconfig or a cluster list from a file or https address, once
- [follow a team list](#share-clusters-with-your-team), which then keeps its clusters up to date

**Files setup touches:** only these, all in your home directory and without `sudo`.

| File | Change |
|---|---|
| your shell's startup file: `~/.config/fish/conf.d/kubewarp.fish`, `~/.zshrc`, or `~/.bashrc` (macOS: the first of `~/.bash_profile`, `~/.bash_login`, `~/.profile` that exists) | fish: a new file; zsh and bash: one marked block, the rest of the file stays as it is |
| `~/.config/kubewarp/config.yaml` | your cluster list, only if you add clusters |
| `~/.kube/config.<name>` | one new file per cluster you pick from `~/.kube/config` or a list; an existing file changes only if you add or replace its login that way |
| `~/.local/state/kubewarp/none.kubeconfig` | an empty kubeconfig, used while no cluster is selected |
| `~/.local/state/kubewarp/sync/`, `~/.cache/kubewarp/lists/` | only if you follow a team list: what was last applied, and the list as last read |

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
| one `~/.kube/config`, also with many clusters | `kw import ~/.kube/config` ([how](#migrate-from-one-large-kubeconfig)) |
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
| `kw <name>` | switch directly; logs in first if the session expired |
| `kw <number>` | the same, with the number from the menu or `kw list` |
| `kw none` | select no cluster |
| `kw login [name]` | check the selected (or named) cluster and log in if needed (`--nodes` also lists its nodes) |
| `kw list [name]...` | check all clusters, or the named ones, now and list them; never logs in |
| `kw new [name]` | add a cluster |
| `kw clone <name> <new name>` | [copy a cluster](#clone-a-cluster) as one of your own (`--with-login` copies its token too) |
| `kw manage` | clone, rename, recolour, reorder, edit or delete clusters |
| `kw import` | add new `~/.kube/config.<name>` files |
| `kw import <kubeconfig>` | add the cluster of a kubeconfig, or [migrate from a large one](#migrate-from-one-large-kubeconfig) |
| `kw export <file> [name]...` | write a [cluster list](#shared-cluster-list) for your team |
| `kw import <file or https address>` | add the clusters of a [shared list](#shared-cluster-list) |
| `kw sync` | apply the changes of the [lists you follow](#keep-in-sync-with-a-list) (`--dry-run` only shows them) |
| `kw sync add <address>` | follow a shared list: file, folder, https, Git or S3 |
| `kw sync remove <list>` | stop following it; keep its clusters (`--keep`) or archive them (`--archive`) |
| `kw sync list` | show the lists, what they changed, and clashes |
| `kw sync on\|notify\|off [list]` | what [autosync](#autosync) does with changes: apply, only say so, or nothing |
| `kw sync restore [name]` | bring back a deleted or archived cluster (`--as <name>`); without a name list them |
| `kw setup` | set up your shell, the prompt and the clusters |
| `kw doctor` | check your setup, the programs you need and the lists you follow |
| `kw update` | update kubewarp |
| `kw uninstall` | remove kubewarp |
| `kw version` | show the version |
| `kw help` | list all commands; `kw <command> --help` shows the options of one |

`kw login`, `kw list`, `kw clone` and `kw export <file>` take the number of a cluster too. A cluster whose
name is a number, such as `1`, is always found by its name first. New clusters cannot have the name of a command, such as `list`
or `sync`; one that already has it can be selected only in the menu.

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
| `p` | clone |

Creating or renaming never overwrites an existing file.

### Clone a cluster

Press `p`, or run `kw clone prod prod-2`. The menu asks for the new name and the login: log in
separately (preselected) or copy it.

- The copy is your own cluster, also if the first one comes from a [team list](#keep-in-sync-with-a-list):
  no sync changes, removes or reports it. Use it to try other settings for a team cluster.
- Everything but the login is copied. Change it afterwards as for any other cluster.
- The first cluster stays as it is, and an existing file is never overwritten.
- Without the login, an OpenShift cluster logs in on the first switch. A plain OIDC, EKS, GKE or AKS
  login is copied always: it only names the program and holds no secret. For others add the login
  to the kubeconfig (`e`).

### Migrate from one large kubeconfig

Many people have one `~/.kube/config` with all their clusters in it. kubewarp splits it into one
file per cluster:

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

## Share clusters with your team

The cluster list is managed in one place, such as a Git repository, by everyone who may write there.
Each team member runs one command, once, and has the same clusters from then on.

**1. Write the list** from your own clusters:

```sh
kw export clusters.yaml                                    # pick the clusters
kw export clusters.yaml prod stage --name "Example team"   # or name them
```

**2. Put it where everyone can read it:**

| Place | Your team runs |
|---|---|
| Git repository, as `clusters.yaml` | `kw sync add git@git.example.com:team/clusters.git` |
| web server with https | `kw sync add https://example.com/clusters.yaml` |
| S3 bucket | `kw sync add s3://example-lists/clusters.yaml` |
| shared folder | `kw sync add /mnt/team` |

`kw sync add` shows the clusters and asks. `kubewarp setup` offers the same to new colleagues.

**3. To change something,** edit the file, or export to it again with `--force`. Everyone gets the
change the next time they use kubewarp ([autosync](#autosync)).

**What the team decides, what you decide:**

| | The list | You |
|---|---|---|
| which clusters there are | adds and removes team clusters | your own clusters are never touched; a team cluster you delete stays deleted |
| type, description, labels | decides | – |
| server, CA, certificate checks off (`insecure`) | decides | if you changed one in the kubeconfig, yours stays and is reported. You can accept a certificate for yourself |
| name, colour | suggests | your choice stays |
| how to log in | sets it up | a login you made yourself stays and is reported, except when the server changes |
| tokens, passwords, keys | never in the list | only on your computer |
| when changes are applied | – | `kw sync on`, `notify` or `off` |
| order, key bindings, prompt | – | decide |

To change more of a team cluster, [clone it](#clone-a-cluster): the copy is yours.

**Switch it off:** `kw sync off` stops the automatic part, `kw sync remove <list>` stops following
the list and asks whether to keep its clusters.

> **Whoever can write to the list decides which servers you log in to,** and whether their
> certificates are checked. A sync does not ask. Protect the list like code: few people with write
> access, and a review of each change. If the list adds a cluster with a login (EKS, GKE, AKS, OIDC), or
> changes its server or login, no login goes there **until you switch or log in to that cluster**; until
> then the menu shows only `reachable`. When you do, these programs often hand out a token without
> asking you again. `kw sync list` shows what the list has changed. With `kw sync notify` nothing
> changes before you run `kw sync`; `kw sync --dry-run` shows the changes.

### Shared cluster list

The file never holds credentials or commands. It looks like this:

```yaml
version: 2
id: example-team-4m2x8c      # written by kw export; never change an id
name: Example team
clusters:
  - id: prod-7k3f9a
    name: prod
    server: https://api.prod.example.com:6443
    type: openshift          # or kubernetes; guessed from the server if missing
    color: red               # this and the rest is optional
    description: Production
    labels: {env: prod}
    ca: |                    # CA certificate(s) of the API server
      -----BEGIN CERTIFICATE-----
      ...
      -----END CERTIFICATE-----
  - id: shop-2q9d5t
    name: shop
    type: kubernetes
    server: https://shop.example.com
    login: {method: eks, cluster: shop, region: eu-central-1}
  - id: lab-5n8r3v
    name: lab
    server: https://lab.example.com
    insecure: true           # no certificate checks
  - id: old-8h4w2c
    state: retired           # removed on purpose
```

- `kw export` options: `--yes` takes all clusters that others can use, `--force` replaces an
  existing file, `--name` names the list. With `--force` the list keeps its IDs, so a renamed
  cluster is still the same one. If clusters would leave the list, it asks first; with `--yes` or
  without a terminal it needs `--drop`.
- `login` is for Kubernetes clusters with OIDC, EKS, GKE or AKS (**experimental**, see
  [Logging in](#logging-in)). kubewarp builds the login command from these fields.
  [All fields](docs/install.md#logins-in-a-list).
- Clusters without `login`: OpenShift opens the browser on the first switch; for others add the
  login to the kubeconfig (`kw manage`, then `e`).

There are two ways to use a list:

| Command | The clusters |
|---|---|
| `kw sync add <address>` | belong to the list: kubewarp adds, changes and removes them |
| `kw import <file or https address>`, `kubewarp setup --profile <…>` | are added once and are then your own |

Both show the clusters and ask first. An address for `kw import` must be readable without a login;
otherwise download the file.

### Keep in sync with a list

| The list is | Address |
|---|---|
| in a Git repository, as `clusters.yaml` | `git@host:path`, `ssh://…`, `https://….git`, or `git+https://…`; `--branch` and `--path` for another place |
| behind https | `https://example.com/clusters.yaml` |
| in a folder | the folder, or the file |
| in S3 | `s3://bucket/path/clusters.yaml`; `--profile`, and `--endpoint` for other servers than AWS |

Git needs `git`, S3 the AWS CLI (`aws`); both use the login you have there.
[Details of each](docs/install.md#where-a-list-can-be).

| In the list | What happens |
|---|---|
| new cluster | it is added |
| other name | it is renamed, the login stays; not if you gave it another name yourself |
| other server | it is changed and **the old login is removed**; a copy of the kubeconfig goes to the archive |
| CA, `insecure`, type, description, labels | applied |
| `login` | set up, changed or removed; a login of your own stays |
| colour | applied, unless you chose your own |
| retired or gone | it is removed; its kubeconfig goes to the archive. It stays, with a line, while a symlink in `~/.kube` points to its kubeconfig |

- Where you and the list disagree, your side stays and a line with `!` says so
  ([all cases](docs/install.md#follow-a-list)). If you have a cluster with the same server already,
  `kw sync` offers to link it to the list (default: no); not for a [clone](#clone-a-cluster).
- A list that cannot be read, or is empty, cut off or not valid, changes nothing.
  `kubewarp doctor` says why.
- If a name passes from one cluster to another, `kw sync` says so: another open terminal that
  has it selected talks to the new cluster from then on. Select the cluster again there.
- `kw sync restore <name>` brings back a team cluster you deleted, and clusters from the archive,
  which keeps them for 90 days.
- kubewarp never writes to the list.

### Autosync

You rarely need `kw sync`: kubewarp syncs when you use it, and at no other time.

| When | `on` (default) | `notify` | `off` |
|---|---|---|---|
| `kw` (menu) | opens at once; the list changes in place | says how many changes wait | – |
| `kw list` | applies the changes, then lists | lists, then says how many changes wait | – |
| `kw <name>`, `kw login` | applies them beside the check, before a login | says how many changes wait | – |
| `kw <name>` with an unknown name | applies them and looks again | says whether a list has it | error |

- `kw sync on|notify|off` sets it for all lists, with the name of a list only for that one.
- `--no-sync` or `KUBEWARP_SYNC=off` skips it once, for example `kw prod --no-sync`.
- You see errors, new clashes, removed clusters (the numbers of the others may change) and what
  changed in the cluster you use; nothing else. `kw sync list` has the history.
- If the sync gives the cluster you just named a new server or login, and it logs in with a program,
  kubewarp stops there and says so. To use it, run the command again.
- **A name that would become another cluster** waits for `kw sync`, and so do the other changes of
  that list. A line says so each time.
- A list that does not answer takes at most 3 seconds (`kw list` and unknown names: 5), and only
  1 second in the next 10 minutes. The command goes on without it.
- It never asks for a password. If `git` needs one, run `kw sync`.

[ADR 0005](docs/adr/0005-team-sync.md) has the reasons.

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

| Command | Does |
|---|---|
| `kubewarp update` | update to the latest release (`--check` only looks) |
| `kubewarp uninstall` | show what will be removed, ask, then remove kubewarp and its shell setup |
| `kubewarp uninstall --purge` | also remove your cluster list, cache and state, with the archived kubeconfigs and the logins in them; the question says how many |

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
