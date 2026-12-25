// Failure paths of the MCP helpers, driven through an injected fetch.

import { describe, expect, it } from "vitest";

import { McpClient, type McpEvent } from "../src/mcp.js";
import { HTTPError } from "../src/types.js";

async function drain(source: AsyncIterable<McpEvent>): Promise<McpEvent[]> {
  const out: McpEvent[] = [];
  for await (const event of source) out.push(event);
  return out;
}

const answering = (makeResponse: () => Response) => (async () => makeResponse()) as typeof fetch;

/** A fetch that never answers, but honours its abort signal like the real one. */
const hangingFetch = ((_input: unknown, init?: RequestInit) =>
  new Promise((_resolve, reject) => {
    init?.signal?.addEventListener("abort", () => reject(init.signal!.reason));
  })) as typeof fetch;

describe("McpClient.connect failures", () => {
  it("throws HTTPError when the subscription is refused", async () => {
    const client = new McpClient({ fetch: answering(() => new Response("mcp disabled", { status: 404 })) });
    const err = await drain(client.connect()).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(HTTPError);
    expect(err).toMatchObject({ status: 404, body: "mcp disabled" });
  });

  it("propagates a transport error", async () => {
    const client = new McpClient({
      fetch: (async () => {
        throw new TypeError("fetch failed");
      }) as typeof fetch,
    });
    await expect(drain(client.connect())).rejects.toThrow("fetch failed");
  });

  it("yields nothing for a bodyless response", async () => {
    const client = new McpClient({ fetch: answering(() => new Response(null)) });
    expect(await drain(client.connect())).toEqual([]);
  });

  it("ends quietly when closed before the server answered", async () => {
    const stream = new McpClient({ fetch: hangingFetch }).connect();
    const events = drain(stream);
    await stream.close();
    await stream.close(); // idempotent
    expect(await events).toEqual([]);
  });

  it("does not apply timeoutMs to the subscription", async () => {
    const body = () =>
      new ReadableStream<Uint8Array>({
        async pull(controller) {
          await new Promise((resolve) => setTimeout(resolve, 60));
          controller.enqueue(new TextEncoder().encode('data: {"method":"late"}'));
          controller.close();
        },
      });
    const client = new McpClient({ timeoutMs: 10, fetch: answering(() => new Response(body())) });
    // Also: a final frame without its blank line is delivered, with the SSE
    // default event kind.
    expect(await drain(client.connect())).toEqual([{ kind: "message", payload: { method: "late" } }]);
  });
});

describe("McpClient replies", () => {
  const request: McpEvent = { kind: "request", payload: { id: 1, method: "m" } };

  it("sendResponse is bounded by timeoutMs", async () => {
    const client = new McpClient({ timeoutMs: 20, fetch: hangingFetch });
    await expect(client.sendResponse(1, { result: {} })).rejects.toMatchObject({ name: "AbortError" });
  });

  it("sendResponse rejects both result and error", async () => {
    const client = new McpClient({ fetch: hangingFetch });
    await expect(
      client.sendResponse(1, { result: {}, error: { code: -1, message: "x" } }),
    ).rejects.toThrow(/exactly one/);
  });

  it("dispatchRequest fails when the reply cannot be delivered", async () => {
    const client = new McpClient({ fetch: answering(() => new Response("unknown id", { status: 404 })) });
    await expect(client.dispatchRequest(request, { m: () => ({ ok: true }) })).rejects.toBeInstanceOf(HTTPError);
  });

  it("dispatchRequest posts a non-Error throw as its string form", async () => {
    const posted: unknown[] = [];
    const client = new McpClient({
      fetch: (async (_input: unknown, init?: RequestInit) => {
        posted.push(JSON.parse(String(init?.body)));
        return new Response(null, { status: 202 });
      }) as typeof fetch,
    });
    const handler = () => {
      throw "plain string";
    };
    await expect(client.dispatchRequest(request, { m: handler })).rejects.toBe("plain string");
    expect(posted).toEqual([{ jsonrpc: "2.0", id: 1, error: { code: -32603, message: "plain string" } }]);
  });
});
