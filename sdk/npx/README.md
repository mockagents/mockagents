# mockagents (npx launcher)

Run the launcher from a checkout with Node.js 18 or later. The package version in
this checkout may have no matching binary on GitHub Releases. Install a
[released CLI](https://github.com/mockagents/mockagents/releases) and choose it
explicitly. From the repository root on macOS or Linux, run the following.

```bash
export MOCKAGENTS_BINARY="$(command -v mockagents)"
node sdk/npx/bin/mockagents.js --version
node sdk/npx/bin/mockagents.js start --agents-dir examples
```

Keep that terminal running. In another terminal, point the OpenAI client at
`http://127.0.0.1:8080/v1` with a dummy API key. Several examples share
`gpt-4o`. Use a separate directory with one fixture to test a specific agent.

When a matching release exists, the launcher can download and verify the
platform archive automatically. It caches the binary by version, OS and
architecture. All command arguments pass through to the binary.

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

See the [installation guide](https://mockagents.github.io/mockagents/getting-started/installation/)
for CLI options and registry availability.

> This package is the CLI launcher. The TypeScript SDK (a client library and server
> manager for tests) is a separate package, `@mockagents/sdk`.

License: Apache-2.0.
