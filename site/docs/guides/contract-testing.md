# Contract testing

Your application depends on parts of an agent: its name, its tools, their
parameters. A contract check compares two versions of an agent and tells you
whether the change could break a consumer.

## Compare two versions

```yaml title="v1.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: weather
spec:
  protocol: openai-chat-completions
  model: weather
  tools:
    - name: get_weather
      description: Current weather
      parameters:
        type: object
        properties:
          city: { type: string }
        required: [city]
  behavior:
    scenarios:
      - name: default
        response: { content: "Sunny." }
```

```yaml title="v2.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: weather
spec:
  protocol: openai-chat-completions
  model: weather
  tools:
    - name: get_weather
      description: Current weather for a city
      parameters:
        type: object
        properties:
          city: { type: string }
          unit: { type: string }
        required: [city, unit]
  behavior:
    scenarios:
      - name: default
        response: { content: "Sunny." }
```

```bash
mockagents contract diff v1.yaml v2.yaml
```

```text
  [info] tools.get_weather.description: description changed
  [additive] tools.get_weather.properties.unit: property "unit" added
  [breaking] tools.get_weather.required: parameter "unit" newly required

breaking changes detected
```

The command exits with `1` when there is a breaking change, `0` when there is none, and
`2` when a file cannot be read. Use `--format json` for scripts.

## What counts as breaking

| Change | Severity |
|---|---|
| Agent renamed, or protocol changed | breaking |
| Tool removed | breaking |
| Parameter removed or newly required | breaking |
| **Any** change inside a parameter, even a higher `maximum` or a new description | breaking |
| Parameter object made stricter, such as adding `additionalProperties: false` | breaking |
| Scenario removed or renamed | breaking |
| `streaming.enabled` turned off | breaking |
| Tool, scenario, or optional parameter added; parameter no longer required; parameter object relaxed; streaming turned on | additive |
| Model name or tool description changed | info |

When the check cannot tell whether a change is safe, it reports *breaking*.

Match rules and replies are **not** part of the contract, and neither are the tool calls
in a reply. Cover those with a [test suite](test-suites.md).

## Keep a baseline in the repository

Extract the contract of your agent file once, commit it, and compare against it on every
pull request:

```bash
mkdir -p contracts
mockagents contract extract agents/weather.yaml -o contracts/weather.json
```

```bash
mockagents contract diff contracts/weather.json agents/weather.yaml
```

`diff` accepts YAML and extracted JSON on either side. When a breaking change is
intended, run `extract` again and commit the new baseline, so the change shows up in
review.

To compare with the main branch without a baseline file:

```bash
git show origin/main:agents/weather.yaml > /tmp/before.yaml
mockagents contract diff /tmp/before.yaml agents/weather.yaml
```

## Related

This checks your mock against itself. To check that a mock still matches the *real
provider*, see [Provider drift](provider-drift.md).
