#!/usr/bin/env bash
# Install reviewed scanner release bytes, not a mutable remote install script.
set -euo pipefail
tools="$(mkdir -p "$1" && cd "$1" && pwd)"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
install_scanner() {
  local name=$1 version=$2 digest=$3 archive
  archive="${name}_${version#v}_linux_amd64.tar.gz"
  curl --proto '=https' --tlsv1.2 --retry 3 -fsSL \
    "https://github.com/anchore/$name/releases/download/$version/$archive" -o "$tmp/$archive"
  printf '%s  %s\n' "$digest" "$tmp/$archive" | sha256sum -c -
  tar -xzf "$tmp/$archive" -C "$tools" "$name"
  test -x "$tools/$name"
}
install_scanner syft v1.58.0 8bf6b1b9f1cd0b9eaca595f8f4b45f5d2815850a5b0f78d31fac0023772d24e8
install_scanner grype v0.124.0 eac3d7bfde660dcf286c32da3e470e1dd957fe5fe31bf4b32967587b35fb28fe
