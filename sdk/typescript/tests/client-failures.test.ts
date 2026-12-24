// Failure paths and request shaping of MockAgentClient, driven through an
// injected fetch so no network is involved.

import { describe, expect, it } from "vitest";

import {
  MockAgentClient,
  normalizeAnthropicStream,
  normalizeOpenAIStream,
  parseAnthropicResponse,
} from "../src/client.js";
import { runScenario, Scenario } from "../src/scenario.js";
import { HTTPError, parseToolCallAnthropic, parseToolCallOpenAI } from "../src/types.js";

const user = [{ role: "user" as const, content: "x" }];

async function drain<T>(source: AsyncIterable<T>): Promise<T[]> {
  const out: T[] = [];
  for await (const v of source) out.push(v);
  return out;
}

interface Seen {
  method?: string;
  url: string;
  body: any;
  headers: Record<string, string>;
}

function respondWith(makeResponse: () => Response, seen: Seen[] = []): typeof fetch {
  return (async (input: string | URL | Request, init?: RequestInit) => {
    seen.push({
      method: init?.method,
      url: String(input),
      body: init?.body ? JSON.parse(String(init.body)) : undefined,
      headers: { ...(init?.headers as Record<string, string>) },
    });
    return makeResponse();
  }) as typeof fetch;
}

/** A fetch that never answers, but honours its abort signal like the real one. */
const hangingFetch = ((_input: unknown, init?: RequestInit) =>
  new Promise((_resolve, reject) => {
    init?.signal?.addEventListener("abort", () => reject(init.signal!.reason));
  })) as typeof fetch;

const calls: Array<[string, (c: MockAgentClient) => Promise<unknown>]> = [
  ["chat", (c) => c.chat(user)],
  ["message", (c) => c.message(user)],
  ["chatStream", (c) => drain(c.chatStream(user))],
  ["messageStream", (c) => drain(c.messageStream(user))],
  ["iterStream", (c) => drain(c.iterStream(user))],
  ["health", (c) => c.health()],
  ["listAgents", (c) => c.listAgents()],
  ["getAgent", (c) => c.getAgent("a")],
  ["reloadAgent", (c) => c.reloadAgent("a")],
  ["runPipeline", (c) => c.runPipeline("p", "in")],
];

describe("every request path surfaces failures", () => {
  for (const [name, call] of calls) {
    it(`${name}: HTTP error status and body`, async () => {
      const client = new MockAgentClient({
        fetch: respondWith(() => new Response('{"error":"slow down"}', { status: 429 })),
      });
      const err = await call(client).catch((e: unknown) => e);
      expect(err).toBeInstanceOf(HTTPError);
      expect(err).toMatchObject({ status: 429, body: '{"error":"slow down"}' });
    });

    it(`${name}: transport error`, async () => {
      const client = new MockAgentClient({
        fetch: (async () => {
          throw new TypeError("fetch failed");
        }) as typeof fetch,
      });
      await expect(call(client)).rejects.toThrow("fetch failed");
    });

    it(`${name}: times out when the server never answers`, async () => {
      const client = new MockAgentClient({ timeoutMs: 20, fetch: hangingFetch });
      await expect(call(client)).rejects.toMatchObject({ name: "AbortError" });
    });
  }

  it("rejects a success status with a non-JSON body", async () => {
    const client = new MockAgentClient({ fetch: respondWith(() => new Response("<html>")) });
    await expect(client.chat(user)).rejects.toBeInstanceOf(SyntaxError);
  });

  it("treats an empty success body as an empty object", async () => {
    const client = new MockAgentClient({ fetch: respondWith(() => new Response("")) });
    expect(await client.health()).toEqual({});
  });
});

describe("caller cancellation while waiting for headers", () => {
  for (const [name, call] of [
    ["chat", (c: MockAgentClient, signal: AbortSignal) => c.chat(user, { signal })],
    ["chatStream", (c: MockAgentClient, signal: AbortSignal) => drain(c.chatStream(user, { signal }))],
  ] as const) {
    it(`${name} rejects with the caller's reason`, async () => {
      const controller = new AbortController();
      const client = new MockAgentClient({ fetch: hangingFetch });
      const pending = call(client, controller.signal);
      controller.abort(new Error("user gave up"));
      await expect(pending).rejects.toThrow("user gave up");
    });
  }
});

