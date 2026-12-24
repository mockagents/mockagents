// lib/api.ts: the console's only path to the management API. These tests pin
// the wire contract of every helper (method, path encoding, query, body,
// credential) and what each upstream outcome is turned into, because the pages
// decide what to show from exactly those distinctions.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import * as api from "@/lib/api";
import { MAX_DETAIL_LENGTH } from "@/lib/errors";

import { apiError, json, offline, resetServer, setCookie, stubApi } from "./serverHarness";

vi.mock("next/headers", async () => (await import("./serverHarness")).headersMock);

const { APIError, AUTH_COOKIE, SESSION_COOKIE } = api;

beforeEach(() => {
  resetServer();
  vi.stubEnv("MOCKAGENTS_API_URL", "http://upstream.test");
});
afterEach(resetServer);

const LIMITS = { rate_per_sec: 1.5, rate_burst: 3, monthly_spend_usd: 10 };

describe("request shape of every client function", () => {
  // Ids carry characters that change the path if they are not encoded.
  const ID = "a/b?c d";
  const ENC = "a%2Fb%3Fc%20d";
  // Unencoded, this tenant id would name tenant "t" and add a parameter.
  const TENANT = "t&tenant=x#y/z";
  const TENANT_QUERY = "?tenant=t%26tenant%3Dx%23y%2Fz";

  const cases: Array<[string, () => Promise<unknown>, string, unknown?, string?]> = [
    ["getHealth", () => api.getHealth(), "GET /api/v1/health"],
    ["listAgents", () => api.listAgents(), "GET /api/v1/agents"],
    ["getAgent", () => api.getAgent(ID), `GET /api/v1/agents/${ENC}`],
    ["reloadAgent", () => api.reloadAgent(ID), `POST /api/v1/agents/${ENC}/reload`],
    ["listLogs", () => api.listLogs(), "GET /api/v1/logs"],
    ["getLog", () => api.getLog(42), "GET /api/v1/logs/42"],
    ["getCosts", () => api.getCosts(), "GET /api/v1/costs"],
    ["listAudit", () => api.listAudit(), "GET /api/v1/audit"],
    ["getIdentity", () => api.getIdentity(), "GET /api/v1/identity"],
    ["listTenants", () => api.listTenants(), "GET /api/v1/tenants"],
    ["createTenant", () => api.createTenant("Acme"), "POST /api/v1/tenants", { name: "Acme" }],
    ["deleteTenant", () => api.deleteTenant(ID), `DELETE /api/v1/tenants/${ENC}`],
    ["listAPIKeys", () => api.listAPIKeys(ID), `GET /api/v1/tenants/${ENC}/keys`],
    [
      "createAPIKey",
      () => api.createAPIKey(ID, "ci", "editor"),
      `POST /api/v1/tenants/${ENC}/keys`,
      { name: "ci", role: "editor" },
    ],
    [
      "updateAPIKeyRole",
      () => api.updateAPIKeyRole(TENANT, ID, "viewer"),
      `PATCH /api/v1/keys/${ENC}`,
      { role: "viewer" },
      TENANT_QUERY,
    ],
    ["deleteAPIKey", () => api.deleteAPIKey(TENANT, ID), `DELETE /api/v1/keys/${ENC}`, undefined, TENANT_QUERY],
    ["bulkRotateTenantKeys", () => api.bulkRotateTenantKeys(ID), `POST /api/v1/tenants/${ENC}/keys/rotate`],
    ["rotateAPIKey", () => api.rotateAPIKey(TENANT, ID), `POST /api/v1/keys/${ENC}/rotate`, undefined, TENANT_QUERY],
    ["rotateMyAPIKey", () => api.rotateMyAPIKey(), "POST /api/v1/keys/me/rotate"],
    ["burnMyAPIKey", () => api.burnMyAPIKey(), "POST /api/v1/keys/me/burn"],
    ["getQuota", () => api.getQuota(), "GET /api/v1/quota"],
    ["setTenantQuota", () => api.setTenantQuota(ID, LIMITS), `PUT /api/v1/tenants/${ENC}/quota`, LIMITS],
    ["listPipelineInventory", () => api.listPipelineInventory(), "GET /api/v1/pipelines"],
    ["listPipelines", () => api.listPipelines(), "GET /api/v1/pipelines"],
    ["getPipeline", () => api.getPipeline(ID), `GET /api/v1/pipelines/${ENC}`],
    ["getPipelineWithVersion", () => api.getPipelineWithVersion(ID), `GET /api/v1/pipelines/${ENC}`],
    ["getAgentSource", () => api.getAgentSource(ID), `GET /api/v1/agents/${ENC}`],
    ["runPipeline", () => api.runPipeline(ID, "hi", "s1"), `POST /api/v1/pipelines/${ENC}/run`, { input: "hi", session_id: "s1" }],
    ["deleteAgentByName", () => api.deleteAgentByName(ID), `DELETE /api/v1/agents/${ENC}`],
  ];

  it.each(cases)("%s", async (_name, call, route, body, search = "") => {
    setCookie(AUTH_COOKIE, "ma_key");
    const calls = stubApi({ [route]: json({}) });

    await call();

    expect(calls).toHaveLength(1);
    expect(`${calls[0].method} ${calls[0].path}`).toBe(route);
    expect(calls[0].search).toBe(search);
    expect(calls[0].headers.Authorization).toBe("Bearer ma_key");
    if (body === undefined) {
      expect(calls[0].body).toBeUndefined();
      expect(calls[0].headers).not.toHaveProperty("Content-Type");
    } else {
      expect(JSON.parse(calls[0].body!)).toEqual(body);
      expect(calls[0].headers["Content-Type"]).toBe("application/json");
    }
  });
});

