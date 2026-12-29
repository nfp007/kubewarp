# Clusters

What the status means, and how to add, change, copy and import clusters.

**On this page:** [Cluster status](#cluster-status) ·
[Untrusted certificates](#untrusted-certificates) · [Manage clusters](#manage-clusters) ·
[Clone a cluster](#clone-a-cluster) ·
[Migrate from one large kubeconfig](#migrate-from-one-large-kubeconfig) ·
[Import from ~/.kube](#import-from-kube)

## Cluster status

| Status | Meaning | What to do |
|---|---|---|
| `valid` | logged in | |
| `expired` | not logged in, or the session ended | switch to it, or press `r` in the menu |
| `reachable` | the Kubernetes API answers | |
| `trusted` | works; you accepted its certificate | |
| `insecure` | works, but certificate checks are switched off | once its certificate is valid, press Enter on it to switch them on again |
| `untrusted` | its certificate is not trusted | press Enter on it to decide ([more](#untrusted-certificates)) |
| `unreachable` | no answer | the highlighted row shows why: no network, DNS, cluster down |
| `broken` | the kubeconfig cannot be read | `kw manage`, then `e` to edit it |

A Kubernetes cluster that is `reachable` answers, but kubewarp cannot tell whether your login
there is still valid. For EKS, GKE and AKS it can in most cases ([Logging in](logins.md)).

## Untrusted certificates

A new cluster that is still being set up often has a certificate your computer does not know.
kubewarp shows it and asks, before any login. In the menu, press Enter on the cluster:

![the certificate of the cluster lab with its expiry date, sha256 and issuer, and the choices: trust these certificates, allow insecure connections, or change nothing, which is preselected](images/certificate.svg)

You can trust it, allow insecure connections for this one cluster, or change nothing. "Change
nothing" is preselected, so pressing Enter too often accepts nothing.

Trust a certificate only if you know where it comes from: compare the sha256 with the one the
cluster's administrator gives you.

## Manage clusters

Press `e` in the menu, or run `kw manage`:

![the manage screen: keys and clusters on the left, the details of the cluster prod on the right](images/manage.svg)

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

Renaming and deleting are refused, and nothing changes, while

- a login of the cluster is running, also in another terminal: finish or cancel it first
- a symlink in `~/.kube`, such as `~/.kube/config`, points to its kubeconfig: remove or change it
  first

A new Kubernetes cluster can be a copy of another kubeconfig. Of a file with several clusters, only
the current one is copied; [import](#migrate-from-one-large-kubeconfig) the file to get them all. Or
fill in a template in your editor: without a change, or if the file cannot be used, no cluster is
created.

## Clone a cluster

Press `p`, or run `kw clone prod prod-2`. The menu asks for the new name and the login: log in
separately (preselected) or copy it.

- The copy is your own cluster, also if the first one comes from a [team list](teams.md):
  no sync changes, removes or reports it. Use it to try other settings for a team cluster.
- Everything but the login is copied. Change it afterwards as for any other cluster.
- The first cluster stays as it is, and an existing file is never overwritten.
- Without the login, an OpenShift cluster logs in on the first switch. A plain OIDC, EKS, GKE or AKS
  login is copied always: it only names the program and holds no secret. For others add the login
  to the kubeconfig (`e`).

## Migrate from one large kubeconfig

Many people have one `~/.kube/config` with all their clusters in it. kubewarp splits it into one
file per cluster:

```sh
kw import ~/.kube/config
```

![the clusters of a large kubeconfig to tick: three are ticked; others are not, with the reason, such as "you have this server as production" or "no login"](images/import.svg)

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

## Import from ~/.kube

For one file with several clusters see [Migrate from one large kubeconfig](#migrate-from-one-large-kubeconfig).

`kw import` adds every `~/.kube/config.<name>` file that is not in the list yet. It names the
files it skips:

| Skipped | Why |
|---|---|
| `config.lock`, `config.<name>.lock` | lock files of `oc` and `kubectl` |
| ending in `.bak`, `.backup`, `.old`, `.orig`, `.save`, `.swp`, `.tmp` | backup copies; the manage menu can still add them |
| names of a command, such as `config.list` | `kw list` runs the command |
| other characters than `A-Z a-z 0-9 . _ -`, or starting with `-` | not a valid name |
| files that are no kubeconfig | they cannot be read |
