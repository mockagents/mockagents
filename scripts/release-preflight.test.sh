#!/usr/bin/env bash
set -uo pipefail
cd "$(dirname "$0")/.."
script=scripts/release-preflight.sh
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

pass=0 fail=0
run() {
  local name="$1" tag="$2" want="$3" needle="$4" classify="${5:-false}" out_file="$tmp/out"
  : > "$out_file"
  GITHUB_OUTPUT="$out_file" RELEASE_PREFLIGHT_CLASSIFY_ONLY="$classify" bash "$script" "$tag" >"$tmp/log" 2>&1
  local got=$?
  if [[ "$got" == "$want" ]] && grep -qF "$needle" "$tmp/log" "$out_file"; then
    echo "ok - $name"; pass=$((pass + 1))
  else
    echo "not ok - $name (exit=$got expected=$want)"; cat "$tmp/log"; cat "$out_file"
    fail=$((fail + 1))
  fi
}

# Without "classify only", the tag must equal the package versions in this
# checkout, so read them: a fixed tag would fail the gate for every new release.
current=$(node -p "require('./sdk/npx/package.json').version")
run current "v$current" 0 "version=$current"
run mismatch v0.0.1 1 '!= 0.0.1'
run stable v0.5.0 0 stable=true true
run prerelease v0.5.0-rc.1 0 npm-channel=next true
run malformed v0.5 1 malformed
run leading-zero v00.5.0 1 malformed
run prerelease-leading-zero v0.5.0-rc.01 1 malformed true
run arbitrary-prefix release-0.5.0 1 malformed

# Mutate a disposable lockfile copy; never change the checkout under test.
mkdir -p "$tmp/checkout"
for package in sdk/npx sdk/typescript sdk/vitest; do
  mkdir -p "$tmp/checkout/$package"
  cp "$package/package.json" "$package/package-lock.json" "$tmp/checkout/$package/"
done
mkdir -p "$tmp/checkout/sdk/python/mockagents"
cp sdk/python/pyproject.toml "$tmp/checkout/sdk/python/"
cp sdk/python/mockagents/__init__.py "$tmp/checkout/sdk/python/mockagents/"
node -e 'let fs=require("node:fs"), p=process.argv[1], x=JSON.parse(fs.readFileSync(p)); x.packages[""].version="0.0.1"; fs.writeFileSync(p,JSON.stringify(x));' "$tmp/checkout/sdk/npx/package-lock.json"
script_path="$PWD/$script"
if (cd "$tmp/checkout" && bash "$script_path" "v$current") >"$tmp/log" 2>&1 || ! grep -q 'stale lockfile identity' "$tmp/log"; then
  echo "not ok - stale lockfile"; cat "$tmp/log"; fail=$((fail + 1))
else
  echo "ok - stale lockfile"; pass=$((pass + 1))
fi

echo "$pass passed, $fail failed"
[[ "$fail" == 0 ]]
