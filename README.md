<p align="center">
  <img src="docs/images/banner.png" alt="kubewarp: switch between Kubernetes and OpenShift clusters from one menu, with login status at a glance" width="800">
</p>

# kubewarp

Switch between Kubernetes and OpenShift clusters from one menu. Every cluster has its own
colour, you see at a glance where you are still logged in, and an expired OpenShift session
is renewed through the browser when you switch to it.

![kubewarp menu with six example clusters in different states](docs/images/menu.svg)

- **One menu for all clusters:** press a number or Enter and your terminal uses that cluster.
- **Login status up front:** no more finding out from a failed command that a token expired.
- **Each terminal on its own:** switching in one window does not change the others.
- **No accidents on a forgotten cluster:** a new terminal starts with no cluster selected,
  and `oc` / `kubectl` refuse to run until you pick one.
- **The cluster in your prompt,** in its colour, if you want it.

Works on Linux and macOS (amd64 and arm64) in fish, zsh and bash.

> Early development: things can still change between releases.

**Contents:** [Install](#install) · [First steps](#first-steps) · [The menu](#the-menu) ·
[Commands](#commands) · [Cluster status](#cluster-status) ·
[Managing clusters](#managing-clusters) · [Settings](#settings) ·
[Troubleshooting](#troubleshooting) · [Update and uninstall](#update-and-uninstall)

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/nfp007/kubewarp/main/scripts/install.sh | bash
```

This installs the latest release to `~/.local/bin` and offers to set up your shell. Setup
asks at most three things:

| Question | Asked when |
|---|---|
| Add `~/.local/bin` to your `PATH`? | it is missing there |
| Show the selected cluster in your prompt? | always (except with Powerlevel10k) |
| Import your kube configs? | your cluster list is empty and there are some to import |

**Files setup touches:** only these, all in your home directory and without `sudo`.

| File | Change |
|---|---|
| your shell's startup file: `~/.config/fish/conf.d/kubewarp.fish`, `~/.zshrc`, or `~/.bashrc` (`~/.bash_profile` on macOS) | fish: a new file; zsh and bash: one marked block, the rest of the file stays as it is |
| `~/.config/kubewarp/config.yaml` | your cluster list, only if you accept the import |
| `~/.local/state/kubewarp/none.kubeconfig` | an empty kubeconfig, used while no cluster is selected |

Your kubeconfigs are only read. To see the shell change first, run
`kubewarp setup --dry-run`. [All files kubewarp uses](docs/install.md#files).

Then load it with the `exec` command that setup prints, or open a new terminal.

You also need the official client for your clusters: `oc` for OpenShift, `kubectl` for
Kubernetes. `kubewarp doctor` tells you what is missing and how to install it.

Other ways to install, all options and prompt styles: [docs/install.md](docs/install.md).

## First steps

kubewarp keeps **one kubeconfig file per cluster**, named `~/.kube/config.<name>`. The part
after the dot is the name in the menu: `~/.kube/config.prod` becomes `prod`.

| You have | Do this |
|---|---|
| files named `~/.kube/config.<name>` | `kw import` (setup offers it too) |
| only `~/.kube/config` | `cp ~/.kube/config ~/.kube/config.dev`, then `kw import` |
| an OpenShift cluster, no file yet | `kw new`: enter the API URL and log in through the browser |

A file with several contexts counts as one cluster and uses its current context.

Then switch:

```sh
kw            # open the menu, pick a cluster
kw prod       # or go there directly
kubectl get nodes
kw none       # done: no cluster selected
```

## The menu

`kw` opens it. The bar at the top always shows the available keys.

| Key | Does |
|---|---|
| `1`–`9` | switch to that cluster |
| `↑` `↓`, Enter | choose and switch |
| `/` | search by name |
| `r` | log in again to all expired OpenShift clusters |
| `n` | select no cluster |
| `e` | manage clusters |
| Esc, `q` | leave without switching |

The menu opens at once with the last known status. Rows marked `⟳` are being checked and
update by themselves.

## Commands

| Command | Does |
|---|---|
| `kw` | open the menu |
| `kw <name>` | switch directly; logs in first if the OpenShift session expired |
| `kw none` | select no cluster |
| `kw login` | check the selected cluster and log in if needed (`--nodes` also lists its nodes) |
| `kw check [name]` | check all clusters, or one, now |
| `kw list` | list clusters with their last known status |
| `kw new [name]` | add a cluster |
| `kw manage` | rename, recolour, reorder, edit or delete clusters |
| `kw import` | add new `~/.kube/config.<name>` files |
| `kw doctor` | check your setup |
| `kw update` | update kubewarp |
| `kw uninstall` | remove kubewarp |

Tab completes cluster names and commands.

## Cluster status

| Status | Meaning | What to do |
|---|---|---|
| `valid` | logged in (OpenShift) | |
| `expired` | the OpenShift session ended | switch to it, or press `r` in the menu |
| `reachable` | the Kubernetes API answers | |
| `trusted` | works; you accepted its certificate | |
| `insecure` | works, but certificate checks are switched off | once its certificate is valid, press Enter on it to switch them on again |
| `untrusted` | its certificate is not trusted | press Enter on it to decide (see below) |
| `unreachable` | no answer | the highlighted row shows why: no network, DNS, cluster down |
| `broken` | the kubeconfig cannot be read | `kw manage`, then `e` to edit it |

For Kubernetes clusters kubewarp only checks that the API answers. It cannot tell whether
your login there is still valid.

**Untrusted certificates.** A new cluster that is still being set up often has a certificate
your computer does not know. Enter on it shows the certificate and the choices that apply:
trust it, allow insecure connections for this one cluster, or change nothing (preselected).
Trust a certificate only if you know where it comes from.

## Managing clusters

Press `e` in the menu, or run `kw manage`:

| Key | Does |
|---|---|
| `n` | new cluster |
| `t` | test, and log in if needed |
| `l` | log in again to all expired clusters |
| `r` | rename (renames the kubeconfig file too) |
| `c` | colour |
| `y` | type: OpenShift or Kubernetes |
| `s` | API server URL |
| `e` | edit the kubeconfig in your editor |
| `k` / `j` | move the cluster up / down in the list |
| `d` | delete (removes the kubeconfig file too) |

Creating or renaming never overwrites an existing file.

## Settings

| To change | Run |
|---|---|
| prompt style | `kubewarp setup --prompt plain` (or `arrow`, `none`) |
| kube context on the right side of the prompt (fish, zsh) | `kubewarp setup --prompt-right` |
| command name, for example `k` instead of `kw` | `kubewarp setup --name k` |
| let `oc` / `kubectl` run with no cluster selected | `kubewarp setup --no-guard` |
| use kubewarp in another shell too | `kubewarp setup` in that shell |

Clusters, colours and your own key bindings are in `~/.config/kubewarp/config.yaml`; see the
[example](docs/features.md#configuration-and-setup).

## Troubleshooting

Start with `kubewarp doctor`: it checks the configuration, `oc`, `kubectl` and your shell.

| Problem | Solution |
|---|---|
| `kubewarp: command not found` | run `~/.local/bin/kubewarp setup`; it offers to fix your `PATH` |
| `kw: command not found` | open a new terminal; if it is still missing, run `kubewarp setup` in this shell |
| `oc` / `kubectl` refuse to run | no cluster is selected: pick one with `kw` |
| the arrow in the prompt is a box or `?` | your font has no arrow: `kubewarp setup --prompt plain`, or [install a font](docs/install.md#prompt) |
| a cluster is missing from the menu | its file must be named `~/.kube/config.<name>`; then run `kw import` |

Still stuck? [Open an issue](https://github.com/nfp007/kubewarp/issues) with the output of
`kubewarp doctor`. Remove names and paths you do not want to publish.

## Update and uninstall

| Command | Does |
|---|---|
| `kubewarp update` | update to the latest release (`--check` only looks) |
| `kubewarp uninstall` | show what will be removed, ask, then remove kubewarp and its shell setup |
| `kubewarp uninstall --purge` | also remove your cluster list, cache and state |

An update keeps your clusters and settings. Your kubeconfig files always stay where they
are. With v0.2.0, which has neither command, run the install command again to update.

## More

- [All features](docs/features.md), including planned ones such as support for AI assistants
  that work on OpenShift clusters
- [Install and setup in detail](docs/install.md)
- [Contributing](CONTRIBUTING.md): build, test, release, design documents

## License

[Apache-2.0](LICENSE)
