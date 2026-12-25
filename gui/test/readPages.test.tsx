// The console's read-only server pages.
//
// The rule they share: an outage, a refusal, a disabled feature and an empty
// result are four different facts, and none may be rendered as another.
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import AuditPage from "@/app/audit/page";
import CostsPage from "@/app/costs/page";
import LogDetailPage from "@/app/logs/[id]/page";
import LogsPage from "@/app/logs/page";
import type { LogsConsoleProps } from "@/app/logs/LogsConsole";
import NotFound from "@/app/not-found";
import OverviewPage from "@/app/overview/page";
import HomePage from "@/app/page";
import PipelinesPage from "@/app/pipelines/page";
import ReportsPage from "@/app/reports/page";
import { ERROR_MESSAGES, GENERIC_ERROR_MESSAGE } from "@/lib/errors";

import {
  apiError,
  identity,
  json,
  NotFoundSignal,
  offline,
  redirectedTo,
  renderPage,
  resetServer,
  revalidated,
  searchOf,
  stubApi,
  writes,
} from "./serverHarness";

vi.mock("next/headers", async () => (await import("./serverHarness")).headersMock);
vi.mock("next/navigation", async () => (await import("./serverHarness")).navigationMock);
vi.mock("next/cache", async () => (await import("./serverHarness")).cacheMock);

beforeEach(resetServer);
afterEach(() => {
  resetServer();
  vi.useRealTimers();
});

const local = identity({ mode: "local", authenticated: false, role: null, tenant_id: undefined, capabilities: ["agents.write"] });
const NOW = new Date("2026-12-24T12:00:00.000Z");

/** The label/value pairs of the page's stat tiles or definition lists. */
const dd = (term: string) => screen.getByText(term, { selector: "dt" }).nextElementSibling as HTMLElement;

describe("audit page", () => {
  const AUDIT = "GET /api/v1/audit";
  const show = async (reply: Parameters<typeof stubApi>[0][string], kind?: string) => {
    const calls = stubApi({ [AUDIT]: reply });
    await renderPage(AuditPage({ searchParams: Promise.resolve({ kind }) }));
    return calls;
  };
  const event = (over: object = {}) => ({
    id: 1,
    timestamp: "2026-12-01T00:00:00Z",
    kind: "api_key.rotated",
    actor: { name: "root", role: "platform", remote_ip: "10.0.0.9" },
    target: "key_1",
    details: '{"self":true,"old_prefix":"ma_old"}',
    ...over,
  });

  it("renders actor, target and flattened details", async () => {
    const calls = await show(json([event()]));
    expect(calls[0].query).toEqual({ limit: "200" });
    const row = screen.getByText("key_1").closest("tr")!;
    expect(row).toHaveTextContent("platform · 10.0.0.9");
    expect(row).toHaveTextContent("self=true old_prefix=ma_old");
    expect(within(row).getByText("api_key.rotated")).toHaveClass("badge-info");
    expect(screen.getByRole("link", { name: "all" })).toHaveClass("active");
  });

  it("tolerates anonymous actors, odd details and unknown kinds", async () => {
    await show(
      json([
        event({ id: 1, actor: { name: "anonymous" }, target: "", details: "" }),
        event({ id: 2, kind: "future.kind", target: "t2", details: "plain text", timestamp: "not a date" }),
        event({ id: 3, target: "t3", details: "{}", actor: { name: "ci" } }),
      ]),
    );
    expect(screen.getByText("anonymous")).toBeInTheDocument();
    const future = screen.getByText("t2").closest("tr")!;
    expect(future).toHaveTextContent("plain text");
    expect(future).toHaveTextContent("not a date");
    expect(within(future).getByText("future.kind")).toHaveClass("badge-secondary");
  });

  it("filters on the server and marks the active filter", async () => {
    const calls = await show(json([]), "auth.denied");
    expect(calls[0].query).toEqual({ limit: "200", kind: "auth.denied" });
    expect(screen.getByRole("link", { name: "auth.denied" })).toHaveClass("active");
    expect(screen.getByText("No audit events match this filter.")).toBeInTheDocument();
  });

  it("still applies a kind this build does not know, and says so", async () => {
    const calls = await show(json([]), "future.kind");
    expect(calls[0].query.kind).toBe("future.kind");
    expect(screen.getByRole("note")).toHaveTextContent("not in this build's event taxonomy");
    expect(screen.getByText(/No audit events of kind "future.kind"/)).toBeInTheDocument();
  });

  it("distinguishes a refusal from a failure", async () => {
    await show(apiError(403));
    expect(screen.getByText("Admin access required.")).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
  });

  it.each([
    [apiError(500, "db locked"), /500 db locked/],
    [offline, /unknown error/],
  ])("reports failure %# without leaking the host or claiming no access", async (reply, text) => {
    await show(reply);
    expect(screen.getByText("Could not load audit events.").parentElement).toHaveTextContent(text);
    expect(screen.queryByText("Admin access required.")).toBeNull();
    expect(document.body).not.toHaveTextContent("10.1.2.3");
  });
});

