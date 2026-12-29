# ADR 0004: Login programs of other clusters

- Status: accepted
- Date: 2026-12-28

## Context

A kubeconfig can name a program (`users[].user.exec`) that `oc` and `kubectl` run to get a
login: `aws`, `gke-gcloud-auth-plugin`, `kubelogin`, `kubectl oidc-login`, `tsh` or any
script. Two things follow:

1. Some of them open a browser as soon as they are called. A status check of ten clusters
   must not open ten browser windows.
2. The kubeconfig may come from someone else. Running what it names is running their code.

## Decision

- **The type stays `openshift` or `kubernetes`.** How to log in is read from the kubeconfig
  each time (`check.MethodOf`) and shown behind the type. It is not stored, so it cannot
  disagree with the kubeconfig.
- **Checks use the client** (`oc whoami`, `kubectl get --raw /version`), so every login
  method works without code of its own.
- **Except where the client would run something it should not:** a program that logs in by
  itself (whatever the type), or one the user has not allowed. Then kubewarp asks the API server for `/version`
  over TLS itself, without credentials. That shows `reachable`, `untrusted` or
  `unreachable`, never whether the login is valid.
- **Unknown programs need a yes, once per cluster.** `program:` in `config.yaml` holds a
  hash of the command, its arguments and its environment; a change asks again. A known
  name counts as known only if it is the installed program, gets no settings that make it
  run something else, and has only the command and options listed in `profile.UsualLogin`.
  An option that is not listed leads to the question. An Azure token must be for AKS.
- **Unused clusters of a list** are checked without their login program until the user chooses them
  ([ADR 0005](0005-team-sync.md)).
- **Team lists** ([ADR 0005](0005-team-sync.md)) can only choose one of the known programs and fill in
  checked values. The result is recognised like a kubeconfig written by hand.
- **Logins** call the provider's own command with fixed arguments, without a shell.

## Consequences

- Clusters that use `tsh` or a script ask once on the first switch and cannot be used from
  scripts before that.
- `oc` and `kubectl` that the user runs directly are not covered.
- A known program used in the usual way sends its token to the server in the kubeconfig,
  whoever wrote it. kubewarp cannot tell whether that server is the right one.
- The cloud logins are tested with stand-ins only and are marked experimental.