describe("stream bodies", () => {
  it("cancels the response body when the caller stops early", async () => {
    let cancelled = false;
    const body = () =>
      new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(
            new TextEncoder().encode('data: {"choices":[{"delta":{"content":"a"}}]}\n\n'),
          );
        },
        cancel() {
          cancelled = true;
        },
      });
    const client = new MockAgentClient({ fetch: respondWith(() => new Response(body())) });
    for await (const chunk of client.iterStream(user)) {
      expect(chunk.text).toBe("a");
      break;
    }
    expect(cancelled).toBe(true);
  });

  it("propagates a connection that breaks mid-stream", async () => {
    let pulls = 0;
    const body = () =>
      new ReadableStream<Uint8Array>({
        pull(controller) {
          if (pulls++ === 0) {
            controller.enqueue(
              new TextEncoder().encode('data: {"choices":[{"delta":{"content":"a"}}]}\n\n'),
            );
          } else {
            controller.error(new Error("socket hang up"));
          }
        },
      });
    // idleTimeoutMs routes reads through the racing path as well.
    for (const options of [{}, { idleTimeoutMs: 10_000 }]) {
      pulls = 0;
      const client = new MockAgentClient({ fetch: respondWith(() => new Response(body())) });
      const stream = client.iterStream(user, options);
      const seen: string[] = [];
      await expect(
        (async () => {
          for await (const chunk of stream) seen.push(chunk.text);
        })(),
      ).rejects.toThrow("socket hang up");
      expect(seen).toEqual(["a"]);
      expect(stream.stats.completed).toBe(false);
    }
  });

  it("reports a bodyless success response as truncated", async () => {
    const client = new MockAgentClient({
      fetch: respondWith(() => new Response(null, { status: 200 })),
    });
    const stream = client.chatStream(user);
    expect(await drain(stream)).toEqual([]);
    expect(stream.stats).toMatchObject({ completed: false, truncated: true });
  });
});

describe("request shaping", () => {
  it("maps every option onto the OpenAI and Anthropic payloads", async () => {
    const seen: Seen[] = [];
    const client = new MockAgentClient({
      baseUrl: "http://mock//",
      fetch: respondWith(() => new Response("{}"), seen),
    });
    const tools = [{ name: "t" }];
    const common = { model: "m", sessionId: "s", tools, maxTokens: 7, extra: { seed: 1 } };
    const openai = { model: "m", messages: user, tools, tool_choice: "auto", temperature: 0, max_tokens: 7, seed: 1 };
    const anthropic = { model: "m", messages: user, tools, system: "sys", max_tokens: 7, seed: 1 };

    await client.chat(user, { ...common, toolChoice: "auto", temperature: 0 });
    await drain(client.chatStream(user, { ...common, toolChoice: "auto", temperature: 0 }));
    await client.message(user, { ...common, system: "sys" });
    await drain(client.messageStream(user, { ...common, system: "sys" }));

    expect(seen.map((r) => r.body)).toEqual([
      { ...openai, stream: false },
      { ...openai, stream: true },
      { ...anthropic, stream: false },
      { ...anthropic, stream: true },
    ]);
    expect(seen.map((r) => r.url)).toEqual([
      "http://mock/v1/chat/completions",
      "http://mock/v1/chat/completions",
      "http://mock/v1/messages",
      "http://mock/v1/messages",
    ]);
    for (const r of seen) expect(r.headers["X-Session-Id"]).toBe("s");
  });

  it("escapes agent and pipeline names in management URLs", async () => {
    const seen: Seen[] = [];
    const client = new MockAgentClient({
      baseUrl: "http://mock",
      fetch: respondWith(() => new Response("{}"), seen),
    });
    await client.getAgent("a/../b");
    await client.reloadAgent("a b");
    const result = await client.runPipeline("p?x", "in", "sess");
    expect(seen.map((r) => `${r.method} ${r.url}`)).toEqual([
      "GET http://mock/api/v1/agents/a%2F..%2Fb",
      "POST http://mock/api/v1/agents/a%20b/reload",
      "POST http://mock/api/v1/pipelines/p%3Fx/run",
    ]);
    expect(seen[2].body).toEqual({ input: "in", session_id: "sess" });
    // A sparse body still yields the documented shape.
    expect(result).toEqual({ pipelineName: "", topology: "", nodes: [], latencyNs: 0 });
  });
});

