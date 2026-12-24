// @vitest-environment node
//
// GET /api/logs attaches the operator's key upstream, so it must not act for
// another site, and must not leak what went wrong upstream.
import { NextRequest } from "next/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { GET } from "@/app/api/logs/route";
import { AUTH_COOKIE } from "@/lib/api";

import { apiError, json, offline, resetServer, setCookie, stubApi } from "./serverHarness";

vi.mock("next/headers", async () => (await import("./serverHarness")).headersMock);

beforeEach(() => {
  resetServer();
  setCookie(AUTH_COOKIE, "ma_key");
});
afterEach(resetServer);

const get = (query = "", headers: Record<string, string> = {}) =>
  GET(new NextRequest(`http://gui.test/api/logs${query}`, { headers }));

describe("GET /api/logs", () => {
  it("relays rows, forwarding the filters and the operator's key", async () => {
    const calls = stubApi({ "GET /api/v1/logs": json([{ id: 1 }]) });
    const res = await get("?limit=20&agent=a%26b&since=2026-01-01&evil=1");
    expect(res.status).toBe(200);
    expect(await res.json()).toEqual([{ id: 1 }]);
    expect(calls[0].query).toEqual({ limit: "20", agent: "a&b", since: "2026-01-01" });
    expect(calls[0].headers.Authorization).toBe("Bearer ma_key");
  });

  it("sends no filters when none were given", async () => {
    const calls = stubApi({ "GET /api/v1/logs": json([]) });
    await get();
    expect(calls[0].query).toEqual({});
  });

  it("refuses a cross-site caller before touching the upstream", async () => {
    const calls = stubApi({});
    expect((await get("", { "sec-fetch-site": "cross-site" })).status).toBe(403);
    expect(calls).toEqual([]);
  });

  it.each(["same-origin", "same-site", "none"])("serves a %s caller", async (site) => {
    stubApi({ "GET /api/v1/logs": json([]) });
    expect((await get("", { "sec-fetch-site": site })).status).toBe(200);
  });

  it.each([apiError(500, "sqlite: disk I/O error"), offline])(
    "answers 502 without upstream detail (%#)",
    async (reply) => {
      const log = vi.spyOn(console, "error").mockImplementation(() => {});
      stubApi({ "GET /api/v1/logs": reply });
      const res = await get();
      expect(res.status).toBe(502);
      expect(await res.json()).toEqual({ error: "upstream request failed" });
      expect(log).toHaveBeenCalled(); // the detail stays in the server log
    },
  );
});
