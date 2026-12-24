import { EventEmitter } from "node:events";
import { chmodSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import {
  findBinary,
  findBinaryInTrustedLocations,
  findFreePort,
  MockAgentServer,
} from "../src/server.js";

describe("MockAgentServer pure logic", () => {
  it("findFreePort returns a listenable port", async () => {
    const port = await findFreePort();
    expect(port).toBeGreaterThan(0);
    expect(port).toBeLessThan(65536);
  });

  it("isRunning is false before start()", () => {
    const server = new MockAgentServer({ agentsDir: "./examples", binaryPath: "unused" });
    expect(server.isRunning).toBe(false);
  });

  it("url reflects the configured port on IPv4 loopback", () => {
    // 127.0.0.1, not localhost: the binary binds IPv4 only (review K-19).
    const server = new MockAgentServer({ agentsDir: "./examples", port: 12345, binaryPath: "unused" });
    expect(server.url).toBe("http://127.0.0.1:12345");
    expect(server.client().baseUrl).toBe("http://127.0.0.1:12345");
  });

  it("stop() is a no-op when never started", async () => {
    const server = new MockAgentServer({ agentsDir: "./examples", binaryPath: "unused" });
    await server.stop(); // must not throw
    expect(server.isRunning).toBe(false);
  });
});

class FakeChild extends EventEmitter {
  exitCode: number | null = null;
  signalCode: NodeJS.Signals | null = null;
  killed = false;
  signals: NodeJS.Signals[] = [];

  kill(signal: NodeJS.Signals = "SIGTERM"): boolean {
    this.killed = true;
    this.signals.push(signal);
    if (signal === "SIGKILL") {
      this.signalCode = signal;
      queueMicrotask(() => this.emit("exit", null, signal));
    }
    return true;
  }
}

describe("MockAgentServer process lifecycle", () => {
  it("bounds retained subprocess logs to the most recent 8 MiB", () => {
    const server = new MockAgentServer({ binaryPath: "unused" });
    const appendLog = (server as unknown as { appendLog(value: string): void }).appendLog.bind(server);
    appendLog("old-prefix");
    appendLog("x".repeat(8 * 1024 * 1024));

    expect(Buffer.byteLength(server.getLogs().join(""))).toBeLessThanOrEqual(8 * 1024 * 1024);
    expect(server.getLogs().join("")).not.toContain("old-prefix");
  });

  it("surfaces spawn errors without retaining a process handle", async () => {
    const server = new MockAgentServer({ binaryPath: "definitely-missing-mockagents-binary", port: 65530 });
    await expect(server.start(1_000)).rejects.toThrow(/did not become ready/);
    expect(server.isRunning).toBe(false);
  });

  it("escalates when SIGTERM was delivered but the child did not exit", async () => {
    const server = new MockAgentServer({ binaryPath: "unused" });
    const child = new FakeChild();
    (server as unknown as { process: FakeChild }).process = child;

    await server.stop(5);

    expect(child.signals).toEqual(["SIGTERM", "SIGKILL"]);
    expect(server.isRunning).toBe(false);
  });

  it("reports a child that survives SIGKILL and keeps tracking it", async () => {
    const server = new MockAgentServer({ binaryPath: "unused" });
    const child = new FakeChild();
    child.kill = (signal) => {
      child.signals.push(signal ?? "SIGTERM");
      return true;
    };
    (server as unknown as { process: FakeChild }).process = child;

    await expect(server.stop(5)).rejects.toThrow("did not exit after SIGKILL");
    expect(child.signals).toEqual(["SIGTERM", "SIGKILL"]);
    expect(server.isRunning).toBe(true);
  });

  it("coalesces concurrent stop calls and signals once", async () => {
    const server = new MockAgentServer({ binaryPath: "unused" });
    const child = new FakeChild();
    (server as unknown as { process: FakeChild }).process = child;

    await Promise.all([server.stop(5), server.stop(5)]);
    expect(child.signals).toEqual(["SIGTERM", "SIGKILL"]);
  });

  it("does not signal an already-exited child", async () => {
    const server = new MockAgentServer({ binaryPath: "unused" });
    const child = new FakeChild();
    child.exitCode = 1;
    (server as unknown as { process: FakeChild }).process = child;
    await server.stop(5);
    expect(child.signals).toEqual([]);
  });
});

// Review K-22: both env-var names, the same precedence as the Python SDK and
// the npx launcher, and no walk up into parent directories.
describe("findBinary discovery", () => {
  const saved = {
    binary: process.env.MOCKAGENTS_BINARY,
    bin: process.env.MOCKAGENTS_BIN,
    path: process.env.PATH,
    cwd: process.cwd(),
  };
  let tmp: string | undefined;

  afterEach(() => {
    process.chdir(saved.cwd);
    for (const [key, value] of [
      ["MOCKAGENTS_BINARY", saved.binary],
      ["MOCKAGENTS_BIN", saved.bin],
      ["PATH", saved.path],
    ] as const) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
    if (tmp) rmSync(tmp, { recursive: true, force: true });
    tmp = undefined;
  });

  function fakeFile(name: string): string {
    tmp ??= mkdtempSync(join(tmpdir(), "ma-ts-bin-"));
    const p = join(tmp, name);
    writeFileSync(p, "x");
    chmodSync(p, 0o755);
    return p;
  }

  function trustedFixture() {
    tmp ??= mkdtempSync(join(tmpdir(), "ma-ts-bin-"));
    const root = join(tmp, "trusted");
    const directory = join(root, "bin");
    mkdirSync(directory, { recursive: true });
    const binary = join(directory, process.platform === "win32" ? "mockagents.exe" : "mockagents");
    writeFileSync(binary, "installed");
    chmodSync(binary, 0o755);
    return { location: { root, directory }, binary };
  }

  const cases: Array<{
    name: string;
    binary?: string;
    bin?: string;
    want: "binary" | "bin" | "installed";
  }> = [
    { name: "MOCKAGENTS_BINARY only", binary: "a", want: "binary" },
    { name: "MOCKAGENTS_BIN only", bin: "b", want: "bin" },
    { name: "both set: MOCKAGENTS_BINARY wins", binary: "a", bin: "b", want: "binary" },
    { name: "MOCKAGENTS_BINARY missing on disk: MOCKAGENTS_BIN used", binary: "missing", bin: "b", want: "bin" },
    { name: "neither set", want: "installed" },
  ];
  for (const c of cases) {
    it(c.name, () => {
      delete process.env.MOCKAGENTS_BINARY;
      delete process.env.MOCKAGENTS_BIN;
      const a = fakeFile("fake-a");
      const b = fakeFile("fake-b");
      fakeFile(process.platform === "win32" ? "mockagents.exe" : "mockagents");
      const installed = trustedFixture();
      process.env.PATH = tmp!;
      if (c.binary) process.env.MOCKAGENTS_BINARY = c.binary === "missing" ? join(tmp!, "nope") : a;
      if (c.bin) process.env.MOCKAGENTS_BIN = b;
      const got = findBinaryInTrustedLocations([installed.location]);
      if (c.want === "binary") expect(got).toBe(a);
      else if (c.want === "bin") expect(got).toBe(b);
      else expect(got).toBe(installed.binary);
    });
  }

  it("rejects working-directory candidates unless explicitly selected", () => {
    delete process.env.MOCKAGENTS_BINARY;
    delete process.env.MOCKAGENTS_BIN;
    const name = process.platform === "win32" ? "mockagents.exe" : "mockagents";
    const planted = fakeFile(name);
    const nested = join(tmp!, "sdk", "typescript");
    mkdirSync(nested, { recursive: true });
    process.chdir(nested);
    process.env.PATH = tmp!;
    const workspaceLocation = { root: tmp!, directory: tmp! };
    expect(() => findBinaryInTrustedLocations([])).toThrow(/binary not found/);

    process.chdir(tmp!);
    process.env.PATH = ".";
    expect(() => findBinaryInTrustedLocations([workspaceLocation])).toThrow(/binary not found/);

    process.env.MOCKAGENTS_BINARY = planted;
    expect(findBinaryInTrustedLocations([])).toBe(planted);
  });

  it("rejects candidates that resolve outside a trusted root", () => {
    delete process.env.MOCKAGENTS_BINARY;
    delete process.env.MOCKAGENTS_BIN;
    tmp ??= mkdtempSync(join(tmpdir(), "ma-ts-bin-"));
    const trustedRoot = join(tmp, "trusted");
    const outside = join(tmp, "outside");
    mkdirSync(trustedRoot);
    mkdirSync(outside);
    const binary = join(outside, process.platform === "win32" ? "mockagents.exe" : "mockagents");
    writeFileSync(binary, "outside");
    chmodSync(binary, 0o755);

    expect(() =>
      findBinaryInTrustedLocations([{ root: trustedRoot, directory: outside }]),
    ).toThrow(/binary not found/);
  });

  it("findBinary and the constructor default honour the env override", () => {
    const explicit = fakeFile("fake-a");
    process.env.MOCKAGENTS_BINARY = explicit;
    expect(findBinary()).toBe(explicit);
    expect(new MockAgentServer().binaryPath).toBe(explicit);
  });

  it.skipIf(process.platform === "win32")("skips an installed file that is not executable", () => {
    delete process.env.MOCKAGENTS_BINARY;
    delete process.env.MOCKAGENTS_BIN;
    const installed = trustedFixture();
    chmodSync(installed.binary, 0o644);
    expect(() => findBinaryInTrustedLocations([installed.location])).toThrow(/binary not found/);
  });

  it("fails closed when no trusted candidate exists", () => {
    delete process.env.MOCKAGENTS_BINARY;
    delete process.env.MOCKAGENTS_BIN;
    process.env.PATH = tmp ?? "";
    expect(() => findBinaryInTrustedLocations([])).toThrow(
      /set binaryPath, MOCKAGENTS_BINARY, or MOCKAGENTS_BIN/,
    );
  });
});

// Review K-23: a child that dies before /health passes must fail start()
// promptly, not after the full health timeout.
describe("MockAgentServer early exit", () => {
  it("rejects fast with the exit status when the child exits before ready", async () => {
    // `node start --port …` exits at once (no module named "start").
    const server = new MockAgentServer({ binaryPath: process.execPath, agentsDir: "." });
    const started = Date.now();
    await expect(server.start(10_000)).rejects.toThrow(/exited before becoming ready/);
    expect(Date.now() - started).toBeLessThan(5_000);
    expect(server.isRunning).toBe(false);
  });
});
