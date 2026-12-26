// The editing pages and the shell layout: what they decide on the server, and
// the server actions they hand to the client islands.
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { isValidElement, type ReactElement, type ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AgentEditor, type AgentEditorProps } from "@/app/agents/[name]/edit/AgentEditor";
import EditAgentPage from "@/app/agents/[name]/edit/page";
import AgentDetailPage from "@/app/agents/[name]/page";
import EditorPage from "@/app/editor/page";
import RootLayout from "@/app/layout";
import PipelineEditPage from "@/app/pipelines/[name]/edit/page";
import { PipelineEditor } from "@/app/pipelines/[name]/edit/PipelineEditor";
import PipelineDetailPage from "@/app/pipelines/[name]/page";
import { Shell } from "@/app/Shell";
import { AUTH_COOKIE, SESSION_COOKIE, type PipelineDefinition } from "@/lib/api";

import {
  apiError,
  identity,
  jar,
  json,
  NotFoundSignal,
  offline,
  RedirectSignal,
  renderPage,
  resetServer,
  setCookie,
  stubApi,
  writes,
} from "./serverHarness";

vi.mock("next/headers", async () => (await import("./serverHarness")).headersMock);
vi.mock("next/navigation", async () => (await import("./serverHarness")).navigationMock);
vi.mock("next/cache", async () => (await import("./serverHarness")).cacheMock);

beforeEach(() => {
  resetServer();
  setCookie(AUTH_COOKIE, "ma_abc1_verysecret");
});
afterEach(resetServer);

type Routes = Parameters<typeof stubApi>[0];

/** Find a component in the tree a server page returned, to call the server
 * actions it passes down exactly as the client island would. */
function find<P>(node: ReactNode, type: unknown): ReactElement<P> {
  const queue: ReactNode[] = [node];
  while (queue.length) {
    const n = queue.shift();
    if (Array.isArray(n)) queue.push(...n);
    else if (isValidElement<{ children?: ReactNode }>(n)) {
      if (n.type === type) return n as ReactElement<P>;
      queue.push(n.props.children);
    }
  }
  throw new Error("component not found in page");
}

const UP = {
  "GET /api/v1/health": json({ version: "1.2.3" }),
  "GET /api/v1/ready": json({ status: "ready" }),
};