describe("costs page", () => {
  const COSTS = "GET /api/v1/costs";
  const costs = (over: object = {}) =>
    json({
      window: {},
      total_requests: 12,
      total_prompt_tokens: 3400,
      total_completion_tokens: 560,
      total_cost_usd: 0.00234,
      by_model: [
        { key: "gpt-4o", requests: 9, cost_usd: 0.002 },
        { key: "(unknown)", requests: 3, cost_usd: 0 },
      ],
      by_agent: [],
      ...over,
    });
  const show = async (reply: Parameters<typeof stubApi>[0][string], window?: string) => {
    vi.useFakeTimers({ now: NOW, toFake: ["Date"] });
    const calls = stubApi({ [COSTS]: reply });
    await renderPage(CostsPage({ searchParams: Promise.resolve({ window }) }));
    return calls;
  };

  it.each([
    ["24h", "2026-12-23T12:00:00.000Z"],
    ["30d", "2026-11-24T12:00:00.000Z"],
    [undefined, "2026-12-17T12:00:00.000Z"],
    ["9999y", "2026-12-17T12:00:00.000Z"],
  ])("window %s reads since %s", async (window, since) => {
    const calls = await show(costs(), window);
    expect(calls[0].query).toEqual({ since, limit: "1000" });
  });

  it("never prices an unknown model at $0", async () => {
    await show(costs());
    expect(screen.getByText("$0.0023")).toBeInTheDocument();
    expect(screen.getByText("(unknown)").closest("tr")).toHaveTextContent(/unknown$/);
    expect(screen.getByText(/3 requests could not be attributed/)).toBeInTheDocument();
    expect(screen.getByText("gpt-4o").closest("tr")).toHaveTextContent("$0.0020");
    expect(screen.getByText("No data in the current window.")).toBeInTheDocument();
    expect(screen.queryByText(/may be a partial sum/)).toBeNull();
  });

  it("warns when the scan reached its cap", async () => {
    await show(costs({ total_requests: 1000 }));
    expect(screen.getByText(/may be a partial sum/)).toBeInTheDocument();
  });

  it("separates disabled logging from a failure", async () => {
    await show(apiError(503));
    expect(screen.getByText(/requires the interaction log store/)).toBeInTheDocument();
  });

  it.each([apiError(500), offline])("reports failure %#", async (reply) => {
    await show(reply);
    expect(screen.getByText("Could not load costs.")).toBeInTheDocument();
    expect(screen.queryByText(/requires the interaction log store/)).toBeNull();
  });
});

describe("logs page", () => {
  const LOGS = "GET /api/v1/logs";
  const load = async (routes: Parameters<typeof stubApi>[0], q: Record<string, string | string[]> = {}) => {
    const calls = stubApi(routes);
    const element = await LogsPage({ searchParams: Promise.resolve(q) });
    return { calls, element, props: element.props as LogsConsoleProps };
  };
  const ok = { [LOGS]: json([{ id: 3 }, { id: 2 }, { id: 1 }]), "GET /api/v1/agents": json([{ name: "a" }, { name: "b" }]) };

  it("reads metadata only, under the URL's allowlisted filters", async () => {
    const { calls, props } = await load(ok, { agent: ["a", "b"], session_id: "s1", limit: "50", fields: "all", evil: "1" });
    expect(calls.find((c) => c.path === "/api/v1/logs")!.query).toEqual({
      limit: "50",
      agent: "a",
      session_id: "s1",
      fields: "meta",
    });
    expect(props.agents).toEqual(["a", "b"]);
    expect(props.window.rows.map((r) => r.id)).toEqual([3, 2, 1]);
  });

  it("recovers only rows newer than the last one seen, still without bodies", async () => {
    const { calls, props } = await load(ok, { agent: "a" });
    expect((await props.recoverAction!(1, 25)).map((r) => r.id)).toEqual([3, 2]);
    expect(calls.at(-1)!.query).toEqual({ limit: "25", agent: "a", fields: "meta" });
    expect(await props.recoverAction!(null, 25)).toHaveLength(3);
  });

  it("reveals the bodies of one row, and nothing else about it", async () => {
    const { calls, props } = await load({
      ...ok,
      "GET /api/v1/logs/3": json({ id: 3, request_body: "in", response_body: "out", agent_name: "a" }),
      "GET /api/v1/logs/4": apiError(404),
    });
    expect(await props.revealAction!(3)).toEqual({ request: "in", response: "out" });
    expect(calls.at(-1)!.path).toBe("/api/v1/logs/3");
    expect(await props.revealAction!(4)).toBeNull();
  });

  it.each([
    [apiError(401), /sign in again/],
    [apiError(503), /logging disabled/],
    [apiError(500), /returned 500/],
    [offline, /could not be reached/],
  ])("never renders failure %# as no traffic", async (reply, text) => {
    const { element } = await load({ ...ok, [LOGS]: reply });
    await renderPage(element);
    expect(screen.getByRole("alert")).toHaveTextContent(text);
  });
});

