// The pipeline editor: what the operator does to the graph must be exactly
// what is validated and saved, under the version it was loaded at.
//
// The React Flow canvas itself (drag, hit-testing) needs a real layout engine
// and belongs to Playwright; here it is replaced by a stand-in that raises the
// same change events through React Flow's own state hooks.
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import type { ReactFlowProps } from "@xyflow/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { PipelineEditor } from "@/app/pipelines/[name]/edit/PipelineEditor";
import type { PipelineDefinition, SavePipelineResult, ValidateResult } from "@/lib/api";

vi.mock("@xyflow/react", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@xyflow/react")>();
  function ReactFlow({ nodes = [], edges = [], onNodesChange, onEdgesChange, onConnect }: ReactFlowProps) {
    const connect = (e: React.FormEvent<HTMLInputElement>) => {
      const [source, target] = e.currentTarget.value.split(">");
      onConnect?.({ source, target, sourceHandle: null, targetHandle: null });
    };
    return (
      <div data-testid="canvas">
        {nodes.map((n) => (
          <button
            key={n.id}
            aria-label={`node ${n.id}`}
            data-position={`${n.position.x},${n.position.y}`}
            onClick={() => onNodesChange?.(new actual.NodeChangeset([{ type: "select", id: n.id, selected: true }]))}
            onDragEnd={() =>
              onNodesChange?.(new actual.NodeChangeset([{ type: "position", id: n.id, position: { x: 999, y: 999 } }]))
            }
          />
        ))}
        {edges.map((e) => (
          <button
            key={e.id}
            aria-label={`edge ${e.source}>${e.target}`}
            onClick={() => onEdgesChange?.(new actual.EdgeChangeset([{ type: "remove", id: e.id }]))}
          />
        ))}
        <input aria-label="connect" onChange={connect} />
      </div>
    );
  }
  return { ...actual, ReactFlow, Background: () => null, Controls: () => null, MiniMap: () => null };
});

const GRAPH: PipelineDefinition = {
  apiVersion: "mockagents/v1",
  kind: "Pipeline",
  metadata: { name: "research", description: "keep me", tags: ["t"] },
  spec: {
    topology: "graph",
    agents: [
      { id: "a", ref: "alpha" },
      { id: "b", ref: "beta" },
      { id: "c", ref: "beta" },
    ],
    edges: [
      { from: "a", to: "b", when_contains: "yes" },
      { from: "a", to: "c" },
    ],
  },
};
const VALID: ValidateResult = { ok: true, kind: "Pipeline", errors: [] };

const withSpec = (spec: Partial<PipelineDefinition["spec"]>): PipelineDefinition => ({
  ...GRAPH,
  spec: { ...GRAPH.spec, ...spec },
});

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

function setup(pipeline = GRAPH, save: SavePipelineResult = { status: "ok", version: "v2" }, agentNames = ["alpha", "beta"]) {
  const validateAction = vi.fn(async (_json: string) => VALID);
  const saveAction = vi.fn(async (_d: PipelineDefinition, _v: string) => save);
  const view = render(
    <PipelineEditor
      pipeline={pipeline}
      agentNames={agentNames}
      version="v1"
      validateAction={validateAction}
      saveAction={saveAction}
    />,
  );
  return { validateAction, saveAction, view };
}

/** The definition shown in the preview — the same value Save submits. */
const shown = () => JSON.parse(document.querySelector(".pe-json")!.textContent!) as PipelineDefinition;
const edges = () => (shown().spec.edges ?? []).map((e) => `${e.from}>${e.to}`);
const drawnEdges = () => screen.queryAllByLabelText(/^edge /).map((e) => e.getAttribute("aria-label")!.slice(5));
const settle = () => act(() => vi.advanceTimersByTimeAsync(400));
const click = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));
const select = (id: string) => fireEvent.click(screen.getByLabelText(`node ${id}`));
const saveButton = () => screen.getByRole("button", { name: /Sav/ });
const topology = (value: string) => fireEvent.change(screen.getByLabelText("Topology"), { target: { value } });
const connect = (value: string) => fireEvent.change(screen.getByLabelText("connect"), { target: { value } });
const addNode = (id: string, ref?: string) => {
  fireEvent.change(screen.getByPlaceholderText("node id"), { target: { value: id } });
  if (ref) fireEvent.change(screen.getByDisplayValue("alpha"), { target: { value: ref } });
  click("Add node");
};
const status = () => document.querySelector(".pe-status")!.textContent;

