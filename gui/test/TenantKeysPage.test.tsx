// "Refused" and "empty" are different answers, and the tenant pages act on the
// difference: a refusal hides the controls, an empty list is where an operator
// creates the first key. Only fetch is stubbed here, so the real helpers in
// lib/api.ts decide which of the two a response is.
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import TenantKeysPage from "@/app/admin/tenants/[id]/page";
import { APIError, listAPIKeys, listAudit, listTenants, type Identity } from "@/lib/api";

vi.mock("next/headers", () => ({
  cookies: async () => ({
    get: (name: string) => (name === "mockagents_api_key" ? { value: "mak_platform" } : undefined),
    set: () => undefined,
  }),
}));
vi.mock("next/cache", () => ({ revalidatePath: vi.fn() }));
vi.mock("next/navigation", () => ({ redirect: vi.fn() }));

const PLATFORM: Identity = {
  mode: "multi_tenant",
  authenticated: true,
  tenant_id: "ten_default",
  key_id: "key_platform",
  role: "platform",
  capabilities: ["tenants.read", "tenants.keys.read", "tenants.keys.write"],
  server: { version: "dev" },
};

const KEYS_PATH = "/api/v1/tenants/ten_new/keys";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

/** Answer identity normally and every other GET with `list`. */
function stubServer(list: () => Response) {
  const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith("/api/v1/identity")) return json(PLATFORM);
    if (init?.method === "POST") {
      return json({ key: { id: "key_1", name: "first" }, plaintext: "mak_new" }, 201);
    }
    return list();
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

async function renderPage() {
  render(
    await TenantKeysPage({
      params: Promise.resolve({ id: "ten_new" }),
      searchParams: Promise.resolve({}),
    }),
  );
}

beforeEach(() => {
  vi.stubEnv("MOCKAGENTS_API_URL", "http://api.test");
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

describe.each([
  ["listAPIKeys", () => listAPIKeys("ten_new")],
  ["listTenants", () => listTenants()],
  ["listAudit", () => listAudit()],
])("%s", (_name, list) => {
  it("returns an empty list as an empty list", async () => {
    stubServer(() => json([]));
    await expect(list()).resolves.toEqual([]);
  });

  it("reads the null body of an older server as empty, not as refused", async () => {
    stubServer(() => json(null));
    await expect(list()).resolves.toEqual([]);
  });

  it.each([401, 403])("returns null when the server refuses with %i", async (status) => {
    stubServer(() => json({ error: "refused" }, status));
    await expect(list()).resolves.toBeNull();
  });

  it("throws on any other failure rather than reporting empty or refused", async () => {
    stubServer(() => json({ error: "internal error" }, 500));
    await expect(list()).rejects.toBeInstanceOf(APIError);
  });
});

describe("tenant keys page", () => {
  it.each([
    ["[]", []],
    ["null (older servers)", null],
  ])("offers the create-key form when the server answers %s", async (_label, body) => {
    stubServer(() => json(body));
    await renderPage();

    expect(screen.getByText("No keys for this tenant yet.")).toBeInTheDocument();
    expect(screen.getByPlaceholderText("key name")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Mint key" })).toBeInTheDocument();
    expect(screen.queryByText(/cannot list keys/)).toBeNull();
    // There is nothing to rotate yet.
    expect(screen.queryByRole("button", { name: "Rotate all" })).toBeNull();
  });

  it("creates the first key from the empty state", async () => {
    const fetchMock = stubServer(() => json([]));
    await renderPage();

    const user = userEvent.setup();
    await user.type(screen.getByPlaceholderText("key name"), "first");
    await user.selectOptions(screen.getByRole("combobox"), "admin");
    await user.click(screen.getByRole("button", { name: "Mint key" }));

    await waitFor(() => {
      const post = fetchMock.mock.calls.find(([, init]) => init?.method === "POST");
      expect(post?.[0]).toBe(`http://api.test${KEYS_PATH}`);
      expect(JSON.parse(String(post?.[1]?.body))).toEqual({ name: "first", role: "admin" });
    });
  });

  it("says so, and offers no form, when the server refuses the credential", async () => {
    stubServer(() => json({ error: "requires editor" }, 403));
    await renderPage();

    expect(screen.getByText(/cannot list keys for this tenant/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Mint key" })).toBeNull();
    expect(screen.queryByText("No keys for this tenant yet.")).toBeNull();
  });

  it("reports a server failure instead of an empty tenant", async () => {
    stubServer(() => json({ error: "internal error" }, 500));
    await renderPage();

    expect(screen.getByText(/the server returned 500/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Mint key" })).toBeNull();
    expect(screen.queryByText("No keys for this tenant yet.")).toBeNull();
  });
});