describe("base URL and credentials", () => {
  it("strips trailing slashes from the configured URL", () => {
    vi.stubEnv("MOCKAGENTS_API_URL", "http://upstream.test///");
    expect(api.getBaseUrl()).toBe("http://upstream.test");
  });

  it("defaults to the local server", () => {
    vi.stubEnv("MOCKAGENTS_API_URL", undefined);
    expect(api.getBaseUrl()).toBe("http://localhost:8080");
  });

  it("prefers an explicit API key over an SSO session", async () => {
    setCookie(SESSION_COOKIE, "mas_session");
    expect(await api.getAuthKey()).toBe("mas_session");
    setCookie(AUTH_COOKIE, "ma_key");
    expect(await api.getAuthKey()).toBe("ma_key");
  });

  it("sends no Authorization header without a credential", async () => {
    const calls = stubApi({ "GET /api/v1/agents": json([]) });
    await api.listAgents();
    expect(calls[0].headers).not.toHaveProperty("Authorization");
  });

  it("validates the supplied key rather than the one in the cookie", async () => {
    setCookie(AUTH_COOKIE, "ma_old");
    const calls = stubApi({ "GET /api/v1/identity": json({}) });
    await api.getIdentity("ma_new");
    expect(calls[0].headers.Authorization).toBe("Bearer ma_new");
  });

  it("only treats mas_ tokens as sessions", () => {
    expect(api.isSessionToken("mas_abc")).toBe(true);
    expect(api.isSessionToken("ma_abc")).toBe(false);
    expect(api.isSessionToken("x_mas_abc")).toBe(false);
    expect(api.isSessionToken(undefined)).toBe(false);
  });
});

describe("deadlines and caching", () => {
  it.each([
    ["a read", () => api.listAgents(), [10_000]],
    ["a pipeline run", () => api.runPipeline("p", "", "s"), [60_000]],
    ["the liveness and readiness probes", () => api.getServerStatus(), [5_000, 5_000]],
  ])("bounds %s and bypasses the data cache", async (_name, call, deadlines) => {
    const timeout = vi.spyOn(AbortSignal, "timeout");
    const fetchMock = vi.fn(async (_url: string, _init?: RequestInit) => new Response("{}"));
    vi.stubGlobal("fetch", fetchMock);

    await call();

    expect(timeout.mock.calls.map(([ms]) => ms)).toEqual(deadlines);
    fetchMock.mock.calls.forEach(([, init], i) => {
      expect(init?.signal).toBe(timeout.mock.results[i].value);
      expect(init?.cache).toBe("no-store");
    });
  });
});

