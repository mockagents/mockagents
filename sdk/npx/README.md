# mockagents (npx launcher)

Run the [MockAgents](https://github.com/mockagents/mockagents) mock server without
installing it. It stands in for the OpenAI, Anthropic and Gemini APIs, so you can
test AI agents without calling a real model. Requires Node.js 18 or later.

```bash
npx mockagents start
```

In a directory without an `agents` folder this serves a built-in example agent. Add
`--agents-dir` to serve your own. Keep that terminal running. In another terminal,
point your app at the server with a dummy API key:

```bash
export OPENAI_BASE_URL=http://127.0.0.1:8080/v1
export OPENAI_API_KEY=mock-key
```

On first run the launcher downloads the `mockagents` binary of its own version from
[GitHub Releases](https://github.com/mockagents/mockagents/releases) and checks its
SHA-256 checksum. It caches the binary by version, OS and architecture. All command
arguments pass through to the binary.

**Binary resolution order:** `$MOCKAGENTS_BINARY` → `$MOCKAGENTS_BIN` → the npx
cache. To use an existing binary instead of downloading, set
`MOCKAGENTS_BINARY=/path/to/mockagents` (`MOCKAGENTS_BIN`, the name the
TypeScript and Go SDKs also read, works too).

On Windows the release `.zip` is extracted with the `tar.exe` in
`%SystemRoot%\System32` (bsdtar, Windows 10 1803+), called by absolute path, so
a GNU `tar` earlier on `PATH` (Git Bash) cannot break the install.

The launcher forwards `SIGINT`, `SIGTERM` and `SIGHUP` to the server and exits
with the server's exit code (or signal). Ctrl+C in a terminal stops both. A script or
process supervisor that signals only the `npx` process can leave the server running.
In that case signal the whole process group, or install the package and run
`node_modules/.bin/mockagents`, which receives the signal directly.

## Run it from a checkout

The first version on npm is 0.6.0-rc.2. The version in a checkout may have no
matching binary on GitHub Releases, so install a
[released CLI](https://github.com/mockagents/mockagents/releases) and choose it
explicitly. From the repository root on macOS or Linux:

```bash
export MOCKAGENTS_BINARY="$(command -v mockagents)"
node sdk/npx/bin/mockagents.js --version
node sdk/npx/bin/mockagents.js start --agents-dir examples
```

Several examples share `gpt-4o`. Use a separate directory with one fixture to test a
specific agent.

See the [installation guide](https://mockagents.github.io/mockagents/getting-started/installation/)
for other ways to install the CLI.

> This package is the CLI launcher. The TypeScript SDK (a client library and server
> manager for tests) is a separate package, `@mockagents/sdk`.

License: Apache-2.0.
