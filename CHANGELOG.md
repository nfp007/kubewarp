# Changelog

What is new for users. Versions before 0.9.0 were under Apache-2.0 and are no longer offered for
download; `kubewarp update` brings you to the latest one.

## 0.9.0 (2026-12-29)

- **New licence:** GPL-3.0-or-later instead of Apache-2.0. For using kubewarp nothing changes.
- The licence texts of all libraries in kubewarp are in every download ([list](docs/licenses.md)).
- Newer libraries, among them the one that draws the menu.
- The documentation has pages of its own for clusters, teams, logins and commands, more pictures,
  and a [schema of the cluster list](docs/cluster-list.schema.json) that editors can use.
- The install script accepts only signed releases.

## 0.8.0 (2026-12-29)

- The key that logs in to all expired clusters is highlighted and says how many there are.

## 0.7.0 (2026-12-29)

- **Share clusters with your team:** `kw sync` follows a cluster list in a folder, behind https, in a
  Git repository or in S3, with autosync, clashes, an archive of removed clusters and
  `kw sync restore`.
- `kw clone` copies a cluster as one of your own.
- Logins for EKS, GKE, AKS and OIDC in a list (experimental).
- `kw export` writes version 2 of the list, with IDs. Version 1 still works with `kw import`.
- Fixed: `kw import` of a login could leave two users with the same name in a kubeconfig, which
  `kubectl` and `oc` then refuse. To repair one: `kw manage`, `e`, and under `users` delete the one
  with the old login.

## 0.6.0 (2026-12-28)

- `kw import ~/.kube/config` splits a large kubeconfig into one file per cluster.
- `kw export` writes a cluster list for your team.
- Numbers instead of names: `kw 2`.
- `kw list` asks the clusters now and takes names. It replaces `kw check`.

## 0.5.0 (2026-12-28)

- Releases are signed; the install script and `kubewarp update` check that.
- A turning icon shows a running check or login.
- Login programs that kubewarp does not know run only after you allow them.
- Moving a cluster to another server asks first and drops the certificates you accepted.
- Server addresses must start with `https://`. An unknown cluster is exit code 3.
- Fixed: a token saved by `oc` or `kubectl` at the same moment is no longer lost.

## 0.4.0 (2026-12-27)

- Setup shows what it checks and what it does, in six steps.
- `kw import <file or https address>` adds the clusters of a shared list.
- Logins for EKS, GKE, AKS and OIDC (experimental).

## 0.3.0 (2026-12-27)

- `kubewarp update` and `kubewarp uninstall`.
- The install script offers the setup, which sets up only the shell you run it from.

## 0.2.0 (2026-12-27)

- First published version: switch menu, login status, browser login for OpenShift, one dialog for
  untrusted certificates.
