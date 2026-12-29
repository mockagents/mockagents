#!/usr/bin/env bash
# Install only the prepared package bytes; never publish or resolve mockagents from a registry.
set -euo pipefail
export npm_config_engine_strict=true
candidate=$(cd "$1" && pwd)
version="$2"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"
tar -xzf "$candidate/binaries/mockagents_${version}_linux_amd64.tar.gz" -C "$tmp/bin" mockagents
export MOCKAGENTS_BINARY="$tmp/bin/mockagents"
[[ "$("$MOCKAGENTS_BINARY" --version)" == "mockagents version $version" ]]
for source in "$candidate/python/"*.whl "$candidate/python/"*.tar.gz; do
  python -m venv "$tmp/venv"
  "$tmp/venv/bin/python" -m pip install --disable-pip-version-check "$source"
  "$tmp/venv/bin/python" -c 'import sys, mockagents; assert mockagents.__version__ == sys.argv[1]' "$version"
  [[ "$("$tmp/venv/bin/mockagents" --version)" == "mockagents version $version" ]]
  rm -rf "$tmp/venv"
done
mkdir "$tmp/npm"
cd "$tmp/npm"
printf '%s\n' '{"name":"mockagents-candidate-consumer","private":true,"type":"module"}' > package.json
npm install --strict-peer-deps --no-audit --no-fund \
  "$candidate/npm/mockagents-$version.tgz" \
  "$candidate/npm/mockagents-sdk-$version.tgz" \
  "$candidate/npm/mockagents-vitest-$version.tgz"
# Resolve the peer advertised by these exact package bytes. A separately pinned
# framework version can drift from the package's supported compatibility range.
vitest_peer=$(node -p 'require("./node_modules/@mockagents/vitest/package.json").peerDependencies.vitest')
npm install --strict-peer-deps --no-audit --no-fund "vitest@$vitest_peer"
node -e 'for(const p of ["mockagents","@mockagents/sdk","@mockagents/vitest"]) {
  const pkg = require("./node_modules/"+p+"/package.json");
  if(pkg.version !== process.argv[1]) process.exit(1);
}' "$version"
[[ "$(./node_modules/.bin/mockagents --version)" == "mockagents version $version" ]]
node --input-type=module -e "await import('@mockagents/sdk'); await import('@mockagents/vitest/jest')"
cat > packed.test.mjs <<'EOF'
import { expect, test } from "vitest";
import * as helper from "@mockagents/vitest";
test("packed Vitest entry imports", () => expect(helper.setupMockAgents).toBeTypeOf("function"));
EOF
./node_modules/.bin/vitest run packed.test.mjs
echo "Exact wheel, sdist, npm launcher, SDK and Vitest packages verified"
