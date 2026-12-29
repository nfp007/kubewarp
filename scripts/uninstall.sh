#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Remove kubewarp. Works with the bash 3.2 that ships with macOS.
set -euo pipefail

usage() {
  cat <<'EOF'
Remove kubewarp and its shell setup.

  uninstall.sh            remove the shell setup and the binary
  uninstall.sh --purge    also delete config, cache and state (~/.config, ~/.cache and
                          ~/.local/state, each /kubewarp), with the kubeconfigs that
                          kubewarp sync archived, logins included

Also works when the binary is gone already. Kube config files (~/.kube/config.*) are never
touched.

Environment:
  KUBEWARP_INSTALL_DIR  where the binary was installed (default: ~/.local/bin)
EOF
}

dir="${KUBEWARP_INSTALL_DIR:-$HOME/.local/bin}"
purge=0

while [ $# -gt 0 ]; do
  case "$1" in
    --purge)
      purge=1
      shift
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      echo "kubewarp uninstall: unknown option: $1" >&2
      exit 1
      ;;
  esac
done

begin='# >>> kubewarp >>>'
end='# <<< kubewarp <<<'

rc_files=("${ZDOTDIR:-$HOME}/.zshrc" "$HOME/.bashrc" "$HOME/.bash_profile" "$HOME/.bash_login" "$HOME/.profile")

# check_block <file>: say what is wrong if the markers are not one complete pair, each on a
# line of its own. Where the block ends is not known then, and what follows may be the user's.
check_block() {
  [ -f "$1" ] || return 0
  awk -v b="$begin" -v e="$end" -v file="$1" '
    function wrong(line, what) {
      printf "%s: line %d: %s\n", file, line, what
      failed = 1
      exit 1
    }
    { text = $0; gsub(/^[ \t\r]+|[ \t\r]+$/, "", text) }
    !index($0, b) && !index($0, e) { next }
    text != b && text != e { wrong(NR, "a marker of the kubewarp block is not on a line of its own") }
    text == b && start { wrong(NR, "the kubewarp block starts a second time") }
    text == b { start = NR; next }
    !start { wrong(NR, "the kubewarp block ends here, but its start (" b ") is missing") }
    stop { wrong(NR, "the kubewarp block ends a second time") }
    { stop = NR }
    END {
      if (!failed && start && !stop) wrong(start, "the kubewarp block starts here, but its end (" e ") is missing")
      exit failed
    }' "$1" >&2
}

# remove_block <file>: take out the marked block. The file is written in place, so its mode
# and a symlink to it stay.
remove_block() {
  local tmp
  [ -f "$1" ] || return 0
  grep -qF -e "$begin" "$1" || return 0
  tmp=$(mktemp)
  awk -v b="$begin" -v e="$end" 'index($0, b) { skip = 1 } !skip { print } index($0, e) { skip = 0 }' "$1" >"$tmp"
  if cat "$tmp" >"$1"; then
    rm -f "$tmp"
    echo "✓ removed the kubewarp block from $1"
  else
    echo "  note: could not write $1; its new content is in $tmp" >&2
  fi
}

# xdg <value> <default>: like kubewarp, ignore a directory that is not absolute.
xdg() {
  case "$1" in
    /*) printf '%s\n' "$1" ;;
    *) printf '%s\n' "$2" ;;
  esac
}
config=$(xdg "${XDG_CONFIG_HOME:-}" "$HOME/.config")
cache=$(xdg "${XDG_CACHE_HOME:-}" "$HOME/.cache")
state=$(xdg "${XDG_STATE_HOME:-}" "$HOME/.local/state")

# Before anything is removed.
broken=0
for f in "${rc_files[@]}"; do
  check_block "$f" || broken=1
done
if [ "$broken" = 1 ]; then
  echo "kubewarp uninstall: nothing was removed; correct or delete the kubewarp lines there, then try again" >&2
  exit 1
fi

bin="$dir/kubewarp"
if [ -x "$bin" ]; then
  # The binary knows what it set up; the steps below find what it leaves.
  if "$bin" setup --remove --yes >/dev/null 2>&1; then
    echo "✓ removed the shell setup"
  fi
  rm -f "$bin"
  echo "✓ removed $bin"
else
  echo "  kubewarp not found in $dir (set KUBEWARP_INSTALL_DIR if installed elsewhere)"
fi

fish="$config/fish/conf.d/kubewarp.fish"
if [ -f "$fish" ] || [ -L "$fish" ]; then
  rm -f "$fish"
  echo "✓ removed $fish"
fi
for f in "${rc_files[@]}"; do
  remove_block "$f"
done

if [ "$purge" = 1 ]; then
  rm -rf "$config/kubewarp" "$cache/kubewarp" "$state/kubewarp"
  echo "✓ removed config, cache and state"
fi
