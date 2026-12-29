# ADR 0005: Following shared cluster lists

- Status: accepted. Login details in lists are experimental
- Date: 2026-12-28

## Context

`kw import` adds the clusters of a shared list once. When a cluster moves, gets another name or
is shut down, everyone has to notice and repair their own setup. A team wants to keep one list
and have everybody follow it, removals included, without losing logins or the clusters people
added themselves.

## Decision

- **One sync logic, one small reader per kind of address.** The rules are the same wherever the
  list comes from. Git and S3 use the installed `git` and `aws`, so their logins, keys and
  proxies work as they are.
- **IDs.** Version 2 of the list gives the list and each cluster an `id`: a readable name and a
  random part. Names can change, and be swapped, without a cluster being taken for another.
- **Ownership is `source` and `id` in `config.yaml`,** nothing else. A cluster without them is
  the user's own and is never changed. State files can be lost without changing that.
- **A clone is marked** (`clone: true`). An own cluster with the server of a team cluster is reported
  and offered for linking, as it was mostly there before the list. A clone has that server on
  purpose. An ID cannot tell them apart: exported and imported clusters have one too.
- **Three values decide:** what the list said last time, what is there now, what the list says.
  So a change of the user is told from a change of the list. The user's name and colour stay; a
  server or certificate setting changed by hand is a clash, which is shown and not overwritten.
- **All or nothing when reading.** A list that is unreachable, empty, of another ID or invalid in
  one entry changes nothing. It never counts as "all clusters gone".
- **A server change removes the login,** in the same write, along with accepted certificates,
  switched-off certificate checks and the allowed login program. A token must not reach another
  server. A copy of the old kubeconfig goes to the archive.
- **Nothing is deleted at once.** Kubeconfigs of removed clusters stay in an archive for 90 days.
- **No secrets, no commands in a list.** Private keys, tokens, passwords and commands are
  refused, also in unknown fields. How to log in is described by fields; kubewarp builds the
  command, one of four known ones, and each field has a strict pattern: no value can become an
  option, a file to read or another program. So these logins need no approval
  ([ADR 0004](0004-login-programs.md)).
- **A login has three values too.** The list's login replaces an empty one or the one a list set up
  before. A token, a certificate or a changed program is the user's: it stays, and is a clash if the
  list names a login.
- **No login before the user chooses the cluster.** A cluster that a list has added, or whose server
  or login it has changed, is marked `unused: true` in `config.yaml`, before its kubeconfig changes.
  While it is, checks only ask whether the server answers. Switching or logging in to it ends that;
  `kw list <name>` does not. The mark does not depend on `source`: it also counts after `kw import`,
  `kw clone`, `kw sync restore` and `kw sync remove --keep`.
- **For AKS only Microsoft's server ID.** With another one, `kubelogin` would hand out a token for
  another service, such as Azure itself.
- **Kubeconfigs that others point to stay.** If a symlink in `~/.kube` leads to the kubeconfig of a
  cluster, that cluster is not renamed or removed, and a clash says why.
- **An interrupted sync is finished by the next one.** The target values are noted before the
  first change, renames go through a name with the cluster's ID, and `config.yaml` is written once.
- **The config version stays 1.** Older versions ignore the new keys and keep them when they save.

## Reading a list

| Rule | Reason |
|---|---|
| no `http://`, `git://`, or S3 endpoint without https (except on this computer), also after a redirect | who changes the list on the way decides which servers people log in to |
| certificates are always checked, with the system's CAs or `SSL_CERT_FILE` | the same; `insecure` in a list is about clusters |
| an https answer without a length is refused | one that was cut off between two clusters looks like a shorter list |
| an unchanged `ETag` is believed for a day | some servers make it from time and size only |
| `git` ignores the repository of the current folder and may use only https, ssh and files | the folder kubewarp runs in, or an `ext::` address, must not run a program |
| a new commit is fetched into a repository that is deleted at once; one regular file is taken out of it | hooks, filters, submodules and symlinks have no effect, and no cache can be damaged |
| programs run without a shell and in a session of their own | they cannot ask, and are killed with their children |
| a login in an https address is kept in `config.yaml`, which then gets mode 0600 | there is no other place that works without questions. Messages and state files never have it |
| a login in the address of a Git repository is refused | other users of the computer can see the arguments of `git`; credential helpers and ssh do the same without that |
| what `git` and `ssh` print is shown without control characters | part of it comes from the server |

