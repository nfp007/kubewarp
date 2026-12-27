#!/usr/bin/env bash
# Remove kubewarp.
#
#   uninstall.sh            remove the binary; undo shell and MCP setup via `kubewarp setup --remove`
#   uninstall.sh --purge    also delete config, cache and state (~/.config, ~/.cache and
#                           ~/.local/state, each /kubewarp)
#
# Kube config files (~/.kube/config.*) are never touched.
#
# Environment:
#   KUBEWARP_INSTALL_DIR  where the binary was installed (default: ~/.local/bin)
set -euo pipefail

dir="${KUBEWARP_INSTALL_DIR:-$HOME/.local/bin}"
purge=0

while [ $# -gt 0 ]; do
  case "$1" in
    --purge)
      purge=1
      shift
      ;;
    -h | --help)
      sed -n '2,11p' "$0" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      echo "kubewarp uninstall: unknown option: $1" >&2
      exit 1
      ;;
  esac
done

bin="$dir/kubewarp"
if [ -x "$bin" ]; then
  # Shell integration and MCP entries are owned by the binary, so it removes them itself.
  if "$bin" setup --remove --yes 2>/dev/null; then
    echo "✓ removed shell integration and MCP entries"
  else
    echo "  note: this kubewarp version cannot undo its setup; remove the 'kubewarp init' line" \
      "from your shell config and the kubewarp MCP entries by hand"
  fi
  rm -f "$bin"
  echo "✓ removed $bin"
else
  echo "  kubewarp not found in $dir (set KUBEWARP_INSTALL_DIR if installed elsewhere)"
fi

if [ "$purge" = 1 ]; then
  rm -rf "${XDG_CONFIG_HOME:-$HOME/.config}/kubewarp" "${XDG_CACHE_HOME:-$HOME/.cache}/kubewarp" \
    "${XDG_STATE_HOME:-$HOME/.local/state}/kubewarp"
  echo "✓ removed config, cache and state"
fi
