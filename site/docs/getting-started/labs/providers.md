# Port one request across model APIs

A team is changing providers. Before changing application logic, prove that the same parcel lookup survives the request and response mapping. Allow 10 minutes.

[Start the practice server](setup.md) on `8180`. In a second terminal at the repository root, run the following command and paste each Python block at the prompt.

```sh
python -i demo/workshop/labs/client.py
```

## Establish a reference answer

```python
prompt = "track PK-42"
messages = [{"role": "user", "content": prompt}]
expected = "Parcel PK-42 is in transit."
assert answer(chat(prompt)) == expected
r = request("/v1/responses", {"model": "parcel", "input": prompt})
assert r.body["output"][0]["content"][0]["text"] == expected
```

Chat uses `choices`. Responses uses typed output items. This fixture returns a single message. A general Responses client needs to account for tool and other output items.

## Try the adapters your team uses

Run the reference block first. These are direct HTTP requests to MockAgents. No SDK, cloud account, local model download or provider key is required.

### Azure OpenAI

```python
az = request("/openai/deployments/parcel/chat/completions?api-version=2024-10-21", {"messages": messages})
assert answer(az) == expected
```

The deployment path selects `parcel` when the body omits `model`. Keep the SDK endpoint at the server root. [Azure setup](../../guides/providers/azure-openai.md)

### Anthropic Messages

```python
data = {"model": "parcel", "messages": messages, "max_tokens": 64}
headers = {"x-api-key": "mock", "anthropic-version": "2023-06-01"}
anthropic = request("/v1/messages", data, headers=headers)
assert anthropic.body["content"][0]["text"] == expected
assert request("/v1/messages", data).status == 401
```

The second request deliberately omits the simulated API key. Expect an authentication error from this adapter. [Anthropic setup and thinking options](../../guides/providers/anthropic.md)

### Google Gemini

```python
turn = {"role": "user", "parts": [{"text": prompt}]}
gemini = request("/v1beta/models/parcel:generateContent", {"contents": [turn]})
assert gemini.body["candidates"][0]["content"]["parts"][0]["text"] == expected
```

The model is in the URL. Gemini uses parts inside candidates. [Gemini setup](../../guides/providers/gemini.md)

### Amazon Bedrock Converse

```python
turn = {"role": "user", "content": [{"text": prompt}]}
bedrock = request("/model/parcel/converse", {"messages": [turn]})
assert bedrock.body["output"]["message"]["content"][0]["text"] == expected
```

Use the Converse route. The mock does not implement InvokeModel. [Bedrock setup](../../guides/providers/bedrock.md)

### Ollama chat

```python
local = request("/api/chat", {"model": "parcel", "messages": messages, "stream": False})
assert local.body["done"] and local.body["message"]["content"] == expected
```

Select a single JSON reply for this comparison. Streaming uses newline-delimited JSON. [Ollama setup](../../guides/providers/ollama.md)

## Check your migration

Change `prompt` to `track ABC`, rebuild `messages` and set `expected` to `Send a tracking number.` Repeat the adapters you use. A 404 suggests a route or base URL error. An unexpected answer suggests the wrong model, deployment, or old prompt.

This checks transport and response extraction. Only OpenAI Chat and the matching Azure surface enforce the structured-output option in these labs. Review the [feature matrix](../../reference/feature-matrix.md) before extending the comparison to [schemas](structured.md) or [streams](streaming.md).
