#!/usr/bin/env bash
# Fail before any publication if npm cannot be published to.
#
# Trusted publishing (OIDC) needs no secret, but npm only lets it be configured
# on a package that already exists. NPM_TOKEN is therefore required exactly
# while one of the packages has never been published.
set -euo pipefail
registry="${NPM_REGISTRY_URL:-https://registry.npmjs.org}"
missing=()
for name in @mockagents/sdk @mockagents/vitest mockagents; do
  code=$(curl -sS -o /dev/null -w '%{http_code}' --retry 3 --max-time 30 "$registry/${name/\//%2f}")
  case "$code" in
    200) ;;
    404) missing+=("$name") ;;
    *) echo "::error::cannot tell whether $name exists on npm (HTTP $code)"; exit 1 ;;
  esac
done
if [ "${#missing[@]}" -gt 0 ] && [ -z "${NPM_TOKEN:-}" ]; then
  echo "::error::NPM_TOKEN is required for the first publish of: ${missing[*]}"
  exit 1
fi
echo "npm authentication: ${#missing[@]} package(s) still need a first publish"
