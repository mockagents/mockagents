# Drop-in Recipes

Start the [quickstart project](../getting-started/quickstart.md) in one terminal.
Run the client examples in another terminal on the same machine. Use dummy
credentials for the mock and check the [feature matrix](../reference/feature-matrix.md)
for the operations you need.

```bash
mockagents start --agents-dir agents
```

Use the agent's `spec.model` in provider requests. Anonymous requests with a
single visible agent can fall back to it even for an unknown model name.
[Team servers](multi-tenancy.md) restrict visibility by tenant.

## Official SDKs

=== "OpenAI (Python)"

    ```python
    from openai import OpenAI
    client = OpenAI(base_url="http://127.0.0.1:8080/v1", api_key="mock")
    # or set OPENAI_BASE_URL=http://127.0.0.1:8080/v1 and construct OpenAI()
    ```

=== "OpenAI (JS/TS)"

    ```ts
    import OpenAI from "openai";
    const client = new OpenAI({ baseURL: "http://127.0.0.1:8080/v1", apiKey: "mock" });
    ```

=== "Anthropic (Python)"

    ```python
    from anthropic import Anthropic
    client = Anthropic(base_url="http://127.0.0.1:8080", api_key="mock")
    # or ANTHROPIC_BASE_URL=http://127.0.0.1:8080
    ```

=== "Anthropic (JS/TS)"

    ```ts
    import Anthropic from "@anthropic-ai/sdk";
    const client = new Anthropic({ baseURL: "http://127.0.0.1:8080", apiKey: "mock" });
    ```

=== "Gemini (google-genai)"

    ```python
    from google import genai
    client = genai.Client(
        api_key="mock",
        http_options={"base_url": "http://127.0.0.1:8080"},  # no /v1 or /v1beta
    )
    # or set GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:8080 and construct genai.Client()
    ```

    The older `google-generativeai` client ignores this base URL variable.
    Use the [Google Gen AI SDK setup](providers/gemini.md) for these examples.

=== "Gemini (JS/TS)"

    ```ts
    import { GoogleGenAI } from "@google/genai";
    const client = new GoogleGenAI({
      apiKey: "mock",
      httpOptions: { baseUrl: "http://127.0.0.1:8080" },
    });
    ```

## Frameworks

=== "Vercel AI SDK"

    ```ts
    import { generateText } from "ai";
    import { createOpenAI } from "@ai-sdk/openai";
    const openai = createOpenAI({ baseURL: "http://127.0.0.1:8080/v1", apiKey: "mock" });
    const { text } = await generateText({ model: openai("gpt-4o"), prompt: "hello" });
    ```

    The other providers need the version in the base URL, unlike the vendors' own SDKs:

    ```ts
    import { createAnthropic } from "@ai-sdk/anthropic";
    import { createGoogleGenerativeAI } from "@ai-sdk/google";
    const anthropic = createAnthropic({ baseURL: "http://127.0.0.1:8080/v1", apiKey: "mock" });
    const google = createGoogleGenerativeAI({ baseURL: "http://127.0.0.1:8080/v1beta", apiKey: "mock" });
    ```

=== "LangChain (Python)"

    ```python
    from langchain_openai import ChatOpenAI
    llm = ChatOpenAI(model="gpt-4o", base_url="http://127.0.0.1:8080/v1", api_key="mock")

    from langchain_anthropic import ChatAnthropic
    claude = ChatAnthropic(model="claude-3-5-sonnet", base_url="http://127.0.0.1:8080", api_key="mock")
    ```

    The Python SDK also ships zero-boilerplate adapters —
    `from mockagents.adapters import chat_openai, crewai_mock_llm, patched_env`.

=== "LlamaIndex"

    ```python
    from llama_index.llms.openai import OpenAI
    llm = OpenAI(model="gpt-4o", api_base="http://127.0.0.1:8080/v1", api_key="mock")
    ```

## In tests

- **pytest:** the `mockagents` fixture (part of the
  [Python SDK](../sdk/python-sdk.md)) sets the base-URL env vars for you — see
  [Testing AI Agents](testing-agents.md).
- **Vitest / Jest:** `setupMockAgents()` does the same — see the
  [TypeScript SDK](../sdk/typescript-sdk.md).
- **CI:** the [`setup-mockagents` GitHub Action](https://github.com/mockagents/mockagents/tree/main/deploy/actions/setup-mockagents)
  starts the server and exports `OPENAI_BASE_URL` / `ANTHROPIC_BASE_URL`. It does
  not set the Gemini variables; add those to your workflow yourself.

> Anything not listed here works too, as long as it lets you set the base URL
> (env var or client option). That's the whole point — MockAgents is a drop-in
> for the wire protocol, not a framework you integrate against.
