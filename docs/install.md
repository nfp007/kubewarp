# Install

kubewarp runs on Linux and macOS, amd64 and arm64.

| Step | Run |
|---|---|
| 1. [Download](#1-download) | the install script |
| 2. [Set up your shell](#2-set-up-your-shell) | `~/.local/bin/kubewarp setup` (the script offers to start it) |
| 3. Open a new terminal | nothing; or restart the shell in this one with the `exec` command setup prints |
| 4. Use it | `kw`; with no clusters yet: `kw import` or `kw new` |

### Required programs

| Program | Needed for |
|---|---|
| `oc` | OpenShift clusters |
| `kubectl` | Kubernetes clusters |
| the login program a kubeconfig or a [team list](#logins-in-a-list) names, such as `aws`, `gke-gcloud-auth-plugin` or `kubelogin` | only the clusters that use it |
| `git` | only to follow a [cluster list](#where-a-list-can-be) in a Git repository |
| `aws` (AWS CLI) | only to follow a cluster list in S3 |

You need only those your clusters and lists use. Setup and `kubewarp doctor` check the first
three and print how to install what is missing; `kubewarp doctor` also says when a list needs
`git` or `aws`. kubewarp needs nothing else; the install script uses `curl`, `tar` and `openssl`.

## 1. Download

```sh
curl -fsSL https://raw.githubusercontent.com/nfp007/kubewarp/main/scripts/install.sh | bash
```

The script downloads the release archive for your OS and CPU, checks the signature of the
release's `checksums.txt` and the archive against it, and installs the binary to
`~/.local/bin`. Releases up to v0.4.0 are not signed; the script knows their checksums. In a terminal it then
offers to set up your shell ([step 2](#2-set-up-your-shell)), unless that is done already.

| Option | Environment variable | Default |
|---|---|---|
| `--version <tag>` | `KUBEWARP_VERSION` | latest release |
| `--dir <path>` | `KUBEWARP_INSTALL_DIR` | `~/.local/bin` |
| `--no-setup` | `KUBEWARP_NO_SETUP=1` | offer the shell setup |
| — | `KUBEWARP_BASE_URL` | GitHub release downloads; another https address (signed like the original), or a local directory such as `dist/` from `mise run snapshot` (no signature needed) |

Pass options through the pipe with `bash -s --`:

```sh
curl -fsSL .../install.sh | bash -s -- --version v0.4.0 --dir /usr/local/bin
```

### Other ways

| Method | Command |
|---|---|
| mise | `mise use -g github:nfp007/kubewarp` |
| Go | `go install github.com/nfp007/kubewarp/cmd/kubewarp@latest` |
| Manual | download an archive from the [releases page](https://github.com/nfp007/kubewarp/releases), check it against `checksums.txt`, and that with `openssl dgst -sha256 -verify release.pub -signature checksums.txt.sig checksums.txt` ([release.pub](../internal/selfupdate/release.pub)) |

## 2. Set up your shell

`kubewarp setup` sets up the shell you run it from. To use kubewarp in a second shell, run
it there too, or pass `--shell`. It goes through six steps and shows for each what it
checked and what it does:

```
[2/6] PATH
  check   ~/.local/bin is not in your PATH, so your shell does not find kubewarp
  action  Add it? [Y/n]
```

| Step | Asks | Default |
|---|---|---|
| 1. Shell | – | |
| 2. PATH | add kubewarp's directory? Only if `kubewarp` is not in `PATH` | yes |
| 3. Prompt | how to show the selected cluster (not with Powerlevel10k) | plain, or the installed style |
| 4. Startup file | – (writes it) | |
| 5. Clusters | add the kubeconfigs found in `~/.kube`, pick from [`~/.kube/config`](../README.md#migrate-from-one-large-kubeconfig), load a file or a [shared cluster list](#shared-cluster-list), [follow a team list](#follow-a-list), or skip? Only if there are new clusters or the cluster list is empty | empty list: add those found, else skip; otherwise skip |
| 6. Programs | – (shows what is missing and how to install it) | |

`--yes` takes these defaults without asking. A re-run keeps the installed name, guard,
`PATH` and prompt settings unless a flag changes them. `--prompt-right` alone uses the
`plain` style if none is installed.

| Shell | File | What is written |
|---|---|---|
| fish | `~/.config/fish/conf.d/kubewarp.fish` | a file of its own |
| zsh | `${ZDOTDIR:-~}/.zshrc` | a block between `# >>> kubewarp >>>` markers |
| bash | `~/.bashrc`; on macOS the first of `~/.bash_profile`, `~/.bash_login` and `~/.profile` that exists, else a new `~/.bash_profile` | the same block |

The `PATH` entry is part of the same block and only takes effect when the directory is
missing from `PATH`, so it is never added twice. The block only runs `kubewarp init <shell>` when kubewarp is installed, so upgrades
need no new setup and a removed binary leaves the shell working. The rest of the rc file
is kept byte for byte; a symlinked rc file stays a symlink.

```sh
kubewarp setup                    # the current shell
kubewarp setup --shell fish       # another shell
kubewarp setup --yes              # no questions, defaults (scripts); without a terminal nothing changes otherwise
kubewarp setup --name k           # another function name than kw
kubewarp setup --add-path         # add the directory to PATH without asking (=false: never)
kubewarp setup --no-guard         # do not wrap oc and kubectl
kubewarp setup --prompt arrow     # prompt style plain, arrow or none (no prompt question)
kubewarp setup --prompt-right     # also the kube context in the right prompt (fish, zsh)
kubewarp setup --profile team.yaml  # also add the clusters of a shared list, once
kubewarp setup --dry-run          # show the changes
kubewarp setup --remove           # take it out of every shell again
kubewarp doctor                   # check config, programs, lists and setup
```

`--profile` adds the clusters of a list once, and they are your own afterwards. To let the list
keep them up to date, follow it: choose that in step 5, or run `kubewarp sync add <address>`,
which also works in scripts with `--yes`.

`kubewarp doctor` changes nothing. For each list you follow it shows the address, the autosync
setting and open clashes, and reads the list, for at most 15 seconds (from Git into a temporary
folder that it deletes). If that fails, it says why and what to do. Exit code 1: something you need is missing or cannot be read.

`kubewarp init` loads:

| Part | Does |
|---|---|
| `kw` | the switch function |
| completion | `kw <TAB>`: clusters (with API server), `none`, subcommands; `kubewarp <TAB>` |
| guard | `oc` / `kubectl` refuse to run while no cluster is selected (help, completion, `version --client` and `--kubeconfig` stay allowed); `oc login` / `oc logout` drop the cached status |

**Aliases.** An alias named like the switch function (`kw`) is removed when kubewarp loads;
one defined later in your startup file hides it. An alias for `oc` or `kubectl`, such as
`alias kubectl=kubecolor`, keeps working and takes the place of the guard: with no cluster
selected, the command then fails with a connection error instead of kubewarp's message.

### Files

Everything is in your home directory; nothing needs `sudo`. If you set `ZDOTDIR`,
`XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_CACHE_HOME` or `KUBEWARP_KUBE_DIR`, the paths
follow them.

**Written by the install script:** `~/.local/bin/kubewarp` (or `--dir`).

**Written by `kubewarp setup`:**

| File | Change | After `kubewarp setup --remove` |
|---|---|---|
| startup file of the shell you set up ([table above](#2-set-up-your-shell)) | fish: a file of its own; zsh and bash: one block between markers | file or block removed; in zsh and bash the empty line before the block stays |
| `~/.config/kubewarp/config.yaml` | the cluster list, only if you add clusters | kept |
| `~/.kube/config.<name>` | new files for the clusters you add: of a shared list, without credentials, or picked from `~/.kube/config`, with their login. An existing file changes only if you add or replace its login that way. `~/.kube/config` is only read | kept |
| `~/.local/state/kubewarp/none.kubeconfig` | an empty, read-only kubeconfig, selected while no cluster is | kept |
| `~/.local/state/kubewarp/sync/`, `~/.cache/kubewarp/lists/` | only if you follow a team list in step 5: what was last applied, and the list as last read. Its address goes into `config.yaml` | kept |

**Read** (changed only as the other tables say):

| File | Why |
|---|---|
| the lists you follow | `kw sync`, autosync, `kw doctor`; never changed. From Git and S3 with `git` and `aws`, which read their own settings and logins |
| the file in `SSL_CERT_FILE`, if it is set | certificate authorities for lists behind https, instead of those of the system |
| `~/.kube/config.*` | setup and import: which clusters you have |
| `~/.kube/config`, or the file you give to `kw import` | setup and import: which clusters are in it; never changed |
| your fish prompt files, `~/.zshrc` | setup: warn about a cluster that would show twice, detect Powerlevel10k |
| `~/.claude.json` | the manage menu, if the file exists: which MCP servers use a cluster's kubeconfig (`in MCP`). Only server names and their `KUBECONFIG` are used; nothing of it is stored or sent |

`kubewarp setup --dry-run` prints the changes and writes nothing.

**Written later, while you use it:**

| File | When |
|---|---|
| `~/.cache/kubewarp/status/` | each status check: last known status per cluster, no credentials |
| `~/.cache/kubewarp/lists/` | each sync: the lists from https and Git as last read, to load only new ones; for a moment also a new commit. File names are hashes of the addresses. `<list>.late`: the list did not answer in time. Can be deleted at any time |
| `~/.cache/kubewarp/status/.lock.*`, `~/.config/kubewarp/config.yaml.lock` | lock files, so that two kubewarp processes do not get in each other's way; at most the time of a login in them |
| `~/.kube/config.<name>.lock` | for a moment, while kubewarp changes that kubeconfig: the same lock `oc` and `kubectl` use. One that a killed kubewarp left is removed by the next change |
| `~/.kube/.config.<name>.kubewarp-*` | for a moment, while a file is written. A sync deletes what a killed kubewarp left, after an hour |
| `~/.config/kubewarp/config.yaml` | you add, clone, change, reorder or delete clusters, accept a certificate, export (new IDs), or sync. If the address of a list holds a login, only you can read the file afterwards |
| `~/.kube/config.<name>` | only on your action: a login (`oc` stores the token there), accepting a certificate, adding a shared cluster list or clusters of a large kubeconfig (also their logins), a sync for the clusters of a list you follow (server, certificates, login program), or creating, cloning (a new file; a token only if you say so), editing, renaming or deleting the cluster |
| `~/.kube/.kubewarp-move.*` | for a moment, while a sync renames clusters; an interrupted one is finished by the next |
| `~/.local/state/kubewarp/sync/` | each sync: per list the values last applied, the last 50 changes and clashes; `.names.json`: which team cluster had a name. No credentials |
| `~/.local/state/kubewarp/archive/` | a sync removed a cluster or changed its server: its kubeconfig **with the login**, readable only by you. Deleted by the first sync after 90 days, or with `kubewarp uninstall --purge` |
| the file you name in `kw export <file>` | IDs, names, types, API servers, CA certificates, colours, descriptions, labels and login methods, no credentials; an existing file only with `--force`, and clusters leave it only after a question or with `--drop` |

The plain `~/.kube/config` is never changed.

You can edit `config.yaml` by hand. When kubewarp changes it, your comments, keys it does not
know, the file mode (see above for the exception) and a symlink stay; blank lines are removed.

### Prompt

`kubewarp setup` asks whether to show the selected cluster in your prompt:

| Style | Looks like | Needs |
|---|---|---|
| `plain` (default) | `⎈ prod` in the cluster's colour, before your prompt | any font |
| `arrow` | a block in the cluster's colour ending in a Powerline arrow | a Powerline or Nerd font |
| `none` | nothing | |

In fish and zsh, `kubewarp setup --prompt-right` also shows the kube context on the right
(`⎈ <context> [prod]`). The choice is stored as flags of the `kubewarp init` line
(`--prompt arrow --prompt-right`); change it with `kubewarp setup --prompt <style>`.

Your prompt is not edited. When the shell starts, `kubewarp init` wraps whatever prompt
you have (fish: `fish_prompt` at the first prompt, so prompts from `config.fish` such as
starship are included; zsh: the last `precmd` hook on `PROMPT`; bash: `PROMPT_COMMAND` on
`PS1`). A prompt you change later is picked up, the exit status your prompt shows is kept,
and nothing is drawn (and kubewarp not run) while no cluster is selected. With `arrow`, fish
themes that have a `prompt_segment` function (oh-my-fish agnoster and similar) draw the
segment themselves, so the arrows join.

**Fonts.** No program can ask a terminal which font it uses, so setup shows the arrow as your
terminal draws it. If it ends in a box or `?`, the font has no Powerline symbols. On Linux,
setup also says whether a font with the arrow is installed, and it warns when the language
settings (`LANG`) are not UTF-8. kubewarp installs no fonts, because the font is a setting of
your terminal app:

- https://github.com/powerline/fonts or https://www.nerdfonts.com
- e.g. `sudo apt install fonts-powerline` (Debian/Ubuntu), `sudo dnf install powerline-fonts`
  (Fedora), `brew install --cask font-meslo-lg-nerd-font` (macOS)
- then select the font in the terminal's settings and run `kubewarp setup --prompt arrow`

**Not wrapped.** Powerlevel10k redraws its prompt itself; setup detects it in `.zshrc` and
adds no hook. If your prompt already draws a kube segment (a call to `kubewarp prompt`, or
the old `ks` prompt functions), setup says so: remove it, or the cluster shows twice.

**By hand.** `kubewarp prompt` prints the selected cluster in its colour and nothing (exit
1) when none is selected; `--style arrow` draws the block, `--context` adds the context,
`--fields` prints name, colour, context and hex colour as lines for theme segments.

| Prompt | Example |
|---|---|
| fish | `function fish_right_prompt; kubewarp prompt --context; end` |
| bash | `PS1='$(kubewarp prompt --shell bash) '"$PS1"` |
| zsh | `setopt prompt_subst; PROMPT='$(kubewarp prompt --shell zsh) '"$PROMPT"` |
| starship | `[custom.kube]` `command = "kubewarp prompt"`, `when = "kubewarp prompt"` |

Powerlevel10k, in `~/.p10k.zsh` (add `kubewarp` to `POWERLEVEL9K_LEFT_PROMPT_ELEMENTS`;
not yet tested with a real Powerlevel10k):

```zsh
function prompt_kubewarp() {
  local f=("${(@f)$(kubewarp prompt --fields 2>/dev/null)}")
  [[ -n $f[1] ]] && p10k segment -b "#$f[4]" -f black -t "⎈ $f[1]"
}
```

An oh-my-fish theme segment:

```fish
function prompt_kube
    set -l f (kubewarp prompt --fields); or return
    set -l fg white
    contains -- $f[2] yellow cyan white orange; and set fg black
    prompt_segment $f[4] $fg "⎈ $f[1]"
end
```

## Import from ~/.kube

For one file with several clusters see [Migrate from one large kubeconfig](../README.md#migrate-from-one-large-kubeconfig).

`kw import` adds every `~/.kube/config.<name>` file that is not in the list yet. It names the
files it skips:

| Skipped | Why |
|---|---|
| `config.lock`, `config.<name>.lock` | lock files of `oc` and `kubectl` |
| ending in `.bak`, `.backup`, `.old`, `.orig`, `.save`, `.swp`, `.tmp` | backup copies; the manage menu can still add them |
| names of a command, such as `config.list` | `kw list` runs the command |
| other characters than `A-Z a-z 0-9 . _ -`, or starting with `-` | not a valid name |
| files that are no kubeconfig | they cannot be read |

## Shared cluster list

A YAML file with a team's clusters. `kw export <file>` writes one from your own list:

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

Refused anywhere in the file: private keys, tokens, passwords, client secrets, commands. Other
unknown fields are ignored with a note. Lists of version 1 (only `name`, `server`, `type`,
`color`, no `id`) still work with `kw import`. kubewarp 0.6 and older cannot read version 2.

### Logins in a list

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

### Add the clusters once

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
of its own when it loads an address, so it must be readable without a login.

### Follow a list

`kw sync add <address>` follows a list, `kw sync` applies its changes.
[What it changes](../README.md#keep-in-sync-with-a-list).

```sh
kubewarp sync add git@git.example.com:team/clusters.git --branch main
kubewarp sync --dry-run                  # only show the changes
kubewarp sync                            # exit code 1 if a list could not be applied
kubewarp sync remove "Example team"      # asks: keep its clusters, or archive them
kubewarp sync restore lab --as lab-old   # from the archive, under another name
kubewarp sync notify "Example team"      # autosync of this list: only say that changes wait
kubewarp list --no-sync                  # without autosync, this time
```

[Autosync](../README.md#autosync) runs with the menu, `kw <name>`, `kw login` and `kw list`. In
scripts: its messages go to stderr, and a list that fails does not change the exit code. The command
fails if the sync removes the cluster it names, or gives it another server or login that a login
program would use: run it again to use the new one. `kw list --names`, `export`,
`import`, `doctor`, `prompt` and completion never sync. To switch it off for a script, set
`KUBEWARP_SYNC=off`.

| Clash (line with `!`) | Your side stays until you |
|---|---|
| the name belongs to another of your clusters, or to a file that is not in your list | rename yours, or import the file |
| your own cluster has this server already | type `y` when `kw sync` offers to link it. Your login, name and colour stay. To keep both without this line, add `clone: true` to yours in `config.yaml`, as `kw clone` does |
| two lists have the same cluster or name | remove one list, or correct it. The list you have the cluster from keeps it |
| you changed server, CA or `insecure` in the kubeconfig | change it back, or delete the cluster and restore it. What you decide in the certificate dialog is no clash |
| you have a login of your own and the list names one (`login`) | remove yours from the kubeconfig, if you want the list's |
| the list renames or removes a cluster, but a symlink in `~/.kube` (such as `~/.kube/config`) points to its kubeconfig | remove or change the symlink |
| the kubeconfig cannot be changed safely: unreadable, YAML aliases, a login shared by two clusters, a symlink to a file that another cluster uses | change it by hand |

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

#### Where a list can be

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

## Login programs in a kubeconfig

A kubeconfig can name a program that `oc` and `kubectl` run to log in. kubewarp shows it when
you import the file (`runs`) and in the manage menu. A program that a [team list](#logins-in-a-list)
sets up is always one of the first row.

| Program | What kubewarp does |
|---|---|
| `aws`, `aws-iam-authenticator`, `gke-gcloud-auth-plugin`, `kubelogin`, `kubectl oidc-login`, used in the usual way | runs it |
| any other, such as `tsh` or a script | does not run it until you allow it: the background check only asks whether the server answers |
| a known name with another path, or with settings that make it run something else | treated like any other |

The first time you switch to such a cluster, kubewarp shows the whole command and asks. "Do not
run it" is preselected and does not switch. Your answer is kept for that cluster (`program:` in
`config.yaml`) until the command, its arguments or its settings change. Without a terminal,
nothing is run or switched. This covers what kubewarp starts: `oc` or `kubectl` that you run
yourself with such a file run the program without asking.

## Cloud and OIDC clusters (experimental)

> Written from the documentation and source code of these tools and tested only with
> stand-ins, never against a real cluster of that kind. It may not work.

kubewarp recognises the login program in the kubeconfig and starts the matching login when
you switch to a cluster you are not logged in to. If the clusters are already in
`~/.kube/config`, run `kw import ~/.kube/config`. A [team list](#logins-in-a-list) can set the login up. Otherwise
give each its own file, then run `kw import`:

| Cluster | Create the kubeconfig |
|---|---|
| EKS | `aws eks update-kubeconfig --name <cluster> --kubeconfig ~/.kube/config.<name>` |
| GKE | `KUBECONFIG=~/.kube/config.<name> gcloud container clusters get-credentials <cluster> --location <location>` |
| AKS | `az aks get-credentials -g <group> -n <cluster> -f ~/.kube/config.<name>`, then `kubelogin convert-kubeconfig -l azurecli --kubeconfig ~/.kube/config.<name>` |
| OIDC | the file your administrator gives you, with `kubectl oidc-login` in it |

| Login program in the kubeconfig | Login kubewarp runs | Good to know |
|---|---|---|
| `aws`, `aws-iam-authenticator` | `aws sso login` or `aws login`, with the profile of the kubeconfig | which one is taken from the error `aws` prints; access keys have no login |
| `gke-gcloud-auth-plugin` | `gcloud auth login` (`gcloud auth application-default login` if the kubeconfig uses those credentials) | changes the active account of `gcloud` |
| `kubelogin`, mode `azurecli` | `az login` (with the tenant, if set) | the recommended mode for AKS |
| `kubelogin`, mode `azd` | `azd auth login` | |
| `kubelogin`, mode `devicecode` or `interactive` | none of its own: `kubelogin` signs you in | status: see below |
| `kubelogin`, other modes | none | service identities |
| `kubectl oidc-login` | none of its own: it signs you in | status: see below |

Programs that sign you in by themselves open a browser whenever they are called without a
valid login. So kubewarp does not call them for the menu: it only asks the server whether
it answers and shows `reachable`. Your login is checked when you switch to the cluster.

Clusters that share a login, such as an AWS profile, need it once.

## Update

```sh
kubewarp update           # install the latest release
kubewarp update --check   # only show whether there is one
```

The signature of the release's `checksums.txt` and the archive's checksum are checked before
the binary is replaced; if anything fails, the old version stays. Clusters, settings and shell setup are kept.
kubewarp never looks for updates by itself.

| Installed with | Update with |
|---|---|
| install script or manually | `kubewarp update` |
| mise | `mise upgrade` |
| `go install`, or built from source | the same way again |
| v0.2.0 (has no `update`) | the install script |

## Uninstall

```sh
kubewarp uninstall           # shows what will be removed and asks
kubewarp uninstall --purge   # also remove kubewarp's config (cluster list), cache and state (with the archive)
kubewarp uninstall --yes     # do not ask (scripts)
```

If the binary is already gone or does not run, use the script. It does not ask, and removes
the shell setup itself:

```sh
curl -fsSL https://raw.githubusercontent.com/nfp007/kubewarp/main/scripts/uninstall.sh | bash
# also delete kubewarp's config, cache and state, with archived kubeconfigs and their logins:
curl -fsSL .../uninstall.sh | bash -s -- --purge
```

Your kubeconfig files (`~/.kube/config.*`) are never touched.
