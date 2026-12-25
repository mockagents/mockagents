# Use one expectation across three SDKs

Start with one observable behavior. For `track PK-42`, every client should see `Parcel PK-42 is in transit.` Allow 8 minutes after installing the SDK you choose. The [standalone workshop clients](../workshop.md) work without installing these packages.

## Establish the HTTP baseline

Start the [practice server](setup.md). From the root of the checkout run the following command in a second terminal.

```sh
python -i demo/workshop/labs/client.py
```

```python
assert answer(chat("track PK-42")) == "Parcel PK-42 is in transit."
```

Exit Python. Pick one section. Python and TypeScript use the already running server. Go will load the same fixture directory into an isolated server in the test process.

## Python and pytest

Use a clean virtual environment to avoid picking up unrelated pytest plugins. Install the local Python SDK and pytest. Save the test below as `.mockagents-lab/test_parcel.py`.

```sh
python -m pip install ./sdk/python pytest
```

```python
from mockagents import MockAgentClient

def test_parcel():
    client = MockAgentClient(base_url="http://127.0.0.1:8180")
    reply = client.chat(messages=[{"role": "user", "content": "track PK-42"}], model="parcel")
    assert reply.content == "Parcel PK-42 is in transit."
```

```sh
python -m pytest -q .mockagents-lab/test_parcel.py
```

Expect one pass. The [pytest fixtures](../../sdk/python-sdk.md) can also start a server for a whole test session.

## TypeScript and Vitest

Follow the [SDK and Vitest installation](../../sdk/typescript-sdk.md) in your test project. Save this as `parcel.test.ts` in that project and run `npx vitest run parcel.test.ts` there.

```typescript
import { expect, test } from "vitest"
import { MockAgentClient } from "@mockagents/sdk"

test("looks up a parcel", async () => {
  const client = new MockAgentClient({ baseUrl: "http://127.0.0.1:8180" })
  const reply = await client.chat(
    [{ role: "user", content: "track PK-42" }], { model: "parcel" }
  )
  expect(reply.content).toBe("Parcel PK-42 is in transit.")
})
```

Expect one passing test. For the independent Node.js application try [stock dispatch](tools.md).

## Go in-process

Save this as `.mockagents-lab/parcel_test.go`. The Go test runs in the file's directory, so `agents` resolves to the practice fixtures.

```go
package parcel

import (
    "context"
    "testing"

    "github.com/mockagents/mockagents/sdk/go/mockagents"
)

func TestParcel(t *testing.T) {
    c, err := mockagents.NewInProcessClient(mockagents.InProcessOptions{AgentsDir: "agents"})
    if err != nil { t.Fatal(err) }
    defer c.Close()
    messages := []mockagents.ChatMessage{{Role: "user", Content: "track PK-42"}}
    reply, err := c.Chat(context.Background(), messages, mockagents.ChatOptions{Model: "parcel"})
    if err != nil { t.Fatal(err) }
    mockagents.Expect(t, reply).ToHaveContentContaining("Parcel PK-42 is in transit.")
}
```

```sh
go test ./.mockagents-lab -run TestParcel -count=1
```

Expect `ok` even if the external server is stopped. The request won't appear in the external log. See the [Go SDK](../../sdk/go-sdk.md) for HTTP mode.

## Prove the assertion works

Change only the prompt to `track ABC`. The test should fail. Expect `Send a tracking number.` for this input, then restore the original test. If Python or TypeScript cannot connect, verify the server root URL without a trailing `/v1`. For existing applications see [framework integrations](../../guides/framework-testing.md) and [drop-in recipes](../../guides/drop-in-recipes.md).
