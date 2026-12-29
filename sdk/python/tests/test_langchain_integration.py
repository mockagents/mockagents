"""Exercise installed LangChain providers against a disposable MockAgents process.

The base SDK suite can run without optional dependencies. The compatibility CI
matrix sets MOCKAGENTS_LANGCHAIN_REQUIRED=1, so missing packages or a missing
explicit MOCKAGENTS_BINARY fail that gate instead of silently skipping it.
"""

from __future__ import annotations

import asyncio
import importlib
import os
from pathlib import Path

import pytest
import yaml

from mockagents import MockAgentServer
from mockagents.adapters import chat_anthropic, chat_openai, patched_env


PROVIDERS = {
    "openai": (chat_openai, "langchain_openai", "ChatOpenAI", "gpt-4o"),
    "anthropic": (chat_anthropic, "langchain_anthropic", "ChatAnthropic", "claude-test"),
}
GREETING = "Hello from the local compatibility fixture."
TOOL = {
    "name": "lookup_order",
    "description": "Look up an order.",
    "parameters": {
        "type": "object",
        "properties": {"order_id": {"type": "string"}},
        "required": ["order_id"],
    },
}


@pytest.fixture(scope="module")
def langchain_server(tmp_path_factory):
    required = os.environ.get("MOCKAGENTS_LANGCHAIN_REQUIRED") == "1"
    try:
        for _, module, _, _ in PROVIDERS.values():
            importlib.import_module(module)
    except ImportError as exc:
        if required:
            pytest.fail(f"LangChain compatibility dependencies are required: {exc}")
        pytest.skip("install mockagents[langchain] to run provider integration tests")

    binary = os.environ.get("MOCKAGENTS_BINARY")
    if not binary or not Path(binary).is_file():
        if required:
            pytest.fail("MOCKAGENTS_BINARY must identify a built MockAgents executable")
        pytest.skip("set MOCKAGENTS_BINARY to run provider integration tests")

    root = tmp_path_factory.mktemp("langchain-compatibility")
    agents = root / "agents"
    agents.mkdir()
    for provider, (_, _, _, model) in PROVIDERS.items():
        protocol = "openai-chat-completions" if provider == "openai" else "anthropic-messages"
        definition = {
            "apiVersion": "mockagents/v1",
            "kind": "Agent",
            "metadata": {"name": f"langchain-{provider}"},
            "spec": {
                "protocol": protocol,
                "model": model,
                "tools": [{**TOOL, "responses": [{"default": True, "response": {"status": "shipped"}}]}],
                "behavior": {
                    "scenarios": [
                        {
                            "name": "tool",
                            "match": {"content_contains": "lookup"},
                            "response": {
                                "tool_calls": [{"name": "lookup_order", "arguments": {"order_id": "123"}}],
                            },
                        },
                        {"name": "greeting", "response": {"content": GREETING}},
                    ],
                    "streaming": {"enabled": True, "chunk_size": 4, "chunk_delay_ms": 1},
                },
            },
        }
        (agents / f"{provider}.yaml").write_text(yaml.safe_dump(definition), encoding="utf-8")

    import httpx

    original_send = httpx.Client.send
    original_async_send = httpx.AsyncClient.send

    def local_send(client, request, *args, **kwargs):
        assert request.url.host == "127.0.0.1", f"unexpected external request: {request.url.host}"
        return original_send(client, request, *args, **kwargs)

    async def local_async_send(client, request, *args, **kwargs):
        assert request.url.host == "127.0.0.1", f"unexpected external request: {request.url.host}"
        return await original_async_send(client, request, *args, **kwargs)

    with pytest.MonkeyPatch.context() as patch:
        # Do not inherit tracing endpoints, credentials, or server settings from
        # a developer's shell. All data belongs to this fixture's temporary dir.
        for key in tuple(os.environ):
            if key.startswith(("OTEL_", "MOCKAGENTS_", "LANGSMITH_", "LANGCHAIN_")):
                patch.delenv(key)
        patch.setenv("MOCKAGENTS_DATA_DIR", str(root / "data"))
        patch.setenv("LANGSMITH_TRACING", "false")
        patch.setenv("LANGCHAIN_TRACING_V2", "false")
        patch.setenv("NO_PROXY", "127.0.0.1,localhost")
        patch.setattr(httpx.Client, "send", local_send)
        patch.setattr(httpx.AsyncClient, "send", local_async_send)
        with MockAgentServer(agents_dir=str(agents), binary_path=str(Path(binary).resolve())) as server:
            yield server


def _model(provider, server):
    factory, _, _, model = PROVIDERS[provider]
    return factory(server, model=model, temperature=0, max_tokens=64, max_retries=0, timeout=5)


@pytest.mark.parametrize("provider", PROVIDERS)
def test_real_provider_invoke(langchain_server, provider):
    model = _model(provider, langchain_server)
    reply = model.invoke("hello")
    assert reply.content == GREETING
    assert reply.usage_metadata["total_tokens"] > 0


@pytest.mark.parametrize("provider", PROVIDERS)
def test_real_provider_stream(langchain_server, provider):
    chunks = list(_model(provider, langchain_server).stream("hello"))
    assert len(chunks) > 1
    assert "".join(chunk.text for chunk in chunks) == GREETING


@pytest.mark.parametrize("provider", PROVIDERS)
def test_real_provider_tool_binding(langchain_server, provider):
    model = _model(provider, langchain_server).bind_tools([TOOL])
    reply = model.invoke("lookup order 123")
    assert len(reply.tool_calls) == 1
    assert reply.tool_calls[0]["name"] == "lookup_order"
    assert reply.tool_calls[0]["args"] == {"order_id": "123"}


@pytest.mark.parametrize("provider", PROVIDERS)
def test_real_provider_async_invoke_and_stream(langchain_server, provider):
    async def exercise():
        model = _model(provider, langchain_server)
        try:
            assert (await model.ainvoke("hello")).content == GREETING
            chunks = [chunk async for chunk in model.astream("hello")]
            assert "".join(chunk.text for chunk in chunks) == GREETING
        finally:
            # Close the provider SDK's pool before asyncio.run closes the loop,
            # including on assertion failure (Windows otherwise leaks a transport).
            client = model.root_async_client if provider == "openai" else model._async_client
            await client.close()

    asyncio.run(exercise())


@pytest.mark.parametrize("provider", PROVIDERS)
def test_patched_env_constructs_real_provider(langchain_server, provider):
    _, module_name, class_name, model_name = PROVIDERS[provider]
    client_class = getattr(importlib.import_module(module_name), class_name)
    names = (f"{provider.upper()}_BASE_URL", f"{provider.upper()}_API_KEY")
    before = {name: os.environ.get(name) for name in names}
    with patched_env(langchain_server, providers=(provider,)):
        model = client_class(model=model_name, max_tokens=64, max_retries=0, timeout=5)
        assert model.invoke("hello").content == GREETING
    assert {name: os.environ.get(name) for name in names} == before