async function* from(...events: Record<string, unknown>[]) {
  yield* events;
}

describe("stream normalizers skip unusable events", () => {
  it("openai", async () => {
    const chunks = await drain(
      normalizeOpenAIStream(
        from({}, { choices: [] }, { choices: [null] }, { choices: [{ delta: { tool_calls: [{}] } }] }),
      ),
    );
    // A tool delta without index/name/arguments is kept with neutral defaults.
    expect(chunks.map((c) => c.toolCallDelta)).toEqual([[0, "", ""]]);
  });

  it("anthropic", async () => {
    const chunks = await drain(
      normalizeAnthropicStream(
        from(
          {},
          { type: "ping" },
          { type: "content_block_start" },
          { type: "content_block_start", content_block: { type: "tool_use", name: "t" } },
          { type: "content_block_delta" },
          { type: "content_block_delta", delta: { type: "text_delta", text: "" } },
          { type: "content_block_delta", delta: { type: "input_json_delta" } },
          { type: "message_delta" },
          { type: "message_stop" },
        ),
      ),
    );
    expect(chunks.map((c) => [c.toolCallDelta, c.finishReason, c.finished])).toEqual([
      [[0, "t", ""], "", false],
      [undefined, "end_turn", true],
    ]);
  });
});

describe("response parsers tolerate non-standard tool calls", () => {
  it("accepts OpenAI arguments sent as an object and defaults missing ids", () => {
    expect(parseToolCallOpenAI({ function: { name: "f", arguments: { a: 1 } } })).toEqual({
      id: "",
      name: "f",
      arguments: { a: 1 },
      rawArguments: '{"a":1}',
      argumentsValid: true,
    });
    expect(parseToolCallAnthropic({}).argumentsValid).toBe(false);
  });

  it("ignores unknown Anthropic content blocks", () => {
    const resp = parseAnthropicResponse(
      { content: [{ type: "thinking", thinking: "hm" }, null, { type: "text", text: "a" }] },
      200,
      0,
    );
    expect(resp.content).toBe("a");
    expect(resp.toolCalls).toEqual([]);
  });
});

describe("runScenario", () => {
  it("uses the Anthropic endpoint and replays the growing history", async () => {
    const seen: Seen[] = [];
    const client = new MockAgentClient({
      fetch: respondWith(
        () => new Response('{"content":[{"type":"text","text":"reply"}],"stop_reason":"end_turn"}'),
        seen,
      ),
    });
    const scenario = new Scenario({
      name: "s",
      protocol: "anthropic",
      model: "m",
      sessionId: "sess",
      steps: [
        { role: "user", content: "one" },
        { role: "user", content: "two" },
      ],
    });
    const result = await runScenario(client, scenario);
    expect(result.lastContent).toBe("reply");
    expect(seen).toHaveLength(2);
    expect(seen[1].url).toMatch(/\/v1\/messages$/);
    expect(seen[1].headers["X-Session-Id"]).toBe("sess");
    expect(seen[1].body.messages).toEqual([
      { role: "user", content: "one" },
      { role: "assistant", content: "reply" },
      { role: "user", content: "two" },
    ]);
  });

  it("rejects a scenario without a name", () => {
    expect(() => new Scenario({ name: "", steps: [{ role: "user", content: "x" }] })).toThrow(/name is required/);
  });

  it("reports a scenario without user steps as having no responses", async () => {
    const client = new MockAgentClient({ fetch: hangingFetch });
    const result = await runScenario(
      client,
      new Scenario({ name: "s", steps: [{ role: "system", content: "x" }] }),
    );
    expect(result.responses).toEqual([]);
    expect(result.lastContent).toBe("");
    expect(() => result.last).toThrow(/no responses/);
  });
});