describe("log detail page", () => {
  const LOG = "GET /api/v1/logs/7";
  const page = (id = "7") => LogDetailPage({ params: Promise.resolve({ id }) });
  const row = (over: object = {}) =>
    json({
      id: 7,
      timestamp: "2026-12-01T00:00:00Z",
      agent_name: "bot/1",
      session_id: "s&1",
      request_method: "POST",
      request_path: "/v1/chat/completions",
      response_status: 200,
      latency_ms: 12,
      prompt_tokens: 5,
      completion_tokens: 0,
      cost_usd: 0.0000123,
      response_body: '{"a":1}',
      request_body: "not json",
      ...over,
    });
  const show = async (reply: Parameters<typeof stubApi>[0][string]) => {
    stubApi({ [LOG]: reply });
    return renderPage(page());
  };

  it("shows the interaction and links to its agent and session", async () => {
    const { container } = await show(row());
    expect(dd("Status")).toHaveTextContent("200");
    expect(dd("Latency")).toHaveTextContent("12.0 ms");
    expect(dd("Tokens")).toHaveTextContent("5 prompt · 0 completion");
    expect(dd("Estimated cost")).toHaveTextContent("$0.000012");
    expect(screen.getByRole("link", { name: "bot/1" })).toHaveAttribute("href", "/agents/bot%2F1");
    expect(screen.getByRole("link", { name: "s&1" })).toHaveAttribute("href", "/logs?session_id=s%261");
    const bodies = [...container.querySelectorAll("pre")].map((p) => p.textContent);
    expect(bodies).toEqual(['{\n  "a": 1\n}', "not json"]);
    expect(screen.queryByRole("note")).toBeNull();
  });

  it("flags engine errors, injected faults and clipped bodies", async () => {
    await show(
      row({
        error: "template failed",
        chaos_action: "error",
        chaos_source: "agent",
        chaos_seed: 0,
        chaos_rate: 0.5,
        truncated: true,
      }),
    );
    const notes = screen.getAllByRole("note").map((n) => n.textContent);
    expect(notes[0]).toContain("template failed");
    expect(notes[1]).toMatch(/Fault injected: error.*source agent, seed 0, rate 0\.5/);
    expect(notes[2]).toContain("clipped");
  });

  it("marks missing values as missing", async () => {
    const { container } = await show(
      json({ id: 7, timestamp: "whenever", agent_name: "", latency_ms: undefined, response_body: "" }),
    );
    expect(dd("Time")).toHaveTextContent("whenever");
    for (const term of ["Agent", "Status", "Latency", "Scenario", "Session"]) expect(dd(term)).toHaveTextContent("—");
    expect(container.querySelectorAll("pre")).toHaveLength(1);
    expect(container.querySelector("pre")).toHaveTextContent("(empty)");
  });

  it("is a 404 for a missing row or a non-numeric id", async () => {
    stubApi({ [LOG]: apiError(404) });
    await expect(page()).rejects.toBeInstanceOf(NotFoundSignal);
    await expect(page("abc")).rejects.toBeInstanceOf(NotFoundSignal);
  });

  it.each([apiError(500), offline])("reports failure %# rather than a 404", async (reply) => {
    await show(reply);
    expect(screen.getByText("Could not load this log entry.")).toBeInTheDocument();
  });
});

