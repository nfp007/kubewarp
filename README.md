<p align="center">
  <img src="docs/images/banner.png" alt="kubewarp: switch between Kubernetes and OpenShift clusters from one menu, with login status at a glance" width="800">
</p>

# kubewarp

Switch between kube configs from one menu, keep their login status fresh, and let AI
assistants work on OpenShift clusters without stalling on expired tokens.

![kubewarp menu with six example clusters in different states](docs/images/menu.svg)

> Status: early development; see the [latest release](https://github.com/nfp007/kubewarp/releases/latest).
> Switching, status checks, browser logins and the prompt segment work. See
> [docs/features.md](docs/features.md).

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/nfp007/kubewarp/main/scripts/install.sh | bash
kubewarp setup                        # asks per detected shell (fish, zsh, bash), offers the import
```

Open a new shell; `kw` is ready. Setup also offers the selected cluster in your prompt, in
its colour ([Prompt](docs/install.md#prompt)).

## Use

| Command | Does |
|---|---|
| `kw` | menu: Enter switches, `1`–`9` jump, `/` search, `r` re-login expired, `n` no cluster, `e` manage, Esc quits |
| `kw manage` | add, rename, recolour, reorder, delete clusters; test / login; edit the kubeconfig |
| `kw new [name]` | create a cluster (OpenShift: browser login writes the kubeconfig), or add a `~/.kube/config.<name>` that is not in the list yet |
| `kw <name>` | switch directly; opens the browser login if the OpenShift session expired |
| `kw login [--nodes]` | check the selected cluster, log in if needed |
| `kw check` | check all clusters now |
| `kw none` | select no cluster |
| `kw list` | clusters with status |
| `kw import` | add new kubeconfig files |
| `kw doctor` | check the setup; shows how to install missing `oc` / `kubectl` |

A cluster whose server certificate is not trusted (for example one still being set up)
shows `untrusted`; Enter on it lets you trust its certificates or allow insecure
connections for that cluster only ([details](docs/features.md)).

Linux and macOS, amd64 and arm64. Needs `oc` (OpenShift) and/or `kubectl` (Kubernetes);
`kubewarp doctor` checks them. Details: [docs/install.md](docs/install.md).

## Documentation

| Page | Content |
|---|---|
| [Features](docs/features.md) | What kubewarp does, planned and done |
| [Install](docs/install.md) | Install, setup, update, uninstall |
| [ADR 0001 — Architecture](docs/adr/0001-architecture.md) | Overall design |
| [ADR 0002 — MCP integration](docs/adr/0002-mcp-integration.md) | How kubewarp works with OpenShift MCP servers |
| [ADR 0003 — Single binary](docs/adr/0003-single-binary.md) | One binary, shared core, no daemon |

## Development

Tool versions are pinned in `mise.toml`.

```sh
mise install        # toolchain
mise run build      # bin/kubewarp
mise run test
mise run lint
mise run snapshot   # local release build into dist/
mise run screenshot # docs/images/menu.svg from made-up clusters
```

Release: tag and push, CI builds and publishes the archives.

```sh
git tag -a v0.2.0 -m v0.2.0 && git push origin v0.2.0
```

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/)
(`feat:`, `fix:`, …); the release changelog is generated from them.

## License

[Apache-2.0](LICENSE)
