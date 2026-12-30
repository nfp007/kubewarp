# Security

**Report a vulnerability privately:** on GitHub, open the
[Security tab](https://github.com/nfp007/kubewarp/security/advisories/new) and choose
"Report a vulnerability". Please do not open a public issue for it.

Helpful: the kubewarp version (`kubewarp version`), your OS and shell, and the steps to
reproduce it. Never include real tokens, kubeconfigs or cluster names.

Fixes go into the latest release only; older versions are not updated. This is a personal
project, so there is no guaranteed response time.

## Shared cluster lists

If you follow a [team list](README.md#share-clusters-with-your-team), whoever can write to it decides
which servers your clusters are and whether their certificates are checked. This is by design;
`kw sync notify` lets you look first.

A way around one of these is a vulnerability:

- A list never holds credentials and never names a command.
- After a list has added a cluster, or changed its server or login, no login program is called for it
  until you switch or log in to it. From then on it can get a token without another question.
- AKS tokens are only requested for AKS itself, not for other Azure services.

[ADR 0005](docs/adr/0005-team-sync.md) has the details.

## How releases are protected

- `checksums.txt` of every release is signed (`checksums.txt.sig`, ECDSA P-256).
  `kubewarp update` checks it with the key built into the installed program and refuses
  anything else. The one exception is a local directory that you name yourself in
  `KUBEWARP_BASE_URL`, for your own builds: it needs no signature.
- By default kubewarp only says that there is a new version. After `kubewarp update auto` it installs
  releases by itself, within a day and without asking, with the same checks and never from a local
  directory. You then trust the release key at any time, not only when you run an update. If the
  signature or the checksum is wrong, the installed program stays and kubewarp says so once.
  [ADR 0006](docs/adr/0006-automatic-updates.md) has the details.
- The install script checks the same signature, with the same exception. The script comes from the same repository as
  the release, so this protects against changed release files, not against someone who can
  change the repository itself.
- `go install` and mise do not check this signature; Go uses its own checksum database.