describe("home page", () => {
  const page = (q: Record<string, string> = {}) => HomePage({ searchParams: Promise.resolve(q) });
  const agent = (name: string) => ({ name, model: "m", protocol: "openai-chat", scenario_count: 2, tool_count: 1 });
  const base = {
    "GET /api/v1/agents": json([agent("alpha"), agent("beta")]),
    "GET /api/v1/health": json({ status: "ok", version: "1.2.3" }),
    "GET /api/v1/identity": local,
  };
  const show = async (routes: Parameters<typeof stubApi>[0] = {}, q = {}) => {
    vi.stubEnv("MOCKAGENTS_API_URL", "http://internal-host:9999");
    const calls = stubApi({ ...base, ...routes });
    const view = await renderPage(page(q));
    return { calls, view };
  };

  it("summarises the catalog", async () => {
    await show();
    expect(screen.getByRole("heading", { name: "alpha" })).toBeInTheDocument();
    const stat = (label: string) => screen.getByText(label).parentElement!.parentElement!;
    expect(stat("Scenarios")).toHaveTextContent("4");
    expect(stat("Server")).toHaveTextContent("onlinev1.2.3");
    expect(screen.getByText("internal-host:9999")).toBeInTheDocument();
  });

  it("hides the upstream address from an anonymous multi-tenant visitor", async () => {
    vi.stubEnv("NODE_ENV", "production");
    const { view } = await show({ "GET /api/v1/identity": apiError(401) });
    expect(view.container.innerHTML).not.toContain("internal-host");
  });

  it("offers New agent only to a credential that can write", async () => {
    let { view } = await show();
    expect(screen.getByRole("link", { name: /New agent/ })).toHaveAttribute("href", "/editor");
    view.unmount();
    ({ view } = await show({ "GET /api/v1/identity": identity({ role: "viewer", capabilities: ["agents.read"] }) }));
    expect(screen.queryByRole("link", { name: /New agent/ })).toBeNull();
    expect(screen.getByText(/New agent/)).toHaveAttribute("aria-disabled", "true");
    view.unmount();
    // A failed probe is not a refusal: let the server answer.
    await show({ "GET /api/v1/identity": offline });
    expect(screen.getByRole("link", { name: /New agent/ })).toBeInTheDocument();
  });

  it("does not show a read failure as an empty catalog", async () => {
    await show({ "GET /api/v1/agents": offline, "GET /api/v1/health": offline });
    expect(screen.getByText("MockAgents server unreachable.")).toBeInTheDocument();
    expect(screen.queryByText(/No agents loaded/)).toBeNull();
  });

  it("names an empty catalog", async () => {
    await show({ "GET /api/v1/agents": json([]) });
    expect(screen.getByText(/No agents loaded/)).toBeInTheDocument();
  });

  const confirmDelete = async () => {
    await userEvent.click(screen.getByTitle(/Delete.*alpha/));
    const dialog = screen.getByRole("dialog");
    await userEvent.type(within(dialog).getByRole("textbox"), "alpha");
    await userEvent.click(within(dialog).getByRole("button", { name: /delete/i }));
  };

  it("deletes a confirmed agent and announces it", async () => {
    const { calls, view } = await show({ "DELETE /api/v1/agents/alpha": { status: 204 } });
    await confirmDelete();
    const to = await redirectedTo();
    expect(to).toBe("/?deleted=alpha");
    expect(writes(calls)).toHaveLength(1);
    expect(revalidated).toEqual(["/"]);
    view.unmount();
    await show({}, searchOf(to));
    expect(screen.getByRole("status")).toHaveTextContent("alpha has stopped serving");
  });

  it("reports a refused delete", async () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    const { view } = await show({ "DELETE /api/v1/agents/alpha": apiError(403) });
    await confirmDelete();
    const to = await redirectedTo();
    expect(to).toBe("/?error=forbidden");
    expect(revalidated).toEqual([]);
    view.unmount();
    await show({}, searchOf(to));
    expect(screen.getByRole("alert")).toHaveTextContent(`Not deleted. ${ERROR_MESSAGES.forbidden}`);
  });

  it("does not print text supplied by the link", async () => {
    await show({}, { deleted: "Call 555-0100 now", error: "Call 555-0100 now" });
    expect(screen.queryByRole("status")).toBeNull();
    expect(screen.getByRole("alert")).toHaveTextContent(GENERIC_ERROR_MESSAGE);
    expect(document.body).not.toHaveTextContent("555-0100");
  });
});