describe("error mapping", () => {
  it("carries the status and the API's own message", async () => {
    stubApi({ "POST /api/v1/tenants": apiError(409, "name already in use") });
    const err = await api.createTenant("Acme").catch((e) => e);
    expect(err).toBeInstanceOf(APIError);
    expect(err).toMatchObject({
      status: 409,
      detail: "name already in use",
      message: "/api/v1/tenants: 409 name already in use",
    });
  });

  it("never keeps a body that is not the API's envelope", async () => {
    stubApi({ "GET /api/v1/agents": { status: 502, body: "<html>nginx at 10.0.0.7</html>" } });
    const err = await api.listAgents().catch((e) => e);
    expect(err).toMatchObject({ status: 502, detail: null, message: "/api/v1/agents: 502" });
  });

  it("bounds a long message", async () => {
    stubApi({ "GET /api/v1/agents": apiError(500, "x".repeat(5000)) });
    const err = await api.listAgents().catch((e) => e);
    expect(err.detail).toHaveLength(MAX_DETAIL_LENGTH);
  });

  it("treats 204 and an empty 200 as no content", async () => {
    stubApi({
      "DELETE /api/v1/keys/k": { status: 204 },
      "POST /api/v1/agents/a/reload": { status: 200 },
    });
    await expect(api.deleteAPIKey("t", "k")).resolves.toBeUndefined();
    await expect(api.reloadAgent("a")).resolves.toBeUndefined();
  });

  // Which statuses are an ANSWER ("not there", "not enabled", "not for you")
  // and which are failures. Everything outside the listed set must throw, or a
  // page renders an outage as an empty state.
  const nullOn: Array<[string, () => Promise<unknown>, string, number[]]> = [
    ["getLog", () => api.getLog(1), "GET /api/v1/logs/1", [404]],
    ["getCosts", () => api.getCosts(), "GET /api/v1/costs", [503]],
    ["getQuota", () => api.getQuota(), "GET /api/v1/quota", [503]],
    ["listAudit", () => api.listAudit(), "GET /api/v1/audit", [401, 403]],
    ["listTenants", () => api.listTenants(), "GET /api/v1/tenants", [401, 403]],
    ["listAPIKeys", () => api.listAPIKeys("t"), "GET /api/v1/tenants/t/keys", [401, 403]],
    ["getPipeline", () => api.getPipeline("p"), "GET /api/v1/pipelines/p", [404]],
    ["getPipelineWithVersion", () => api.getPipelineWithVersion("p"), "GET /api/v1/pipelines/p", [404]],
    ["getAgentSource", () => api.getAgentSource("a"), "GET /api/v1/agents/a", [404]],
  ];

  it.each(nullOn)("%s returns null only for its own not-available status", async (_n, call, route, statuses) => {
    for (const status of [401, 403, 404, 500, 503]) {
      stubApi({ [route]: apiError(status) });
      if (statuses.includes(status)) await expect(call()).resolves.toBeNull();
      else await expect(call()).rejects.toMatchObject({ name: "APIError", status });
    }
    stubApi({ [route]: offline });
    await expect(call()).rejects.toBe(offline);
  });

  it("getHealth reports every failure as null", async () => {
    stubApi({ "GET /api/v1/health": apiError(500) });
    expect(await api.getHealth()).toBeNull();
    stubApi({ "GET /api/v1/health": offline });
    expect(await api.getHealth()).toBeNull();
    stubApi({ "GET /api/v1/health": json({ status: "ok", version: "1" }) });
    expect(await api.getHealth()).toEqual({ status: "ok", version: "1" });
  });
});

