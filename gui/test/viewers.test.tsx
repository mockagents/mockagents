// Presentational components with their own logic: the DAG layout, the agent
// tabs, the copy field, the evidence export and the YAML editor.
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { AgentTabs } from "@/app/agents/[name]/AgentTabs";
import { YamlEditor } from "@/app/editor/YamlEditor";
import { CopyField } from "@/app/overview/CopyField";
import { DAGViewer } from "@/app/pipelines/[name]/DAGViewer";
import { ReportExport } from "@/app/reports/ReportExport";
import type { InteractionLog, SaveResult, ValidateResult } from "@/lib/api";
import type { BuildReportInput } from "@/lib/report";

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("DAGViewer", () => {
  const agents = (...ids: string[]) => ids.map((id) => ({ id, ref: `${id}-ref` }));
  const at = (id: string) =>
    /translate\((\d+), (\d+)\)/.exec(screen.getByText(id).closest("g")!.getAttribute("transform")!)!.slice(1).map(Number);
  const paths = (c: HTMLElement) => c.querySelectorAll(".dag-edges path");

  it("explains a pipeline with no agents", () => {
    const { container } = render(<DAGViewer topology="graph" agents={[]} edges={[]} />);
    expect(container).toHaveTextContent("This pipeline has no agents.");
    expect(container.querySelector("svg")).toBeNull();
  });

  it("places a node after its longest path, not its shortest", () => {
    const { container } = render(
      <DAGViewer
        topology="graph"
        agents={agents("a", "b", "c")}
        edges={[
          { from: "a", to: "c", when_contains: "skip" },
          { from: "a", to: "b" },
          { from: "b", to: "c" },
        ]}
      />,
    );
    expect([at("a"), at("b"), at("c")]).toEqual([[32, 32], [272, 32], [512, 32]]);
    expect(paths(container)).toHaveLength(3);
    expect(screen.getByText(/when contains/)).toHaveTextContent("when contains “skip”");
    expect(screen.getByRole("img", { name: "Pipeline DAG with 3 agents and 3 edges" })).toBeInTheDocument();
  });

  it("stacks siblings and parallel agents", () => {
    const { unmount } = render(
      <DAGViewer topology="graph" agents={agents("a", "b", "c")} edges={[{ from: "a", to: "b" }, { from: "a", to: "c" }]} />,
    );
    expect([at("b"), at("c")]).toEqual([[272, 32], [272, 112]]);
    unmount();
    render(<DAGViewer topology="parallel" agents={agents("a", "b")} edges={[]} />);
    expect([at("a"), at("b")]).toEqual([[32, 32], [32, 112]]);
  });

  it("still draws every node of a cycle, and skips dangling edges", () => {
    const { container } = render(
      <DAGViewer
        topology="graph"
        agents={agents("a", "b")}
        edges={[{ from: "a", to: "b" }, { from: "b", to: "a" }, { from: "a", to: "ghost" }]}
      />,
    );
    expect(screen.getByText("a")).toBeInTheDocument();
    expect(screen.getByText("b")).toBeInTheDocument();
    expect(paths(container)).toHaveLength(2);
  });
});

