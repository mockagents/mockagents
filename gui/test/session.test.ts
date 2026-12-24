// lib/auth.ts and lib/session.ts: how the console acquires, replaces and
// destroys the operator's credential. (logout is covered in auth.test.ts.)
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AUTH_COOKIE, SESSION_COOKIE } from "@/lib/api";
import { burnSession, login, rotateSelf } from "@/lib/auth";
import { getAuthStatus } from "@/lib/session";

import { apiError, identity, jar, json, offline, resetServer, setCookie, stubApi } from "./serverHarness";

vi.mock("next/headers", async () => (await import("./serverHarness")).headersMock);

beforeEach(resetServer);
afterEach(resetServer);

const IDENTITY = "GET /api/v1/identity";

function keyForm(key?: string): FormData {
  const fd = new FormData();
  if (key !== undefined) fd.set("key", key);
  return fd;
}

describe("login", () => {
  it("validates the pasted key and stores it in a locked-down cookie", async () => {
    vi.stubEnv("NODE_ENV", "production");
    const calls = stubApi({ [IDENTITY]: identity({ role: "viewer" }) });

    expect(await login(keyForm("  ma_secret \n"))).toEqual({ ok: true });

    expect(calls[0].headers.Authorization).toBe("Bearer ma_secret");
    expect(jar.get(AUTH_COOKIE)).toEqual({
      value: "ma_secret",
      options: {
        httpOnly: true,
        secure: true,
        sameSite: "strict",
        path: "/",
        maxAge: 60 * 60 * 24 * 30,
      },
    });
  });

  it("relaxes only Secure outside production, so http://localhost works", async () => {
    vi.stubEnv("NODE_ENV", "development");
    stubApi({ [IDENTITY]: identity() });
    await login(keyForm("ma_secret"));
    expect(jar.get(AUTH_COOKIE)?.options).toMatchObject({ httpOnly: true, secure: false, sameSite: "strict" });
  });

  it.each([undefined, "", "   "])("refuses an empty key (%j) without calling the server", async (key) => {
    const calls = stubApi({});
    expect(await login(keyForm(key))).toEqual({ ok: false, error: "key_required" });
    expect(calls).toEqual([]);
  });

  it.each([
    ["a rejected key", apiError(401), "key_rejected"],
    ["a forbidden identity read", apiError(403), "forbidden"],
    ["rate limiting", apiError(429), "rate_limited"],
    ["a server fault", apiError(500), "server_error"],
    ["an unreachable server", offline, "unreachable"],
    ["local mode", identity({ mode: "local", authenticated: false, role: null }), "local_mode"],
  ])("does not persist the key after %s", async (_label, reply, error) => {
    setCookie(AUTH_COOKIE, "ma_previous");
    stubApi({ [IDENTITY]: reply });
    expect(await login(keyForm("ma_bad"))).toEqual({ ok: false, error });
    expect(jar.get(AUTH_COOKIE)?.value).toBe("ma_previous");
  });
});

describe("rotateSelf", () => {
  const ROUTE = "POST /api/v1/keys/me/rotate";

  it("swaps the cookie for the new secret, with the same flags", async () => {
    vi.stubEnv("NODE_ENV", "production");
    setCookie(AUTH_COOKIE, "ma_old");
    const calls = stubApi({ [ROUTE]: json({ key: { prefix: "ma_new" }, plaintext: "ma_new_secret" }) });

    expect(await rotateSelf()).toEqual({ ok: true, plaintext: "ma_new_secret", prefix: "ma_new" });

    expect(calls[0].headers.Authorization).toBe("Bearer ma_old");
    expect(jar.get(AUTH_COOKIE)).toMatchObject({
      value: "ma_new_secret",
      options: { httpOnly: true, secure: true, sameSite: "strict", path: "/" },
    });
  });

  it.each([
    [apiError(401), "unauthorized"],
    [apiError(409), "conflict"],
    [offline, "request_failed"],
  ])("keeps the working key when rotation fails (%#)", async (reply, error) => {
    setCookie(AUTH_COOKIE, "ma_old");
    stubApi({ [ROUTE]: reply });
    expect(await rotateSelf()).toEqual({ ok: false, error });
    expect(jar.get(AUTH_COOKIE)?.value).toBe("ma_old");
  });
});

describe("burnSession", () => {
  const ROUTE = "POST /api/v1/keys/me/burn";

  it("burns on the server, then forgets the key", async () => {
    setCookie(AUTH_COOKIE, "ma_old");
    const calls = stubApi({
      [ROUTE]: () => {
        // Clearing first would lose the credential the burn needs.
        expect(jar.has(AUTH_COOKIE)).toBe(true);
        return { status: 204 };
      },
    });
    expect(await burnSession()).toEqual({ ok: true });
    expect(calls[0].headers.Authorization).toBe("Bearer ma_old");
    expect(jar.has(AUTH_COOKIE)).toBe(false);
  });

  it.each([
    [apiError(403), "forbidden"],
    [apiError(500), "server_error"],
    [offline, "request_failed"],
  ])("does not pretend to have burned a key that is still live (%#)", async (reply, error) => {
    setCookie(AUTH_COOKIE, "ma_old");
    stubApi({ [ROUTE]: reply });
    expect(await burnSession()).toEqual({ ok: false, error });
    expect(jar.get(AUTH_COOKIE)?.value).toBe("ma_old");
  });
});

describe("getAuthStatus", () => {
  it("is signed out without a credential, and does not probe", async () => {
    const calls = stubApi({});
    expect(await getAuthStatus()).toBeNull();
    expect(calls).toEqual([]);
  });

  it("reports the server's role and only a prefix of the key", async () => {
    setCookie(AUTH_COOKIE, "ma_abc1_verysecret");
    stubApi({ [IDENTITY]: identity({ role: "editor", capabilities: ["agents.write"] }) });
    const status = await getAuthStatus();
    expect(status).toEqual({
      prefix: "ma_abc1_",
      role: "editor",
      tenantId: "ten_acme",
      capabilities: ["agents.write"],
      unreachable: false,
    });
    expect(JSON.stringify(status)).not.toContain("verysecret");
  });

  it("accepts an SSO session cookie", async () => {
    setCookie(SESSION_COOKIE, "mas_session_token");
    const calls = stubApi({ [IDENTITY]: identity({ tenant_id: undefined }) });
    expect(await getAuthStatus()).toMatchObject({ prefix: "mas_sess", tenantId: null });
    expect(calls[0].headers.Authorization).toBe("Bearer mas_session_token");
  });

  it("treats a rejected credential as signed out", async () => {
    setCookie(AUTH_COOKIE, "ma_revoked");
    stubApi({ [IDENTITY]: apiError(401) });
    expect(await getAuthStatus()).toBeNull();
  });

  it.each([
    ["an outage", offline],
    ["a server fault", apiError(500)],
    ["a 403", apiError(403)],
  ])("never signs out, or grants anything, on %s", async (_label, reply) => {
    setCookie(AUTH_COOKIE, "ma_abc1_verysecret");
    stubApi({ [IDENTITY]: reply });
    expect(await getAuthStatus()).toEqual({
      prefix: "ma_abc1_",
      role: null,
      tenantId: null,
      capabilities: [],
      unreachable: true,
    });
  });
});
