# MockAgents Python SDK

MockAgents runs deterministic local stand-ins for OpenAI, Anthropic, Gemini,
MCP, and A2A APIs so application and agent tests do not call live providers.

## Install

In an activated virtual environment:

```bash
pip install mockagents
mockagents-install
```

Python 3.10 through 3.13 is supported. The package controls the MockAgents Go
binary. `mockagents-install` downloads the binary of the same version from
[GitHub Releases](https://github.com/mockagents/mockagents/releases). To download it
on first use instead, set `MOCKAGENTS_AUTO_DOWNLOAD=1`.

To use a binary you already have, set `MOCKAGENTS_BINARY=/absolute/path/to/mockagents`.
Don't look the path up with `command -v mockagents` in the virtual environment: there it
finds this package's own `mockagents` command, which the SDK refuses.

The first version on PyPI is 0.6.0-rc.3. To install from the repository instead:

```bash
pip install "mockagents @ git+https://github.com/mockagents/mockagents.git#subdirectory=sdk/python"
```

The repository can be newer than the published binaries. `mockagents-install` then
finds no matching release, so set `MOCKAGENTS_BINARY`.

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

## LangChain compatibility

The unreleased source version's `langchain` extra uses the following provider
packages. The base SDK still supports Python 3.10 through 3.13 and does not
import LangChain unless an adapter is called.

| Package | Supported range |
| --- | --- |
| `langchain-openai` | `>=1.1.14,<2.0.0` |
| `langchain-anthropic` | `>=1.4.6,<2.0.0` |
| `langsmith` | `>=0.16.12,<1.0.0` |

These minimums replace the older `0.2.0` provider floors. Upgrade application
constraints and regenerate your lockfile together; a project pinned to
`langchain-core<1` cannot use these providers. The adapter calls `chat_openai`,
`chat_anthropic`, and `patched_env` keep their existing signatures and URL rules.
Applications using other LangChain or LangGraph APIs should also follow their
[upstream migration guide](https://docs.langchain.com/oss/python/migrate/langchain-v1)
and run their own integration tests.

Install this source version in a fresh Python 3.11+ virtual environment:

```bash
python -m pip install --upgrade "mockagents[langchain] @ git+https://github.com/mockagents/mockagents.git#subdirectory=sdk/python"
python -m pip check
```

The LangChain extra requires Python 3.11 or later. Python 3.10 resolves an older
LangSmith dependency graph containing unfixed `orjson` advisories; the explicit
LangSmith floor prevents that graph from being installed. The base SDK and its
development extra still support Python 3.10. Compatibility CI checks that the
LangChain extra rejects Python 3.10, installs the built wheel with exact provider
and LangSmith minimums on Python 3.11, and tests the current supported provider
versions on Python 3.13. It exercises real synchronous and asynchronous calls, streaming, tool
binding, and environment-based client creation against a local MockAgents
process, without provider credentials or live model calls.

See the [Python SDK guide](https://github.com/mockagents/mockagents/blob/main/site/docs/sdk/python-sdk.md)
for the full API, and the
[user documentation](https://github.com/mockagents/mockagents/tree/main/site/docs)
for agent schemas and protocol examples.
