# Changelog

What is new for users. Versions before 0.9.0 were under Apache-2.0 and are no longer offered for
download; `kubewarp update` brings you to the latest one.

## 0.10.0 (2026-12-30)

- kubewarp looks once a day for a new version, and the menu and `kw list` say so. With
  `kw update auto` it installs new versions by itself, with the same check of the signature as
  `kubewarp update`; `kw update off` switches the look off. The setup asks for it, and
  `kubewarp doctor` shows the setting and the last check. It never looks in scripts and CI, and sends
  nothing about you or your clusters.

## 0.9.1 (2026-12-30)

- **Security:** kubewarp asks before it runs a known login program (`aws`, `kubelogin`, ...) that a
  kubeconfig uses in an unusual way, such as `aws` with another command, or for an Azure token for a
  service other than AKS. With rare options, you are asked once.
- Fixed: a background check no longer opens a browser for OpenShift clusters with an OIDC login.
- Renaming or deleting a cluster is refused while its login runs, or while a symlink such as
  `~/.kube/config` leads to its kubeconfig.
- `kw new` keeps relative paths working when it copies a kubeconfig, and copies only the current
  cluster. A template that was not filled in adds nothing; one with a mistake can be corrected.
- `kubewarp setup` changes nothing if a line that marks its block in `.bashrc` or `.zshrc` is
  missing; before, a later setup could delete your own lines. `--dry-run` shows only kubewarp's
  lines, a symlinked fish file stays a link, and `--name` refuses `oc`, `kubectl` and `kubewarp`.
- `uninstall.sh` stops before it removes anything if that block is not complete.
- `--help` of `oc` and `kubectl` works anywhere without a cluster, bash and zsh complete several
  names after `kw list`, and a shell started in another keeps your own `KUBECONFIG`.
- Cluster lists: a file with more than one YAML document is refused instead of read in part, the
  real reason for a refused name is shown, and the schema gives the same answer as kubewarp.
- `kubewarp update` accepts a relative directory in `KUBEWARP_BASE_URL`, and the install script
  refuses one that holds another version than `--version`.
- Wrong options end with exit code 3, and the documentation was corrected in many places.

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
