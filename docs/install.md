# Install

kubewarp runs on Linux and macOS, amd64 and arm64. It needs `oc` for OpenShift clusters
and `kubectl` for Kubernetes clusters in `PATH`; `kubewarp doctor` checks them and prints
install commands for your platform.

## Install script

```sh
curl -fsSL https://raw.githubusercontent.com/nfp007/kubewarp/main/scripts/install.sh | bash
```

The script downloads the release archive for your OS and CPU, checks it against the
release's `checksums.txt` and installs the binary to `~/.local/bin`. In a terminal it then
offers to set up your shell ([below](#shell-integration)), unless that is done already.

| Option | Environment variable | Default |
|---|---|---|
| `--version <tag>` | `KUBEWARP_VERSION` | latest release |
| `--dir <path>` | `KUBEWARP_INSTALL_DIR` | `~/.local/bin` |
| `--no-setup` | `KUBEWARP_NO_SETUP=1` | offer the shell setup |
| — | `KUBEWARP_BASE_URL` | GitHub release downloads; a local directory (e.g. `dist/` from `mise run snapshot`) also works |

Pass options through the pipe with `bash -s --`:

```sh
curl -fsSL .../install.sh | bash -s -- --version v0.3.0 --dir /usr/local/bin
```

### Other ways

| Method | Command |
|---|---|
| mise | `mise use -g github:nfp007/kubewarp` |
| Go | `go install github.com/nfp007/kubewarp/cmd/kubewarp@latest` |
| Manual | download an archive from the [releases page](https://github.com/nfp007/kubewarp/releases), check it against `checksums.txt` |

## Shell integration

`kubewarp setup` sets up the shell you run it from. To use kubewarp in a second shell, run
it there too, or pass `--shell`. It asks at most three questions:

| Question | Asked when | Default |
|---|---|---|
| Add kubewarp's directory to `PATH`? | `kubewarp` is not in `PATH` | yes |
| Show the selected cluster in your prompt? | always (not with Powerlevel10k) | plain, or the installed style |
| Import kubeconfigs from `~/.kube`? | the cluster list is empty and there are some | yes |

A re-run keeps the installed name, guard, `PATH` and right-prompt settings unless a flag
changes them.

| Shell | File | What is written |
|---|---|---|
| fish | `~/.config/fish/conf.d/kubewarp.fish` | a file of its own |
| zsh | `${ZDOTDIR:-~}/.zshrc` | a block between `# >>> kubewarp >>>` markers |
| bash | `~/.bashrc` (`~/.bash_profile` on macOS) | the same block |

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
kubewarp setup --dry-run          # show the change
kubewarp setup --remove           # take it out of every shell again
kubewarp doctor                   # check config, tools and setup
```

`kubewarp init` loads:

| Part | Does |
|---|---|
| `kw` | the switch function |
| completion | `kw <TAB>`: clusters (with API server), `none`, subcommands; `kubewarp <TAB>` |
| guard | `oc` / `kubectl` refuse to run while no cluster is selected (help, completion, `version --client` and `--kubeconfig` stay allowed); `oc login` / `oc logout` drop the cached status |

### Files

Everything is in your home directory; nothing needs `sudo`. If you set `ZDOTDIR`,
`XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_CACHE_HOME` or `KUBEWARP_KUBE_DIR`, the paths
follow them.

**Written by the install script:** `~/.local/bin/kubewarp` (or `--dir`).

**Written by `kubewarp setup`:**

| File | Change | After `kubewarp setup --remove` |
|---|---|---|
| startup file of the shell you set up ([table above](#shell-integration)) | fish: a file of its own; zsh and bash: one block between markers | file or block removed; in zsh and bash the empty line before the block stays |
| `~/.config/kubewarp/config.yaml` | the cluster list, only if you accept the import | kept |
| `~/.local/state/kubewarp/none.kubeconfig` | an empty, read-only kubeconfig, selected while no cluster is | kept |

Setup reads other files but does not change them: your kubeconfigs (`~/.kube/config.*`) for
the import, and your fish prompt files to warn about a cluster that would show twice.
`kubewarp setup --dry-run` prints the change to the startup file and writes nothing.

**Written later, while you use it:**

| File | When |
|---|---|
| `~/.cache/kubewarp/status/` | each status check: last known status per cluster, no credentials |
| `~/.config/kubewarp/config.yaml` | you add, change, reorder or delete clusters, or accept a certificate |
| `~/.kube/config.<name>` | only on your action: a login (`oc` stores the token there), accepting a certificate, or creating, editing, renaming or deleting the cluster |

The plain `~/.kube/config` is never changed.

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

**Fonts.** Setup shows the arrow as your terminal draws it. If it ends in a box or `?`, the
font has no Powerline symbols. kubewarp installs no fonts, because the font is a setting of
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

## Team profiles

> Planned; not available yet.

```sh
kubewarp setup --profile team.yaml   # apply a team profile
```

## Update

```sh
kubewarp update           # install the latest release
kubewarp update --check   # only show whether there is one
```

The archive is checked against the release's `checksums.txt` before the binary is replaced;
if anything fails, the old version stays. Clusters, settings and shell setup are kept.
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

If the binary is already gone or does not run, use the script (it does not ask):

```sh
curl -fsSL https://raw.githubusercontent.com/nfp007/kubewarp/main/scripts/uninstall.sh | bash
# also delete kubewarp's config, cache and state:
curl -fsSL .../uninstall.sh | bash -s -- --purge
```

Your kubeconfig files (`~/.kube/config.*`) are never touched.
