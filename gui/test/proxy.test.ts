// @vitest-environment node
//
// proxy.ts: the per-request CSP nonce. The request header is what Next reads
// to stamp its scripts, so it and the response header must carry one policy.
import { unstable_doesMiddlewareMatch } from "next/experimental/testing/server";
import { NextRequest } from "next/server";
import { afterEach, describe, expect, it, vi } from "vitest";

import { config, proxy } from "@/proxy";

afterEach(() => {
  vi.unstubAllEnvs();
});

function run(headers: Record<string, string> = {}) {
  const res = proxy(new NextRequest("http://gui.test/logs", { headers }));
  // NextResponse.next({ request }) forwards overridden request headers this way.
  const forwarded = (name: string) => res.headers.get(`x-middleware-request-${name}`);
  return { csp: res.headers.get("content-security-policy") ?? "", forwarded, res };
}

const nonceOf = (csp: string) => /'nonce-([^']+)'/.exec(csp)?.[1];

describe("proxy", () => {
  it("gives the renderer and the browser the same nonce and policy", () => {
    const { csp, forwarded } = run();
    expect(nonceOf(csp)).toBeTruthy();
    expect(forwarded("x-nonce")).toBe(nonceOf(csp));
    expect(forwarded("content-security-policy")).toBe(csp);
  });

  it("uses a new nonce for every request", () => {
    expect(nonceOf(run().csp)).not.toBe(nonceOf(run().csp));
  });

  it("ignores a nonce or policy supplied by the client", () => {
    const { csp, forwarded } = run({
      "x-nonce": "attacker",
      "content-security-policy": "script-src 'unsafe-inline'",
    });
    expect(forwarded("x-nonce")).toBe(nonceOf(csp));
    expect(forwarded("content-security-policy")).toBe(csp);
    expect(csp).not.toContain("attacker");
  });

  it("keeps the caller's other headers", () => {
    expect(run({ cookie: "a=b" }).forwarded("cookie")).toBe("a=b");
  });

  it("permits eval only outside production", () => {
    vi.stubEnv("NODE_ENV", "production");
    expect(run().csp).not.toContain("'unsafe-eval'");
    vi.stubEnv("NODE_ENV", "development");
    expect(run().csp).toContain("'unsafe-eval'");
  });
});

describe("matcher", () => {
  const matches = (url: string, headers: Record<string, string> = {}) =>
    unstable_doesMiddlewareMatch({ config, url, headers });

  it.each(["/", "/login", "/admin/tenants/t1", "/agents/api", "/apiary"])("covers page %s", (url) => {
    expect(matches(url)).toBe(true);
  });

  it.each(["/api/logs", "/api/logs/stream", "/_next/static/a.js", "/_next/image", "/favicon.ico"])(
    "leaves %s alone",
    (url) => {
      expect(matches(url)).toBe(false);
    },
  );

  it("skips prefetches", () => {
    expect(matches("/logs", { "next-router-prefetch": "1" })).toBe(false);
    expect(matches("/logs", { purpose: "prefetch" })).toBe(false);
  });
});
