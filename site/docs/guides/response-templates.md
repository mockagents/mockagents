# Response templates

Put `{{ ... }}` in a scenario's `content` and the server fills it in for each
request. Use it to echo input, show the turn number, or create fake data. The
syntax is Go's [`text/template`](https://pkg.go.dev/text/template).

```yaml title="agents/templates.yaml"
apiVersion: mockagents/v1
kind: Agent
metadata:
  name: templates
spec:
  protocol: openai-chat-completions
  model: templates
  behavior:
    scenarios:
      - name: order
        match:
          content_regex: '(?i)order (?P<id>[A-Z]-\d+)'
        response:
          content: 'Order {{ .Match.id | upper }} arrives on {{ date_offset 2 "days" }}.'
      - name: profile
        match: { content_contains: profile }
        response:
          content: 'Name: {{ fake_name }}, email: {{ fake_email }}'
      - name: json
        match: { content_contains: json }
        response:
          content: '{"echo": {{ to_json .Message }}, "turn": {{ .TurnNumber }}}'
      - name: branch
        match: { content_contains: again }
        response:
          content: '{{ if gt .TurnNumber 1 }}Welcome back!{{ else }}First time?{{ end }}'
      - name: default
        response:
          content: 'You said: {{ .Message }}'
```

```python title="templates.py"
import datetime
import json

from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080/v1", api_key="mock")


def ask(text, session=None):
    headers = {"X-Session-Id": session} if session else {}
    return client.chat.completions.create(
        model="templates",
        messages=[{"role": "user", "content": text}],
        extra_headers=headers,
    ).choices[0].message.content


assert ask("hello") == "You said: hello"
assert ask("where is order a-7?").startswith("Order A-7 arrives on 20")
assert json.loads(ask('json "quoted" text')) == {"echo": 'json "quoted" text', "turn": 1}
assert "@" in ask("show my profile")
assert [ask("again", "s1"), ask("again", "s1")] == ["First time?", "Welcome back!"]
```

## Values

| Name | Contains |
|---|---|
| `.Message` | The latest user message |
| `.TurnNumber` | The turn in this session, from 1 |
| `.SessionID` | The session id; empty when the request sends none |
| `.Match` | Named groups from the scenario's `content_regex` |
| `.Agent` | The agent definition, for example `{{ .Agent.Metadata.Name }}` |
| `.Timestamp` | The time of the request |

Read a captured group with `{{ .Match.id }}` or `{{ index .Match "id" }}`. For a
group that does not exist, the first form prints `<no value>` and the second
prints nothing.

## Functions

| Function | Example | Result |
|---|---|---|
| `upper`, `lower`, `title` | `{{ .Message \| upper }}` | Changes case |
| `to_json` | `{{ to_json .Message }}` | A quoted, escaped JSON value |
| `now` | `{{ now }}` | The current UTC time, as `2026-01-31T09:30:00Z` |
| `timestamp` | `{{ timestamp }}` | The current time in Unix seconds |
| `date_format` | `{{ date_format "Jan 2, 2006" }}` | Today, in a [Go layout](https://pkg.go.dev/time#pkg-constants) |
| `date_offset` | `{{ date_offset 7 "days" }}` | The date that many `days`, `hours`, or `minutes` away, as `YYYY-MM-DD`. Negative numbers go back |
| `uuid` | `{{ uuid }}` | A random UUID |
| `random_int` | `{{ random_int 1 6 }}` | A whole number; both ends included |
| `random_float` | `{{ random_float 0.0 1.0 }}` | A decimal; the upper end excluded |
| `random_string` | `{{ random_string 8 }}` | Random letters and digits, up to 4096 |
| `random_choice` | `{{ random_choice "red" "blue" }}` | One of the arguments |
| `fake_name`, `fake_email`, `fake_phone`, `fake_company`, `fake_username` | `{{ fake_name }}` | Made-up personal data |

The standard template functions (`if`, `eq`, `gt`, `printf`, `len`, `index`)
work too.

## Good to know

- Only `response.content` is a template. Tool arguments, refusals, and tool
  results are sent as written.
- Content without `{{` is never parsed, so plain braces are safe.
- `now`, `uuid`, `random_*`, and `fake_*` change on every request. Match them with a
  pattern (`response_matches`), not an exact value.
- Always use `to_json` when you put user text inside JSON. Quotes in the message
  would break it otherwise.
- `mockagents validate` reports template syntax errors before you start the server.

To print a literal `{{`, write `{{ "{{" }}`.
