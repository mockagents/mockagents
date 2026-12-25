# Installation

The latest release is **0.5.0**. A binary from the releases page and `go install`
both work today. The container image, PyPI, npm and Homebrew packages are built
in the repository but not published yet; each section below gives a route that
works in the meantime.

!!! note "These docs follow `main`"
    A few things described here may be newer than the last release. The
    `Unreleased` section of the
    [changelog](https://github.com/mockagents/mockagents/blob/main/CHANGELOG.md)
    lists them. To get them now, install with `@main` (see [Go Install](#go-install)).

## Binary Download

Download pre-built binaries from [GitHub Releases](https://github.com/mockagents/mockagents/releases):

| Platform | Architecture | Download (`<version>` is the release, e.g. `0.5.0`) |
|----------|-------------|----------|
| Linux | x86-64 | `mockagents_<version>_linux_amd64.tar.gz` |
| Linux | ARM64 | `mockagents_<version>_linux_arm64.tar.gz` |
| macOS | Intel | `mockagents_<version>_darwin_amd64.tar.gz` |
| macOS | Apple Silicon | `mockagents_<version>_darwin_arm64.tar.gz` |
| Windows | x86-64 | `mockagents_<version>_windows_amd64.zip` |

For example, on Linux x86-64:

```bash
VERSION=0.5.0
BASE="https://github.com/mockagents/mockagents/releases/download/v${VERSION}"
curl -fsSLO "$BASE/mockagents_${VERSION}_linux_amd64.tar.gz"
curl -fsSLO "$BASE/checksums.txt"
sha256sum --check --ignore-missing checksums.txt   # macOS: shasum -a 256 --check --ignore-missing
tar xzf "mockagents_${VERSION}_linux_amd64.tar.gz" mockagents
sudo mv mockagents /usr/local/bin/
```

`/usr/local/bin` is a good place for it: the SDKs look there by themselves (see
[How the SDKs find the binary](#how-the-sdks-find-the-binary)).

## Go Install

```bash
go install github.com/mockagents/mockagents/cmd/mockagents@latest   # last release
go install github.com/mockagents/mockagents/cmd/mockagents@main     # current development version
```

Requires Go 1.26+. The binary goes to `$(go env GOPATH)/bin`, which must be on
your `PATH`. Version 0.5.0 installed this way reports `mockagents version dev`;
the release binary reports `0.5.0`.

## Docker

!!! warning "Not published yet"
    `docker pull mockagents/mockagents` fails: there is no image on Docker Hub or
    GHCR. Build it from a checkout:

    ```bash
    git clone https://github.com/mockagents/mockagents.git
    docker build -t mockagents/mockagents mockagents
    ```

```bash
# Run with mounted agents
docker run -p 127.0.0.1:8080:8080 -v "$PWD/agents:/agents:ro" mockagents/mockagents

# Persist interaction/audit logs across restarts (the image runs from /data)
docker run -p 127.0.0.1:8080:8080 -v "$PWD/agents:/agents:ro" -v mockagents-data:/data mockagents/mockagents
```

`127.0.0.1:` keeps the server private to your machine. With `-p 8080:8080` anyone on
your network can use it, because it has no login by default.

Without a mount on `/agents`, the image serves one example agent. An empty mount is
an error.

The container runs as a non-root user from the `/data` volume, so SQLite
state and `mockagents init` scaffolds land there. Set
`MOCKAGENTS_DATA_DIR=/some/dir` to relocate state elsewhere.

## SDKs

There are SDKs for Python, TypeScript and Go. Each has a client, a server
manager, scenarios, assertions and streaming helpers; the
[parity table](../sdk/go-sdk.md#parity-with-the-other-sdks) lists the differences.

=== "Python"

    Not on PyPI yet. Install from the repository, in a virtual environment:

    ```bash
    pip install "mockagents @ git+https://github.com/mockagents/mockagents.git#subdirectory=sdk/python"
    ```

=== "TypeScript"

    Not on npm yet. Build the packages from a checkout: see the
    [TypeScript SDK guide](../sdk/typescript-sdk.md#install).

=== "Go"

    ```bash
    go get github.com/mockagents/mockagents/sdk/go/mockagents
    ```

### How the SDKs find the binary

The SDKs start the `mockagents` binary for you, but they do not install it and
they do not search `PATH`. Each one checks, in order:

1. the path you pass in code (`binary_path`, `binaryPath`, `BinaryPath`);
2. `MOCKAGENTS_BINARY`, then `MOCKAGENTS_BIN`;
3. the standard system and Homebrew directories, such as `/usr/local/bin`.

A binary from `go install` is in none of those directories, so point to it:

```bash
export MOCKAGENTS_BINARY="$(go env GOPATH)/bin/mockagents"
```

The Python SDK can also download a checksum-verified binary: run
`mockagents-install` once, or set `MOCKAGENTS_AUTO_DOWNLOAD=1`. The Go SDK's
`NewInProcessClient` runs the engine inside your test and needs no binary.

## Not available yet

These commands appear in the project but fail today, because the packages behind
them are not public yet: `brew install mockagents/tap/mockagents`,
`npx mockagents`, `pipx install mockagents`, `pip install mockagents`,
`npm install @mockagents/sdk` and `docker pull mockagents/mockagents`. The
[install-paths workflow](https://github.com/mockagents/mockagents/actions/workflows/install-paths.yml)
checks each one daily.

## Verify Installation

```bash
mockagents --version
```

Next: the [Quickstart](quickstart.md).
