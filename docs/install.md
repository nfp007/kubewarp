# Install

kubewarp runs on Linux and macOS, amd64 and arm64. It needs `oc` for OpenShift clusters
and `kubectl` for Kubernetes clusters in `PATH`; `kubewarp doctor` checks them and prints
install commands for your platform.

## Install script

```sh
curl -fsSL https://raw.githubusercontent.com/nfp007/kubewarp/main/scripts/install.sh | bash
```

The script downloads the release archive for your OS and CPU, checks it against the
release's `checksums.txt` and installs the binary to `~/.local/bin`.

| Option | Environment variable | Default |
|---|---|---|
| `--version <tag>` | `KUBEWARP_VERSION` | latest release |
| `--dir <path>` | `KUBEWARP_INSTALL_DIR` | `~/.local/bin` |
| — | `KUBEWARP_BASE_URL` | GitHub release downloads; a local directory (e.g. `dist/` from `mise run snapshot`) also works |

Pass options through the pipe with `bash -s --`:

```sh
curl -fsSL .../install.sh | bash -s -- --version v0.1.0 --dir /usr/local/bin
```

### Other ways

| Method | Command |
|---|---|
| mise | `mise use -g github:nfp007/kubewarp` |
| Go | `go install github.com/nfp007/kubewarp/cmd/kubewarp@latest` |
| Manual | download an archive from the [releases page](https://github.com/nfp007/kubewarp/releases), check it against `checksums.txt` |

## Shell integration

`kubewarp setup` asks for the name of the switch command (default `kw`), then finds
fish, zsh and bash (installed, or with a startup file) and asks for each one, your login
shell first. Running `kubewarp` with no arguments in a terminal does the same while no
shell is set up yet. A re-run keeps the installed name and guard setting unless
`--name` or `--no-guard` is given.

| Shell | File | What is written |
|---|---|---|
| fish | `~/.config/fish/conf.d/kubewarp.fish` | a file of its own |
| zsh | `${ZDOTDIR:-~}/.zshrc` | a block between `# >>> kubewarp >>>` markers |
| bash | `~/.bashrc` (`~/.bash_profile` on macOS) | the same block |

The block only runs `kubewarp init <shell>` when kubewarp is installed, so upgrades
need no new setup and a removed binary leaves the shell working. The rest of the rc file
is kept byte for byte; a symlinked rc file stays a symlink.

```sh
kubewarp setup                    # ask for the name and per shell; also offers kubewarp import
kubewarp setup --yes              # no questions (install scripts); without a terminal nothing changes otherwise
kubewarp setup --shell fish       # only fish
kubewarp setup --name k           # another function name than kw (no name question)
kubewarp setup --no-guard         # do not wrap oc and kubectl
kubewarp setup --prompt arrow     # prompt style plain, arrow or none (no prompt question)
kubewarp setup --prompt-right     # also the kube context in the right prompt (fish, zsh)
kubewarp setup --dry-run          # show the change
kubewarp setup --remove           # take it out again
kubewarp doctor                   # check config, tools and setup
```

`kubewarp init` loads:

| Part | Does |
|---|---|
| `kw` | the switch function |
| completion | `kw <TAB>`: clusters (with API server), `none`, subcommands; `kubewarp <TAB>` |
| guard | `oc` / `kubectl` refuse to run while no cluster is selected (help, completion, `version --client` and `--kubeconfig` stay allowed); `oc login` / `oc logout` drop the cached status |

### Prompt

`kubewarp setup` asks whether to show the selected cluster in your prompt:

| Style | Looks like | Needs |
|---|---|---|
| `plain` (default) | `⎈ prod` in the cluster's colour, before your prompt | any font |
| `arrow` | a block in the cluster's colour ending in a Powerline arrow | a Powerline or Nerd font |
| `none` | nothing | |

For fish and zsh it also asks whether to show the kube context on the right
(`⎈ <context> [prod]`). The choice is stored as flags of the `kubewarp init` line
(`--prompt arrow --prompt-right`); change it with `kubewarp setup --prompt <style>`.

Your prompt is not edited. When the shell starts, `kubewarp init` wraps whatever prompt
you have (fish: `fish_prompt` at the first prompt, so prompts from `config.fish` such as
starship are included; zsh: the last `precmd` hook on `PROMPT`; bash: `PROMPT_COMMAND` on
`PS1`). A prompt you change later is picked up, the exit status your prompt shows is kept,
and nothing is drawn (and kubewarp not run) while no cluster is selected. With `arrow`, fish
themes that have a `prompt_segment` function (oh-my-fish agnoster and similar) draw the
segment themselves, so the arrows join.

**Fonts.** For `arrow`, setup shows a sample and asks whether you see the arrow. If not,
it keeps `plain` and points to the official fonts; kubewarp installs no fonts, because the
font is a setting of your terminal app:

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

> Planned; not available yet.

```sh
kubewarp update
```

## Uninstall

```sh
curl -fsSL https://raw.githubusercontent.com/nfp007/kubewarp/main/scripts/uninstall.sh | bash
# also delete config and cache:
curl -fsSL .../uninstall.sh | bash -s -- --purge
```

Your kubeconfig files (`~/.kube/config.*`) are never touched.
