# Install

kubewarp runs on Linux and macOS, amd64 and arm64.

**On this page:** [Download](#1-download) · [Set up your shell](#2-set-up-your-shell) ·
[Files](#files) · [Prompt](#prompt) · [Settings](#settings) · [Update](#update) ·
[Uninstall](#uninstall)

**Moved to pages of their own:** [import from `~/.kube`](clusters.md#import-from-kube) ·
[shared cluster lists](teams.md) · [login programs, cloud and OIDC clusters](logins.md)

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
| the login program a kubeconfig or a [team list](teams.md#logins-in-a-list) names, such as `aws`, `gke-gcloud-auth-plugin` or `kubelogin` | only the clusters that use it |
| `git` | only to follow a [cluster list](teams.md#where-a-list-can-be) in a Git repository |
| `aws` (AWS CLI) | only to follow a cluster list in S3 |

You need only those your clusters and lists use. Setup and `kubewarp doctor` check the first
three and print how to install what is missing; `kubewarp doctor` also says when a list needs
`git` or `aws`. kubewarp needs nothing else. The install script needs `bash`, `curl`, `tar`,
`openssl`, `awk`, `install`, `mktemp`, and `sha256sum` or `shasum`; most systems have them all.

## 1. Download

```sh
curl -fsSL https://raw.githubusercontent.com/nfp007/kubewarp/main/scripts/install.sh | bash
```

The script downloads the release archive for your OS and CPU, checks the signature of the
release's `checksums.txt` and the archive against it, and installs the binary to
`~/.local/bin`. In a terminal it then
offers to set up your shell ([step 2](#2-set-up-your-shell)), unless that is done already.

| Option | Environment variable | Default |
|---|---|---|
| `--version <tag>` | `KUBEWARP_VERSION` | latest release |
| `--dir <path>` | `KUBEWARP_INSTALL_DIR` | `~/.local/bin` |
| `--no-setup` | `KUBEWARP_NO_SETUP=1` | offer the shell setup |
| — | `KUBEWARP_BASE_URL` | GitHub release downloads; another https address (signed like the original), or a local directory such as `dist/` from `mise run snapshot` (no signature needed). It holds one release: `--version` does not choose one there, but the script stops if it is another. `kubewarp update` uses it too |

Pass options through the pipe with `bash -s --`:

```sh
curl -fsSL .../install.sh | bash -s -- --version v0.9.0 --dir /usr/local/bin
```

### Other ways

| Method | Command |
|---|---|
| mise | `mise use -g github:nfp007/kubewarp` |
| Go | `go install github.com/nfp007/kubewarp/cmd/kubewarp@latest` |
| Manual | download an archive from the [releases page](https://github.com/nfp007/kubewarp/releases), check it against `checksums.txt`, and that with `openssl dgst -sha256 -verify release.pub -signature checksums.txt.sig checksums.txt` ([release.pub](../internal/selfupdate/release.pub)) |

## 2. Set up your shell

`kubewarp setup` sets up the shell you run it from. To use kubewarp in a second shell, run
it there too, or pass `--shell`.

Setup goes through seven steps and shows the result of each. It asks before it adds anything to
your `PATH` or your cluster list. If something is fine already, it says so and goes on. For example:

```
[2/7] PATH
  check   ~/.local/bin is not in your PATH, so your shell does not find kubewarp
  action  Add it? [Y/n]
```

| Step | What it looks at | What it does | Default |
|---|---|---|---|
| 1. Shell | Do you use fish, zsh or bash? Is kubewarp set up there already? | Only shows the answer. The next steps apply to this shell | |
| 2. PATH | Can you start `kubewarp` by its name, without typing the whole path? | If not, asks "Add it?". With yes, step 4 adds kubewarp's folder (normally `~/.local/bin`) to your `PATH` | yes |
| 3. Prompt | Does the line where you type commands show which cluster is selected? | Shows samples and lets you choose: plain text (`⎈ prod`), a coloured arrow, or nothing. Not with [Powerlevel10k](#prompt) | plain, or the installed style |
| 4. Startup file | Does your shell load kubewarp in every new terminal? | If not, writes a few lines to your shell's startup file (listed below), with your answers from steps 2 and 3. From then on `kw` works in new terminals | |
| 5. Clusters | Which clusters are in kubewarp's list? Are there others in `~/.kube`? | If there are new ones, or your list is empty, asks where to get clusters from (see below). You can skip this and add them later | list empty: add the files found, else skip; otherwise skip |
| 6. Programs | Are `oc`, `kubectl` and the login programs of your clusters installed? | Shows how to install what is missing. It installs nothing itself | |
| 7. Updates | What happens when there is a new version of kubewarp? | Asks: tell you, [install it automatically](#update), or never look | the setting you have; at first: tell you |

**Choices in step 5.** The first two appear only if setup finds something there:

- add the `~/.kube/config.<name>` files it found; the files are not changed
- pick clusters from [one large `~/.kube/config`](clusters.md#migrate-from-one-large-kubeconfig)
- load a kubeconfig or a cluster list from a file or https address, once
- [follow a team list](teams.md), which then keeps its clusters up to date

![step 3 offers the prompt styles plain, arrow and none; step 5 offers to add the kubeconfigs found, to pick clusters from ~/.kube/config, to load a file, to follow a team list, or to skip](images/setup.svg)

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
is kept byte for byte. A symlinked startup file, also the one for fish, stays a symlink, and
the file it points at is written.

If a startup file holds only a part of the block, for example because one of its markers was
deleted, setup, `--remove` and `kubewarp uninstall` change nothing and name the line. Correct
or delete the kubewarp lines there, then run the command again.

```sh
kubewarp setup                    # the current shell
kubewarp setup --shell fish       # another shell
kubewarp setup --yes              # no questions, defaults (scripts); without a terminal nothing changes otherwise
kubewarp setup --name k           # another function name than kw (not oc, kubectl or kubewarp)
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
| guard | `oc` / `kubectl` refuse to run while no cluster is selected (help, also as `--help` or `-h`, completion, `version --client` and `--kubeconfig` stay allowed); `oc login` / `oc logout` drop the cached status |

**Aliases.** An alias named like the switch function (`kw`) is removed when kubewarp loads;
one defined later in your startup file hides it. An alias for `oc` or `kubectl`, such as
`alias kubectl=kubecolor`, keeps working and takes the place of the guard: with no cluster
selected, the command then fails with a connection error instead of kubewarp's message.

## Files

Everything is in your home directory; nothing needs `sudo`. If you set `ZDOTDIR`,
`XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_CACHE_HOME` or `KUBEWARP_KUBE_DIR`, the paths
follow them.

**Written by the install script:** `~/.local/bin/kubewarp` (or `--dir`).

**Written by `kubewarp setup`:**

| File | Change | After `kubewarp setup --remove` |
|---|---|---|
| startup file of the shell you set up ([table above](#2-set-up-your-shell)) | fish: a file of its own; zsh and bash: one block between markers | file or block removed; in zsh and bash the empty line before the block stays. If the fish file is a symlink, only the link is removed |
| `~/.config/kubewarp/config.yaml` | the cluster list, only if you add clusters; the setting for updates, only if you change it | kept |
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
| your fish configuration (`config.fish`, `conf.d/`, `functions/`), `~/.zshrc` | setup: warn about a cluster that would show twice, detect Powerlevel10k; fish: find functions of `ks`, the older shell tool that kubewarp replaces |
| `~/.kube/.config_meta`, `.config_colors`, `.config_order` | setup and import, if you used `ks`: types, colours and order of its clusters |
| `~/.claude.json` | the manage menu, if the file exists: which MCP servers use a cluster's kubeconfig (`in MCP`). Only server names and their `KUBECONFIG` are used; nothing of it is stored or sent |

`kubewarp setup --dry-run` prints the lines it would write, or with `--remove` take out, not the
rest of your startup file. It writes nothing.

**Connection test.** If a cluster cannot be reached, or a login program fails, kubewarp asks
`https://1.1.1.1` for an answer (a `HEAD` request without any data about you or your clusters), to
tell "no network" from "cluster down". Where that address is blocked, every cluster that cannot be
reached is shown as `network down`. Set another address as `diagnostics.probeURL` in
`config.yaml` ([example](features.md#configuration-and-setup)).

**Look for a new version.** Once a day kubewarp asks `https://github.com/nfp007/kubewarp` for the
latest release. The request holds nothing about you or your clusters, no ID and not even your
version; GitHub sees your IP address. `kubewarp update off` stops it ([more](#update)).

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
| `~/.local/state/kubewarp/update/` | the daily look for a new version: `state.json` (time, newest version, last error), `message` (what the next command tells you), `lock` |
| `~/.local/bin/kubewarp`, or where you installed it | `kubewarp update`; with `kubewarp update auto` also by itself |
| `~/.local/state/kubewarp/archive/` | a sync removed a cluster or changed its server: its kubeconfig **with the login**, readable only by you. Deleted by the first sync after 90 days, or with `kubewarp uninstall --purge` |
| the file you name in `kw export <file>` | IDs, names, types, API servers, CA certificates, colours, descriptions, labels and login methods, no credentials; an existing file only with `--force`, and clusters leave it only after a question or with `--drop` |

The plain `~/.kube/config` is never changed.

You can edit `config.yaml` by hand. When kubewarp changes it, your comments, keys it does not
know, the file mode (see above for the exception) and a symlink stay; blank lines are removed.

## Prompt

`kubewarp setup` asks whether to show the selected cluster in your prompt:

| Style | Looks like | Needs |
|---|---|---|
| `plain` (default) | `⎈ prod` in the cluster's colour, before your prompt | any font |
| `arrow` | a block in the cluster's colour ending in a Powerline arrow | a Powerline or Nerd font |
| `none` | nothing | |

![the plain and the arrow style with the clusters dev and prod selected](images/prompt.svg)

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
adds no hook. If your prompt already draws the cluster (a call to `kubewarp prompt`, or the
prompt functions of the older tool `ks`), setup says so: remove it, or the cluster shows twice.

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

## Settings

| To change | Run |
|---|---|
| prompt style | `kubewarp setup --prompt plain` (or `arrow`, `none`) |
| kube context on the right side of the prompt (fish, zsh) | `kubewarp setup --prompt-right` |
| command name, for example `k` instead of `kw` | `kubewarp setup --name k` |
| let `oc` / `kubectl` run with no cluster selected | `kubewarp setup --no-guard` |
| what happens when there is a new version | `kubewarp update notify` (or `auto`, `off`) |
| use kubewarp in another shell too | `kubewarp setup` in that shell |

Clusters, colours and your own key bindings are in `~/.config/kubewarp/config.yaml`; see the
[example](features.md#configuration-and-setup).

## Update

```sh
kubewarp update           # install the latest release
kubewarp update --check   # only show whether there is one
```

The signature of the release's `checksums.txt` and the archive's checksum are checked before
the binary is replaced: an update is installed only if it is signed with kubewarp's release key. If
anything fails, the old version stays. Clusters, settings and shell setup are kept.

**New versions.** Once a day, when you open the menu, switch to a cluster or run `kw list`, kubewarp
looks in the background whether there is a new version. You choose what happens then, in the setup or
with:

| Command | What happens |
|---|---|
| `kubewarp update notify` (default) | the menu and `kw list` say `kubewarp 1.2.3 is available: kw update` |
| `kubewarp update auto` | it is installed, with the checks above; the next command says `updated kubewarp 1.2.2 → 1.2.3` |
| `kubewarp update off` | nothing: kubewarp never looks |

- It does not slow down a command, and is silent if there is no network.
- It does not look in scripts, pipes and CI, and not if you built kubewarp yourself.
- `auto` never installs a pre-release or an older version. If it fails, you are told once, and it
  tries again a day later.
- `auto` replaces only a program file that is yours and that you can write. If kubewarp came from a
  package manager, or is a symlink, you get the notice instead.
- `kubewarp doctor` shows the setting, the last check, and why kubewarp cannot update itself.

| Installed with | Update with |
|---|---|
| install script or manually | `kubewarp update` |
| mise | `mise upgrade` |
| `go install`, or built from source | the same way again |

## Uninstall

```sh
kubewarp uninstall           # shows what will be removed and asks
kubewarp uninstall --purge   # also remove kubewarp's config (cluster list), cache and state
kubewarp uninstall --yes     # do not ask (scripts)
```

If the binary is already gone or does not run, use the script. It does not ask, and removes
the shell setup itself. If the kubewarp block in a startup file is not complete, it says where and
removes nothing:

```sh
curl -fsSL https://raw.githubusercontent.com/nfp007/kubewarp/main/scripts/uninstall.sh | bash
# also delete kubewarp's config, cache and state, with archived kubeconfigs and their logins:
curl -fsSL .../uninstall.sh | bash -s -- --purge
```

`--purge` also deletes the archived kubeconfigs and the logins in them; the question says how many.
Your kubeconfig files (`~/.kube/config.*`) are never touched.
