// Harness for driving the console's async server pages and server actions.
//
// Everything below the HTTP boundary is real: lib/api, lib/auth, lib/session
// and lib/flash all run, and only `fetch`, the cookie store and Next's
// navigation signals are replaced. A page test can therefore assert what an
// operator sees AND what actually went over the wire, including which
// credential was attached.
//
// Usage (vi.mock is hoisted, so the factories import this module lazily):
//
//   vi.mock("next/headers", async () => (await import("./serverHarness")).headersMock);
//   vi.mock("next/navigation", async () => (await import("./serverHarness")).navigationMock);
//   vi.mock("next/cache", async () => (await import("./serverHarness")).cacheMock);
import { render, screen } from "@testing-library/react";
import { Component, type ReactNode } from "react";
import { expect, onTestFinished, vi } from "vitest";

// --- cookies ---------------------------------------------------------------

export interface StoredCookie {
  value: string;
  options: Record<string, unknown> | undefined;
}

/** The browser's cookie jar, with the flags each cookie was set with. */
export const jar = new Map<string, StoredCookie>();

export function setCookie(name: string, value: string): void {
  jar.set(name, { value, options: undefined });
}

export const headersMock = {
  cookies: async () => ({
    get: (name: string) => {
      const c = jar.get(name);
      return c ? { name, value: c.value } : undefined;
    },
    set: (name: string, value: string, options?: Record<string, unknown>) => {
      jar.set(name, { value, options });
    },
    delete: (name: string) => {
      jar.delete(name);
    },
  }),
};

// --- navigation ------------------------------------------------------------

/** Like Next's own signal, redirect() works by throwing. Code that wraps it in
 * a try/catch must let it through, and these tests would fail if it did not. */
export class RedirectSignal extends Error {
  constructor(public readonly url: string) {
    super(`NEXT_REDIRECT:${url}`);
  }
}

export class NotFoundSignal extends Error {
  constructor() {
    super("NEXT_NOT_FOUND");
  }
}

export const navigationMock = {
  redirect: (url: string) => {
    throw new RedirectSignal(url);
  },
  notFound: () => {
    throw new NotFoundSignal();
  },
  usePathname: () => "/",
  useRouter: () => ({ push: vi.fn(), replace: vi.fn(), refresh: vi.fn() }),
};

export const revalidated: string[] = [];
export const cacheMock = {
  revalidatePath: (path: string) => {
    revalidated.push(path);
  },
};

// --- upstream API ----------------------------------------------------------

export interface UpstreamCall {
  method: string;
  /** Path as sent, still percent-encoded, without the query string. */
  path: string;
  /** Query string as sent, still percent-encoded, with its "?" ("" if none). */
  search: string;
  query: Record<string, string>;
  headers: Record<string, string>;
  body: string | undefined;
}

type Reply = Response | Error | { status: number; body?: unknown; headers?: Record<string, string> };
type Route = Reply | ((call: UpstreamCall) => Reply);

/** A JSON reply. */
export function json(body: unknown, status = 200, headers: Record<string, string> = {}): Reply {
  return { status, body, headers };
}

/** The management API's error envelope. */
export function apiError(status: number, message = "upstream says no"): Reply {
  return { status, body: { error: message } };
}

export const offline = new TypeError("fetch failed: connect ECONNREFUSED 10.1.2.3:8080");

/** Replace fetch with a router keyed by "METHOD /path". A request nobody
 * declared fails the test rather than quietly behaving like an outage. */
export function stubApi(routes: Record<string, Route>): UpstreamCall[] {
  const calls: UpstreamCall[] = [];
  const undeclared: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string | URL, init: RequestInit = {}) => {
      const url = new URL(String(input));
      const call: UpstreamCall = {
        method: init.method ?? "GET",
        path: url.pathname,
        search: url.search,
        query: Object.fromEntries(url.searchParams),
        headers: { ...(init.headers as Record<string, string> | undefined) },
        body: init.body as string | undefined,
      };
      calls.push(call);
      const route = routes[`${call.method} ${call.path}`];
      if (route === undefined) {
        undeclared.push(`${call.method} ${call.path}`);
        throw new Error(`undeclared upstream request ${call.method} ${call.path}`);
      }
      const reply = typeof route === "function" ? route(call) : route;
      if (reply instanceof Error) throw reply;
      if (reply instanceof Response) return reply;
      const text =
        reply.body === undefined
          ? null
          : typeof reply.body === "string"
            ? reply.body
            : JSON.stringify(reply.body);
      return new Response(reply.status === 204 ? null : text, {
        status: reply.status,
        headers: reply.headers,
      });
    }),
  );
  onTestFinished(() => {
    expect(undeclared, "requests with no declared route").toEqual([]);
  });
  return calls;
}

/** The mutations among the recorded calls. */
export function writes(calls: UpstreamCall[]): UpstreamCall[] {
  return calls.filter((c) => c.method !== "GET");
}

export function identity(overrides: Record<string, unknown> = {}): Reply {
  return json({
    mode: "multi_tenant",
    authenticated: true,
    tenant_id: "ten_acme",
    key_id: "key_1",
    role: "admin",
    capabilities: [],
    server: { version: "1.2.3" },
    ...overrides,
  });
}

// --- rendering -------------------------------------------------------------

/** Next's root handles a redirect thrown by a form action; here a boundary
 * turns it into something the test can read. */
class NavigationBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state = { error: null as Error | null };
  static getDerivedStateFromError(error: Error) {
    return { error };
  }
  render() {
    const { error } = this.state;
    if (!error) return this.props.children;
    if (error instanceof RedirectSignal) return <output data-testid="redirect">{error.url}</output>;
    return <output data-testid="crash">{error.message}</output>;
  }
}

/** Render an element returned by an async server page. */
export async function renderPage(page: Promise<ReactNode> | ReactNode) {
  return render(<NavigationBoundary>{await page}</NavigationBoundary>, {
    onCaughtError: () => {},
  });
}

/** Where the last form action sent the browser. */
export async function redirectedTo(): Promise<string> {
  return (await screen.findByTestId("redirect")).textContent ?? "";
}

/** The `?a=b` of a redirect target, as a page's searchParams. */
export function searchOf(url: string): Record<string, string> {
  return Object.fromEntries(new URL(url, "http://gui.test").searchParams);
}

export function resetServer(): void {
  jar.clear();
  revalidated.length = 0;
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
}
