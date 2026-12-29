#!/usr/bin/env bash
set -euo pipefail
script="$(cd "$(dirname "$0")" && pwd)/prepare-candidate-tag.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git init -q "$tmp/origin"
git -C "$tmp/origin" -c user.name=test -c user.email=test@example.invalid commit -q --allow-empty -m initial
old=$(git -C "$tmp/origin" rev-parse HEAD)
git -C "$tmp/origin" tag v1.2.3-rc.1
git -C "$tmp/origin" -c user.name=test -c user.email=test@example.invalid commit -q --allow-empty -m candidate
new=$(git -C "$tmp/origin" rev-parse HEAD)
git clone -q "$tmp/origin" "$tmp/checkout"
(
  cd "$tmp/checkout"
  GITHUB_REF=refs/pull/1/merge GITHUB_SHA="$new" bash "$script" v1.2.3-rc.1 1.2.3-rc.1
  [[ "$(git rev-list -n1 v1.2.3-rc.1)" == "$new" ]]
  [[ "$(git -C "$tmp/origin" rev-list -n1 v1.2.3-rc.1)" == "$old" ]]
  git tag -f v1.2.3-rc.1 "$old"
  if GITHUB_REF=refs/tags/v1.2.3-rc.1 GITHUB_SHA="$new" bash "$script" v1.2.3-rc.1 1.2.3-rc.1; then
    echo "mismatched real release tag accepted" >&2; exit 1
  fi
  [[ "$(git rev-list -n1 v1.2.3-rc.1)" == "$old" ]]
  if GITHUB_REF=refs/pull/1/merge GITHUB_SHA="$old" bash "$script" v1.2.3-rc.1 1.2.3-rc.1; then
    echo "wrong checkout accepted" >&2; exit 1
  fi
  git checkout -q "$old"
  GITHUB_REF=refs/tags/v1.2.3-rc.1 GITHUB_SHA="$old" bash "$script" v1.2.3-rc.1 1.2.3-rc.1
)
echo "candidate tag isolation and immutable real tag checks passed"