If a name passes from one cluster to another, other terminals that selected it use the new
cluster without noticing, as they know only the file name. Only `kw sync`, run by the user, does
that, and says so.

## Autosync

| Rule | Reason |
|---|---|
| it runs with the menu and the commands that use clusters; no interval, no background service | kubewarp never runs for long; a check of the clusters takes as long |
| it is on by default | a list that must be fetched by hand is soon out of date |
| lists are read at the same time, with a limit; one that was late gets a second for ten minutes | a server that is down must not slow every command down |
| nothing is written before all lists are read or given up | Ctrl-C and closing the menu are safe at any time |
| a cluster is found again by its ID after the sync; a number is looked up before | Enter, a name or a number means the cluster that was shown before this sync |
| removed clusters are named in one line | the numbers after them change, so the next `kw 3` can be another cluster than in the last output |
| a cluster that gets another server or login while the user switches to it is not selected and gets no login, if it has a login program (exit code 1) | the user has not seen that server |
| the menu applies changes only while no dialog, editor or login is open; rows stay in place, new ones come last | nothing changes under the cursor |
| a name that a team cluster had and that passes to another holds back its whole list, until `kw sync` | with only the names left out, the old cluster would be removed, and the name be free the next time. The names of the past are kept in a file, across lists |
| a clash is shown once, then by `kw sync` and `kw sync list` | a line at each command is soon ignored |
| it never asks, and a list that fails never changes an exit code | scripts |

## Alternatives considered

| Alternative | Why not |
|---|---|
| Built-in Git and S3 clients | large dependencies, and own handling of SSH keys and AWS SSO |
| Sync whole kubeconfigs | would share logins and overwrite local files |
| Match clusters by name or server | a rename or a move would look like a removal and a new cluster |
| Ask before each change | with many clusters nobody reads the questions; `notify` is meant for teams that want to look first |
| A background service | see [ADR 0003](0003-single-binary.md) |

## Accepted risk

A sync applies everything without asking, and a list may switch certificate checks off. So
whoever can write to the list can point `prod` at another server, and users will log in there.

With a login program the switch is enough. `aws`, `gke-gcloud-auth-plugin` and `kubelogin` give out
a token from a sign-in that exists already, `oidc-login` one that it has kept, and none of them looks
at which server gets it. So when the user switches to a cluster whose server a sync has changed, the
new server gets a token, mostly without a browser. It is good for some minutes up to about an hour:
for EKS for the cluster the list names, for AKS for every AKS cluster the user may use, for GKE for
the Google Cloud account. After the first switch the status checks of the menu and of `kw list` send
one too.

A check that has just read the kubeconfig when a sync changes it can still start a client that reads
the new one. That takes a sync within the few milliseconds in which `oc` or `kubectl` starts.

| Protection | Where |
|---|---|
| write access to the list, and review of changes in Git | the team |
| the old login is removed when the server changes | kubewarp |
| no login program is called before the user chooses the cluster | kubewarp |
| `kw sync list` keeps the last 50 changes of a list; new servers, `insecure` and removals the longest | kubewarp |
| clusters without certificate checks are shown as `insecure` | kubewarp |
| `kw sync notify` applies nothing before the user runs `kw sync`; `--dry-run` shows the changes | the user |

## Consequences

- The archive holds logins. It is readable only by the user, like `~/.kube`.
- The programs' own caches of tokens are not touched when a list changes a login.
- Following a list means trusting its authors. The question of `kw sync add` says so.
- A switch takes a little longer: as long as the slowest list, at most 3 seconds.
- A name freed by hand before a sync saw it on a team cluster is not known, and can pass on.
- Other open terminals are not told about a rename: they have to select the cluster again.
- After `kill -9` or a crash, the next `kw sync` repairs what is unfinished. Lock files next to
  kubeconfigs that kubewarp left are recognised and removed; those of `oc` and `kubectl` are not.
- If two lists have the same cluster, the one it came from first keeps it.
- Older versions do not note that a team cluster was deleted: after a deletion with one of them, a
  newer version adds it again.