describe("overview page", () => {
  const base = {
    "GET /api/v1/health": json({ version: "1.2.3" }),
    "GET /api/v1/ready": json({ status: "ready", checks: [{ name: "db", status: "ok" }] }),
    "GET /api/v1/identity": local,
    "GET /api/v1/agents": json([{ name: "a" }]),
    "GET /api/v1/pipelines": json([{ name: "p" }]),
    "GET /api/v1/logs": json([{ id: 1 }]),
  };
  const show = async (routes: Parameters<typeof stubApi>[0] = {}) => {
    vi.stubEnv("MOCKAGENTS_API_URL", "http://mock.test:8080");
    const calls = stubApi({ ...base, ...routes });
    await renderPage(OverviewPage());
    return calls;
  };
  const card = (title: string) => screen.getByRole("heading", { name: title }).closest(".card") as HTMLElement;

  it("describes a ready local server", async () => {
    const calls = await show();
    expect(screen.getByText("Process up")).toBeInTheDocument();
    expect(screen.getByText("db: ok")).toBeInTheDocument();
    expect(screen.getByText(/local mode · unauthenticated/)).toBeInTheDocument();
    expect(screen.getByLabelText("base URL")).toHaveValue("http://mock.test:8080/v1");
    expect(screen.getByText("1 agent definition loaded and serving.")).toBeInTheDocument();
    expect(card("Pipelines")).toHaveTextContent("1 pipeline registered.");
    expect(card("First-run checklist")).toHaveTextContent("3 of 4 complete");
    expect(screen.getByRole("link", { name: "Investigate requests" })).toHaveAttribute("href", "/logs");
    expect(screen.queryByRole("alert")).toBeNull();
    // One row answers "any traffic?"; the page must not pull the window.
    expect(calls.find((c) => c.path === "/api/v1/logs")!.query).toEqual({ limit: "1" });
  });

  it("names the tenant of an authenticated caller", async () => {
    await show({ "GET /api/v1/identity": identity() });
    expect(screen.getByText("authenticated · ten_acme")).toBeInTheDocument();
  });

  it("separates not-ready from an empty install", async () => {
    await show({
      "GET /api/v1/ready": json({ status: "not_ready", checks: [{ name: "db", status: "failed", error: "locked" }] }, 503),
    });
    expect(screen.getByRole("alert")).toHaveTextContent(/up but not ready.*db.*not an empty install/);
    expect(screen.getByText("Not ready")).toBeInTheDocument();
  });

  it("reports every unreadable part as unknown when the server is down", async () => {
    await show(Object.fromEntries(Object.keys(base).map((k) => [k, offline])));
    expect(screen.getByText("Unreachable")).toBeInTheDocument();
    expect(screen.getByText("cannot verify while unreachable")).toBeInTheDocument();
    expect(screen.getByText("identity unknown")).toBeInTheDocument();
    expect(card("Point an SDK at this server")).toHaveTextContent("The server could not be reached. This is not an empty install");
    expect(card("Pipelines")).toHaveTextContent("This is unknown, not zero.");
    expect(card("Recent activity")).toHaveTextContent("is unknown — not none");
    expect(screen.queryByText(/No agents loaded|No interactions captured/)).toBeNull();
  });

  it("keeps one failed read from blanking the others", async () => {
    await show({ "GET /api/v1/agents": apiError(500) });
    expect(card("Point an SDK at this server")).toHaveTextContent("The server returned 500.");
    expect(card("Pipelines")).toHaveTextContent("1 pipeline registered.");
  });

  it("names genuinely empty states", async () => {
    await show({
      "GET /api/v1/agents": json([]),
      "GET /api/v1/pipelines": json([]),
      "GET /api/v1/logs": json([]),
      "GET /api/v1/ready": json({}),
    });
    expect(card("Point an SDK at this server")).toHaveTextContent("No agents loaded.");
    expect(card("Pipelines")).toHaveTextContent("Seed one from the documented starter");
    expect(card("Recent activity")).toHaveTextContent("No interactions captured yet.");
    expect(screen.getByText("no checks reported")).toBeInTheDocument();
  });

  it("distinguishes pipelines that are not enabled from none", async () => {
    await show({ "GET /api/v1/pipelines": apiError(404) });
    expect(card("Pipelines")).toHaveTextContent("Pipelines are not enabled on this server.");
  });
});

