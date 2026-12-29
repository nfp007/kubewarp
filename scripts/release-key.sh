#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# For the maintainer: create the key that signs releases and put its public half into the
# files that check it (internal/selfupdate/release.pub and scripts/install.sh).
#
#   scripts/release-key.sh [key file]    default: ~/.config/kubewarp-release/release.key
#
# An existing key is used, never replaced. Keep a copy of the key file in a safe place:
# without it, no installed kubewarp accepts another release. Never commit it.
set -euo pipefail

cd "$(dirname "$0")/.."
key="${1:-$HOME/.config/kubewarp-release/release.key}"
pub=internal/selfupdate/release.pub

if [ -e "$key" ]; then
  echo "using the existing key $key"
else
  (
    umask 077
    mkdir -p "$(dirname "$key")"
    openssl ecparam -name prime256v1 -genkey -noout -out "$key"
  )
  echo "created $key"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
openssl pkey -in "$key" -pubout -out "$tmp/pub"
# The key in install.sh is the text between public_key=' and the next quote.
awk -v pub="$tmp/pub" '
  /^public_key=/ {
    printf "public_key=\047"
    sep = ""
    while ((getline line < pub) > 0) { printf "%s%s", sep, line; sep = "\n" }
    print "\047"
    skip = ($0 !~ /\047$/)
    next
  }
  skip { if ($0 ~ /\047$/) skip = 0; next }
  { print }' scripts/install.sh >"$tmp/install.sh"
cat "$tmp/pub" >"$pub"
cat "$tmp/install.sh" >scripts/install.sh
echo "wrote the public key to $pub and scripts/install.sh"
echo
echo "Next, store the private key for the release workflow:"
echo "  gh secret set KUBEWARP_SIGNING_KEY --env release < $key"
