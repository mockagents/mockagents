# Keep two customers' conversations separate

A support agent should recognize a returning customer without giving a new customer the same welcome. Try both session headers and stored conversations. Allow 7 minutes.

[Start the practice server](setup.md) on `8180`. In a second terminal at the repository root, run the following command and paste each Python block at the prompt.

```sh
python -i demo/workshop/labs/client.py
```

## Interleave two sessions

```python
from uuid import uuid4
a, b = uuid4().hex, uuid4().hex
print(answer(chat("hello", session=a)))
assert answer(chat("again", session=b)) == "Send a tracking number."
assert answer(chat("again", session=a)) == "Welcome back."
```

The second customer is on turn one. The first customer is on turn two. Inspect `returning` in `.mockagents-lab/agents/parcel.yaml`. Both the keyword and `turn_number: 2` must match.

## Try a variation

Send `again` to customer A once more.

```python
assert answer(chat("again", session=a)) == "Send a tracking number."
```

On turn three the fallback wins. Generate new IDs at the start of each test so that earlier turns cannot change the result.

## Persist and inspect a Responses conversation

```python
conversation = request("/v1/conversations", {}).body["id"]
result = request("/v1/responses", {"model": "parcel", "input": "track PK-42", "conversation": conversation})
assert result.body["status"] == "completed"
items = request("/v1/conversations/" + conversation + "/items")
print(items.body["data"])
assert len(items.body["data"]) >= 2
```

Find the user message and the assistant's reply. This time the server stores conversation items. With Chat Completions the application supplies the message history needed for the next call. A session header alone does not resend a tool result.

## If the result differs

A missing ID after a restart is expected for in-memory conversations. Recreate the conversation and reuse its returned ID. If parallel tests influence one another, check for a hard-coded session ID first.

Next try [tool calls](tools.md). See [session isolation](../../guides/sessions.md), [OpenAI Responses](../../guides/providers/openai.md) and [templates](../../guides/response-templates.md).