describe("round trip", () => {
  it("serializes an untouched pipeline unchanged", () => {
    setup();
    expect(shown()).toEqual(GRAPH);
  });

  it("does not write derived edges for implicit topologies", () => {
    const { view } = setup(withSpec({ topology: "sequential", edges: undefined }));
    expect(drawnEdges()).toEqual(["a>b", "b>c"]);
    expect(shown().spec).not.toHaveProperty("edges");
    view.unmount();
    setup(withSpec({ topology: "parallel" }));
    expect(drawnEdges()).toEqual([]);
    expect(shown().spec).not.toHaveProperty("edges");
  });

  it("lays nodes out by depth, and never persists positions", () => {
    setup(withSpec({ edges: [{ from: "a", to: "b" }, { from: "b", to: "c" }, { from: "a", to: "c" }] }));
    const at = (id: string) => screen.getByLabelText(`node ${id}`).dataset.position;
    expect([at("a"), at("b"), at("c")]).toEqual(["40,40", "270,40", "500,40"]);
    fireEvent.dragEnd(screen.getByLabelText("node b"));
    expect(at("b")).toBe("999,999");
    expect(shown().spec.agents[1]).toEqual({ id: "b", ref: "beta" });
  });

  it("stacks parallel nodes", () => {
    setup(withSpec({ topology: "parallel" }));
    expect(screen.getAllByLabelText(/^node /).map((n) => n.dataset.position)).toEqual(["40,40", "40,160", "40,280"]);
  });
});

describe("editing", () => {
  it("draws and removes edges in a graph", () => {
    setup();
    connect("b>c");
    expect(edges()).toEqual(["a>b", "a>c", "b>c"]);
    connect("b>c"); // already there
    expect(edges()).toHaveLength(3);
    fireEvent.click(screen.getByLabelText("edge a>c"));
    expect(edges()).toEqual(["a>b", "b>c"]);
  });

  it("ignores a connection outside graph topology", () => {
    setup(withSpec({ topology: "sequential", edges: undefined }));
    connect("a>c");
    expect(drawnEdges()).toEqual(["a>b", "b>c"]);
  });

  it("edits and clears guards", () => {
    setup();
    const [ab, ac] = screen.getAllByPlaceholderText("(always)");
    expect(ab).toHaveValue("yes");
    fireEvent.change(ac, { target: { value: "no" } });
    fireEvent.change(ab, { target: { value: "" } });
    expect(shown().spec.edges).toEqual([
      { from: "a", to: "b" },
      { from: "a", to: "c", when_contains: "no" },
    ]);
  });

  it("turns a sequential chain into editable edges, and back into order", () => {
    setup(withSpec({ topology: "sequential", edges: undefined }));
    expect(screen.queryByText(/Edge guards/)).toBeNull();
    topology("graph");
    expect(edges()).toEqual(["a>b", "b>c"]);
    connect("a>c");
    topology("sequential");
    expect(shown().spec.topology).toBe("sequential");
    expect(drawnEdges()).toEqual(["a>b", "b>c"]);
    topology("parallel");
    expect(drawnEdges()).toEqual([]);
  });

  it("adds a node, extending a sequential chain", () => {
    setup(withSpec({ topology: "sequential", edges: undefined }));
    addNode("  d ", "beta");
    expect(shown().spec.agents.at(-1)).toEqual({ id: "d", ref: "beta" });
    expect(drawnEdges()).toEqual(["a>b", "b>c", "c>d"]);
    expect(screen.getByPlaceholderText("node id")).toHaveValue("");
  });

  it("refuses a blank, duplicate or agentless node", () => {
    const { view } = setup();
    addNode("   ");
    addNode("a");
    expect(shown().spec.agents).toHaveLength(3);
    view.unmount();
    setup(GRAPH, undefined, []);
    expect(screen.getByText("(no agents loaded)")).toBeInTheDocument();
    addNode("d");
    expect(shown().spec.agents).toHaveLength(3);
  });

  it("removes selected nodes together with their edges", () => {
    setup();
    click(/Remove selected/); // nothing selected
    expect(shown()).toEqual(GRAPH);
    select("b");
    click(/Remove selected/);
    expect(shown().spec.agents.map((a) => a.id)).toEqual(["a", "c"]);
    expect(edges()).toEqual(["a>c"]);
  });

  it("closes the gap when a node leaves a sequential chain", () => {
    setup(withSpec({ topology: "sequential", edges: undefined }));
    select("b");
    click(/Remove selected/);
    expect(drawnEdges()).toEqual(["a>c"]);
  });
});

