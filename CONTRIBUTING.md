# Contributing

## Build and test

Tool versions are pinned in `mise.toml` ([mise](https://mise.jdx.dev)), their checksums in
`mise.lock`. After changing a version, run
`mise lock --platform linux-x64,linux-arm64,macos-x64,macos-arm64`.

```sh
mise install        # toolchain
mise run build      # bin/kubewarp
mise run test
mise run test-race  # with the race detector, as in CI (needs a C compiler)
mise run lint
mise run snapshot   # local release build into dist/
mise run release-test # the same, signed with a throwaway key, as in CI
mise run screenshot # docs/images/menu.svg from made-up clusters
```

`lefthook install` once per clone adds the pre-commit checks.

## Design documents

| Page | Content |
|---|---|
| [ADR 0001 — Architecture](docs/adr/0001-architecture.md) | Overall design |
| [ADR 0002 — MCP integration](docs/adr/0002-mcp-integration.md) | How kubewarp is meant to work with OpenShift MCP servers |
| [ADR 0003 — Single binary](docs/adr/0003-single-binary.md) | One binary, shared core, no daemon |
| [ADR 0004 — Login programs](docs/adr/0004-login-programs.md) | Logins of other clusters, and which programs are run |

## Commits

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/)
(`feat:`, `fix:`, …). The release notes start as a list of them and are then edited by hand.

## Versions and releases

Versions follow [Semantic Versioning](https://semver.org/), `vMAJOR.MINOR.PATCH`:

| Part | Raised for | Before 1.0 |
|---|---|---|
| MAJOR | changes that break existing setups or scripts | stays 0 |
| MINOR | new features (`feat:`) | also for breaking changes |
| PATCH | fixes only (`fix:`) | the same |

Tag a commit whose `ci` run passed, and push the tag. The `release` workflow runs the tests and
waits until the maintainer approves the `release` environment; then a second job builds and
publishes the archives. Only that job can write to the repository. GitHub refuses to move or
delete a `v*` tag, and to delete `main` or rewrite its history. Actions are pinned by
commit: update the hash and the version comment together.

```sh
git tag -a vX.Y.Z -m "kubewarp vX.Y.Z" && git push origin vX.Y.Z
```

### The release key

Releases are signed, and installed programs accept only that key. `scripts/release-key.sh`
creates it once and writes the public half into the repository; the private half is the secret
`KUBEWARP_SIGNING_KEY` of the GitHub environment `release`, which only `v*` tags may use. Keep
a copy of the key offline: if it is lost, users have to run the install script again to get
the next release. The release workflow stops before publishing if the key does not match.
