# Contributing

## Build and test

Tool versions are pinned in `mise.toml` ([mise](https://mise.jdx.dev)).

```sh
mise install        # toolchain
mise run build      # bin/kubewarp
mise run test
mise run lint
mise run snapshot   # local release build into dist/
mise run screenshot # docs/images/menu.svg from made-up clusters
```

`lefthook install` once per clone adds the pre-commit checks.

## Design documents

| Page | Content |
|---|---|
| [ADR 0001 — Architecture](docs/adr/0001-architecture.md) | Overall design |
| [ADR 0002 — MCP integration](docs/adr/0002-mcp-integration.md) | How kubewarp is meant to work with OpenShift MCP servers |
| [ADR 0003 — Single binary](docs/adr/0003-single-binary.md) | One binary, shared core, no daemon |

## Commits

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/)
(`feat:`, `fix:`, …); the release changelog is generated from them.

## Versions and releases

Versions follow [Semantic Versioning](https://semver.org/), `vMAJOR.MINOR.PATCH`:

| Part | Raised for | Before 1.0 |
|---|---|---|
| MAJOR | changes that break existing setups or scripts | stays 0 |
| MINOR | new features (`feat:`) | also for breaking changes |
| PATCH | fixes only (`fix:`) | the same |

Tag and push; CI tests, builds and publishes the archives.

```sh
git tag -a vX.Y.Z -m vX.Y.Z && git push origin vX.Y.Z
```
