// MockAgentServer against a real child process. The "binary" is Node itself:
// start() runs `<binaryPath> start --port N …`, so running from a directory
// holding a script called `start` turns `node` into a fake server that needs no
// shebang and works on every platform.

import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";

import { MockAgentServer, type MockAgentServerOptions } from "../src/server.js";
import { ServerError } from "../src/types.js";

const isWindows = process.platform === "win32";

const FAKE_SERVER = `
const http = require("http");
const args = process.argv.slice(2);
const flag = (name) => args[args.indexOf(name) + 1];
// The tests pass the behaviour through --agents-dir.
const mode = flag("--agents-dir");
console.log("args " + JSON.stringify(args));
if (mode === "invalid-agents") {
  console.error("fake server: agents dir is invalid");
  process.exitCode = 3;
} else {
  process.on("SIGTERM", () => {
    console.log("got SIGTERM");
    if (mode !== "stubborn") process.exit(0);
  });
  http
    .createServer((req, res) => {
      if (req.url === "/crash") process.exit(4);
      res.statusCode = mode === "unhealthy" ? 503 : 200;
      res.setHeader("Content-Type", "application/json");
      res.end('{"status":"ok"}');
    })
    .listen(Number(flag("--port")), "127.0.0.1");
}
`;

let dir: string;
const originalCwd = process.cwd();
let current: MockAgentServer | undefined;

beforeAll(() => {
  dir = mkdtempSync(join(tmpdir(), "ma-ts-fake-"));
  writeFileSync(join(dir, "start"), FAKE_SERVER);
  process.chdir(dir);
});

afterEach(async () => {
  await current?.stop();
  current = undefined;
});

afterAll(() => {
  process.chdir(originalCwd);
  rmSync(dir, { recursive: true, force: true });
});

function fakeServer(mode: string, options: MockAgentServerOptions = {}): MockAgentServer {
  current = new MockAgentServer({ binaryPath: process.execPath, agentsDir: mode, ...options });
  return current;
}

async function isServing(url: string): Promise<boolean> {
  try {
    await fetch(`${url}/api/v1/health`);
    return true;
  } catch {
    return false;
  }
}

async function eventually(condition: () => boolean): Promise<void> {
  const deadline = Date.now() + 5_000;
  while (!condition()) {
    if (Date.now() > deadline) throw new Error("condition never became true");
    await new Promise((resolve) => setTimeout(resolve, 5));
  }
}

describe("MockAgentServer with a real child process", () => {
  it("starts, serves, stops, and restarts", async () => {
    const server = fakeServer("healthy", { logLevel: "debug" });
    await server.start();
    expect(server.isRunning).toBe(true);
    expect(server.port).toBeGreaterThan(0);
    expect(await server.client().health()).toEqual({ status: "ok" });
    const wantArgs = ["--port", String(server.port), "--agents-dir", "healthy", "--log-level", "debug"];
    await eventually(() => server.getLogs().join("").includes(`args ${JSON.stringify(wantArgs)}`));

    await server.start(); // already running: no second child
    expect(server.getLogs().join("").match(/^args /gm)).toHaveLength(1);

    await server.stop();
    expect(server.isRunning).toBe(false);
    expect(await isServing(server.url)).toBe(false);
    await server.stop(); // idempotent

    await server.start();
    expect(await server.client().health()).toEqual({ status: "ok" });
    expect(server.getLogs().join("")).not.toContain("got SIGTERM"); // logs reset
  });

  it.skipIf(isWindows)("stop() escalates to SIGKILL when the child ignores SIGTERM", async () => {
    const server = fakeServer("stubborn");
    await server.start();
    await server.stop(200);
    expect(server.isRunning).toBe(false);
    expect(server.getLogs().join("")).toContain("got SIGTERM");
    expect(await isServing(server.url)).toBe(false);
  });

  it("notices a crash after startup and can be started again", async () => {
    const server = fakeServer("healthy");
    await server.start();
    await expect(fetch(`${server.url}/crash`)).rejects.toThrow();
    await eventually(() => !server.isRunning);
    await server.start();
    expect(server.isRunning).toBe(true);
  });

  it("gives up after timeoutMs, kills the child, and reports its logs", async () => {
    const server = fakeServer("unhealthy");
    const err = await server.start(1_500).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ServerError);
    expect((err as Error).message).toContain("did not become ready within 1500ms: health check failed");
    expect((err as Error).message).toContain('"--agents-dir","unhealthy"');
    expect(server.isRunning).toBe(false);
    expect(await isServing(server.url)).toBe(false);
  });

  it("carries the exit code and stderr of a child that dies at startup", async () => {
    const server = fakeServer("invalid-agents");
    const err = await server.start(20_000).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ServerError);
    expect((err as Error).message).toContain("exited before becoming ready (code=3, signal=null)");
    expect((err as Error).message).toContain("agents dir is invalid");
  });
});
