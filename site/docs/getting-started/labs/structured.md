# Validate an extraction and handle a refusal

An invoice service needs a predictable object. First test the output shape, then verify that the application can take a different path when extraction is refused. Allow 8 minutes.

[Start the practice server](setup.md) on `8180`. In a second terminal at the repository root, run the following command and paste each Python block at the prompt.

```sh
python -i demo/workshop/labs/client.py
```

## Require a JSON object

```python
model = "gpt-4o-structured"
schema = {"type": "object", "properties": {"name": {"type": "string"}}, "required": ["name"], "additionalProperties": False}
fmt = {"type": "json_schema", "json_schema": {"name": "event", "strict": True, "schema": schema}}
reply = chat("extract", model=model, response_format=fmt)
event = json.loads(answer(reply))
print(event)
assert isinstance(event["name"], str)
```

The structured output fixture deliberately supplies prose for `extract`. MockAgents can generate a schema-shaped object when the response needs it. Passing the shape check tells you nothing about whether a name is correct.

## Refuse before parsing

```python
reply = chat("ssn", model=model, response_format=fmt)
choice = reply.body["choices"][0]
assert reply.status == 200 and choice["message"]["refusal"]
print(choice["finish_reason"], choice["message"]["refusal"])
```

The input is a synthetic trigger word. When a refusal is present, hold the document and skip parsing. Inspect `.mockagents-lab/agents/structured-output-agent.yaml` to find the rule.

## Test a photo upload branch

```python
model = "gpt-4o-vision"
image = {"type": "image_url", "image_url": {"url": "https://example.test/parcel.png"}}
parts = [{"type": "text", "text": "parcel"}, image]
assert "see the image" in answer(chat(parts, model=model))
assert "Send me an image" in answer(chat("parcel", model=model))
```

The mock checks for an image part without fetching the URL or examining pixels. A URL inside plain text should take the fallback branch.

## If the result differs

If parsing fails, inspect the raw message, refusal and finish reason. Verify the route is Chat Completions and that the request used `response_format`. [OpenAI features](../../guides/providers/openai.md) · [Reconcile a batch](batch.md)