describe("AgentTabs", () => {
  const definition = {
    metadata: { name: "bot" },
    spec: {
      protocol: "openai-chat-completions",
      model: "gpt-4o",
      systemPrompt: "  Be nice.  ",
      tools: [
        {
          name: "lookup",
          description: "Finds things",
          parameters: { properties: { id: {}, region: {} } },
          responses: [
            { match: { id: "1" }, response: { ok: true } },
            { default: true, error: { message: "boom" } },
          ],
        },
        { name: "bare" },
      ],
      behavior: {
        scenarios: [
          { name: "greet", match: { content_contains: "hi" }, response: { content: "Hello" } },
          { name: "order", match: { content_regex: "#\\d+" }, response: { content: "Found" } },
          { name: "default", response: {} },
        ],
        streaming: { enabled: true, chunk_size: 3, chunk_delay_ms: 20 },
        chaos: {
          enabled: true,
          latency: { distribution: "uniform", min_ms: 5, max_ms: 50 },
          errors: { rate: 0.25, status_codes: [500, 503], message: "injected" },
          rate_limit: { requests: 10, window_ms: 1000 },
        },
      },
    },
  };
  const open = (name: RegExp) => fireEvent.click(screen.getByRole("button", { name }));
  const dd = (term: string) => screen.getByText(term, { selector: "dt" }).nextElementSibling;

  it("opens on an overview of the definition", () => {
    render(<AgentTabs definition={definition} name="bot" />);
    expect(screen.getByText("Be nice.")).toBeInTheDocument();
    expect(dd("model")).toHaveTextContent("gpt-4o");
    expect(dd("streaming")).toHaveTextContent("enabled");
    expect(dd("chaos")).toHaveTextContent("active");
    expect(screen.getByRole("button", { name: /Scenarios/ })).toHaveTextContent("3");
    expect(screen.getByRole("button", { name: /Tools/ })).toHaveTextContent("2");
  });

  it("describes how each scenario matches", () => {
    render(<AgentTabs definition={definition} name="bot" />);
    open(/Scenarios/);
    const cards = [...document.querySelectorAll(".card")].map((c) => c.textContent);
    expect(cards[0]).toMatch(/greet.*content_contains "hi".*Hello/);
    expect(cards[1]).toMatch(/order.*content_regex \/#\\d\+\/.*Found/);
    expect(cards[2]).toMatch(/default.*fallback · matches everything.*\(no content\)/);
    expect(screen.getByText("default")).toHaveClass("badge-secondary");
    expect(screen.getByText("greet")).toHaveClass("badge-default");
  });

  it("shows tool parameters and canned responses, errors apart", () => {
    render(<AgentTabs definition={definition} name="bot" />);
    open(/Tools/);
    const card = screen.getByRole("heading", { name: "lookup" }).closest(".card") as HTMLElement;
    expect(card).toHaveTextContent("2 responses");
    expect(within(card).getByText("region")).toHaveClass("tag");
    const rows = within(card).getAllByRole("row").slice(1).map((r) => r.textContent);
    expect(rows).toEqual(['{"id":"1"}response{"ok":true}', 'defaulterror{"message":"boom"}']);
    expect(screen.getByRole("heading", { name: "bare" }).closest(".card")).toHaveTextContent("none");
  });

  it("shows only the fault classes that are configured", () => {
    const { unmount } = render(<AgentTabs definition={definition} name="bot" />);
    open(/Chaos/);
    expect(dd("rate")).toHaveTextContent("25%");
    expect(dd("status_codes")).toHaveTextContent("500, 503");
    expect(dd("max_ms")).toHaveTextContent("50");
    expect(dd("window_ms")).toHaveTextContent("1000");
    unmount();
    render(<AgentTabs definition={{ spec: { behavior: { chaos: { enabled: true, latency: { min_ms: 1 } } } } }} name="x" />);
    open(/Chaos/);
    expect(screen.getByText("Latency")).toBeInTheDocument();
    expect(screen.queryByText("Errors")).toBeNull();
    expect(screen.queryByText("Rate limit")).toBeNull();
  });

  it("shows streaming settings and the raw definition", () => {
    render(<AgentTabs definition={definition} name="bot" />);
    open(/Streaming/);
    expect(dd("chunk_size")).toHaveTextContent("3 tokens");
    expect(dd("chunk_delay_ms")).toHaveTextContent("20 ms");
    open(/Definition/);
    expect(JSON.parse(document.querySelector("pre")!.textContent!)).toEqual(definition);
  });

  it("survives a malformed definition", () => {
    render(<AgentTabs definition={{ spec: { tools: "x", behavior: [] } }} name="x" />);
    expect(dd("model")).toHaveTextContent("—");
    const empty: Array<[RegExp, RegExp]> = [
      [/Scenarios/, /No scenarios declared/],
      [/Tools/, /declares no tools/],
      [/Chaos/, /disabled for this agent/],
      [/Streaming/, /Streaming is disabled/],
    ];
    for (const [tab, text] of empty) {
      open(tab);
      expect(screen.getByText(text)).toBeInTheDocument();
    }
  });
});

describe("CopyField", () => {
  it("copies the value, says so, then returns to the hint", async () => {
    vi.useFakeTimers();
    const writeText = vi.fn(async (_t: string) => {});
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    render(<CopyField label="base URL" value="http://x/v1" hint="Any string." />);
    expect(screen.getByRole("status")).toHaveTextContent("Any string.");
    await act(async () => fireEvent.click(screen.getByRole("button", { name: "Copy" })));
    expect(writeText).toHaveBeenCalledWith("http://x/v1");
    expect(screen.getByRole("status")).toHaveTextContent("Copied to clipboard.");
    act(() => vi.advanceTimersByTime(2000));
    expect(screen.getByRole("status")).toHaveTextContent("Any string.");
  });

  it.each([
    ["denied", { clipboard: { writeText: async () => Promise.reject(new Error("denied")) } }],
    ["absent (insecure origin)", {}],
  ])("never claims success when the clipboard is %s", async (_label, nav) => {
    vi.stubGlobal("navigator", nav);
    render(<CopyField label="base URL" value="http://x/v1" />);
    await act(async () => fireEvent.click(screen.getByRole("button", { name: "Copy" })));
    expect(screen.getByRole("status")).toHaveTextContent(/copy it manually/);
  });

  it("selects the value on focus for a manual copy", () => {
    render(<CopyField label="base URL" value="http://x/v1" />);
    const input = screen.getByLabelText<HTMLInputElement>("base URL");
    fireEvent.focus(input);
    expect([input.selectionStart, input.selectionEnd]).toEqual([0, 11]);
  });
});

describe("ReportExport", () => {
  const row = (over: Partial<InteractionLog>): InteractionLog => ({
    id: 1,
    timestamp: "2026-12-24T00:00:00Z",
    agent_name: "bot",
    protocol: "openai",
    request: null,
    response: null,
    latency_ms: 1,
    ...over,
  });
  const input: Omit<BuildReportInput, "includeBodies"> = {
    rows: [
      row({ request_body: "sk-captured-secret", response_body: "<script>x</script>" }),
      row({ id: 2, response_body: "partial", truncated: true }),
    ],
    window: { since: null, until: null, limit: 10, offset: 0 },
    mayHaveMore: false,
    pagingStable: true,
    costs: null,
    costScanLimit: 10,
    source: "http://x",
    serverVersion: "1",
    tenantId: null,
    mode: "local",
    role: null,
  };

  /** Click an export button and return the file the browser would save. */
  async function exported(button: string) {
    let blob!: Blob;
    let name = "";
    URL.createObjectURL = (b: Blob | MediaSource) => {
      blob = b as Blob;
      return "blob:x";
    };
    const revoke = vi.fn();
    URL.revokeObjectURL = revoke;
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      name = this.download;
      expect(this.href).toBe("blob:x");
    });
    await userEvent.click(screen.getByRole("button", { name: button }));
    expect(click).toHaveBeenCalledTimes(1);
    click.mockRestore();
    await vi.waitFor(() => expect(revoke).toHaveBeenCalledWith("blob:x"));
    const text = await new Promise<string>((resolve) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result as string);
      reader.readAsText(blob);
    });
    return { text, name, type: blob.type };
  }
  const want = () => screen.getByRole("checkbox", { name: /Include raw request/ });
  const accept = () => screen.getByRole("checkbox", { name: /I have reviewed/ });

  it("exports metadata only by default", async () => {
    render(<ReportExport input={input} />);
    const file = await exported("Download JSON");
    expect(file.name).toMatch(/^mockagents-evidence-[\dTZ-]+\.json$/);
    expect(file.type).toBe("application/json");
    expect(JSON.parse(file.text).records).toHaveLength(2);
    expect(file.text).not.toContain("sk-captured-secret");
    expect((await exported("Printable HTML")).text).not.toContain("sk-captured-secret");
  });

  it("does not arm bodies on the first tick alone", async () => {
    render(<ReportExport input={input} />);
    await userEvent.click(want());
    const review = screen.getByRole("region", { name: "included data review" });
    expect(review).toHaveTextContent("request bodies1");
    expect(review).toHaveTextContent("response bodies2");
    expect(review).toHaveTextContent("1 — exported as fragments");
    expect(screen.getByText(/not armed yet/)).toBeInTheDocument();
    expect((await exported("Download JSON")).text).not.toContain("sk-captured-secret");
  });

  it("embeds bodies after the review is accepted, escaped in HTML", async () => {
    render(<ReportExport input={input} />);
    await userEvent.click(want());
    await userEvent.click(accept());
    expect(screen.getByText(/Bodies WILL be embedded/)).toBeInTheDocument();
    expect((await exported("Download JSON")).text).toContain("sk-captured-secret");
    const html = await exported("Printable HTML");
    expect(html.type).toBe("text/html");
    expect(html.name).toMatch(/\.html$/);
    expect(html.text).toContain("sk-captured-secret");
    expect(html.text).not.toContain("<script>x");
  });

  it("asks for a new review after bodies are switched off", async () => {
    render(<ReportExport input={input} />);
    await userEvent.click(want());
    await userEvent.click(accept());
    await userEvent.click(want());
    await userEvent.click(want());
    expect(accept()).not.toBeChecked();
    expect((await exported("Download JSON")).text).not.toContain("sk-captured-secret");
  });
});