describe("queries", () => {
  it("sends every log filter, encoded", async () => {
    const calls = stubApi({ "GET /api/v1/logs": json([]) });
    await api.listLogs({
      limit: 5,
      offset: 10,
      agent: "a&limit=999",
      since: "2026-01-01T00:00:00+02:00",
      until: "2026-01-02",
      session_id: "s 1",
      session_prefix: "run::",
      metadataOnly: true,
    });
    expect(calls[0].query).toEqual({
      limit: "5",
      offset: "10",
      agent: "a&limit=999",
      since: "2026-01-01T00:00:00+02:00",
      until: "2026-01-02",
      session_id: "s 1",
      session_prefix: "run::",
      fields: "meta",
    });
  });

  it("asks for bodies only when metadataOnly is not set", async () => {
    const calls = stubApi({ "GET /api/v1/logs": json([]) });
    await api.listLogs({ limit: 1, metadataOnly: false });
    expect(calls[0].query).toEqual({ limit: "1" });
  });

  it("sends cost and audit filters", async () => {
    const calls = stubApi({ "GET /api/v1/costs": json({}), "GET /api/v1/audit": json([]) });
    await api.getCosts({ since: "a", until: "b", agent: "c", limit: 7 });
    await api.listAudit({ kind: "auth.denied", actor: "root", since: "d", limit: 9 });
    expect(calls.map((c) => c.query)).toEqual([
      { since: "a", until: "b", agent: "c", limit: "7" },
      { kind: "auth.denied", actor: "root", since: "d", limit: "9" },
    ]);
  });

  it("excludes the caller's own key from a bulk rotation when asked", async () => {
    const calls = stubApi({ "POST /api/v1/tenants/t/keys/rotate": json({ count: 0, results: [] }) });
    await api.bulkRotateTenantKeys("t", { exceptSelf: true });
    expect(calls[0].query).toEqual({ except: "self" });
  });

  it("describes a log page honestly", async () => {
    const rows = (n: number) => json(Array.from({ length: n }, (_, id) => ({ id })));
    let calls = stubApi({ "GET /api/v1/logs": rows(2) });
    expect(await api.listLogWindow({ limit: 2, offset: 4 })).toMatchObject({
      limit: 2,
      offset: 4,
      mayHaveMore: true,
      stable: false,
    });
    expect(calls[0].query).toEqual({ limit: "2", offset: "4" });

    calls = stubApi({ "GET /api/v1/logs": rows(99) });
    expect(await api.listLogWindow()).toMatchObject({ limit: 100, offset: 0, mayHaveMore: false, stable: true });
    expect(calls[0].query).toEqual({ limit: "100" });
  });
});

describe("pipeline versions", () => {
  const DEF = {
    apiVersion: "mockagents/v1",
    kind: "Pipeline",
    metadata: { name: "p" },
    spec: { topology: "graph", agents: [] },
  };
  const PATH = "/api/v1/pipelines/p";

  it("reads the ETag without its quotes", async () => {
    stubApi({ [`GET ${PATH}`]: json(DEF, 200, { ETag: '"v7"' }) });
    expect(await api.getPipelineWithVersion("p")).toEqual({ definition: DEF, version: "v7" });
  });

  it("saves under If-Match and returns the new version", async () => {
    setCookie(AUTH_COOKIE, "ma_key");
    const calls = stubApi({ [`PUT ${PATH}`]: json({}, 200, { ETag: '"v8"' }) });
    expect(await api.savePipeline("p", DEF, "v7")).toEqual({ status: "ok", version: "v8" });
    expect(calls[0].headers).toMatchObject({
      "If-Match": '"v7"',
      Authorization: "Bearer ma_key",
      "Content-Type": "application/json",
    });
    expect(JSON.parse(calls[0].body!)).toEqual(DEF);
  });

  it("returns the validator's errors on 422", async () => {
    const errors = [{ field: "spec", message: "bad" }];
    stubApi({ [`PUT ${PATH}`]: json({ ok: false, errors }, 422) });
    expect(await api.savePipeline("p", DEF, "v")).toEqual({ status: "invalid", errors });
    stubApi({ [`PUT ${PATH}`]: json({}, 422) });
    expect(await api.savePipeline("p", DEF, "v")).toEqual({ status: "invalid", errors: [] });
  });

  it.each([409, 412, 428])("maps %i to a conflict", async (status) => {
    stubApi({ [`PUT ${PATH}`]: apiError(status) });
    expect((await api.savePipeline("p", DEF, "v")).status).toBe("conflict");
  });

  it("reports other failures with bounded upstream detail", async () => {
    stubApi({ [`PUT ${PATH}`]: apiError(403, "editor role required") });
    expect(await api.savePipeline("p", DEF, "v")).toEqual({
      status: "error",
      message: "Server returned 403: editor role required",
    });
    stubApi({ [`PUT ${PATH}`]: { status: 500, body: "panic: goroutine 1" } });
    expect(await api.savePipeline("p", DEF, "v")).toEqual({ status: "error", message: "Server returned 500." });
  });

  it("calls a lost response unknown and hides the upstream host", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    stubApi({ [`PUT ${PATH}`]: offline });
    const res = await api.savePipeline("p", DEF, "v");
    expect(res.status).toBe("error");
    expect(res).toHaveProperty("message", expect.stringContaining("unknown whether"));
    expect(JSON.stringify(res)).not.toContain("10.1.2.3");
  });
});