describe("validation", () => {
  it("waits for edits to settle, then validates the latest document only", async () => {
    const { validateAction } = setup();
    expect(status()).toBe("Validating…");
    expect(saveButton()).toBeDisabled();
    await act(() => vi.advanceTimersByTimeAsync(300));
    connect("b>c");
    await act(() => vi.advanceTimersByTimeAsync(300));
    expect(validateAction).not.toHaveBeenCalled();
    await settle();
    expect(validateAction).toHaveBeenCalledTimes(1);
    expect(JSON.parse(validateAction.mock.calls[0][0])).toEqual(shown());
    expect(status()).toBe("Valid");
    expect(saveButton()).toBeEnabled();
  });

  it("blocks saving an invalid document and shows why", async () => {
    const { validateAction, saveAction } = setup();
    validateAction.mockResolvedValue({
      ok: false,
      kind: "Pipeline",
      errors: [{ field: "spec.agents[1].ref", message: "unknown agent", suggestion: "did you mean alpha?" }],
    });
    await settle();
    expect(status()).toBe("1 validation error");
    expect(screen.getByRole("listitem")).toHaveTextContent("spec.agents[1].ref: unknown agent — did you mean alpha?");
    fireEvent.click(saveButton());
    expect(saveAction).not.toHaveBeenCalled();
  });

  it("ignores a verdict about a document that has since changed", async () => {
    const { validateAction } = setup();
    let answer!: (r: ValidateResult) => void;
    validateAction.mockReturnValueOnce(new Promise((r) => (answer = r)));
    await settle();
    connect("b>c");
    await act(async () => answer({ ok: false, kind: "", errors: [{ field: "old", message: "stale" }] }));
    expect(screen.queryByText(/stale/)).toBeNull();
    await settle();
    expect(status()).toBe("Valid");
  });
});

describe("saving", () => {
  const unloadBlocked = () => {
    const e = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(e);
    return e.defaultPrevented;
  };
  const save = () => act(async () => fireEvent.click(saveButton()));

  it("saves under the loaded version, then under the version it was given", async () => {
    const { saveAction } = setup();
    expect(unloadBlocked()).toBe(false);
    connect("b>c");
    expect(unloadBlocked()).toBe(true);
    await settle();
    await save();
    expect(saveAction).toHaveBeenLastCalledWith(shown(), "v1");
    expect(screen.getByText("Saved to disk.")).toBeInTheDocument();
    expect(unloadBlocked()).toBe(false);
    await save();
    expect(saveAction).toHaveBeenLastCalledWith(shown(), "v2");
  });

  it("keeps the draft and its old version on a conflict", async () => {
    const { saveAction } = setup(GRAPH, { status: "conflict", message: "changed on disk" });
    connect("b>c");
    await settle();
    await save();
    const banner = screen.getByText("changed on disk").closest("div")!;
    expect(within(banner).getByRole("button", { name: /Reload/ })).toBeInTheDocument();
    expect(edges()).toContain("b>c");
    expect(unloadBlocked()).toBe(true);
    await save();
    expect(saveAction).toHaveBeenLastCalledWith(expect.anything(), "v1");
  });

  it("shows the server's validation errors", async () => {
    setup(GRAPH, { status: "invalid", errors: [{ field: "spec", message: "cycle" }] });
    await settle();
    await save();
    expect(screen.getByText(/the file was not written/)).toBeInTheDocument();
    expect(screen.getByRole("listitem")).toHaveTextContent("spec: cycle");
    expect(saveButton()).toBeDisabled();
  });

  it("shows any other failure, and does not report a save", async () => {
    setup(GRAPH, { status: "error", message: "Server returned 403." });
    await settle();
    await save();
    expect(screen.getByText("Server returned 403.")).toBeInTheDocument();
    expect(screen.queryByText("Saved to disk.")).toBeNull();
    expect(saveButton()).toBeEnabled();
  });

  it("cannot be pressed twice while a save is in flight", async () => {
    const { saveAction } = setup();
    let finish!: (r: SavePipelineResult) => void;
    saveAction.mockReturnValueOnce(new Promise((r) => (finish = r)));
    await settle();
    await save();
    expect(saveButton()).toHaveTextContent("Saving…");
    expect(saveButton()).toBeDisabled();
    await act(async () => finish({ status: "ok", version: "v2" }));
    expect(saveButton()).toBeEnabled();
  });

  it("copies the definition", async () => {
    const writeText = vi.fn(async (_t: string) => {});
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    setup();
    await act(async () => click(/Copy/));
    expect(JSON.parse(writeText.mock.calls[0][0])).toEqual(GRAPH);
    expect(screen.getByRole("button", { name: /Copied/ })).toBeInTheDocument();
    await act(() => vi.advanceTimersByTimeAsync(1500));
    expect(screen.queryByRole("button", { name: /Copied/ })).toBeNull();
  });
});
