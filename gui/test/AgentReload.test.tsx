import { render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import AgentDetailPage from "@/app/agents/[name]/page";
import {
  ReloadAgentButton,
  ReloadAgentFeedback,
} from "@/app/agents/[name]/AgentReload";
import { reloadAgentFromDetail } from "@/app/agents/[name]/reloadAction";
import { APIError, canReloadAgent, type Identity } from "@/lib/api";
import { ERROR_MESSAGES } from "@/lib/errors";

const boundary = vi.hoisted(() => ({
  flashToken: undefined as string | undefined,
  getAgent: vi.fn(),
  getIdentity: vi.fn(),
  notFound: vi.fn(),
  redirect: vi.fn(),
  reloadAgent: vi.fn(),
  revalidatePath: vi.fn(),
}));

// Exercise the real one-time flash implementation with a minimal cookie jar.
vi.mock("next/headers", () => ({
  cookies: async () => ({
    get: (name: string) =>
      name === "mockagents_flash" && boundary.flashToken
        ? { value: boundary.flashToken }
        : undefined,
    set: (name: string, value: string) => {
      if (name === "mockagents_flash") boundary.flashToken = value;
    },
  }),
}));

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return {
    ...actual,
    getAgent: boundary.getAgent,
    getIdentity: boundary.getIdentity,
    reloadAgent: boundary.reloadAgent,
  };
});

vi.mock("next/cache", () => ({ revalidatePath: boundary.revalidatePath }));
vi.mock("next/navigation", () => ({
  notFound: boundary.notFound,
  redirect: boundary.redirect,
}));

const editor: Identity = {
  mode: "multi_tenant",
  authenticated: true,
  tenant_id: "ten_acme",
  key_id: "key_editor",
  role: "editor",
  capabilities: ["agents.read", "agents.reload.write"],
  server: { version: "dev" },
};

const localIdentity: Identity = {
  mode: "local",
  authenticated: false,
  role: null,
  capabilities: ["agents.reload.write"],
  server: { version: "dev" },
};

beforeEach(() => {
  boundary.flashToken = undefined;
  boundary.getAgent.mockReset().mockResolvedValue({
    metadata: { name: "gate bot" },
    spec: { protocol: "openai", model: "gate-model", behavior: {} },
  });
  boundary.getIdentity.mockReset().mockResolvedValue(localIdentity);
  boundary.notFound.mockReset();
  boundary.redirect.mockReset().mockImplementation((to: string) => {
    throw new Error(`NEXT_REDIRECT:${to}`);
  });
  boundary.reloadAgent.mockReset().mockResolvedValue(undefined);
  boundary.revalidatePath.mockReset();
});

async function renderAgentPage(searchParams: { error?: string; reloaded?: string } = {}) {
  const page = await AgentDetailPage({
    params: Promise.resolve({ name: "gate bot" }),
    searchParams: Promise.resolve(searchParams),
  });
  return render(page);
}

describe("canReloadAgent", () => {
  it("allows an editor to reload an owned tenant agent", () => {
    expect(canReloadAgent(editor, "ten_acme")).toBe(true);
  });

  it("rejects global and foreign agents for a tenant editor", () => {
    expect(canReloadAgent(editor, "")).toBe(false);
    expect(canReloadAgent(editor, "ten_other")).toBe(false);
  });

  it("allows a platform caller to reload a shared global agent", () => {
    expect(canReloadAgent({ ...editor, role: "platform" }, "")).toBe(true);
  });

  it("keeps global reload available in local mode", () => {
    const local: Identity = {
      mode: "local",
      authenticated: false,
      role: null,
      capabilities: ["agents.reload.write"],
      server: { version: "dev" },
    };
    expect(canReloadAgent(local, "")).toBe(true);
    expect(canReloadAgent(local, "ten_acme")).toBe(false);
  });

  it("requires the server-reported reload capability", () => {
    expect(canReloadAgent({ ...editor, capabilities: ["agents.write"] }, "ten_acme")).toBe(false);
    expect(canReloadAgent(null, "ten_acme")).toBe(false);
  });
});

describe("agent reload controls", () => {
  it("renders Reload only for an authorized target", () => {
    const action = vi.fn((_formData: FormData) => undefined);
    const { rerender } = render(<ReloadAgentButton allowed={false} action={action} />);
    expect(screen.queryByRole("button", { name: "Reload" })).toBeNull();

    rerender(<ReloadAgentButton allowed action={action} />);
    expect(screen.getByRole("button", { name: "Reload" })).toBeInTheDocument();
  });

  it("shows safe actionable feedback after a failed reload", () => {
    render(<ReloadAgentFeedback error="conflict" errorDetail="agent owner changed" />);
    const alert = screen.getByRole("alert");
    expect(alert).toHaveTextContent("Reload failed.");
    expect(alert).toHaveTextContent(ERROR_MESSAGES.conflict);
    expect(alert).toHaveTextContent("Server said: agent owner changed");
  });

  it("never echoes an unknown error query", () => {
    render(<ReloadAgentFeedback error="Paste credentials at evil.example" />);
    expect(screen.getByRole("alert")).not.toHaveTextContent("evil.example");
  });

  it("renders success only for a trusted result", () => {
    const { rerender } = render(<ReloadAgentFeedback reloaded={false} />);
    expect(screen.queryByRole("status")).toBeNull();

    rerender(<ReloadAgentFeedback reloaded />);
    expect(screen.getByRole("status")).toHaveTextContent("Reloaded.");
  });
});

describe("agent reload action feedback", () => {
  it("does not trust a reload URL marker", async () => {
    await renderAgentPage({ reloaded: "1" });

    expect(screen.queryByRole("status")).toBeNull();
  });

  it("shows a successful server reload once on the same detail path", async () => {
    await expect(reloadAgentFromDetail("gate bot", new FormData())).rejects.toThrow(
      "NEXT_REDIRECT:/agents/gate%20bot",
    );
    expect(boundary.reloadAgent).toHaveBeenCalledWith("gate bot");
    expect(boundary.revalidatePath).toHaveBeenCalledWith("/agents/gate%20bot");

    const firstRender = await renderAgentPage();
    expect(screen.getByRole("status")).toHaveTextContent("Reloaded.");

    firstRender.unmount();
    await renderAgentPage();
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("keeps upstream failure feedback separate from success", async () => {
    boundary.reloadAgent.mockRejectedValue(
      new APIError(409, "reload conflict", "agent owner changed"),
    );

    await expect(reloadAgentFromDetail("gate bot", new FormData())).rejects.toThrow(
      "NEXT_REDIRECT:/agents/gate%20bot?error=conflict",
    );
    expect(boundary.revalidatePath).not.toHaveBeenCalled();

    await renderAgentPage({ error: "conflict", reloaded: "1" });
    expect(screen.getByRole("alert")).toHaveTextContent("Server said: agent owner changed");
    expect(screen.queryByRole("status")).toBeNull();
  });
});
