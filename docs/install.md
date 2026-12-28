# Install

kubewarp runs on Linux and macOS, amd64 and arm64.

| Step | Run |
|---|---|
| 1. [Download](#1-download) | the install script |
| 2. [Set up your shell](#2-set-up-your-shell) | `~/.local/bin/kubewarp setup` (the script offers to start it) |
| 3. Load it | the `exec` command setup prints, or open a new terminal |
| 4. Use it | `kw`; with no clusters yet: `kw import` or `kw new` |

### Required programs

| Program | Needed for |
|---|---|
| `oc` | OpenShift clusters |
| `kubectl` | Kubernetes clusters |
| the login program a kubeconfig names, such as `aws`, `gke-gcloud-auth-plugin` or `kubelogin` | only the clusters that use it |

You need only those your clusters use. Setup and `kubewarp doctor` check them, also the
login programs, and print install commands for `oc` and `kubectl`. kubewarp needs nothing
else; the install script uses `curl`, `tar` and `openssl`.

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
| 5. Clusters | add the kubeconfigs found in `~/.kube`, pick from [`~/.kube/config`](../README.md#one-large-kubeconfig), load a [shared cluster list](#shared-cluster-list), or skip? Only if there are new clusters or the cluster list is empty | empty list: add those found, else skip; otherwise skip |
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
kubewarp setup --profile team.yaml  # also add a shared cluster list (file or https address)
kubewarp setup --dry-run          # show the changes
kubewarp setup --remove           # take it out of every shell again
kubewarp doctor                   # check config, tools and setup
```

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
| `~/.kube/config.<name>` | new files for the clusters you add: of a shared list, without a login, or picked from `~/.kube/config`, with their login. An existing file changes only if you add or replace its login that way. `~/.kube/config` is only read | kept |
| `~/.local/state/kubewarp/none.kubeconfig` | an empty, read-only kubeconfig, selected while no cluster is | kept |

**Read** (changed only as the other tables say):

| File | Why |
|---|---|
| `~/.kube/config.*` | setup and import: which clusters you have |
| `~/.kube/config`, or the file you give to `kw import` | setup and import: which clusters are in it; never changed |
| your fish prompt files, `~/.zshrc` | setup: warn about a cluster that would show twice, detect Powerlevel10k |
| `~/.claude.json` | the manage menu, if the file exists: which MCP servers use a cluster's kubeconfig (`in MCP`). Only server names and their `KUBECONFIG` are used; nothing of it is stored or sent |

`kubewarp setup --dry-run` prints the changes and writes nothing.

**Written later, while you use it:**

| File | When |
|---|---|
| `~/.cache/kubewarp/status/` | each status check: last known status per cluster, no credentials |
| `~/.cache/kubewarp/status/.lock.*`, `~/.config/kubewarp/config.yaml.lock` | lock files, so that two kubewarp processes do not get in each other's way; at most the time of a login in them |
| `~/.kube/config.<name>.lock` | for a moment, while kubewarp changes that kubeconfig: the same lock `oc` and `kubectl` use |
| `~/.config/kubewarp/config.yaml` | you add, change, reorder or delete clusters, or accept a certificate |
| `~/.kube/config.<name>` | only on your action: a login (`oc` stores the token there), accepting a certificate, adding a shared cluster list or clusters of a large kubeconfig (also their logins), or creating, editing, renaming or deleting the cluster |
| the file you name in `kw export <file>` | names, types, API servers and colours, no logins; an existing file only with `--force` |

The plain `~/.kube/config` is never changed.

You can edit `config.yaml` by hand. When kubewarp changes it, your comments, keys it does not
know, the file mode and a symlink stay; blank lines are removed.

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

For one file with several clusters see [One large kubeconfig](../README.md#one-large-kubeconfig).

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

A YAML file with a team's clusters, on disk or behind https. `kw export <file>` writes one from
your own list:

```yaml
version: 1
clusters:
  - name: prod                                  # also the file name: ~/.kube/config.prod
    server: https://api.prod.example.com:6443
    type: openshift                             # or kubernetes; guessed from the server if missing
    color: red                                  # optional
```

```sh
kubewarp import team.yaml                              # add its clusters
kubewarp import https://example.com/team.yaml --yes    # without asking
kubewarp setup --yes --profile team.yaml               # shell setup and clusters in one go
```

| Case | What happens |
|---|---|
| new cluster | gets `~/.kube/config.<name>` with the server and no login, and is added to the list |
| `~/.kube/config.<name>` exists, not in the list | added with that file; the file is not changed |
| already in the list | nothing |
| unknown key, wrong value, `http://` | refused, nothing is added |

The file cannot hold credentials or switch certificate checks off. OpenShift clusters open
the browser login on the first switch. For Kubernetes clusters, add the login to the new
kubeconfig (`kw manage`, then `e`), or skip the list and use the kubeconfig your provider's
command writes, such as `aws eks update-kubeconfig --kubeconfig ~/.kube/config.<name>`.
kubewarp sends no credentials of its own when it loads an address, so it must be readable
without a login.

## Login programs in a kubeconfig

A kubeconfig can name a program that `oc` and `kubectl` run to log in. kubewarp shows it when
you import the file (`runs`) and in the manage menu.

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
`~/.kube/config`, run `kw import ~/.kube/config`. Otherwise give each its own file, then run
`kw import`:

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
kubewarp uninstall --purge   # also remove kubewarp's config (cluster list), cache and state
kubewarp uninstall --yes     # do not ask (scripts)
```

If the binary is already gone or does not run, use the script. It does not ask, and removes
the shell setup itself:

```sh
curl -fsSL https://raw.githubusercontent.com/nfp007/kubewarp/main/scripts/uninstall.sh | bash
# also delete kubewarp's config, cache and state:
curl -fsSL .../uninstall.sh | bash -s -- --purge
```

Your kubeconfig files (`~/.kube/config.*`) are never touched.
