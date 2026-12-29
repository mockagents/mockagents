#!/usr/bin/env bash
set -euo pipefail
mode=${1:-all}
case "$mode" in
  all|jest|vitest) ;;
  *) echo "usage: $0 [all|jest|vitest]" >&2; exit 2 ;;
esac
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d "$root/.tmp-packed-consumer.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
export npm_config_engine_strict=true

pack() { (cd "$tmp" && npm pack --silent "$root/$1"); }
sdk=$(pack sdk/typescript | tail -1)
helper=$(pack sdk/vitest | tail -1)
cd "$tmp"
printf '%s\n' '{"name":"mockagents-packed-consumer","private":true,"type":"module"}' > package.json
npm install --strict-peer-deps --no-audit --no-fund "./$sdk" "./$helper" >/dev/null
npm audit --audit-level=low

# The optional peer must stay absent for Jest consumers, including Node 18.
# Drive the exported hooks without a framework install or a real subprocess.
node --input-type=module <<'EOF'
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { resolve } from "node:path";
import { MockAgentServer } from "@mockagents/sdk";
import { setupMockAgents, providerEnv } from "@mockagents/vitest/jest";
const require = createRequire(resolve("package.json"));
assert.throws(() => require.resolve("vitest"), { code: "MODULE_NOT_FOUND" });
const hooks = {};
globalThis.beforeAll = (fn) => { hooks.before = fn; };
globalThis.afterAll = (fn) => { hooks.after = fn; };
let starts = 0;
let stops = 0;
MockAgentServer.prototype.start = async () => { starts++; };
MockAgentServer.prototype.stop = async () => { stops++; };
const keys = Object.keys(providerEnv("http://127.0.0.1:4321"));
const previous = Object.fromEntries(keys.map((key) => [key, process.env[key]]));
const mock = setupMockAgents({ binaryPath: "unused", port: 4321 });
assert.throws(() => mock.client, /not running yet/);
await hooks.before();
assert.equal(starts, 1);
assert.equal(mock.client.baseUrl, "http://127.0.0.1:4321");
assert.equal(process.env.OPENAI_BASE_URL, "http://127.0.0.1:4321/v1");
await hooks.after();
assert.equal(stops, 1);
assert.throws(() => mock.client, /not running yet/);
for (const key of keys) assert.equal(process.env[key], previous[key]);
console.log("packed Jest entry lifecycle passed without Vitest on " + process.version);
EOF
if [[ "$mode" == jest ]]; then exit 0; fi

# Audit and execute the declared minimum, not a separately maintained version.
# Fail closed if the peer range stops being one simple bounded-major range or
# minimum range: that change needs an explicit compatibility-matrix decision.
vitest_minimum=$(node --input-type=module <<'EOF'
import { readFileSync } from "node:fs";
const pkg = JSON.parse(readFileSync("node_modules/@mockagents/vitest/package.json", "utf8"));
const range = pkg.peerDependencies.vitest;
const match = /^(?:\^|>=)(\d+\.\d+\.\d+)$/.exec(range);
if (!match) throw new Error("Unsupported Vitest peer range: " + range);
console.log(match[1]);
EOF
)
npm install --strict-peer-deps --no-audit --no-fund "vitest@$vitest_minimum" typescript@7.1.2 @types/node@22.12.0 >/dev/null
npm audit --audit-level=low
cat > packed.test.mjs <<'EOF'
import { afterAll, expect, vi } from "vitest";
import { MockAgentServer, mockagentsFixture, setupMockAgents } from "@mockagents/vitest";
const previous = process.env.OPENAI_BASE_URL;
let starts = 0;
let stops = 0;
vi.spyOn(MockAgentServer.prototype, "start").mockImplementation(async () => { starts++; });
vi.spyOn(MockAgentServer.prototype, "stop").mockImplementation(async () => { stops++; });
// Vitest's default stack order runs this after the helper's later hook.
afterAll(() => {
  expect(starts).toBe(1);
  expect(stops).toBe(1);
  expect(process.env.OPENAI_BASE_URL).toBe(previous);
  expect(() => mock.client).toThrow(/not running yet/);
});
const mock = setupMockAgents({ binaryPath: "unused", port: 4321 });
const test = mockagentsFixture(mock);
test("packed setup registers Vitest lifecycle hooks", () => {
  expect(mock.url).toBe("http://127.0.0.1:4321");
  expect(process.env.OPENAI_BASE_URL).toBe(mock.url + "/v1");
});
test("packed fixtures forward the active server and client", ({ mockagents, mockagentsClient }) => {
  expect(mockagents).toBe(mock.server);
  expect(mockagentsClient).toBe(mock.client);
});
EOF
npx --no-install vitest run packed.test.mjs
cat > packed-types.ts <<'EOF'
import { mockagentsFixture, setupMockAgents } from "@mockagents/vitest";
import type { MockAgentClient, MockAgentServer } from "@mockagents/sdk";
const test = mockagentsFixture(setupMockAgents({ binaryPath: "unused" }));
test("packed fixture types", ({ mockagents, mockagentsClient }) => {
  const server: MockAgentServer = mockagents;
  const client: MockAgentClient = mockagentsClient;
  void server; void client;
  // @ts-expect-error the public fixtures must not degrade to any
  mockagentsClient.nonexistentMethod();
});
EOF
npx --no-install tsc --noEmit --strict --skipLibCheck --module NodeNext --moduleResolution NodeNext --target ES2022 packed-types.ts
echo "packed Vitest minimum $vitest_minimum lifecycle, fixtures and declarations passed on $(node --version)"