describe("runPipeline outcomes", () => {
  const ROUTE = "POST /api/v1/pipelines/p/run";
  const run = (reply: Parameters<typeof stubApi>[0][string]) => {
    stubApi({ [ROUTE]: reply });
    return api.runPipeline("p", "in", "s");
  };
  const result = { pipeline_name: "p", topology: "graph", nodes: [], latency: 1 };

  it("returns the result on 200", async () => {
    expect(await run(json(result))).toEqual({ status: "ok", result });
  });

  it("keeps the completed nodes of a partial run", async () => {
    expect(await run(json({ error: "node b\u0000 failed", result }, 422))).toEqual({
      status: "partial",
      error: "node b failed",
      result,
    });
  });

  it("separates a missing dependency from a failed node", async () => {
    expect(await run(json({ error: "no agent x", code: "missing_dependency" }, 422))).toEqual({
      status: "blocked",
      error: "no agent x",
      result: null,
    });
  });

  it("survives a 422 that is not JSON", async () => {
    expect(await run({ status: 422, body: "<html>" })).toEqual({
      status: "partial",
      error: "A node could not execute.",
      result: null,
    });
  });

  it.each([
    [401, "denied", /Sign in again/],
    [403, "denied", /permission/],
    [503, "unavailable", /disabled/],
    [404, "invalid", /No pipeline named "p"/],
    [400, "invalid", /Server returned 400: upstream says no/],
  ])("maps %i to %s", async (status, outcome, message) => {
    const res = await run(apiError(status));
    expect(res.status).toBe(outcome);
    expect((res as { message: string }).message).toMatch(message);
  });

  it("never reports a lost response as a failure", async () => {
    expect((await run(offline)).status).toBe("unknown");
  });
});

describe("agent source and conditional save", () => {
  const PATH = "/api/v1/agents/bot";

  it("loads YAML with its revisions", async () => {
    setCookie(AUTH_COOKIE, "ma_key");
    const calls = stubApi({
      [`GET ${PATH}`]: {
        status: 200,
        body: "kind: Agent\n",
        headers: { ETag: '"r1"', "X-Mockagents-Revision-Effective": "eff", "X-Mockagents-Revision-Source": "src" },
      },
    });
    expect(await api.getAgentSource("bot")).toEqual({
      name: "bot",
      yaml: "kind: Agent\n",
      revision: "r1",
      effective: "eff",
      source: "src",
      drifted: false,
    });
    expect(calls[0].headers).toMatchObject({ Accept: "application/yaml", Authorization: "Bearer ma_key" });
  });

  it("sends exactly one precondition, quoted once", async () => {
    setCookie(AUTH_COOKIE, "ma_key");
    const calls = stubApi({ [`PUT ${PATH}`]: json({ persisted: true, file: "bot.yaml", revision: "r2" }) });
    await api.saveAgentConditional("bot", "a: 1", { ifMatch: '"r1"' });
    await api.saveAgentConditional("bot", "a: 1", { ifNoneMatch: "*" });
    expect(calls[0].headers).toMatchObject({ "If-Match": '"r1"', Authorization: "Bearer ma_key" });
    expect(calls[0].headers).not.toHaveProperty("If-None-Match");
    expect(calls[1].headers["If-None-Match"]).toBe("*");
    expect(calls[1].headers).not.toHaveProperty("If-Match");
    expect(calls[0].body).toBe("a: 1");
  });

  const save = (reply: Parameters<typeof stubApi>[0][string]) => {
    stubApi({ [`PUT ${PATH}`]: reply });
    return api.saveAgentConditional("bot", "a: 1", { ifMatch: "r1" });
  };

  it("reports whether the save was created and persisted", async () => {
    expect(await save(json({ persisted: true, file: "bot.yaml", revision: "r2" }))).toEqual({
      status: "ok",
      created: false,
      persisted: true,
      file: "bot.yaml",
      revision: "r2",
    });
    // Not persisted unless the server says so; revision falls back to the ETag.
    expect(await save(json({}, 201, { ETag: '"r3"' }))).toMatchObject({
      created: true,
      persisted: false,
      revision: "r3",
    });
  });

  it("returns field errors on 422", async () => {
    const errors = [{ field: "spec.model", message: "required" }];
    expect(await save(json({ errors }, 422))).toEqual({ status: "invalid", errors });
  });

  it("returns the current revision on a conflict", async () => {
    expect(await save(json({ error: "changed by ci" }, 412, { ETag: '"r9"' }))).toEqual({
      status: "conflict",
      message: "changed by ci",
      currentRevision: "r9",
    });
    expect(await save({ status: 412, body: "nope" })).toEqual({
      status: "conflict",
      message: "The agent changed since it was loaded.",
      currentRevision: "",
    });
  });

  it("separates an expired session from a missing role", async () => {
    expect(await save(apiError(401))).toMatchObject({ status: "denied", message: expect.stringMatching(/Sign in/) });
    expect(await save(apiError(403))).toMatchObject({ status: "denied", message: expect.stringMatching(/editor role/) });
  });

  it("reports anything else, and calls a lost response unknown", async () => {
    expect(await save(apiError(500, "disk full"))).toEqual({
      status: "error",
      message: "Server returned 500: disk full",
    });
    const lost = await save(offline);
    expect(lost).toMatchObject({ status: "error", message: expect.stringMatching(/outcome of this save is unknown/) });
    expect(JSON.stringify(lost)).not.toContain("10.1.2.3");
  });
});

