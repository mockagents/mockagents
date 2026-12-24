# Azure OpenAI

The Azure routes return the same bodies as [OpenAI](openai.md). Only the URL and
the way you name the model differ.

## Connect

```yaml title="agents/azure.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: azure-shop
spec:
  protocol: openai-chat-completions
  model: my-gpt4o-deployment
  behavior:
    scenarios:
      - name: default
        response:
          content: "Hello from the mock deployment."
```

```python title="azure.py"
from openai import AzureOpenAI

client = AzureOpenAI(
    azure_endpoint="http://localhost:8080",
    api_key="mock",
    api_version="2024-10-21",
)

reply = client.chat.completions.create(
    model="my-gpt4o-deployment",
    messages=[{"role": "user", "content": "hi"}],
)
assert reply.choices[0].message.content == "Hello from the mock deployment."

vector = client.embeddings.create(model="text-embedding-3-small", input="hello")
assert len(vector.data[0].embedding) == 1536
```

**Set `spec.model` to your deployment name.** In Azure, the `model` argument is
the deployment.

## Routes

| Route | Notes |
|---|---|
| `POST /openai/deployments/{deployment}/chat/completions` | The deployment selects the agent, unless the body also has a `model` |
| `POST /openai/deployments/{deployment}/embeddings` | |
| `POST /openai/v1/chat/completions` | The newer v1 surface; the model comes from the body |
| `POST /openai/v1/embeddings` | |

For the v1 surface, use the ordinary `OpenAI` client with
`base_url="http://localhost:8080/openai/v1"`.

`api-version` is accepted and ignored. Microsoft Entra ID tokens are not checked.

## Not supported

There are no Azure routes for Responses, files, batches, or Realtime. If you need
one of those, point the ordinary OpenAI client at `/v1`. Azure content-filter
annotations are not produced on any route.
