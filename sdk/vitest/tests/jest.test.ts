// The Jest entry point binds the global hooks lazily. Vitest runs without
// injected globals here, so the tests install stand-ins the way Jest would.

import { afterEach, describe, expect, it, vi } from "vitest";

import { MockAgentServer } from "@mockagents/sdk";
import * as jestEntry from "../src/jest.js";

type Hook = (fn: () => void | Promise<void>) => void;

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("@mockagents/vitest/jest", () => {
  it("names the missing global hook when called outside Jest", () => {
    vi.stubGlobal("beforeAll", undefined);
    vi.stubGlobal("afterAll", undefined);
    expect(() => jestEntry.setupMockAgents()).toThrow(/global `beforeAll` was not found/);
    vi.stubGlobal("beforeAll", vi.fn());
    expect(() => jestEntry.setupMockAgents()).toThrow(/global `afterAll` was not found/);
  });

  it("registers on Jest's globals and drives the server through them", async () => {
    const registered: Record<string, () => void | Promise<void>> = {};
    vi.stubGlobal("beforeAll", ((fn) => void (registered.before = fn)) satisfies Hook);
    vi.stubGlobal("afterAll", ((fn) => void (registered.after = fn)) satisfies Hook);
    const start = vi.spyOn(MockAgentServer.prototype, "start").mockResolvedValue();
    const stop = vi.spyOn(MockAgentServer.prototype, "stop").mockResolvedValue();
    const previous = process.env.OPENAI_BASE_URL;

    const mock = jestEntry.setupMockAgents({ binaryPath: "unused", port: 4321 });
    expect(start).not.toHaveBeenCalled();
    await registered.before();
    expect(start).toHaveBeenCalledOnce();
    expect(mock.client.baseUrl).toBe("http://127.0.0.1:4321");
    expect(process.env.OPENAI_BASE_URL).toBe("http://127.0.0.1:4321/v1");

    await registered.after();
    expect(stop).toHaveBeenCalledOnce();
    expect(process.env.OPENAI_BASE_URL).toBe(previous);
  });
});