describe("agent edit page", () => {
  const SOURCE = { status: 200, body: "kind: Agent\n", headers: { ETag: '"r1"' } };
  const pipeline = (name: string, ref: string) => json({ metadata: { name }, spec: { agents: [{ id: "n", ref }] } });
  const base: Routes = {
    ...UP,
    "GET /api/v1/identity": identity({ capabilities: ["agents.write"] }),
    "GET /api/v1/agents/my%20bot": SOURCE,
    "GET /api/v1/agents": json([{ name: "my bot", persistence: "file", file: "bot.yaml" }]),
    "GET /api/v1/pipelines": json([{ name: "uses" }, { name: "other" }]),
    "GET /api/v1/pipelines/uses": pipeline("uses", "my bot"),
    "GET /api/v1/pipelines/other": pipeline("other", "someone-else"),
  };
  const load = async (routes: Routes = {}) => {
    const calls = stubApi({ ...base, ...routes });
    const element = await EditAgentPage({ params: Promise.resolve({ name: "my%20bot" }) });
    return { calls, element };
  };
  const props = async (routes: Routes = {}) => {
    const { calls, element } = await load(routes);
    return { calls, props: find<AgentEditorProps>(element, AgentEditor).props };
  };

  it("hands the editor the source, its revision and its blast radius", async () => {
    expect((await props()).props).toMatchObject({
      name: "my bot",
      original: "kind: Agent\n",
      revision: "r1",
      canWrite: true,
      online: true,
      persistence: "file",
      file: "bot.yaml",
      referencingPipelines: ["uses"],
      pipelinesReadable: true,
    });
  });

  it("withholds writing only when the server says so", async () => {
    expect((await props({ "GET /api/v1/identity": identity() })).props.canWrite).toBe(false);
    expect((await props({ "GET /api/v1/identity": offline })).props.canWrite).toBe(true);
    expect((await props({ "GET /api/v1/identity": apiError(500) })).props.canWrite).toBe(true);
  });

  it("reports unknown rather than a shorter answer when supporting reads fail", async () => {
    expect((await props({ "GET /api/v1/pipelines/other": apiError(500) })).props.pipelinesReadable).toBe(false);
    const { props: p } = await props({
      "GET /api/v1/pipelines": offline,
      "GET /api/v1/agents": offline,
      "GET /api/v1/health": offline,
    });
    expect(p).toMatchObject({ pipelinesReadable: false, persistence: undefined, online: false });
  });

  it("saves under the revision the editor holds", async () => {
    const { props: p, calls } = await props({ "PUT /api/v1/agents/my%20bot": json({ revision: "r2" }) });
    expect(await p.saveAction("new: yaml", "r1")).toMatchObject({ status: "ok", revision: "r2" });
    expect(writes(calls)[0]).toMatchObject({ body: "new: yaml", headers: { "If-Match": '"r1"' } });
  });

  it("validates and reloads through the server", async () => {
    const report = { ok: true, kind: "Agent", errors: [] };
    const { props: p } = await props({ "POST /api/v1/config/validate": json(report) });
    expect(await p.validateAction("x")).toEqual(report);
    expect(await p.reloadAction()).toEqual({ yaml: "kind: Agent\n", revision: "r1" });
    stubApi({ "GET /api/v1/agents/my%20bot": apiError(404) });
    expect(await p.reloadAction()).toBeNull();
    stubApi({ "GET /api/v1/agents/my%20bot": offline });
    expect(await p.reloadAction()).toBeNull();
  });

  it.each([
    [apiError(401), /sign in again/],
    [apiError(500), /returned 500/],
    [offline, /could not be reached/],
  ])("does not show failure %# as a missing agent", async (reply, text) => {
    const { element } = await load({ "GET /api/v1/agents/my%20bot": reply });
    await renderPage(element);
    expect(screen.getByRole("alert")).toHaveTextContent(text);
    expect(screen.getByRole("alert")).toHaveTextContent("Nothing has been changed.");
    expect(screen.queryByText(/No agent named/)).toBeNull();
  });

  it("names a missing agent", async () => {
    const { element } = await load({ "GET /api/v1/agents/my%20bot": apiError(404) });
    await renderPage(element);
    expect(screen.getByText(/No agent named/)).toHaveTextContent("my bot");
  });
});

