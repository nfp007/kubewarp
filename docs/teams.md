# Share clusters with your team

The cluster list is managed in one place, such as a Git repository, by everyone who may write there.
Each team member runs one command, once, and has the same clusters from then on.

![one list, clusters.yaml, with the clusters dev, stage and prod; kw sync brings them into the menus of Alice and Bob; Alice's own cluster my-lab is never touched](images/team.svg)

> **Whoever can write to the list decides which servers you log in to,** and whether their
> certificates are checked. [Read this first](../README.md#share-clusters-with-your-team).

**On this page:** [Create and follow a list](#create-and-follow-a-list) ·
[Who decides what](#who-decides-what) · [What a sync changes](#what-a-sync-changes) ·
[Clashes](#clashes) · [Autosync](#autosync) · [Archive and restore](#archive-and-restore) ·
[Where a list can be](#where-a-list-can-be) · [The list file](#the-list-file) ·
[Logins in a list](#logins-in-a-list) · [Add the clusters once](#add-the-clusters-once)

## Create and follow a list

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
[More about each place](#where-a-list-can-be).

**3. To change something,** edit the file, or export to it again with `--force`. Everyone gets the
change the next time they use kubewarp ([autosync](#autosync)).

**Switch it off:** `kw sync off` stops the automatic part, `kw sync remove "Example team"` stops
following the list and asks whether to keep its clusters or to archive them.

There are two ways to use a list:

| Command | The clusters |
|---|---|
| `kw sync add <address>` | belong to the list: kubewarp adds, changes and removes them |
| `kw import <file or https address>`, `kubewarp setup --profile <…>` | are added once and are then your own |

Both show the clusters and ask first.

## Who decides what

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

To change more of a team cluster, [clone it](clusters.md#clone-a-cluster): the copy is yours.

## What a sync changes

```sh
kubewarp sync add git@git.example.com:team/clusters.git --branch main
kubewarp sync --dry-run                  # only show the changes
kubewarp sync                            # exit code 1 if a list could not be applied
kubewarp sync notify "Example team"      # autosync of this list: only say that changes wait
kubewarp list --no-sync                  # without autosync, this time
```

![kw sync removes the cluster old, renames test to qa, adds edge, and reports with an exclamation mark that the user's own cluster my-shop has the server of shop already](images/sync.svg)

`-` removed, `~` changed, `+` added, `!` a clash: your side stays.

| In the list | What happens |
|---|---|
| new cluster | it is added |
| other name | it is renamed, the login stays; not if you gave it another name yourself |
| other server | it is changed and **the old login is removed**; a copy of the kubeconfig goes to the archive |
| CA, `insecure`, type, description, labels | applied |
| `login` | set up, changed or removed; a login of your own stays |
| colour | applied, unless you chose your own |
| retired or gone | it is removed; its kubeconfig goes to the archive. It stays, with a line, while a symlink in `~/.kube` points to its kubeconfig |

- Where you and the list disagree, your side stays: [Clashes](#clashes).
- If you have a cluster with the same server already, `kw sync` offers to link it to the list
  (default: no); not for a [clone](clusters.md#clone-a-cluster).
- A list that cannot be read, or is empty, cut off or not valid, changes nothing.
  `kubewarp doctor` says why.
- If a name passes from one cluster to another, `kw sync` says so: another open terminal that
  has it selected talks to the new cluster from then on. Select the cluster again there.
- kubewarp never writes to the list.
- A cluster belongs to a list only through `source` and `id` in `config.yaml`. Remove both lines
  and it is your own.
- After a sync has renamed or removed the cluster selected in this terminal, `kw` follows it.
  Other open terminals keep the old name: select the cluster there again. If another cluster
  has that name now, they talk to it. Only `kw sync` does that, not autosync, and it names
  these clusters.
- kubewarp remembers which cluster had a name. If yours was once that of another team cluster,
  autosync leaves it to `kw sync`, also weeks later.
- While a login of an affected cluster runs, nothing is changed; sync again afterwards.
- Replace a list in a folder in one step (Git does, and so does `kw export`). A half-copied file is
  mostly not valid and then ignored, but it can also look like a shorter list.

### Clashes

A clash is a line with `!`: you and the list disagree, and your side stays.

| Clash | Your side stays until you |
|---|---|
| the name belongs to another of your clusters, or to a file that is not in your list | rename yours, or import the file |
| your own cluster has this server already | type `y` when `kw sync` offers to link it. Your login, name and colour stay. To keep both without this line, add `clone: true` to yours in `config.yaml`, as `kw clone` does |
| two lists have the same cluster or name | remove one list, or correct it. The list you have the cluster from keeps it |
| you changed server, CA or `insecure` in the kubeconfig | change it back, or delete the cluster and restore it. What you decide in the certificate dialog is no clash |
| you have a login of your own and the list names one (`login`) | remove yours from the kubeconfig, if you want the list's |
| the list renames or removes a cluster, but a symlink in `~/.kube` (such as `~/.kube/config`) points to its kubeconfig | remove or change the symlink |
| the kubeconfig cannot be changed safely: unreadable, YAML aliases, a login shared by two clusters, a symlink to a file that another cluster uses | change it by hand |

## Autosync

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
- In scripts: its messages go to stderr, and a list that fails does not change the exit code. The
  command fails if the sync removes the cluster it names, or gives it another server or login that
  a login program would use: run it again to use the new one. `kw list --names`, `export`,
  `import`, `doctor`, `prompt` and completion never sync. To switch it off for a script, set
  `KUBEWARP_SYNC=off`.

[ADR 0005](adr/0005-team-sync.md) has the reasons.

## Archive and restore

When a sync removes a cluster or changes its server, the old kubeconfig **with its login** goes to
`~/.local/state/kubewarp/archive/`, readable only by you, for 90 days.

```sh
kw sync restore                      # list what can be restored
kw sync restore lab                  # bring it back
kw sync restore lab --as lab-old     # under another name
```

| Cluster | Comes back as |
|---|---|
| one of a list that you deleted | a cluster of the list again, with the next sync |
| one that a list removed, or its kubeconfig from before a server change | one of your own, with its login |

## Where a list can be

| Address | Read with | Notes |
|---|---|---|
| `~/team`, `~/team/clusters.yaml` | – | a folder with a `clusters.yaml`, or the file |
| `https://example.com/clusters.yaml` | – | the server must send the length of the file (`Content-Length`) or use chunks |
| `git@git.example.com:team/lists.git`, `ssh://…`, `https://….git`, `git+https://…`, `file://…` | `git` | `clusters.yaml` in the main branch, else `--branch` and `--path`. `git+` is for https addresses that do not end in `.git` |
| `s3://bucket/lists/clusters.yaml` | `aws` | `s3://bucket` and `s3://bucket/lists/` mean the `clusters.yaml` there. `--profile` names an AWS profile, `--endpoint` another server, such as MinIO |

```sh
kubewarp sync add https://git.example.com/team/lists.git --path prod/clusters.yaml
kubewarp sync add s3://example-lists/clusters.yaml --profile dev --endpoint https://s3.example.com
```

- **Encrypted only:** `http://` and `git://` are refused, also after a redirect. An S3 endpoint can
  be `http://` only on this computer.
- **Certificates** of https addresses are always checked. For a company CA that your system does not
  know, set `SSL_CERT_FILE` to a file with your certificate authorities; it replaces those of the
  system. Git and the AWS CLI have their own settings (`http.sslCAInfo`, `AWS_CA_BUNDLE`).
- **Login:** for Git and S3 it is the one that `git` and `aws` have on your computer. If `git` needs
  a password or does not know the host, it asks when you run `kw sync` in a terminal, and fails
  otherwise, also in autosync. `aws` never asks: log in first, for example with `aws sso login`. S3 is tested only
  with a stand-in for `aws`, not against a real server.
- **An address with a token** (`https://example.com/clusters.yaml?token=…`) works for a file behind
  https. It is stored in `config.yaml`, which kubewarp then makes readable only for you, and shown as
  `(its login is hidden)`. A token in the path itself is not recognised as one. In the address of a
  Git repository a token or password is refused, as other users of the computer can see it while
  `git` runs: use a credential helper (`git config credential.helper`) or ssh.
- **Limits:** 1 MiB; 20 seconds for https, a minute for `git` and `aws`, 5 minutes if `git` asks.
  Autosync: 20 seconds in the menu, 5 for `kw list`, 3 for a switch.
- For Git, keep the list in a small repository: each new commit is loaded completely, without its
  history. Symlinks in the repository are not followed.

## The list file

A YAML file that never holds credentials or commands. `kw export <file>` writes it from your own
clusters:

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

| Field | Notes |
|---|---|
| `id` | of the list and of each cluster: identifies it when names change. `kw export` creates them (`kubewarp` names a fitting one if it is missing); never change or reuse one |
| `name` | also the file name: `~/.kube/config.<name>` |
| `server` | https only |
| `ca` | certificates only; not together with `insecure: true` |
| `insecure` | `kw export` does not write it from your own exception: add it by hand if the team wants it. It then stays in the file |
| `state` | `active` (default) or `retired` |
| `login` | how users log in to a Kubernetes cluster: [see below](#logins-in-a-list) |
| `requires` | features a reader must know; a kubewarp that does not asks for an update |

Refused anywhere in the file: private keys, tokens, passwords, client secrets, commands. The file
holds one list: a second YAML document (after a line `---`) is refused too. Other
unknown fields are ignored with a note. Lists of version 1 (only `name`, `server`, `type`,
`color`, no `id`) still work with `kw import`. kubewarp 0.6 and older cannot read version 2.

- `kw export` options: `--yes` takes all clusters that others can use, `--force` replaces an
  existing file, `--name` names the list. With `--force` the list keeps its IDs, so a renamed
  cluster is still the same one. If clusters would leave the list, it asks first; with `--yes` or
  without a terminal it needs `--drop`.
- Clusters without `login`: OpenShift opens the browser on the first switch; for others add the
  login to the kubeconfig (`kw manage`, then `e`).

### Check a list while you edit it

[cluster-list.schema.json](cluster-list.schema.json) is a JSON Schema of version 2 with every
field, its allowed values and limits. With this as the first line of the list, editors that use
the YAML language server (VS Code with the YAML extension, Neovim and others) show mistakes and
suggest fields:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/nfp007/kubewarp/main/docs/cluster-list.schema.json
```

`kw export` does not write this line, so add it again after an export with `--force`. The schema
and kubewarp differ only here:

| In the list | Schema | kubewarp |
|---|---|---|
| unknown field | a mistake, to catch typos | ignored with a note |
| cluster with the name of a kubewarp command, such as `list` | a mistake | reads the list, but cannot add this cluster and says so |
| name or other text that YAML reads as a number, such as `name: 1` | wants quotes: `name: "1"` | accepted |
| field without a value (`color:`), empty optional field of `login` | a mistake | as if it were left out |
| other fields of a `retired` cluster | checked | ignored |
| name or ID used twice, broken certificate or IPv6 address, private key in a text or comment, second YAML document | not seen | refused |

## Logins in a list

> **Experimental:** written from the documentation of these tools and tested only with stand-ins,
> never against a real cluster of that kind.

With `login`, kubewarp writes the provider's login program into the kubeconfig of the cluster. A
list never names a command: kubewarp builds it from the fields. Only for `type: kubernetes`.

| `method` | Fields (**bold**: required) | What `kubectl` then runs | Everyone needs |
|---|---|---|---|
| `eks` | **`cluster`**, `region`, `profile` | `aws --region … eks get-token --cluster-name …`, with `AWS_PROFILE` | `aws`. `profile` is a profile in everyone's own `~/.aws/config`; without it and `region`, the default there counts |
| `gke` | `project`, `location`, `cluster` | `gke-gcloud-auth-plugin` | `gcloud` and the plugin. The fields are only for people who read the list: the plugin needs none |
| `aks` | `serverID`, `tenantID`, `clientID` | `kubelogin get-token --login azurecli …`; with `clientID`: `--login interactive` | `kubelogin`, and `az` without `clientID`. `clientID` needs `tenantID` |
| `oidc` | **`issuer`**, **`clientID`**, `scopes` | `kubectl oidc-login get-token …` | the plugin [`oidc-login`](https://github.com/int128/kubelogin) |

```yaml
login: {method: eks, cluster: shop, region: eu-central-1, profile: example}
login: {method: gke, project: example-dev, location: europe-west6, cluster: shop}
login: {method: aks, tenantID: example.onmicrosoft.com}
login: {method: oidc, issuer: "https://login.example.com/realms/dev", clientID: kubernetes, scopes: [email, groups]}
```

- **OIDC needs a public client** (with PKCE) at your identity provider. A client secret is refused:
  everyone who can read the list would have it.
- **AKS:** `serverID` can be left out. It is always `6dae42f8-4368-4678-94ff-3960e28e3630`, which
  Microsoft uses for all AKS clusters with its Entra login; another one is refused, as the token would
  be for another service. The client that belongs to it, for a browser login without `az`, is
  `80faf920-1908-4b52-b5ef-a8e7bedfc67a`.
- **No login before you choose the cluster:** until you switch or log in to a cluster that a list has
  added or changed (server or login), checks only ask whether its server answers.
- **A login of your own stays:** a token, a certificate, or a login program you changed. If the list
  names a login too, that is a clash; to use the list's, remove yours from the kubeconfig
  (`kw manage`, then `e`; leave `user: {}`).
- **When the server changes,** the old login goes, your own too (a copy is in the archive), and the
  list's is set up.
- **Tokens that `aws`, `gcloud`, `kubelogin` and `oidc-login` keep** are not touched, whatever the
  list changes.
- `kw export` writes `login` only if your kubeconfig has exactly what such an entry stands for. With
  other options, a path, a client secret or another program, it is left out and a line says so. If
  the file you replace has a `login` for that cluster, that one stays. An AWS `profile` is written
  only if the entry is new; what the file says about it later stays.
- A list with a wrong value, such as one that begins with `-`, is refused as a whole.

## Add the clusters once

```sh
kubewarp import team.yaml                              # add its clusters
kubewarp import https://example.com/team.yaml --yes    # without asking
kubewarp setup --yes --profile team.yaml               # shell setup and clusters in one go
```

| Case | What happens |
|---|---|
| new cluster | gets `~/.kube/config.<name>` with the server, no credentials and the `login` of the list, if any, and is added to your clusters |
| `~/.kube/config.<name>` exists, not in the list | added with that file; the file is not changed |
| already in the list | nothing |
| wrong value, credentials, `http://` | refused, nothing is added |

OpenShift clusters open the browser login on the first switch. For Kubernetes clusters without
`login` in the list, add the login to the new kubeconfig (`kw manage`, then `e`), or skip the list and use the kubeconfig
your provider's command writes, such as
`aws eks update-kubeconfig --kubeconfig ~/.kube/config.<name>`. kubewarp sends no credentials
of its own when it loads an address, so it must be readable without a login; otherwise download the file first.
