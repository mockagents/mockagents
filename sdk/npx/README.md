# mockagents (npx launcher)

Run the [MockAgents](https://github.com/mockagents/mockagents) mock server with
no install — a drop-in mock for the OpenAI, Anthropic & Gemini APIs for testing
AI agents.

> **Not on npm yet.** `npx mockagents` fails until the package is published. To
> run the launcher now, use a checkout: `npx ./mockagents/sdk/npx start --agents-dir ./agents`.

```bash
npx mockagents start --agents-dir ./agents
# then point your app at it (no code changes):
export OPENAI_BASE_URL=http://localhost:8080/v1
```

On first run this downloads the platform-matched `mockagents` binary from GitHub
Releases (sha256-verified, fail-closed) and caches it by requested version,
operating system, and architecture; subsequent runs reuse only that exact slot.
Downloads publish atomically after verification, so concurrent or interrupted
installs cannot expose a partial executable. All arguments pass through to the binary
(`start`, `validate`, `test`, `record`, `replay`, `mcp`, …).

**Binary resolution order:** `$MOCKAGENTS_BINARY` → `$MOCKAGENTS_BIN` → the npx
cache. To use an existing binary instead of downloading, set
`MOCKAGENTS_BINARY=/path/to/mockagents` (`MOCKAGENTS_BIN`, the name the
TypeScript and Go SDKs also read, works too).

On Windows the release `.zip` is extracted with the `tar.exe` in
`%SystemRoot%\System32` (bsdtar, Windows 10 1803+), called by absolute path, so
a GNU `tar` earlier on `PATH` (Git Bash) cannot break the install.

The launcher forwards `SIGINT`, `SIGTERM` and `SIGHUP` to the server and exits
with the server's exit code (or signal), so stopping `npx mockagents` from a
process supervisor or a cancelled CI step stops the server too.

**Other installs:** a binary from
[GitHub Releases](https://github.com/mockagents/mockagents/releases), or
`go install github.com/mockagents/mockagents/cmd/mockagents@latest`. The Homebrew
formula (`brew install mockagents/tap/mockagents`) and the container image
(`mockagents/mockagents`) are not published yet.

> This package is the CLI launcher. The TypeScript SDK (a client library and server
> manager for tests) is a separate package, `@mockagents/sdk`.

License: Apache-2.0.