describe("agent detail page", () => {
  const page = () => AgentDetailPage({ params: Promise.resolve({ name: "bot" }), searchParams: Promise.resolve({}) });

  it("summarises streaming and chaos", async () => {
    stubApi({
      "GET /api/v1/identity": identity(),
      "GET /api/v1/agents/bot": json({
        metadata: { name: "bot", description: "Helps", tags: ["t1"] },
        spec: { behavior: { chaos: { enabled: true }, streaming: { enabled: true, chunk_size: 4 } } },
      }),
    });
    await renderPage(page());
    expect(screen.getByText("chaos active")).toBeInTheDocument();
    expect(screen.getByText("4 tok/chunk")).toBeInTheDocument();
    expect(screen.getByText("t1")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Reload" })).toBeNull();
  });

  it("is a 404 only for a missing agent", async () => {
    stubApi({ "GET /api/v1/agents/bot": apiError(404) });
    await expect(page()).rejects.toBeInstanceOf(NotFoundSignal);
    stubApi({ "GET /api/v1/agents/bot": apiError(500) });
    await expect(page()).rejects.toMatchObject({ status: 500 });
  });
});

describe("config editor page", () => {
  it("validates and saves with the operator's credential", async () => {
    const calls = stubApi({
      "POST /api/v1/config/validate": json({ ok: true, kind: "Agent", errors: [] }),
      "PUT /api/v1/agents/hello-world": json({}, 201),
    });
    await renderPage(EditorPage());
    await userEvent.click(screen.getByRole("button", { name: "Validate" }));
    expect(await screen.findByText("Valid.")).toBeInTheDocument();
    // The result panel can render while the async React transition is still
    // settling. Wait for the actionable control, not just the result text.
    const save = await screen.findByRole("button", { name: "Save" });
    expect(save).toBeEnabled();
    await userEvent.click(save);
    expect(await screen.findByText("Created.")).toBeInTheDocument();
    expect(calls.map((c) => c.headers.Authorization)).toEqual(Array(2).fill("Bearer ma_abc1_verysecret"));
  });

  it("turns an outage into a visible result", async () => {
    stubApi({ "POST /api/v1/config/validate": offline, "PUT /api/v1/agents/hello-world": offline });
    await renderPage(EditorPage());
    await userEvent.click(screen.getByRole("button", { name: "Validate" }));
    expect(await screen.findByText("1 error.")).toBeInTheDocument();
    expect(screen.getByText(/Server unreachable/)).toBeInTheDocument();
    // The result panel can render while the async React transition is still
    // settling. Wait for the actionable control, not just the result text.
    const save = await screen.findByRole("button", { name: "Save" });
    expect(save).toBeEnabled();
    await userEvent.click(save);
    expect(await screen.findByText("Save failed.")).toBeInTheDocument();
  });
});

const definition = (spec: Partial<PipelineDefinition["spec"]> = {}): PipelineDefinition => ({
  apiVersion: "mockagents/v1",
  kind: "Pipeline",
  metadata: { name: "p", description: "Research flow", tags: ["prod"] },
  spec: { topology: "sequential", agents: [{ id: "a", ref: "alpha" }, { id: "b", ref: "be/ta" }], ...spec },
});

describe("pipeline detail page", () => {
  const base: Routes = {
    "GET /api/v1/pipelines/p": json(definition()),
    "GET /api/v1/identity": identity({ capabilities: ["pipelines.run.write"] }),
    "GET /api/v1/agents": json([{ name: "alpha", effective_revision: "sha256:abc" }]),
  };
  const page = () => PipelineDetailPage({ params: Promise.resolve({ name: "p" }) });
  const show = async (routes: Routes = {}) => {
    const calls = stubApi({ ...base, ...routes });
    await renderPage(page());
    return calls;
  };
  const dag = () => screen.getByRole("img").getAttribute("aria-label");

  it("shows the definition and links each node to its agent", async () => {
    await show();
    expect(screen.getByText("Research flow")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "be/ta" })).toHaveAttribute("href", "/agents/be%2Fta");
    expect(screen.getByRole("link", { name: /Edit/ })).toHaveAttribute("href", "/pipelines/p/edit");
  });

  it.each([
    [definition(), "2 agents and 1 edges"],
    [definition({ topology: "parallel", edges: [{ from: "a", to: "b" }] }), "2 agents and 0 edges"],
    [definition({ topology: "graph", edges: [{ from: "b", to: "a" }] }), "2 agents and 1 edges"],
  ])("draws the edges its topology implies (%#)", async (def, label) => {
    await show({ "GET /api/v1/pipelines/p": json(def) });
    expect(dag()).toContain(label);
  });

  it("runs the pipeline on the server with a fresh session", async () => {
    const calls = await show({
      "POST /api/v1/pipelines/p/run": json({ pipeline_name: "p", topology: "sequential", nodes: [], latency: 1 }),
    });
    await userEvent.type(screen.getByLabelText("Input"), "hello");
    await userEvent.click(screen.getByRole("button", { name: /run pipeline/i }));
    await vi.waitFor(() => expect(writes(calls)).toHaveLength(1));
    const [call] = writes(calls);
    expect(JSON.parse(call.body!)).toEqual({ input: "hello", session_id: expect.stringMatching(/.{8,}/) });
    expect(call.headers.Authorization).toBe("Bearer ma_abc1_verysecret");
  });

  it("disables Run only when the server says it is not allowed", async () => {
    await show({ "GET /api/v1/identity": identity() });
    expect(screen.getByRole("button", { name: /run pipeline/i })).toBeDisabled();
  });

  it("still renders when identity and the catalog cannot be read", async () => {
    await show({ "GET /api/v1/identity": apiError(500), "GET /api/v1/agents": offline });
    await userEvent.type(screen.getByLabelText("Input"), "x");
    expect(screen.getByRole("button", { name: /run pipeline/i })).toBeEnabled();
  });

  it("is a 404 for an unknown pipeline and an error for a failed read", async () => {
    stubApi({ "GET /api/v1/pipelines/p": apiError(404) });
    await expect(page()).rejects.toBeInstanceOf(NotFoundSignal);
    stubApi({ "GET /api/v1/pipelines/p": offline });
    await expect(page()).rejects.toBe(offline);
  });
});

