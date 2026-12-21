import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AUTH_COOKIE, SESSION_COOKIE } from "@/lib/api";
import { logout } from "@/lib/auth";

const cookieHarness = vi.hoisted(() => {
  const values = new Map<string, string>();
  const deleteCookie = vi.fn((name: string) => {
    values.delete(name);
  });
  return { values, deleteCookie };
});

vi.mock("next/headers", () => ({
  cookies: async () => ({
    get: (name: string) => {
      const value = cookieHarness.values.get(name);
      return value === undefined ? undefined : { value };
    },
    delete: cookieHarness.deleteCookie,
  }),
}));

beforeEach(() => {
  cookieHarness.values.clear();
  cookieHarness.deleteCookie.mockClear();
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("logout", () => {
  const confirmed = () =>
    new Response('{"status":"session_revoked","session_revocation_confirmed":true}', {
      status: 200,
    });

  it("revokes a session persisted in the API-key cookie", async () => {
    cookieHarness.values.set(AUTH_COOKIE, "mas_auth_cookie_session");
    const fetchMock = vi.fn(async (_url: string, init?: RequestInit) => {
      expect(cookieHarness.deleteCookie).not.toHaveBeenCalled();
      expect(init?.method).toBe("POST");
      expect((init?.headers as Record<string, string>).Authorization).toBe(
        "Bearer mas_auth_cookie_session",
      );
      return confirmed();
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(logout()).resolves.toEqual({ ok: true });

    expect(fetchMock.mock.calls[0]?.[0]).toContain("/auth/logout");
    expect(cookieHarness.deleteCookie.mock.calls).toEqual([
      [AUTH_COOKIE],
      [SESSION_COOKIE],
    ]);
  });

  it("revokes every distinct session before clearing cookies", async () => {
    cookieHarness.values.set(AUTH_COOKIE, "mas_auth_session");
    cookieHarness.values.set(SESSION_COOKIE, "mas_session_cookie");
    const fetchMock = vi.fn(async (_url: string, _init?: RequestInit) => {
      expect(cookieHarness.deleteCookie).not.toHaveBeenCalled();
      return confirmed();
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(logout()).resolves.toEqual({ ok: true });

    expect(fetchMock).toHaveBeenCalledTimes(2);
    const authorizationHeaders = fetchMock.mock.calls.map(
      ([, init]) => (init?.headers as Record<string, string>).Authorization,
    );
    expect(authorizationHeaders).toEqual([
      "Bearer mas_auth_session",
      "Bearer mas_session_cookie",
    ]);
    expect(cookieHarness.deleteCookie.mock.calls).toEqual([
      [AUTH_COOKIE],
      [SESSION_COOKIE],
    ]);
  });

  it("deduplicates one session stored in both cookies", async () => {
    cookieHarness.values.set(AUTH_COOKIE, "mas_shared_session");
    cookieHarness.values.set(SESSION_COOKIE, "mas_shared_session");
    const fetchMock = vi.fn(async () => confirmed());
    vi.stubGlobal("fetch", fetchMock);

    await expect(logout()).resolves.toEqual({ ok: true });

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(cookieHarness.deleteCookie.mock.calls).toEqual([
      [AUTH_COOKIE],
      [SESSION_COOKIE],
    ]);
  });

  const unconfirmedResponses: Array<[string, () => Response]> = [
    ["legacy envelope", () => new Response('{"status":"logged_out"}', { status: 200 })],
    ["malformed JSON", () => new Response("{", { status: 200 })],
    ["empty body", () => new Response(null, { status: 200 })],
    ["unrelated envelope", () => new Response('{"ok":true}', { status: 200 })],
  ];

  it.each(unconfirmedResponses)(
    "preserves cookies after an unconfirmed %s",
    async (_name, response) => {
      cookieHarness.values.set(AUTH_COOKIE, "mak_api_key");
      cookieHarness.values.set(SESSION_COOKIE, "mas_session_token");
      vi.stubGlobal("fetch", vi.fn(async () => response()));

      await expect(logout()).resolves.toEqual({ ok: false, error: "request_failed" });

      expect(cookieHarness.deleteCookie).not.toHaveBeenCalled();
      expect(cookieHarness.values.get(AUTH_COOKIE)).toBe("mak_api_key");
      expect(cookieHarness.values.get(SESSION_COOKIE)).toBe("mas_session_token");
    },
  );

  it("attempts every revocation and preserves cookies when one fails", async () => {
    cookieHarness.values.set(AUTH_COOKIE, "mas_failing_session");
    cookieHarness.values.set(SESSION_COOKIE, "mas_confirmed_session");
    const fetchMock = vi.fn(async (_url: string, init?: RequestInit) => {
      const authorization = (init?.headers as Record<string, string>).Authorization;
      return authorization === "Bearer mas_failing_session"
        ? new Response('{"error":"store unavailable"}', { status: 503 })
        : confirmed();
    });
    vi.stubGlobal("fetch", fetchMock);

    await expect(logout()).resolves.toEqual({ ok: false, error: "server_error" });

    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(cookieHarness.deleteCookie).not.toHaveBeenCalled();
    expect(cookieHarness.values.get(AUTH_COOKIE)).toBe("mas_failing_session");
    expect(cookieHarness.values.get(SESSION_COOKIE)).toBe("mas_confirmed_session");
  });

  it("keeps API-key-only sign-out local", async () => {
    cookieHarness.values.set(AUTH_COOKIE, "mak_api_key");
    cookieHarness.values.set(SESSION_COOKIE, "mak_not_a_session");
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);

    await expect(logout()).resolves.toEqual({ ok: true });

    expect(fetchMock).not.toHaveBeenCalled();
    expect(cookieHarness.deleteCookie.mock.calls).toEqual([
      [AUTH_COOKIE],
      [SESSION_COOKIE],
    ]);
  });
});
