#!/usr/bin/env bash
# This script runs in an isolated, read-only CI checkout. Published refs are
# never modified; only the disposable checkout's local tag can be replaced.
set -euo pipefail
tag="$1"
version="$2"
: "${GITHUB_REF:?missing ref}" "${GITHUB_SHA:?missing commit}"
[[ "$tag" == "v$version" && "$(git rev-parse HEAD)" == "$GITHUB_SHA" ]] || {
  echo "candidate checkout or tag identity mismatch" >&2
  exit 1
}
if [[ "$GITHUB_REF" == refs/tags/* ]]; then
  # Real tagged runs must use the existing immutable tag, never re-point it.
  [[ "$GITHUB_REF" == "refs/tags/$tag" ]] || exit 1
else
  # The package version can still name an already-published RC. Only in the
  # disposable qualification checkout, move the local tag to the exact tested
  # commit so GoReleaser can stamp that version without changing the remote.
  git tag --force "$tag" "$GITHUB_SHA"
fi
[[ "$(git rev-list -n 1 "$tag")" == "$GITHUB_SHA" ]]
