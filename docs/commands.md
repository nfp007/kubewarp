# Commands

`kw` is the command your shell has after the setup. `kw <command> --help` shows the options of
one command.

| Command | Does |
|---|---|
| `kw` | open the menu |
| `kw <name>` | switch directly; logs in first if the session expired |
| `kw <number>` | the same, with the number from the menu or `kw list` |
| `kw none` | select no cluster |
| `kw login [name]` | check the selected (or named) cluster and log in if needed |
| `kw list [name]...` | check all clusters, or the named ones, now and list them; never logs in |
| `kw new [name]` | add a cluster |
| `kw clone <name> <new name>` | [copy a cluster](clusters.md#clone-a-cluster) as one of your own |
| `kw manage` | clone, rename, recolour, reorder, edit or delete clusters |
| `kw import` | add new `~/.kube/config.<name>` files |
| `kw import <kubeconfig>` | add the cluster of a kubeconfig, or [migrate from a large one](clusters.md#migrate-from-one-large-kubeconfig) |
| `kw export <file> [name]...` | write a [cluster list](teams.md#the-list-file) for your team |
| `kw import <file or https address>` | add the clusters of a [shared list](teams.md#the-list-file) |
| `kw sync` | apply the changes of the [lists you follow](teams.md#what-a-sync-changes) |
| `kw sync add <address>` | follow a shared list: file, folder, https, Git or S3 |
| `kw sync remove <list>` | stop following it; asks whether to keep its clusters or archive them |
| `kw sync list` | show the lists, what they changed, and clashes |
| `kw sync on\|notify\|off [list]` | what [autosync](teams.md#autosync) does with changes: apply, only say so, or nothing |
| `kw sync restore [name]` | bring back a deleted or archived cluster; without a name list them |
| `kw setup` | set up your shell, the prompt and the clusters |
| `kw doctor` | check your setup, the programs you need and the lists you follow |
| `kw update` | update kubewarp |
| `kw update notify\|auto\|off` | what happens [when there is a new version](install.md#update): say so, install it, or never look |
| `kw uninstall` | remove kubewarp |
| `kw version` | show the version; with `--help` also the licence |
| `kw help` | list all commands |

`kw login`, `kw list`, `kw clone` and `kw export <file>` take the number of a cluster too. A cluster whose
name is a number, such as `1`, is always found by its name first. New clusters cannot have the name of a command, such as `list`
or `sync`; one that already has it can be selected only in the menu.

Tab completes cluster names and commands.

**In pipes and scripts, use `kubewarp` instead of `kw`:** `kubewarp list | grep prod`,
`kubewarp list --names`. `kw` prints everything to the error output, because your shell runs what
`kw` prints to the standard output; a pipe after `kw list` gets nothing.

## Options

| Command | Options |
|---|---|
| `kw`, `kw <name>`, `kw list`, `kw login` | `--no-sync`: do not sync the lists you follow this time (also `KUBEWARP_SYNC=off`) |
| `kw list` | `--names`: only the names, without checking or syncing |
| `kw login` | `--nodes`: also list the nodes; `--timeout 280s`: give up after this long |
| `kw import` | `--dry-run`: only show; `--yes`: do not ask, add what is ticked or the whole list |
| `kw export` | `--name`, `--yes`, `--force`, `--drop`: [the list file](teams.md#the-list-file) |
| `kw clone` | `--with-login`: copy the login too, with its secrets |
| `kw sync` | `--dry-run`: only show the changes |
| `kw sync add` | `--branch`, `--path` (Git), `--profile`, `--endpoint` (S3): [where a list can be](teams.md#where-a-list-can-be); `--yes`: do not ask |
| `kw sync remove` | `--keep` its clusters or `--archive` them, without asking |
| `kw sync restore` | `--as <name>`: another name for an archived cluster |
| `kw setup` | [all options](install.md#2-set-up-your-shell) |
| `kw update` | `--check`: only look |
| `kw uninstall` | `--purge`: also remove the cluster list, cache and state; `--yes`: do not ask |

`kw ls` is short for `kw list`.

## Only as `kubewarp`

| Command | Does |
|---|---|
| `kubewarp config check` | check `config.yaml` strictly: unknown keys, wrong values, missing kubeconfigs. `kw doctor` does it too |
| `kubewarp init fish\|bash\|zsh` | print the shell integration, which [setup](install.md#2-set-up-your-shell) loads for you |
| `kubewarp prompt` | print the selected cluster [for a prompt](install.md#prompt) |

`kw`, `kw <name>`, `kw none`, `kw new` and `kw manage` exist only in the shell function, as they
change what your terminal has selected.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | fine. `kw list`: also if clusters are expired or cannot be reached |
| 1 | failed. `kw <name>` and `kw login`: not logged in; `kw sync`: a list could not be applied; `kw doctor`: something you need is missing or cannot be read; `kubewarp prompt`: no cluster is selected |
| 2 | `kw <name>` and `kw login`: the cluster cannot be reached, or its certificate is not trusted |
| 3 | wrong usage or unknown cluster |
