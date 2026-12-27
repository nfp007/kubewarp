#!/usr/bin/env bash
# Install kubewarp from a GitHub release.
#
#   curl -fsSL https://raw.githubusercontent.com/nfp007/kubewarp/main/scripts/install.sh | bash
#   curl -fsSL .../install.sh | bash -s -- --version v0.2.0 --dir /usr/local/bin
#
# Downloads the archive for this OS and CPU, verifies it against checksums.txt and
# installs the binary. Works with the bash 3.2 that ships with macOS.
#
# Environment:
#   KUBEWARP_VERSION      release tag to install (default: latest)
#   KUBEWARP_INSTALL_DIR  target directory (default: ~/.local/bin)
#   KUBEWARP_BASE_URL     where release files live (default: GitHub release download URL);
#                         a local directory works too, e.g. a goreleaser dist/ for testing
set -euo pipefail

REPO="nfp007/kubewarp"
version="${KUBEWARP_VERSION:-latest}"
dir="${KUBEWARP_INSTALL_DIR:-$HOME/.local/bin}"
base="${KUBEWARP_BASE_URL:-}"

die() {
  echo "kubewarp install: $*" >&2
  exit 1
}

while [ $# -gt 0 ]; do
  case "$1" in
    --version)
      version="${2:?--version needs a tag}"
      shift 2
      ;;
    --dir)
      dir="${2:?--dir needs a path}"
      shift 2
      ;;
    -h | --help)
      sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *) die "unknown option: $1" ;;
  esac
done

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) die "unsupported OS: $(uname -s) (Linux and macOS only)" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) die "unsupported CPU: $(uname -m) (amd64 and arm64 only)" ;;
esac

# fetch <url-or-path> <dest>
fetch() {
  if [ -e "$1" ]; then
    cp "$1" "$2"
  else
    curl -fsSL --retry 3 -o "$2" "$1" || die "download failed: $1"
  fi
}

if [ -z "$base" ]; then
  if [ "$version" = latest ]; then
    # The latest-release URL redirects to .../tag/<tag>; take the tag from the final URL.
    url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest") ||
      die "cannot reach GitHub to find the latest release"
    version="${url##*/}"
    case "$version" in v*) ;; *) die "no release found (got: $url)" ;; esac
  fi
  base="https://github.com/$REPO/releases/download/$version"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fetch "$base/checksums.txt" "$tmp/checksums.txt"
# Archive names carry the version without the leading v: kubewarp_1.2.3_linux_amd64.tar.gz
archive=$(awk -v s="_${os}_${arch}.tar.gz" 'substr($2, length($2) - length(s) + 1) == s && $2 ~ /^kubewarp_/ { print $2 }' "$tmp/checksums.txt" | head -1)
[ -n "$archive" ] || die "no kubewarp archive for $os/$arch in $base/checksums.txt"

fetch "$base/$archive" "$tmp/$archive"

want=$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")
if command -v sha256sum >/dev/null 2>&1; then
  got=$(sha256sum "$tmp/$archive" | awk '{ print $1 }')
else
  got=$(shasum -a 256 "$tmp/$archive" | awk '{ print $1 }')
fi
[ "$got" = "$want" ] || die "checksum mismatch for $archive (want $want, got $got)"

tar -xzf "$tmp/$archive" -C "$tmp" kubewarp
mkdir -p "$dir"
install -m 0755 "$tmp/kubewarp" "$dir/kubewarp"

echo "✓ installed $("$dir/kubewarp" version) to $dir/kubewarp"
case ":$PATH:" in
  *":$dir:"*) ;;
  *) echo "  note: $dir is not in PATH; add it to your shell profile" ;;
esac
echo "  next: kubewarp setup"