describe("validateYAML", () => {
  it("posts the raw document and returns the report", async () => {
    setCookie(AUTH_COOKIE, "ma_key");
    const report = { ok: false, kind: "Agent", errors: [{ field: "f", message: "m" }] };
    const calls = stubApi({ "POST /api/v1/config/validate": json(report) });
    expect(await api.validateYAML("a: 1\n")).toEqual(report);
    expect(calls[0].body).toBe("a: 1\n");
    expect(calls[0].headers).toEqual({ "Content-Type": "application/x-yaml", Authorization: "Bearer ma_key" });
  });

  it("throws when validation did not run", async () => {
    stubApi({ "POST /api/v1/config/validate": apiError(413, "too large") });
    await expect(api.validateYAML("x")).rejects.toMatchObject({ status: 413, detail: "too large" });
  });
});

describe("getServerStatus", () => {
  const H = "GET /api/v1/health";
  const R = "GET /api/v1/ready";

  it("does not judge readiness when the process is unreachable", async () => {
    const calls = stubApi({ [H]: offline });
    expect(await api.getServerStatus()).toMatchObject({
      liveness: "unreachable",
      readiness: "unknown",
      version: null,
      stale: true,
    });
    expect(calls).toHaveLength(1);
  });

  it("parses the body of a 503 readiness answer", async () => {
    setCookie(AUTH_COOKIE, "ma_key");
    const calls = stubApi({
      [H]: json({ version: "1.2.3" }),
      [R]: json({ status: "not_ready", checks: [{ name: "db", status: "failed", error: "locked" }, { status: "ok" }] }, 503),
    });
    expect(await api.getServerStatus()).toMatchObject({
      liveness: "process-up",
      readiness: "not-ready",
      version: "1.2.3",
      stale: false,
      checks: [
        { name: "db", status: "failed", error: "locked" },
        { name: "unnamed", status: "ok" },
      ],
    });
    expect(calls.map((c) => c.headers.Authorization)).toEqual(["Bearer ma_key", "Bearer ma_key"]);
  });

  it("falls back to the HTTP status when the bodies are unusable", async () => {
    stubApi({ [H]: { status: 200, body: "ok" }, [R]: { status: 200, body: "ok" } });
    expect(await api.getServerStatus()).toMatchObject({ readiness: "ready", version: null, checks: [] });
    stubApi({ [H]: json({}), [R]: { status: 503, body: "" } });
    expect(await api.getServerStatus()).toMatchObject({ readiness: "not-ready", version: null });
  });

  it("keeps readiness unknown when only that probe is lost", async () => {
    stubApi({ [H]: json({ version: "1" }), [R]: offline });
    expect(await api.getServerStatus()).toMatchObject({
      liveness: "process-up",
      readiness: "unknown",
      version: "1",
      stale: false,
    });
  });
});

