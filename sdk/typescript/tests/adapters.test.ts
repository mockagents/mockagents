// Adapter tests avoid requiring the real framework packages: vi.doMock
// registers a stub *before* the adapter's dynamic import runs, so
// requireModule() resolves to it.

import { afterEach, describe, expect, it, vi } from "vitest";

import { chatAnthropic, chatOpenAI, mockOpenAIProvider, patchEnv } from "../src/adapters/index.js";

describe("patchEnv", () => {
  it("sets and restores OpenAI env vars", () => {
    delete process.env.OPENAI_BASE_URL;
    delete process.env.OPENAI_API_KEY;
    const restore = patchEnv("http://mock:9090", ["openai"]);
    try {
      expect(process.env.OPENAI_BASE_URL).toBe("http://mock:9090/v1");
      expect(process.env.OPENAI_API_KEY).toBe("mock-key");
    } finally {
      restore();
    }
    expect(process.env.OPENAI_BASE_URL).toBeUndefined();
    expect(process.env.OPENAI_API_KEY).toBeUndefined();
  });

  it("restores a preexisting value after the context exits", () => {
    process.env.ANTHROPIC_BASE_URL = "preexisting";
    const restore = patchEnv("http://mock:8080", ["anthropic"]);
    try {
      expect(process.env.ANTHROPIC_BASE_URL).toBe("http://mock:8080");
    } finally {
      restore();
    }
    expect(process.env.ANTHROPIC_BASE_URL).toBe("preexisting");
    delete process.env.ANTHROPIC_BASE_URL;
  });

  it("rejects bad target types", () => {
    expect(() => patchEnv({} as unknown as { url: string })).toThrowError();
  });
});

describe("framework constructors", () => {
  afterEach(() => {
    for (const name of ["@langchain/openai", "@langchain/anthropic", "@ai-sdk/openai"]) vi.doUnmock(name);
  });

  class Recorder {
    constructor(public readonly options: unknown) {}
  }

  it("chatOpenAI points ChatOpenAI at the mock's /v1 and passes options through", async () => {
    vi.doMock("@langchain/openai", () => ({ ChatOpenAI: Recorder }));
    const byDefault = (await chatOpenAI("http://mock:1/")) as Recorder;
    expect(byDefault).toBeInstanceOf(Recorder);
    expect(byDefault.options).toEqual({
      model: "gpt-4o",
      apiKey: "mock-key",
      configuration: { baseURL: "http://mock:1/v1" },
    });
    const custom = (await chatOpenAI({ url: "http://mock:1" }, { model: "m", apiKey: "k", temperature: 0 })) as Recorder;
    expect(custom.options).toMatchObject({ model: "m", apiKey: "k", temperature: 0 });
  });

  it("chatAnthropic points ChatAnthropic at the bare server URL", async () => {
    vi.doMock("@langchain/anthropic", () => ({ ChatAnthropic: Recorder }));
    const model = (await chatAnthropic({ url: "http://mock:1" }, { model: "claude-x", maxTokens: 5 })) as Recorder;
    expect(model.options).toEqual({
      model: "claude-x",
      apiKey: "mock-key",
      anthropicApiUrl: "http://mock:1",
      maxTokens: 5,
    });
  });

  it("mockOpenAIProvider configures the AI SDK provider", async () => {
    vi.doMock("@ai-sdk/openai", () => ({ createOpenAI: (options: unknown) => ({ options }) }));
    expect(await mockOpenAIProvider("http://mock:1")).toEqual({
      options: { baseURL: "http://mock:1/v1", apiKey: "mock-key" },
    });
    expect(await mockOpenAIProvider("http://mock:1", { apiKey: "k", headers: { a: "b" } })).toEqual({
      options: { baseURL: "http://mock:1/v1", apiKey: "k", headers: { a: "b" } },
    });
  });

  it("explains which package to install when the framework is missing", async () => {
    const missing = () => {
      throw new Error("Cannot find package");
    };
    vi.doMock("@langchain/openai", missing);
    vi.doMock("@langchain/anthropic", missing);
    vi.doMock("@ai-sdk/openai", missing);
    await expect(chatOpenAI("http://mock")).rejects.toThrow("npm install @langchain/openai");
    await expect(chatAnthropic("http://mock")).rejects.toThrow("npm install @langchain/anthropic");
    const err = (await mockOpenAIProvider("http://mock").catch((e: unknown) => e)) as Error;
    expect(err.message).toContain("npm install @ai-sdk/openai");
    expect(err.cause).toBeDefined();
  });
});
