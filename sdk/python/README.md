# MockAgents Python SDK

MockAgents runs deterministic local stand-ins for OpenAI, Anthropic, Gemini,
MCP, and A2A APIs so application and agent tests do not call live providers.

## Install

Install from Git in an activated virtual environment. The version in this
checkout is a release candidate. Check [installation options](https://mockagents.github.io/mockagents/getting-started/installation/)
before trying a registry install.

```bash
pip install "mockagents @ git+https://github.com/mockagents/mockagents.git#subdirectory=sdk/python"
```

Python 3.10 through 3.13 is supported. The package controls the MockAgents Go
binary. [Install the CLI](https://github.com/mockagents/mockagents/releases)
separately and set `MOCKAGENTS_BINARY` to its absolute path. For example, on
macOS or Linux run `export MOCKAGENTS_BINARY="$(command -v mockagents)"`.

`mockagents-install` and `MOCKAGENTS_AUTO_DOWNLOAD=1` normally request the
SDK's own version. They require matching release assets. Use an explicit path
when the checkout is newer than the published CLI.

Automatic discovery checks fixed system and Homebrew install roots and ignores
`PATH`; select a repository-local or custom build explicitly with
`binary_path=...` or `MOCKAGENTS_BINARY`. Downloaded binaries and their release
archives are cached by requested version, operating system, and architecture.
Every cache reuse fetches the official release checksum, authenticates the
retained archive, and verifies the executable against it. A missing checksum,
legacy cache entry, or mismatch fails closed. Explicit and system-installed
binaries remain available offline; verified cache reuse requires access to the
release checksum. An explicit binary path always overrides the cache.

## Start a server

Run `mockagents init my-project` and `cd my-project` to create `./agents` before running the example.

```python
from mockagents import MockAgentServer

with MockAgentServer(agents_dir="./agents") as server:
    response = server.client().chat([
        {"role": "user", "content": "hello"},
    ])
```

The context manager owns the subprocess. It continuously drains stdout and
stderr, stops the child when startup fails, and reaps it on exit.

## pytest fixture

Install pytest with `python -m pip install pytest`. The installed pytest plugin provides `mockagents_server`, `mockagents`, and
`mockagents_client` fixtures. Configure definitions in `pytest.ini`:

```ini
[pytest]
mockagents_agents_dir = ./agents
```

The session fixture also accepts `--mockagents-agents-dir` and
`--mockagents-binary`. The command-line option wins, then the
`MOCKAGENTS_AGENTS_DIR` environment variable, then `pytest.ini`. A fixture startup failure is cleaned up before pytest
reports the error.

The `mockagents` fixture redirects provider SDKs through environment variables, so
create clients inside your functions rather than at import time.

See the [Python SDK guide](https://github.com/mockagents/mockagents/blob/main/site/docs/sdk/python-sdk.md)
for the full API, and the
[user documentation](https://github.com/mockagents/mockagents/tree/main/site/docs)
for agent schemas and protocol examples.
