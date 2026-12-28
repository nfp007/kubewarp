#!/usr/bin/env bash
# Install kubewarp from a GitHub release.
#
# Run it with --help for the options. Works with the bash 3.2 and the openssl (LibreSSL)
# that ship with macOS.
set -euo pipefail

usage() {
  cat <<'EOF'
Install kubewarp from a GitHub release.

  curl -fsSL https://raw.githubusercontent.com/nfp007/kubewarp/main/scripts/install.sh | bash
  curl -fsSL .../install.sh | bash -s -- --version v0.4.0 --dir /usr/local/bin

Downloads the archive for this OS and CPU, checks its signature and checksum and installs
the binary; prints each check and action. In a terminal it then offers to set up your
shell (kubewarp setup).

Options:
  --version <tag>  release to install (default: latest)
  --dir <path>     target directory (default: ~/.local/bin)
  --no-setup       do not offer the shell setup

Environment:
  KUBEWARP_VERSION      same as --version
  KUBEWARP_INSTALL_DIR  same as --dir
  KUBEWARP_NO_SETUP     1 = same as --no-setup
  KUBEWARP_BASE_URL     where the release files are (default: GitHub): another https address,
                        or a local directory (your own build, needs no signature)
EOF
}

# The public half of the release key, written by scripts/release-key.sh.
public_key='-----BEGIN PUBLIC KEY-----
MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAED1N7xkpRZZbALrwTemGl9qklDLJg
4KPw4b/qS100MVSuM+u0Ro9GXooxFdzc66QfNlvguS98nlHddvFTIS3gQg==
-----END PUBLIC KEY-----'

REPO="nfp007/kubewarp"
version="${KUBEWARP_VERSION:-latest}"
dir="${KUBEWARP_INSTALL_DIR:-$HOME/.local/bin}"
base="${KUBEWARP_BASE_URL:-}"
no_setup="${KUBEWARP_NO_SETUP:-}"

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
    --no-setup)
      no_setup=1
      shift
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    *) die "unknown option: $1" ;;
  esac
done

check() { echo "  check   $*"; }
action() { echo "  action  $*"; }

echo "kubewarp install"
missing=""
for t in curl tar awk install; do
  command -v "$t" >/dev/null 2>&1 || missing="$missing $t"
done
[ -z "$missing" ] || die "these programs are needed and missing:$missing"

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

check "✓ your system is supported ($os/$arch)"

# fetch <url-or-path> <dest>. An https address is always downloaded: tested as a path, it
# could name a file someone put in the current directory.
fetch() {
  case "$1" in
    https://*) curl -fsSL --proto '=https' --proto-redir '=https' --retry 3 -o "$2" "$1" || die "download failed: $1" ;;
    *) cp "$1" "$2" || die "cannot read $1" ;;
  esac
}

# known_sums <tag>: the SHA-256 of checksums.txt of the releases made before signing.
known_sums() {
  case "$1" in
    v0.2.0) echo 0ab598eea43252b6c2b9427f468fa141073470038b0971fbf376d903a269f1ff ;;
    v0.3.0) echo 111039f2fb373e105a01d985e0d8cf4c004fea34a8feabdbdda472408cdf5789 ;;
    v0.4.0) echo ddde930a810f9d089ad83f4db1888c86e9da7833b76e7712622677262d39eaf1 ;;
  esac
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{ print $1 }'
  else
    shasum -a 256 "$1" | awk '{ print $1 }'
  fi
}

github=""
if [ -z "$base" ]; then
  github=1
  if [ "$version" = latest ]; then
    # The latest-release URL redirects to .../tag/<tag>; take the tag from the final URL.
    url=$(curl -fsSLI --proto '=https' --proto-redir '=https' -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest") ||
      die "cannot reach GitHub to find the latest release"
    version="${url##*/}"
    case "$version" in v*) ;; *) die "no release found (got: $url)" ;; esac
  fi
  base="https://github.com/$REPO/releases/download/$version"
fi
case "$base" in
  https://*) ;;
  *://*) die "KUBEWARP_BASE_URL must be an https address or a local directory" ;;
  *) [ -d "$base" ] || die "no such directory: $base" ;;
esac
check "✓ release to install: $version"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fetch "$base/checksums.txt" "$tmp/checksums.txt"
# Checked before anything in it is used.
known=""
[ -z "$github" ] || known=$(known_sums "$version")
if [ -n "$known" ]; then
  [ "$(sha256 "$tmp/checksums.txt")" = "$known" ] || die "checksums.txt of $version is not the published one"
  check "✓ checksums.txt is the published one ($version was made before releases were signed)"
elif [ -d "$base" ]; then
  check "- local directory: no signature needed"
else
  command -v openssl >/dev/null 2>&1 || die "openssl is needed to check the signature of the release; install it first"
  fetch "$base/checksums.txt.sig" "$tmp/checksums.txt.sig"
  printf '%s\n' "$public_key" >"$tmp/release.pub"
  openssl dgst -sha256 -verify "$tmp/release.pub" -signature "$tmp/checksums.txt.sig" "$tmp/checksums.txt" >/dev/null 2>&1 ||
    die "$base/checksums.txt is not signed with kubewarp's release key; nothing was installed"
  check "✓ the release is signed with kubewarp's release key"
fi
# Archive names carry the version without the leading v: kubewarp_1.2.3_linux_amd64.tar.gz
archive=$(awk -v s="_${os}_${arch}.tar.gz" 'substr($2, length($2) - length(s) + 1) == s && $2 ~ /^kubewarp_/ { print $2 }' "$tmp/checksums.txt" | head -1)
[ -n "$archive" ] || die "no kubewarp archive for $os/$arch in $base/checksums.txt"
if [ -n "$github" ] && [ "$archive" != "kubewarp_${version#v}_${os}_${arch}.tar.gz" ]; then
  die "release $version contains the files of another version: $archive"
fi

action "download $archive"
fetch "$base/$archive" "$tmp/$archive"

want=$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")
got=$(sha256 "$tmp/$archive")
[ "$got" = "$want" ] || die "checksum mismatch for $archive (want $want, got $got)"
check "✓ the download matches its checksum"

tar -xzf "$tmp/$archive" -C "$tmp" kubewarp
mkdir -p "$dir"
install -m 0755 "$tmp/kubewarp" "$dir/kubewarp"

action "✓ installed $("$dir/kubewarp" version) to $dir/kubewarp"
echo
echo "Next: shell setup"

# kubewarp may not be in PATH yet, so call it (and tell the user to call it) by its path.
# exec: setup looks at its parent process to see which shell you use, which must be your
# shell and not this script. stdin is the script itself under curl | bash, hence /dev/tty.
if [ -z "$no_setup" ] && [ -t 2 ] && { : </dev/tty; } 2>/dev/null &&
  "$dir/kubewarp" setup --first-run --help >/dev/null 2>&1; then
  rm -rf "$tmp"
  exec "$dir/kubewarp" setup --first-run </dev/tty
fi
echo "  run: $dir/kubewarp setup"