describe("pipelines page", () => {
  const show = async (reply: Parameters<typeof stubApi>[0][string]) => {
    stubApi({ "GET /api/v1/pipelines": reply });
    await renderPage(PipelinesPage());
  };

  it("lists pipelines", async () => {
    await show(json([{ name: "a b", description: "does it", topology: "graph", agent_count: 3, edge_count: 2 }]));
    const link = screen.getByRole("link", { name: /a b/ });
    expect(link).toHaveAttribute("href", "/pipelines/a%20b");
    expect(link).toHaveTextContent("3 agents · 2 edges");
    expect(link).toHaveTextContent("does it");
  });

  it.each([
    [json([]), "No pipelines registered."],
    [apiError(404), "Pipelines are not enabled on this server."],
    [apiError(500), "Server error."],
    [offline, "Server error."],
  ])("tells outcome %# apart", async (reply, text) => {
    await show(reply);
    const all = ["No pipelines registered.", "Pipelines are not enabled on this server.", "Server error."];
    expect(all.filter((t) => screen.queryByText(t))).toEqual([text]);
  });
});

describe("reports page", () => {
  const base = {
    "GET /api/v1/health": json({ version: "1.2.3" }),
    "GET /api/v1/ready": json({ status: "ready" }),
    "GET /api/v1/identity": identity({ role: "viewer" }),
    "GET /api/v1/logs": json([{ id: 1, timestamp: "2026-12-24T00:00:00Z", agent_name: "a", latency_ms: 1 }]),
    "GET /api/v1/costs": json({
      window: {},
      total_requests: 1,
      total_prompt_tokens: 1,
      total_completion_tokens: 1,
      total_cost_usd: 0.5,
      by_model: [],
      by_agent: [],
    }),
  };
  const show = async (routes: Parameters<typeof stubApi>[0] = {}, window?: string) => {
    vi.useFakeTimers({ now: NOW, toFake: ["Date"] });
    vi.stubEnv("MOCKAGENTS_API_URL", "http://mock.test:8080");
    const calls = stubApi({ ...base, ...routes });
    await renderPage(ReportsPage({ searchParams: Promise.resolve({ window }) }));
    return calls;
  };

  it("states the scope it actually loaded", async () => {
    const calls = await show({}, "1h");
    const since = "2026-12-24T11:00:00.000Z";
    expect(calls.find((c) => c.path === "/api/v1/logs")!.query).toEqual({ since, limit: "500" });
    expect(calls.find((c) => c.path === "/api/v1/costs")!.query).toEqual({ since, limit: "1000" });
    expect(dd("window")).toHaveTextContent(`${since} → now (last 1h)`);
    expect(dd("interactions loaded")).toHaveTextContent("1 of a 500-row read");
    expect(dd("tenant / role")).toHaveTextContent("ten_acme · viewer");
    expect(dd("server version")).toHaveTextContent("1.2.3");
    expect(screen.getByText("$0.5000")).toBeInTheDocument();
    expect(dd("partial sum")).toHaveTextContent("no cap reached");
    expect(screen.getByRole("button", { name: /Download JSON/ })).toBeInTheDocument();
  });

  it("defaults to 24h and names local mode", async () => {
    const calls = await show({ "GET /api/v1/identity": local }, "bogus");
    expect(calls.find((c) => c.path === "/api/v1/logs")!.query.since).toBe("2026-12-23T12:00:00.000Z");
    expect(dd("tenant / role")).toHaveTextContent("local mode · unauthenticated");
  });

  it.each([
    [apiError(503), "The server returned 503."],
    [offline, "The server could not be reached."],
  ])("exports nothing from failed read %#", async (reply, text) => {
    await show({ "GET /api/v1/logs": reply });
    expect(screen.getByRole("alert")).toHaveTextContent(text);
    expect(screen.queryByRole("button", { name: /Download/ })).toBeNull();
  });

  it.each([apiError(503), apiError(500), offline])("makes no cost claim without costs (%#)", async (reply) => {
    await show({ "GET /api/v1/costs": reply, "GET /api/v1/identity": offline });
    expect(screen.getByText("Cost aggregation is not available.")).toBeInTheDocument();
    expect(screen.queryByText(/^\$/)).toBeNull();
    expect(dd("tenant / role")).toHaveTextContent("unknown · unknown");
  });
});

it("the not-found page leads back to the catalog", async () => {
  await renderPage(NotFound());
  expect(screen.getByRole("link")).toHaveAttribute("href", "/");
});
