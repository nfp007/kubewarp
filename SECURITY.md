# Security

**Report a vulnerability privately:** on GitHub, open the
[Security tab](https://github.com/nfp007/kubewarp/security/advisories/new) and choose
"Report a vulnerability". Please do not open a public issue for it.

Helpful: the kubewarp version (`kubewarp version`), your OS and shell, and the steps to
reproduce it. Never include real tokens, kubeconfigs or cluster names.

Fixes go into the latest release only; older versions are not updated. This is a personal
project, so there is no guaranteed response time.

## How releases are protected

- `checksums.txt` of every release after v0.4.0 is signed (`checksums.txt.sig`, ECDSA P-256).
  `kubewarp update` checks it with the key built into the installed program and refuses
  anything else.
- The install script checks the same signature. The script comes from the same repository as
  the release, so this protects against changed release files, not against someone who can
  change the repository itself.
- `go install` and mise do not check this signature; Go uses its own checksum database.
