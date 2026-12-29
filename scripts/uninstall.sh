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

# remove_block <file>: take out the marked block. The file is written in place, so its mode
# and a symlink to it stay.
remove_block() {
  local tmp
  [ -f "$1" ] || return 0
  grep -qF -e "$begin" -e "$end" "$1" || return 0
  # Only a complete block: with one marker missing, the end of it is not known.
  if ! awk -v b="$begin" -v e="$end" '
    $0 == b { nb++ }
    $0 == e { ne++; if (nb != 1) bad = 1 }
    END { exit !(nb == 1 && ne == 1 && !bad) }' "$1"; then
    echo "  note: the kubewarp block in $1 is not complete; remove it by hand" >&2
    return 0
  fi
  tmp=$(mktemp)
  awk -v b="$begin" -v e="$end" '$0 == b { skip = 1 } !skip { print } $0 == e { skip = 0 }' "$1" >"$tmp"
  if cat "$tmp" >"$1"; then
    rm -f "$tmp"
    echo "✓ removed the kubewarp block from $1"
  else
    echo "  note: could not write $1; its new content is in $tmp" >&2
  fi
}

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

fish="${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d/kubewarp.fish"
if [ -f "$fish" ]; then
  rm -f "$fish"
  echo "✓ removed $fish"
fi
for f in "${ZDOTDIR:-$HOME}/.zshrc" "$HOME/.bashrc" "$HOME/.bash_profile" "$HOME/.bash_login" "$HOME/.profile"; do
  remove_block "$f"
done

if [ "$purge" = 1 ]; then
  rm -rf "${XDG_CONFIG_HOME:-$HOME/.config}/kubewarp" "${XDG_CACHE_HOME:-$HOME/.cache}/kubewarp" \
    "${XDG_STATE_HOME:-$HOME/.local/state}/kubewarp"
  echo "✓ removed config, cache and state"
fi