describe("saveAgentYAML", () => {
  // The target of the PUT comes from the document, so a wrong guess overwrites
  // some other agent.
  it.each([
    ["block style", "kind: Agent\nmetadata:\n  name: my-bot\nspec: {}\n"],
    ["quoted and commented", 'metadata: # who\n  name: "my-bot" # id\n'],
    ["CRLF line endings", "metadata:\r\n  name: my-bot\r\n"],
    ["flow style", "metadata: { tags: x, name: 'my-bot' }\n"],
    ["tab indented", "metadata:\n\tname: my-bot\n"],
    ["after a block scalar that mentions a name", "metadata:\n  description: |\n    name: decoy\n\n  name: my-bot\n"],
    ["after a nested mapping with its own name", "metadata:\n  labels:\n    name: decoy\n  name: my-bot\n"],
  ])("finds metadata.name: %s", async (_label, yaml) => {
    setCookie(AUTH_COOKIE, "ma_key");
    const calls = stubApi({ "PUT /api/v1/agents/my-bot": json({}, 201) });
    expect(await api.saveAgentYAML(yaml)).toEqual({
      ok: true,
      status: "created",
      message: 'Agent "my-bot" created.',
    });
    expect(calls[0].body).toBe(yaml);
    expect(calls[0].headers.Authorization).toBe("Bearer ma_key");
  });

  it.each([
    ["no metadata", "kind: Agent\n"],
    ["a name outside metadata", "metadata:\n  tags: []\nspec:\n  name: other\n"],
    ["a name only inside prose", "metadata:\n  description: >\n    name: decoy\n"],
    ["an invalid name", "metadata:\n  name: ../../etc\n"],
  ])("refuses to write with %s", async (_label, yaml) => {
    const calls = stubApi({});
    expect(await api.saveAgentYAML(yaml)).toMatchObject({ ok: false, status: "error" });
    expect(calls).toEqual([]);
  });

  const YAML = "metadata:\n  name: bot\n";
  const save = (reply: Parameters<typeof stubApi>[0][string]) => {
    stubApi({ "PUT /api/v1/agents/bot": reply });
    return api.saveAgentYAML(YAML);
  };

  it("distinguishes an update", async () => {
    expect(await save(json({}))).toMatchObject({ ok: true, status: "updated" });
  });

  it("returns validator errors on 422", async () => {
    const errors = [{ field: "spec", message: "missing", line: 3 }];
    expect(await save(json({ errors }, 422))).toEqual({
      ok: false,
      status: "error",
      message: "Validation failed.",
      errors,
    });
  });

  it("does not forward an unrecognised error body", async () => {
    expect((await save(apiError(403, "editor role required"))).message).toBe(
      "Server rejected the save (HTTP 403): editor role required",
    );
    expect((await save({ status: 422, body: "<html>10.0.0.7</html>" })).message).toBe(
      "Server rejected the save (HTTP 422).",
    );
  });
});

describe("deleteAgentByName", () => {
  beforeEach(() => {
    vi.spyOn(console, "error").mockImplementation(() => {});
  });

  it("confirms a deletion", async () => {
    stubApi({ "DELETE /api/v1/agents/bot": { status: 204 } });
    expect(await api.deleteAgentByName("bot")).toEqual({ ok: true, message: 'Agent "bot" deleted.' });
  });

  it.each([
    [apiError(403, "SECRET"), "forbidden", /editor role/],
    [apiError(404, "SECRET"), "not_found", /no longer exists/],
    [apiError(500, "SECRET"), "server_error", /HTTP 500/],
    [offline, "unreachable", /unreachable/],
  ])("maps failure %# to a clean message", async (reply, code, message) => {
    stubApi({ "DELETE /api/v1/agents/bot": reply });
    const res = await api.deleteAgentByName("bot");
    expect(res).toMatchObject({ ok: false, code, message: expect.stringMatching(message) });
    expect(res.message).not.toMatch(/SECRET|10\.1\.2\.3/);
  });
});
