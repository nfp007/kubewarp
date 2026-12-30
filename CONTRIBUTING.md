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
mise run e2e        # kw sync against a real web server, see below
mise run lint
mise run snapshot   # local release build into dist/
mise run release-test # the same, signed with a throwaway key, as in CI
mise run screenshot # all docs/images/*.svg from made-up clusters
mise run licenses   # licence texts of the libraries, after every change in go.mod or of the Go version
```

`lefthook install` once per clone adds the pre-commit checks.

### End-to-end test

`mise run e2e` builds kubewarp and lets it follow a cluster list that nginx in a container serves
over https. It needs Linux, Docker and the image `nginx:1.25-alpine`, which it does not download
(`docker pull nginx:1.25-alpine`); without them it says so and is skipped. `mise run test` and CI
do not run it: the main cases are normal tests too.

| Part | What it does |
|---|---|
| scripted | changes the list on the server and compares every cluster after each sync; bad lists, answers and certificates; syncs at once; `kill -9` in the middle of a sync; autosync in commands and in the menu; login details; `kubewarp setup` that follows the list, and `kubewarp doctor` |
| random | changes the list, the user's side and the server at random, and compares with a simple model |

After every sync it checks that the user's own clusters are unchanged, no login is lost or at
another server, and the token in the address is shown nowhere.

| Variable | Meaning |
|---|---|
| `KUBEWARP_E2E_SEED` | repeat one random run; a failed run prints its seed |
| `KUBEWARP_E2E_SEEDS` | number of random runs (default 8), at the same time |
| `KUBEWARP_E2E_STEPS` | length of each (default 60) |

Everything it writes is in temporary folders, with test certificates made for the run. The
container has its own name (`kubewarp-e2e-…`), listens on 127.0.0.1 only and is removed at the
end, also after Ctrl-C; at the latest it ends by itself after 30 minutes.

## Licence

kubewarp is under GPL-3.0-or-later. By sending a change you agree that it is published under the same
licence, and confirm that you have the right to send it. New Go files and scripts start with
`SPDX-License-Identifier: GPL-3.0-or-later`.

A test fails when `THIRD_PARTY_LICENSES` and [docs/licenses.md](docs/licenses.md) do not match the
modules in use, so an update of a library needs `mise run licenses`, also in a pull request of
Dependabot. A licence it does not know is an error: check first that it fits the GPL.

## Design documents

| Page | Content |
|---|---|
| [ADR 0001 — Architecture](docs/adr/0001-architecture.md) | Overall design |
| [ADR 0002 — MCP integration](docs/adr/0002-mcp-integration.md) | How kubewarp is meant to work with OpenShift MCP servers |
| [ADR 0003 — Single binary](docs/adr/0003-single-binary.md) | One binary, shared core, no daemon |
| [ADR 0004 — Login programs](docs/adr/0004-login-programs.md) | Logins of other clusters, and which programs are run |
| [ADR 0005 — Team sync](docs/adr/0005-team-sync.md) | Following shared cluster lists, and the risk in it |
| [ADR 0006 — Automatic updates](docs/adr/0006-automatic-updates.md) | The daily look for a new version, and installing it |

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
publishes the archives. Add the version to `CHANGELOG.md` first. Only that job can write to the repository. GitHub refuses to move or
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
