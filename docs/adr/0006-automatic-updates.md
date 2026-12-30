# ADR 0006: Looking for new versions, and automatic updates

- Status: accepted
- Date: 2026-12-30

## Context

`kubewarp update` installs a signed release, but only people who think of it run it. Fixes, also
security fixes, go into the latest release only. kubewarp should say when there is a new version,
and install it for those who want that, without slowing down a command and without a daemon
([ADR 0003](0003-single-binary.md)).

## Decision

1. **One setting**, `update.mode` in `config.yaml`: `notify` (default) says so, `auto` installs,
   `off` sends no request. `kubewarp update notify|auto|off` and the setup set it.
2. **At most one look in 24 hours**, for all terminals together. The menu, `kw list` and a switch
   start it. The time is written under a lock before the request, so a failed look counts too.
3. **In the background.** The look is a kubewarp process of its own, in its own session and without
   the terminal, that ends after the look or the update, at the latest after 5 minutes. The commands
   only read what the last look left in `~/.local/state/kubewarp/update/`. So a short command does
   not end the look, and the notice comes with a later command.
4. **Only for people.** Nothing is looked for unless input and error output are a terminal, in CI,
   and by builds that are not a release.
5. **`auto` is `kubewarp update`**: the same code checks the signature, the checksum and the
   version. On top, it never installs a pre-release, and never from a local directory
   (`KUBEWARP_BASE_URL`), which needs no signature. It replaces only a regular file of the user that
   the user can write, not a symlink or the file of a package manager; else there is the notice.
6. **Nothing is sent** but the requests for the release files, with Go's standard `User-Agent`.

## Alternatives considered

| Alternative | Why not |
|---|---|
| Look inside the command and wait briefly | A switch takes less time than the request; with a slow network the look would never end |
| A timer of the system (systemd, launchd) | One more thing to install and remove, different on each system |
| `auto` as default | A program that has access to clusters should not change itself unless its user said so |
| Mark security releases | A release has no signed field that says so, and free text is no reliable source |

## Consequences

- With `auto`, who holds the release key can run code on the computers of these users within a day.
  With `notify` a user has to act first.
- GitHub sees the IP address of the computer once a day.
- A failed automatic update leaves the old program, is said once and tried again a day later.
- An update that is cut off, for example by a shutdown, is tried again a day later.
