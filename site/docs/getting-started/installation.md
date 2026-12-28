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
sha256sum --check --ignore-missing checksums.txt || exit 1
tar xzf "mockagents_${VERSION}_linux_amd64.tar.gz" mockagents
sudo mv mockagents /usr/local/bin/
```

On macOS use the appropriate Darwin archive. Compare the hash from
`shasum -a 256 <archive>` against its entry in `checksums.txt` before extraction.
On Windows, compare `(Get-FileHash .\mockagents_0.5.0_windows_amd64.zip -Algorithm SHA256).Hash`
to the ZIP entry in the same release's checksum file. Extract the ZIP only if the hashes
match. Add the directory that contains `mockagents.exe` to `PATH` and open a new terminal.

`/usr/local/bin` is a good place for it: the SDKs look there by themselves (see
[How the SDKs find the binary](#how-the-sdks-find-the-binary)).

## Go Install

Choose one version. For the released CLI, run the following.

```bash
go install github.com/mockagents/mockagents/cmd/mockagents@latest
```

For features listed under **Unreleased**, use
`go install github.com/mockagents/mockagents/cmd/mockagents@main` instead.
The [module file](https://github.com/mockagents/mockagents/blob/main/go.mod)
specifies the minimum Go version and preferred toolchain.
Add the directory printed by `go env GOBIN` to your `PATH`. When that setting is
empty, use the `bin` folder under `go env GOPATH`.
A Go installation can report `mockagents version dev`. Check the module revision
with `go version -m` followed by the path to the installed executable.

## Docker

!!! warning "Not published yet"
    `docker pull mockagents/mockagents` fails: there is no image on Docker Hub or
    GHCR. Build it from a checkout:

    ```bash
    git clone https://github.com/mockagents/mockagents.git
    docker build -t mockagents/mockagents mockagents
    ```

Run one of the following commands. The first uses the example included in the
image. The second needs an existing `agents` directory with a valid agent.

```bash
docker run --rm -p 127.0.0.1:8080:8080 mockagents/mockagents

# Alternatively, use your own fixtures and keep the logs in a named volume.
docker run --rm -p 127.0.0.1:8080:8080 -v "$PWD/agents:/agents:ro" -v mockagents-data:/data mockagents/mockagents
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

The SDK server helpers can start the CLI for you. They ignore `PATH` during
automatic discovery and look in these locations first.

1. the path you pass in code (`binary_path`, `binaryPath`, `BinaryPath`);
2. `MOCKAGENTS_BINARY`, then `MOCKAGENTS_BIN`;
3. the standard system and Homebrew directories, such as `/usr/local/bin`.

If the CLI already runs in your shell, set the path in the same terminal as your tests.
For Python, do it before you install the SDK, or before you activate an environment that
has it. The package adds its own `mockagents` command, which these commands would find
instead of the CLI.

=== "macOS or Linux"

    ```bash
    export MOCKAGENTS_BINARY="$(command -v mockagents)"
    ```

=== "Windows PowerShell"

    ```powershell
    $env:MOCKAGENTS_BINARY = (Get-Command mockagents.exe).Source
    ```

The Python SDK and the Node launcher can download a binary for their package
version. A development checkout can be ahead of the [published binaries](https://github.com/mockagents/mockagents/releases).
In that case, use the explicit path above. Python also contacts GitHub to verify
cached downloads. Use an installed binary for offline runs.
The Go SDK's `NewInProcessClient` needs no binary.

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