describe("YamlEditor", () => {
  const setup = (validate: Partial<ValidateResult> = {}, save: Partial<SaveResult> = {}) => {
    const validateAction = vi.fn(async (_y: string): Promise<ValidateResult> => ({ ok: true, kind: "Agent", errors: [], ...validate }));
    const saveAction = vi.fn(
      async (_y: string): Promise<SaveResult> => ({ ok: true, status: "created", message: 'Agent "x" created.', ...save }),
    );
    render(<YamlEditor validateAction={validateAction} saveAction={saveAction} />);
    return { validateAction, saveAction };
  };
  const text = () => screen.getByLabelText<HTMLTextAreaElement>("Agent YAML");
  const type = (value: string) => fireEvent.change(text(), { target: { value } });
  const press = (name: string) => userEvent.click(screen.getByRole("button", { name }));
  const flagged = () =>
    [...document.querySelectorAll<HTMLElement>(".editor-gutter span")].filter((s) => s.style.color).map((s) => s.textContent);
  const unloadBlocked = () => {
    const e = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(e);
    return e.defaultPrevented;
  };

  it("validates exactly what is in the editor and points at the lines", async () => {
    const { validateAction } = setup({
      ok: false,
      errors: [
        { field: "spec.model", message: "required", line: 2, suggestion: "model: gpt-4o" },
        { field: "", message: "no position" },
      ],
    });
    type("a: 1\nb: 2\nc: 3");
    expect(screen.getByText("3 lines")).toBeInTheDocument();
    await press("Validate");
    expect(validateAction).toHaveBeenCalledWith("a: 1\nb: 2\nc: 3");
    expect(await screen.findByText("2 errors.")).toBeInTheDocument();
    expect(screen.getByText("line 2")).toBeInTheDocument();
    expect(screen.getByText("model: gpt-4o")).toBeInTheDocument();
    expect(flagged()).toEqual(["2"]);
  });

  it("clears a verdict as soon as the document changes", async () => {
    setup();
    await press("Validate");
    expect(await screen.findByText("Valid.")).toBeInTheDocument();
    type("changed: true");
    expect(screen.queryByText("Valid.")).toBeNull();
    expect(screen.getByText(/Click Validate/)).toBeInTheDocument();
  });

  it("saves, and only then treats the text as safe to leave", async () => {
    const { saveAction } = setup();
    expect(unloadBlocked()).toBe(false);
    type("a: 1");
    expect(unloadBlocked()).toBe(true);
    await press("Save");
    expect(saveAction).toHaveBeenCalledWith("a: 1");
    expect(await screen.findByText("Created.")).toBeInTheDocument();
    expect(unloadBlocked()).toBe(false);
  });

  it("keeps the draft guarded after a rejected save and flags its lines", async () => {
    setup({}, { ok: false, status: "error", message: "Validation failed.", errors: [{ field: "f", message: "bad", line: 1 }] });
    type("a: 1");
    await press("Save");
    expect(await screen.findByText("Save failed.")).toBeInTheDocument();
    expect(screen.getByText("bad")).toBeInTheDocument();
    expect(flagged()).toEqual(["1"]);
    expect(unloadBlocked()).toBe(true);
  });

  it("loads the samples", async () => {
    setup();
    const valid = text().value;
    await press("Load broken");
    expect(text().value).toContain("name: invoice-agent");
    expect(unloadBlocked()).toBe(false);
    await press("Load valid");
    expect(text().value).toBe(valid);
  });
});