describe("pipeline edit page", () => {
  const base: Routes = {
    "GET /api/v1/pipelines/p": json(definition(), 200, { ETag: '"v1"' }),
    "GET /api/v1/agents": json([{ name: "zeta" }, { name: "alpha" }]),
  };
  const page = () => PipelineEditPage({ params: Promise.resolve({ name: "p" }) });
  const props = async (routes: Routes = {}) => {
    const calls = stubApi({ ...base, ...routes });
    return { calls, props: find<React.ComponentProps<typeof PipelineEditor>>(await page(), PipelineEditor).props };
  };

  it("loads the definition with its version and a sorted picker", async () => {
    expect((await props()).props).toMatchObject({
      pipeline: definition(),
      version: "v1",
      agentNames: ["alpha", "zeta"],
    });
    expect((await props({ "GET /api/v1/agents": apiError(403) })).props.agentNames).toEqual([]);
  });

  it("saves this pipeline under the version it is given", async () => {
    const { props: p, calls } = await props({ "PUT /api/v1/pipelines/p": json({}, 200, { ETag: '"v2"' }) });
    expect(await p.saveAction(definition(), "v1")).toEqual({ status: "ok", version: "v2" });
    expect(writes(calls)[0].headers["If-Match"]).toBe('"v1"');
  });

  it("turns a validation outage into an error instead of a pass", async () => {
    const { props: p } = await props({ "POST /api/v1/config/validate": offline });
    expect(await p.validateAction("{}")).toMatchObject({ ok: false, errors: [{ field: "transport" }] });
  });

  it("is a 404 for an unknown pipeline", async () => {
    stubApi({ "GET /api/v1/pipelines/p": apiError(404) });
    await expect(page()).rejects.toBeInstanceOf(NotFoundSignal);
  });
});

describe("root layout", () => {
  const load = async (routes: Routes = {}) => {
    vi.stubEnv("MOCKAGENTS_API_URL", "http://internal-host:9999");
    stubApi({ ...UP, "GET /api/v1/identity": identity({ capabilities: ["audit.read"] }), ...routes });
    const element = await RootLayout({ children: <p>page body</p> });
    return { html: renderToStaticMarkup(element), shell: find<React.ComponentProps<typeof Shell>>(element, Shell).props };
  };

  it("puts server context on the page, and never the full key", async () => {
    const { html, shell } = await load();
    expect(html).toContain("page body");
    expect(html).toContain("ten_acme · admin");
    expect(html).toContain("internal-host:9999");
    expect(html).not.toContain("verysecret");
    expect(shell.capabilities).toEqual(["audit.read"]);
  });

  it("withholds the upstream address and session details from an anonymous visitor", async () => {
    jar.clear();
    const { html, shell } = await load({ "GET /api/v1/identity": apiError(401) });
    expect(html).not.toContain("internal-host");
    expect(html).toContain("withheld until sign-in");
    expect(shell).toMatchObject({ auth: null, capabilities: null });
  });

  it("claims nothing about access while the server is unreachable", async () => {
    vi.stubEnv("NODE_ENV", "production");
    const { html, shell } = await load({ "GET /api/v1/health": offline, "GET /api/v1/identity": offline });
    expect(html).toContain("Server unreachable.");
    expect(html).not.toContain("internal-host");
    expect(shell.auth).toMatchObject({ unreachable: true, role: null });
    expect(shell.capabilities).toBeNull();
  });

  it.each([
    ["dark", "dark"],
    ["light", "light"],
    ['"><script>', "light"],
    [undefined, "light"],
  ])("theme cookie %j renders %s", async (cookie, theme) => {
    if (cookie) setCookie("mockagents-theme", cookie);
    expect((await load()).html).toMatch(new RegExp(`^<html lang="en" data-theme="${theme}">`));
  });

  it("signs out of both credentials, or says why not", async () => {
    setCookie(SESSION_COOKIE, "mas_session");
    const confirmed = json({ status: "session_revoked", session_revocation_confirmed: true });
    const { shell } = await load({ "POST /auth/logout": apiError(500) });
    await expect(shell.logoutAction()).rejects.toEqual(new RedirectSignal("/account?error=server_error"));
    expect(jar.has(SESSION_COOKIE)).toBe(true);
    stubApi({ "POST /auth/logout": confirmed });
    await expect(shell.logoutAction()).rejects.toEqual(new RedirectSignal("/login"));
    expect([...jar.keys()]).toEqual([]);
  });
});

