# @mockagents/vitest

Auto-spawn [MockAgents](https://github.com/mockagents/mockagents) in your
**Vitest** (or **Jest**) suite and redirect the OpenAI / Anthropic / Gemini SDKs
at it — so your existing application code runs against a deterministic mock,
with no token spend and no code changes.

```bash
npm install -D @mockagents/sdk @mockagents/vitest vitest openai
```

The quick start below uses the `openai` package; leave it out if you don't need it.

The first version on npm is 0.6.0-rc.3. To use builds from a checkout instead, keep the
checkout outside your project. Build the SDK first because the helper depends on it.

```bash
git clone https://github.com/mockagents/mockagents.git
(cd mockagents/sdk/typescript && npm ci && npm run build && npm pack)
(cd mockagents/sdk/vitest && npm ci && npm run build && npm pack)

# in your project
npm install -D /path/to/mockagents/sdk/typescript/mockagents-sdk-*.tgz \
  /path/to/mockagents/sdk/vitest/mockagents-vitest-*.tgz 'vitest@^5.1.2' openai
```

On Windows, if `npm ci` fails to link the local SDK, follow the
[installation fallback](https://mockagents.github.io/mockagents/sdk/typescript-sdk/#install)
to install a local copy.

### Runtime compatibility

These requirements apply to the current checkout and its next package build;
already published packages keep their original requirements.

| Entry point | Supported runtime |
| --- | --- |
| `@mockagents/vitest` | Vitest **5.1.2 or later in major 5**, with Node **22 (from 22.12), 24, or 26 and newer**. |
| `@mockagents/vitest/jest` | Node **18+**, plus the requirements of your Jest version; Vitest is optional and is not installed or imported for this entry point. |

The precise Vitest Node range is `^22.12.0 || ^24.0.0 || >=26.0.0`.
The package-level Node 18 floor preserves the independent Jest entry point;
it does not make Vitest 5 work on Node 18 or 20. The helper remains ESM-only.

**Upgrading from Vitest 1–4:** upgrade Node first, then install
`vitest@^5.1.2` alongside the new helper. Do not bypass peer or engine checks.
Review the [Vitest migration guide](https://vitest.dev/guide/migration/), especially
the new default that clears mock call history before every test. Yarn users
must also install a compatible `vite` peer explicitly (Vitest 5 accepts Vite
6.4+, 7, or 8). The helper's setup and fixture APIs are unchanged. The minimum
Vitest peer is audited and tested from the packed package, including lifecycle,
fixture injection and TypeScript declarations.

The `mockagents` Go binary must be installed in a
standard system or Homebrew root, or pointed to by `binaryPath`,
`MOCKAGENTS_BINARY`, or `MOCKAGENTS_BIN`. `PATH`, repository-local builds, and
custom install roots are never selected implicitly. Download it from
[GitHub Releases](https://github.com/mockagents/mockagents/releases), install it with
`go install github.com/mockagents/mockagents/cmd/mockagents@latest` or build it from the
repo with `make build`, then set `binaryPath` or `MOCKAGENTS_BINARY`.

## Quick start with Vitest

Start in a project with a valid `agents/` directory, such as one created by
`mockagents init`. Save the example as `agent.test.ts` and run `npx vitest run agent.test.ts`.

```ts
import { setupMockAgents } from "@mockagents/vitest";
import { expect, test } from "vitest";

const mock = setupMockAgents({ agentsDir: "./agents" });

test("my agent calls the model", async () => {
  // OPENAI_BASE_URL now points at the mock — real SDK code "just works":
  const { OpenAI } = await import("openai");
  const client = new OpenAI();
  const res = await client.chat.completions.create({
    model: "gpt-4o",
    messages: [{ role: "user", content: "hello" }],
  });
  expect(res.choices[0].message.content).toBeTruthy();
});
```

`setupMockAgents()` registers a `beforeAll` that starts **one** server for the
file (on an auto-selected free port) and patches the provider env vars, and an
`afterAll` that restores the env and stops the server. Access the running server
through the returned handle: `mock.url`, `mock.server`, `mock.client`.

### What gets patched

| Env var | Set to |
| --- | --- |
| `OPENAI_BASE_URL` | `<mock-url>/v1` |
| `ANTHROPIC_BASE_URL` | `<mock-url>` |
| `GOOGLE_GEMINI_BASE_URL` | `<mock-url>` |
| `OPENAI_API_KEY` / `ANTHROPIC_API_KEY` / `GEMINI_API_KEY` / `GOOGLE_API_KEY` | `mock-key` (dummy) |

These variables do not redirect every client:

- **The Vercel AI SDK's Google provider** has no base-URL variable. Use
  ``createGoogleGenerativeAI({ baseURL: `${mock.url}/v1beta`, apiKey: "mock" })``.
- **The Vercel AI SDK's Anthropic provider** reads `ANTHROPIC_BASE_URL` but expects
  it to end in `/v1`. Use
  ``createAnthropic({ baseURL: `${mock.url}/v1`, apiKey: "mock" })``.
- **Clients created when a module loads** read the environment before `beforeAll`
  runs, and keep calling the real provider. This includes the AI SDK's ready-made
  `openai`, `anthropic` and `google` providers. Create the client inside the test.
- **The legacy `@google/generative-ai` package** has no base-URL variable.

## Using the built-in client

The handle exposes a [`MockAgentClient`](../typescript/README.md) bound to the
running server, so you can drive the mock directly without any provider SDK:

```ts
const mock = setupMockAgents({ agentsDir: "./agents" });

test("weather tool routes correctly", async () => {
  const res = await mock.client.chat([{ role: "user", content: "weather in NYC?" }], {
    model: "gpt-4o",
  });
  expect(res.statusCode).toBe(200);
});
```

## Assert the trajectory

The reason to mock rather than stub is that you can check the *shape* of what
the agent did — which tools, in which order, how many times — not just its final
text. `runScenario` drives a multi-turn conversation through `mock.client`. This
example passes with
[`examples/tool-routing-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/tool-routing-agent.yaml) as the
only file in `./agents`:

```ts
import { Scenario, expect as expectAgent, runScenario } from "@mockagents/sdk";
import { setupMockAgents } from "@mockagents/vitest";
import { test } from "vitest";

const mock = setupMockAgents({ agentsDir: "./agents" });

test("support flow", async () => {
  const result = await runScenario(mock.client, new Scenario({
    name: "support",
    steps: [
      { role: "user", content: "what's the weather in London?" },
      { role: "user", content: "and where is my order?" },
    ],
  }));
  expectAgent(result)
    .toHaveToolCallSequence(["get_weather", "search_orders"])
    .toHaveToolCallCount(2)
    .toHaveToolCall("get_weather", { city: "London" });
});
```

`toHaveToolCallSequence` reads the aggregate across **every turn** and compares
for **full equality** — an unexpected extra call fails it. Those are the same
semantics as the `tool_call_sequence` assertion in `kind: TestSuite` YAML and as
the Python SDK's `to_have_tool_call_sequence`, so a check means the same thing
wherever you write it.

Note the import split: trajectory assertions come from `@mockagents/sdk`
(aliased above to keep Vitest's own `expect` usable in the same file), while
this package supplies only the lifecycle.

## Fixture style

If you prefer Vitest's fixture injection over reaching through the handle,
`mockagentsFixture()` produces a `test` with `mockagents` and `mockagentsClient`
fixtures:

```ts
import { setupMockAgents, mockagentsFixture } from "@mockagents/vitest";
import { expect } from "vitest";

const mock = setupMockAgents({ agentsDir: "./agents" });
const test = mockagentsFixture(mock);

test("injected client", async ({ mockagentsClient }) => {
  const res = await mockagentsClient.chat([{ role: "user", content: "hi" }]);
  expect(res.content).toBeTruthy();
});
```

## Jest

The same ergonomics are available for Jest from the `/jest` subpath, wired to
Jest's global `beforeAll` / `afterAll`.

Both this package and `@mockagents/sdk` are **ESM-only** (there is no CommonJS
build), so Jest must run your tests as ES modules. Jest's default CommonJS
runtime fails with errors such as "Must use import to load ES Module", "Cannot find
module '@mockagents/vitest/jest'" or "Cannot use import statement". To set it up:

- Run Jest with `NODE_OPTIONS=--experimental-vm-modules`. For example, set
  `"test": "NODE_OPTIONS=--experimental-vm-modules jest"` (use `cross-env` on
  Windows).
- Write test files as ESM: `.mjs` files, or a package with `"type": "module"`,
  or TypeScript through `ts-jest`'s ESM preset (`preset: "ts-jest/presets/default-esm"`).
- Disable any transform that would compile `import` to `require()` for these
  packages.

If that setup is not an option, use the Vitest entry point instead.

```ts
import { setupMockAgents } from "@mockagents/vitest/jest";

const mock = setupMockAgents({ agentsDir: "./agents" });

test("my agent", async () => {
  const res = await mock.client.chat([{ role: "user", content: "hi" }]);
  expect(res.content).toBeTruthy();
});
```

## Options

`setupMockAgents(options)` accepts every
[`MockAgentServerOptions`](../typescript/README.md) field plus:

| Option | Default | Description |
| --- | --- | --- |
| `agentsDir` | `"./agents"` | Directory of agent YAML definitions. |
| `port` | `0` (auto) | Port to listen on; `0` picks a free one. |
| `binaryPath` | auto-detect | Path to the `mockagents` binary. Honors `MOCKAGENTS_BINARY`, then `MOCKAGENTS_BIN`. |
| `logLevel` | `"warn"` | Server log level. |
| `patchEnv` | `true` | Patch the provider base-URL / key env vars. Set `false` to use the client only. |
| `env` | — | Extra env vars to set for the suite (merged after, and overriding, the provider patch). Restored afterwards. |
| `startTimeoutMs` | `10000` | Health-check timeout for server startup. |

## License

Apache-2.0
