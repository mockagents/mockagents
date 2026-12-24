# MockAgents Python SDK

MockAgents runs deterministic local stand-ins for OpenAI, Anthropic, Gemini,
MCP, and A2A APIs so application and agent tests do not call live providers.

## Install

```bash
pip install mockagents
```

The first version on PyPI is 0.6.0-rc.1. To install from the repository instead:

```bash
pip install "mockagents @ git+https://github.com/mockagents/mockagents.git#subdirectory=sdk/python"
```

Python 3.10 through 3.13 is supported. The package controls the MockAgents Go
binary. Install it separately, set `MOCKAGENTS_BINARY=/absolute/path/mockagents`,
download a verified copy with the `mockagents-install` command, or opt in to
verified downloads on first use with `MOCKAGENTS_AUTO_DOWNLOAD=1`.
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

The installed pytest plugin provides `mockagents_server`, `mockagents`, and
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
create clients inside your functions rather than at import time. `google-genai` 3.x
also needs `GOOGLE_GENAI_API_VERSION=v1beta`, because MockAgents serves Gemini under
`/v1beta` only.

See the [Python SDK guide](https://github.com/mockagents/mockagents/blob/main/site/docs/sdk/python-sdk.md)
for the full API, and the
[user documentation](https://github.com/mockagents/mockagents/tree/main/site/docs)
for agent schemas and protocol examples.
