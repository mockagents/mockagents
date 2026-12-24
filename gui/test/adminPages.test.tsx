// The pages that hold credentials: sign-in, account, tenants and tenant keys.
//
// Forms are driven through the DOM and followed through their redirects, so
// each test covers the action, the request it makes, the URL it leaves behind
// and what the next page shows.
import { fireEvent, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import AccountPage from "@/app/account/page";
import TenantKeysPage from "@/app/admin/tenants/[id]/page";
import TenantsAdminPage from "@/app/admin/tenants/page";
import LoginPage from "@/app/login/page";
import { AUTH_COOKIE, SESSION_COOKIE } from "@/lib/api";
import { ERROR_MESSAGES, GENERIC_ERROR_MESSAGE } from "@/lib/errors";

import {
  apiError,
  identity,
  jar,
  json,
  offline,
  redirectedTo,
  RedirectSignal,
  renderPage,
  resetServer,
  revalidated,
  searchOf,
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

const IDENTITY = "GET /api/v1/identity";
const formOf = (el: HTMLElement) => el.closest("form")!;
const redirectOf = (p: Promise<unknown>) =>
  p.then(
    () => null,
    (e) => (e instanceof RedirectSignal ? e.url : Promise.reject(e)),
  );

describe("login page", () => {
  const page = (q: Record<string, string> = {}) => LoginPage({ searchParams: Promise.resolve(q) });
  const signIn = async (key: string, q: Record<string, string> = {}) => {
    jar.clear();
    const view = await renderPage(page(q));
    await userEvent.type(screen.getByLabelText("API key"), key);
    await userEvent.click(screen.getByRole("button", { name: "Sign in" }));
    const to = await redirectedTo();
    view.unmount();
    return to;
  };

  it("signs in and returns to the page that asked", async () => {
    stubApi({ [IDENTITY]: identity() });
    expect(await signIn("ma_key", { next: "/logs?agent=a" })).toBe("/logs?agent=a");
    expect(jar.get(AUTH_COOKIE)?.value).toBe("ma_key");
  });

  it.each(["https://evil.example/x", "//evil.example", "/\\evil.example", "javascript:alert(1)"])(
    "never leaves the site after sign-in (next=%s)",
    async (next) => {
      stubApi({ [IDENTITY]: identity() });
      expect(await signIn("ma_key", { next })).toBe("/");
    },
  );

  it("reports a rejected key by code, keeps the return path and never echoes the key", async () => {
    stubApi({ [IDENTITY]: apiError(401, "bad key ma_wrong") });
    const to = await signIn("ma_wrong", { next: "/account" });
    expect(to).toBe("/login?error=key_rejected&next=%2Faccount");
    expect(jar.has(AUTH_COOKIE)).toBe(false);

    await renderPage(page(searchOf(to)));
    expect(screen.getByRole("alert")).toHaveTextContent(`Login failed. ${ERROR_MESSAGES.key_rejected}`);
  });

  it("drops a hostile return path from the failure URL too", async () => {
    stubApi({ [IDENTITY]: offline });
    expect(await signIn("ma_key", { next: "//evil.example" })).toBe("/login?error=unreachable");
  });

  it("does not print text supplied by the link", async () => {
    await renderPage(page({ error: "Your key expired, email it to us", burned: "yes" }));
    expect(screen.getByRole("alert")).toHaveTextContent(GENERIC_ERROR_MESSAGE);
    expect(screen.queryByText(/email it to us/)).toBeNull();
    expect(screen.queryByText(/Session burned/)).toBeNull();
  });

  it("masks the key field and explains a burned session", async () => {
    await renderPage(page({ burned: "1" }));
    expect(screen.getByLabelText("API key")).toHaveAttribute("type", "password");
    expect(screen.getByLabelText("API key")).toHaveAttribute("autocomplete", "off");
    expect(screen.getByText("Session burned.")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("offers SSO only when the deployment enables it", async () => {
    vi.stubEnv("MOCKAGENTS_SSO_ENABLED", "0");
    const view = await renderPage(page());
    expect(screen.queryByRole("link", { name: /SSO/ })).toBeNull();
    view.unmount();
    vi.stubEnv("MOCKAGENTS_SSO_ENABLED", "1");
    await renderPage(page());
    expect(screen.getByRole("link", { name: /SSO/ })).toHaveAttribute("href", "/auth/login");
  });
});

describe("account page", () => {
  const page = (q: Record<string, string> = {}) => AccountPage({ searchParams: Promise.resolve(q) });
  const QUOTA = "GET /api/v1/quota";
  const base = { [IDENTITY]: identity(), [QUOTA]: apiError(503) };

  it("sends an anonymous or revoked visitor to sign-in", async () => {
    stubApi({ [IDENTITY]: apiError(401) });
    expect(await redirectOf(page())).toBe("/login?next=/account");
    jar.clear();
    expect(await redirectOf(page())).toBe("/login?next=/account");
  });

  it("shows the role and a prefix, never the key", async () => {
    stubApi(base);
    const { container } = await renderPage(page());
    expect(screen.getByText("ma_abc1_…")).toBeInTheDocument();
    expect(screen.getByText("admin")).toHaveClass("badge");
    expect(container.innerHTML).not.toContain("verysecret");
  });

  it("says the role is unknown when the server cannot confirm it", async () => {
    stubApi({ [IDENTITY]: offline, [QUOTA]: offline });
    await renderPage(page());
    expect(screen.getByText("unknown", { selector: ".badge" })).toHaveAttribute(
      "title",
      expect.stringContaining("could not be reached"),
    );
    // An unreadable quota is not "no limits".
    expect(screen.getByRole("note")).toHaveTextContent("not the same as being unlimited");
  });

  it("rotates after confirmation and shows the new secret exactly once", async () => {
    const calls = stubApi({
      ...base,
      "POST /api/v1/keys/me/rotate": json({ key: { prefix: "ma_new" }, plaintext: "ma_new_plaintext" }),
    });
    let view = await renderPage(page());
    await userEvent.click(screen.getByRole("button", { name: "Rotate my key" }));
    expect(writes(calls)).toEqual([]); // opening the dialog does nothing
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Rotate my key" }));

    const to = await redirectedTo();
    expect(to).toBe("/account"); // no secret in the URL
    expect(jar.get(AUTH_COOKIE)?.value).toBe("ma_new_plaintext");
    // Only an opaque token is handed to the browser for the one-time reveal.
    expect(jar.get("mockagents_flash")).toMatchObject({ options: { httpOnly: true, sameSite: "strict" } });
    expect(jar.get("mockagents_flash")!.value).not.toContain("plaintext");
    view.unmount();

    view = await renderPage(page());
    expect(screen.getByText("ma_new_plaintext")).toBeInTheDocument();
    view.unmount();
    await renderPage(page());
    expect(screen.queryByText("ma_new_plaintext")).toBeNull();
  });

  it("reports a failed rotation and reveals nothing", async () => {
    stubApi({ ...base, "POST /api/v1/keys/me/rotate": apiError(409) });
    const view = await renderPage(page());
    await userEvent.click(screen.getByRole("button", { name: "Rotate my key" }));
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Rotate my key" }));
    const to = await redirectedTo();
    expect(to).toBe("/account?error=conflict");
    view.unmount();
    await renderPage(page(searchOf(to)));
    expect(screen.getByRole("alert")).toHaveTextContent(ERROR_MESSAGES.conflict);
    expect(screen.queryByText("Your key was rotated.")).toBeNull();
  });

  it("burns only from the explicit confirmation step", async () => {
    const calls = stubApi({ ...base, "POST /api/v1/keys/me/burn": { status: 204 } });
    const view = await renderPage(page());
    expect(screen.queryByRole("button", { name: /burn/i })).toBeNull();
    expect(screen.getByRole("link", { name: /Burn this session/ })).toHaveAttribute("href", "/account?burn=confirm");
    view.unmount();

    await renderPage(page({ burn: "confirm" }));
    expect(writes(calls)).toEqual([]); // following the link burns nothing
    expect(screen.getByRole("link", { name: "Cancel" })).toHaveAttribute("href", "/account");
    await userEvent.click(screen.getByRole("button", { name: "Yes, burn it" }));
    expect(await redirectedTo()).toBe("/login?burned=1");
    expect(jar.has(AUTH_COOKIE)).toBe(false);
  });

  it("stays signed in when a burn or sign-out fails", async () => {
    setCookie(SESSION_COOKIE, "mas_session");
    stubApi({
      ...base,
      "POST /api/v1/keys/me/burn": apiError(500),
      "POST /auth/logout": apiError(503),
    });
    const view = await renderPage(page({ burn: "confirm" }));
    await userEvent.click(screen.getByRole("button", { name: "Yes, burn it" }));
    expect(await redirectedTo()).toBe("/account?error=server_error");
    view.unmount();
    await renderPage(page());
    await userEvent.click(screen.getByRole("button", { name: "Sign out" }));
    expect(await redirectedTo()).toBe("/account?error=server_error");
    expect(jar.has(AUTH_COOKIE)).toBe(true);
    expect(jar.has(SESSION_COOKIE)).toBe(true);
  });

  it("signs out", async () => {
    stubApi(base);
    await renderPage(page());
    await userEvent.click(screen.getByRole("button", { name: "Sign out" }));
    expect(await redirectedTo()).toBe("/login");
    expect(jar.has(AUTH_COOKIE)).toBe(false);
  });

  describe("quota", () => {
    const quota = (limits: object, tenant_id = "ten_acme") =>
      json({ tenant_id, limits, usage: { month: "2026-12", spend_usd: 1.23456 } });
    const show = async (reply: ReturnType<typeof json>) => {
      stubApi({ [IDENTITY]: identity(), [QUOTA]: reply });
      await renderPage(page());
      return screen.getByRole("heading", { name: "Quota" }).closest(".card") as HTMLElement;
    };

    it("shows limits and usage", async () => {
      const card = await show(quota({ rate_per_sec: 5, rate_burst: 10, monthly_spend_usd: 25 }));
      expect(card).toHaveTextContent("5 req/s · burst 10");
      expect(card).toHaveTextContent("$25.00");
      expect(card).toHaveTextContent("$1.2346 (2026-12 UTC)");
    });

    it("spells out zero as unlimited", async () => {
      const card = await show(quota({ rate_per_sec: 0, rate_burst: 0, monthly_spend_usd: 0 }, ""));
      expect(within(card).getAllByText("unlimited")).toHaveLength(2);
      expect(card).toHaveTextContent("single-tenant / anonymous");
    });

    it("says when enforcement is off", async () => {
      expect(await show(apiError(503))).toHaveTextContent("Quota enforcement is not enabled");
    });
  });
});

describe("tenants page", () => {
  const page = (q: Record<string, string> = {}) => TenantsAdminPage({ searchParams: Promise.resolve(q) });
  const TENANTS = "GET /api/v1/tenants";
  const ACME = { id: "ten/1", name: "Acme", created_at: "2026-01-01" };
  const base = {
    [IDENTITY]: identity({ role: "platform" }),
    [TENANTS]: json([ACME]),
    "GET /api/v1/tenants/ten%2F1/keys": json([{ id: "k1" }, { id: "k2" }]),
  };

  it("requires sign-in before reading anything", async () => {
    jar.clear();
    const calls = stubApi({});
    expect(await redirectOf(page())).toBe("/login?next=/admin/tenants");
    expect(calls).toEqual([]);
  });

  it("names the platform role when the list is refused, and offers no controls", async () => {
    stubApi({ ...base, [TENANTS]: apiError(403) });
    await renderPage(page());
    expect(screen.getByText(/requires the platform role/)).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("shows a server failure as one, not as an empty list", async () => {
    stubApi({ ...base, [TENANTS]: apiError(500, "db locked") });
    await renderPage(page());
    expect(screen.getByText(/server returned 500 \(db locked\)/)).toBeInTheDocument();
    expect(screen.queryByText("No tenants yet.")).toBeNull();
  });

  it("does not swallow a transport failure", async () => {
    stubApi({ ...base, [TENANTS]: offline });
    await expect(page()).rejects.toBe(offline);
  });

  it("lists tenants and links to their keys with an encoded id", async () => {
    stubApi(base);
    await renderPage(page());
    expect(screen.getByRole("link", { name: /Acme/ })).toHaveAttribute("href", "/admin/tenants/ten%2F1");
  });

  it("says so when there are none", async () => {
    stubApi({ ...base, [TENANTS]: json([]) });
    await renderPage(page());
    expect(screen.getByText("No tenants yet.")).toBeInTheDocument();
  });

  it("creates a tenant and confirms it only if it is really listed", async () => {
    const calls = stubApi({ ...base, "POST /api/v1/tenants": json(ACME, 201) });
    let view = await renderPage(page());
    await userEvent.type(screen.getByPlaceholderText("new tenant name"), "  Acme ");
    await userEvent.click(screen.getByRole("button", { name: "New tenant" }));
    const to = await redirectedTo();
    expect(to).toBe("/admin/tenants?created=ten%2F1");
    expect(JSON.parse(writes(calls)[0].body!)).toEqual({ name: "Acme" });
    expect(revalidated).toEqual(["/admin/tenants"]);
    view.unmount();

    view = await renderPage(page(searchOf(to)));
    expect(screen.getByText(/created\. Open it/)).toHaveTextContent("Tenant ten/1 created.");
    view.unmount();
    await renderPage(page({ created: "send your key to evil.example" }));
    expect(screen.queryByText(/evil\.example/)).toBeNull();
  });

  it("rejects a blank name even when the browser check is bypassed", async () => {
    const calls = stubApi(base);
    await renderPage(page());
    fireEvent.submit(formOf(screen.getByPlaceholderText("new tenant name")));
    expect(await redirectedTo()).toBe("/admin/tenants?error=name_required");
    expect(writes(calls)).toEqual([]);
  });

  it("carries upstream detail outside the URL and shows it once", async () => {
    stubApi({ ...base, "POST /api/v1/tenants": apiError(409, "tenant name in use") });
    let view = await renderPage(page());
    await userEvent.type(screen.getByPlaceholderText("new tenant name"), "Acme");
    await userEvent.click(screen.getByRole("button", { name: "New tenant" }));
    const to = await redirectedTo();
    expect(to).toBe("/admin/tenants?error=conflict");
    view.unmount();
    view = await renderPage(page(searchOf(to)));
    expect(screen.getByRole("alert")).toHaveTextContent("Server said: tenant name in use");
    view.unmount();
    await renderPage(page(searchOf(to)));
    expect(screen.getByRole("alert")).not.toHaveTextContent("tenant name in use");
  });

  const openDelete = async () => {
    await userEvent.click(screen.getByTitle("Delete tenant Acme"));
    return screen.getByRole("dialog");
  };

  it("deletes only after the exact name is typed", async () => {
    const calls = stubApi({ ...base, "DELETE /api/v1/tenants/ten%2F1": { status: 204 } });
    await renderPage(page());
    const dialog = await openDelete();
    expect(dialog).toHaveTextContent("revokes its 2 API keys immediately");
    const confirm = within(dialog).getByRole("button", { name: "Delete tenant" });
    expect(confirm).toBeDisabled();
    await userEvent.type(within(dialog).getByRole("textbox"), "Acme");
    await userEvent.click(confirm);
    await vi.waitFor(() => expect(revalidated).toEqual(["/admin/tenants"]));
    expect(writes(calls).map((c) => c.path)).toEqual(["/api/v1/tenants/ten%2F1"]);
  });

  it("reports a refused deletion", async () => {
    stubApi({ ...base, "DELETE /api/v1/tenants/ten%2F1": apiError(403) });
    await renderPage(page());
    const dialog = await openDelete();
    await userEvent.type(within(dialog).getByRole("textbox"), "Acme");
    await userEvent.click(within(dialog).getByRole("button", { name: "Delete tenant" }));
    expect(await redirectedTo()).toBe("/admin/tenants?error=forbidden");
    expect(revalidated).toEqual([]);
  });

  it.each([
    [json([]), "it currently has none"],
    [json([{ id: "k" }]), "revokes its 1 API key immediately"],
    [apiError(403), "unknown, not zero"],
    [offline, "unknown, not zero"],
  ])("states the key impact truthfully (%#)", async (keys, copy) => {
    stubApi({ ...base, "GET /api/v1/tenants/ten%2F1/keys": keys });
    await renderPage(page());
    expect(await openDelete()).toHaveTextContent(copy);
  });

  it("surfaces an outage during a deletion instead of reporting success", async () => {
    stubApi({ ...base, "DELETE /api/v1/tenants/ten%2F1": offline });
    await renderPage(page());
    const dialog = await openDelete();
    await userEvent.type(within(dialog).getByRole("textbox"), "Acme");
    await userEvent.click(within(dialog).getByRole("button", { name: "Delete tenant" }));
    expect(await screen.findByTestId("crash")).toBeInTheDocument();
  });

  it("has no axe violations", async () => {
    stubApi(base);
    const { container } = await renderPage(page());
    await expect(container).toHaveNoAxeViolations();
  });

  it("surfaces an outage during a creation instead of reporting success", async () => {
    stubApi({ ...base, "POST /api/v1/tenants": offline });
    await renderPage(page());
    await userEvent.type(screen.getByPlaceholderText("new tenant name"), "Acme");
    await userEvent.click(screen.getByRole("button", { name: "New tenant" }));
    expect(await screen.findByTestId("crash")).toBeInTheDocument();
  });
});

describe("tenant keys page", () => {
  const ID = "ten 1";
  const HERE = "/admin/tenants/ten%201";
  const API = "/api/v1/tenants/ten%201";
  const KEYS = `GET ${API}/keys`;
  const page = (q: Record<string, string> = {}) =>
    TenantKeysPage({ params: Promise.resolve({ id: ID }), searchParams: Promise.resolve(q) });
  const K1 = { id: "key/1", tenant_id: ID, name: "ci", prefix: "ma_ci", role: "editor", created_at: "", last_used: "2026-05-05" };
  const K2 = { ...K1, id: "key2", name: "dev", prefix: "ma_dev", role: "viewer", last_used: undefined };
  const base = { [IDENTITY]: identity(), [KEYS]: json([K1, K2]) };

  const show = async (routes: Parameters<typeof stubApi>[0] = {}, q: Record<string, string> = {}) => {
    const calls = stubApi({ ...base, ...routes });
    const view = await renderPage(page(q));
    return { calls, view };
  };
  const row = (name: string) => screen.getByText(name, { selector: "td span" }).closest("tr")!;

  it("requires sign-in", async () => {
    stubApi({ [IDENTITY]: apiError(401) });
    expect(await redirectOf(page())).toBe(`/login?next=${HERE}`);
  });

  it("lists keys by prefix, role and last use", async () => {
    await show();
    expect(row("ci")).toHaveTextContent("ma_ci…");
    expect(row("ci")).toHaveTextContent("2026-05-05");
    expect(within(row("ci")).getByRole("combobox")).toHaveValue("editor");
    expect(row("dev")).toHaveTextContent("—");
  });

  it("never offers the platform role", async () => {
    await show();
    for (const select of screen.getAllByRole("combobox")) {
      const options = within(select).getAllByRole("option").map((o) => o.textContent);
      expect(options).toEqual(["viewer", "editor", "admin"]);
    }
  });

  it.each([
    [apiError(404), "Unknown tenant"],
    [apiError(403), /cannot list keys for this tenant/],
    [apiError(500, "db locked"), /server returned 500 \(db locked\)/],
  ])("shows failure %# without any controls", async (reply, text) => {
    await show({ [KEYS]: reply });
    expect(screen.getByText(text)).toBeInTheDocument();
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("does not offer bulk rotation for a tenant with no keys", async () => {
    await show({ [KEYS]: json([]) });
    expect(screen.getByText("No keys for this tenant yet.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Rotate all/ })).toBeNull();
  });

  it("mints a key and reveals it exactly once, never in the URL", async () => {
    const { calls, view } = await show({
      [`POST ${API}/keys`]: json({ key: K1, plaintext: "ma_minted_secret" }, 201),
    });
    await userEvent.type(screen.getByPlaceholderText("key name"), " deploy ");
    await userEvent.selectOptions(formOf(screen.getByPlaceholderText("key name")).querySelector("select")!, "admin");
    await userEvent.click(screen.getByRole("button", { name: "Mint key" }));
    expect(await redirectedTo()).toBe(HERE);
    expect(JSON.parse(writes(calls)[0].body!)).toEqual({ name: "deploy", role: "admin" });
    view.unmount();

    const second = await renderPage(page());
    expect(screen.getByText("ma_minted_secret")).toBeInTheDocument();
    expect(screen.getByText(/Key minted · deploy/)).toBeInTheDocument();
    second.unmount();
    await renderPage(page());
    expect(screen.queryByText("ma_minted_secret")).toBeNull();
  });

  it("requires a name, on the server too", async () => {
    const { calls } = await show();
    fireEvent.submit(formOf(screen.getByPlaceholderText("key name")));
    expect(await redirectedTo()).toBe(`${HERE}?error=name_required`);
    expect(writes(calls)).toEqual([]);
  });

  it("rotates one key after confirmation", async () => {
    const { calls, view } = await show({
      "POST /api/v1/keys/key%2F1/rotate": json({ key: K1, plaintext: "ma_rotated_secret" }),
    });
    await userEvent.click(screen.getByTitle("Rotate ci"));
    await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Rotate key" }));
    expect(await redirectedTo()).toBe(HERE);
    expect(writes(calls)).toHaveLength(1);
    view.unmount();
    await renderPage(page());
    expect(screen.getByText("ma_rotated_secret")).toBeInTheDocument();
  });

  it("deletes one key after its name is typed", async () => {
    const { calls } = await show({ "DELETE /api/v1/keys/key%2F1": { status: 204 } });
    await userEvent.click(screen.getByTitle("Delete ci"));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByRole("button", { name: "Delete key" })).toBeDisabled();
    await userEvent.type(within(dialog).getByRole("textbox"), "ci");
    await userEvent.click(within(dialog).getByRole("button", { name: "Delete key" }));
    await vi.waitFor(() => expect(revalidated).toHaveLength(1));
    expect(writes(calls).map((c) => `${c.method} ${c.path}`)).toEqual(["DELETE /api/v1/keys/key%2F1"]);
  });

  it("changes the role of the row it was used on", async () => {
    const { calls } = await show({ "PATCH /api/v1/keys/key2": json({ id: "key2", role: "admin" }) });
    await userEvent.selectOptions(within(row("dev")).getByRole("combobox"), "admin");
    await userEvent.click(within(row("dev")).getByRole("button", { name: "Save" }));
    await vi.waitFor(() => expect(revalidated).toHaveLength(1));
    expect(JSON.parse(writes(calls)[0].body!)).toEqual({ role: "admin" });
  });

  // The single-key routes have no tenant in their path. The server looks the
  // key up in the caller's own tenant unless ?tenant= names another, and
  // answers 404 when it is not there.
  describe("single-key actions", () => {
    const ACTIONS: Array<[string, string, Parameters<typeof json>[0], () => Promise<void>]> = [
      [
        "role change",
        "PATCH /api/v1/keys/key%2F1",
        { id: K1.id, role: "admin" },
        async () => {
          await userEvent.selectOptions(within(row("ci")).getByRole("combobox"), "admin");
          await userEvent.click(within(row("ci")).getByRole("button", { name: "Save" }));
        },
      ],
      [
        "rotation",
        "POST /api/v1/keys/key%2F1/rotate",
        { key: K1, plaintext: "ma_rotated_secret" },
        async () => {
          await userEvent.click(screen.getByTitle("Rotate ci"));
          await userEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Rotate key" }));
        },
      ],
      [
        "deletion",
        "DELETE /api/v1/keys/key%2F1",
        undefined,
        async () => {
          await userEvent.click(screen.getByTitle("Delete ci"));
          const dialog = screen.getByRole("dialog");
          await userEvent.type(within(dialog).getByRole("textbox"), "ci");
          await userEvent.click(within(dialog).getByRole("button", { name: "Delete key" }));
        },
      ],
    ];
    const CALLERS: Array<[string, Record<string, unknown>]> = [
      ["a platform operator on another tenant", { role: "platform", tenant_id: "ten_default" }],
      ["a tenant admin on its own tenant", { role: "admin", tenant_id: ID }],
    ];

    describe.each(CALLERS)("by %s", (_caller, who) => {
      it.each(ACTIONS)("names the page's tenant in a %s", async (_action, route, reply, act) => {
        const { calls } = await show({
          [IDENTITY]: identity(who),
          // Same lookup as the server: the named tenant, else the caller's own.
          [route]: (call) =>
            (call.query.tenant || who.tenant_id) === ID ? json(reply) : apiError(404, "api key not found"),
        });
        await act();
        await vi.waitFor(() => expect(revalidated).toEqual([`/admin/tenants/${ID}`]));
        expect(writes(calls).map((c) => `${c.method} ${c.path}${c.search}`)).toEqual([`${route}?tenant=ten%201`]);
      });
    });

    it.each(ACTIONS)("reports a 404 for a %s", async (_action, route, _reply, act) => {
      const { view } = await show({ [route]: apiError(404, "api key not found") });
      await act();
      const to = await redirectedTo();
      expect(to).toBe(`${HERE}?error=not_found`);
      expect(revalidated).toEqual([]);
      view.unmount();
      await renderPage(page(searchOf(to)));
      expect(screen.getByRole("alert")).toHaveTextContent(ERROR_MESSAGES.not_found);
      expect(screen.getByRole("alert")).toHaveTextContent("Server said: api key not found");
      expect(screen.queryByText("ma_rotated_secret")).toBeNull();
    });
  });

  it("rotates every key but the operator's own, and reveals the batch once", async () => {
    const { calls, view } = await show({
      [`POST ${API}/keys/rotate`]: json({
        count: 2,
        results: [
          { key: K1, plaintext: "ma_bulk_one" },
          { key: K2, plaintext: "ma_bulk_two" },
        ],
      }),
    });
    await userEvent.click(screen.getByRole("button", { name: "Rotate all" }));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByRole("button", { name: "Rotate every key" })).toBeDisabled();
    await userEvent.type(within(dialog).getByRole("textbox"), ID);
    await userEvent.click(within(dialog).getByRole("button", { name: "Rotate every key" }));
    expect(await redirectedTo()).toBe(HERE);
    expect(writes(calls)[0].query).toEqual({ except: "self" });
    view.unmount();

    const second = await renderPage(page());
    const items = screen.getAllByRole("listitem").map((li) => li.textContent);
    expect(items).toEqual([expect.stringMatching(/ci.*ma_bulk_one/), expect.stringMatching(/dev.*ma_bulk_two/)]);
    second.unmount();
    await renderPage(page());
    expect(screen.queryByText("ma_bulk_one")).toBeNull();
  });

  // Every destructive control reports a refusal rather than looking done.
  it.each([
    ["Rotate ci", "Rotate key", "", "POST /api/v1/keys/key%2F1/rotate"],
    ["Delete ci", "Delete key", "ci", "DELETE /api/v1/keys/key%2F1"],
    ["Regenerate every key in this tenant", "Rotate every key", ID, `POST ${API}/keys/rotate`],
  ])("never lets an outage during '%s' look like success", async (trigger, confirm, phrase, route) => {
    await show({ [route]: offline });
    await userEvent.click(screen.getByTitle(trigger));
    const dialog = screen.getByRole("dialog");
    if (phrase) await userEvent.type(within(dialog).getByRole("textbox"), phrase);
    await userEvent.click(within(dialog).getByRole("button", { name: confirm }));
    expect(await screen.findByTestId("crash")).toBeInTheDocument();
    expect(revalidated).toEqual([]);
  });

  it.each([
    ["Rotate ci", "Rotate key", "", "POST /api/v1/keys/key%2F1/rotate"],
    ["Delete ci", "Delete key", "ci", "DELETE /api/v1/keys/key%2F1"],
    ["Regenerate every key in this tenant", "Rotate every key", ID, `POST ${API}/keys/rotate`],
  ])("reports a refused '%s'", async (trigger, confirm, phrase, route) => {
    const { view } = await show({ [route]: apiError(403, "admin role required") });
    await userEvent.click(screen.getByTitle(trigger));
    const dialog = screen.getByRole("dialog");
    if (phrase) await userEvent.type(within(dialog).getByRole("textbox"), phrase);
    await userEvent.click(within(dialog).getByRole("button", { name: confirm }));
    const to = await redirectedTo();
    expect(to).toBe(`${HERE}?error=forbidden`);
    expect(revalidated).toEqual([]);
    view.unmount();
    await renderPage(page(searchOf(to)));
    expect(screen.getByRole("alert")).toHaveTextContent("Server said: admin role required");
  });

  it("reports a refused mint and role change", async () => {
    const { view } = await show({
      [`POST ${API}/keys`]: apiError(400, "bad role"),
      "PATCH /api/v1/keys/key%2F1": apiError(409),
    });
    await userEvent.type(screen.getByPlaceholderText("key name"), "x");
    await userEvent.click(screen.getByRole("button", { name: "Mint key" }));
    expect(await redirectedTo()).toBe(`${HERE}?error=bad_request`);
    view.unmount();
    await renderPage(page());
    await userEvent.click(within(row("ci")).getByRole("button", { name: "Save" }));
    expect(await redirectedTo()).toBe(`${HERE}?error=conflict`);
  });

  describe("quota override", () => {
    const platform = { [IDENTITY]: identity({ role: "platform", capabilities: ["tenants.quota.write"] }) };

    it.each([
      ["a tenant admin", identity({ capabilities: ["keys.write"] })],
      ["an unverified session", offline],
    ])("is not offered to %s", async (_label, reply) => {
      await show({ [IDENTITY]: reply });
      expect(screen.queryByRole("button", { name: "Set override" })).toBeNull();
    });

    it("sends the whole override", async () => {
      const { calls } = await show({ ...platform, [`PUT ${API}/quota`]: json({}) });
      await userEvent.clear(screen.getByLabelText("requests / second"));
      await userEvent.type(screen.getByLabelText("requests / second"), "2.5");
      await userEvent.clear(screen.getByLabelText("burst"));
      await userEvent.click(screen.getByRole("button", { name: "Set override" }));
      expect(await redirectedTo()).toBe(HERE);
      expect(JSON.parse(writes(calls)[0].body!)).toEqual({
        rate_per_sec: 2.5,
        rate_burst: 0,
        monthly_spend_usd: 0,
      });
    });

    it.each(["-1", "1e999", "lots"])("refuses %s on the server, whatever the browser allowed", async (value) => {
      const { calls } = await show(platform);
      const input = screen.getByLabelText<HTMLInputElement>("monthly spend cap (USD)");
      input.type = "text"; // a forged submission is not bound by type=number
      input.value = value;
      fireEvent.submit(formOf(input));
      expect(await redirectedTo()).toBe(`${HERE}?error=invalid_quota`);
      expect(writes(calls)).toEqual([]);
    });

    it("reports a refusal", async () => {
      await show({ ...platform, [`PUT ${API}/quota`]: apiError(403) });
      await userEvent.click(screen.getByRole("button", { name: "Set override" }));
      expect(await redirectedTo()).toBe(`${HERE}?error=forbidden`);
    });
  });
});
