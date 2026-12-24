# Provider Drift Detection

A mock is only useful while it still looks like the real API. `mockagents drift`
compares three JSON documents for the same operation and tells you where they
disagree:

- **sdk**: what the provider's SDK expects to receive,
- **provider**: what the real API returned,
- **mock**: what MockAgents returned.

Use it if you maintain a MockAgents adapter, or if your own tests depend on
hand-written fixtures and you want CI to say when the provider has moved on. If
you only *use* MockAgents to test an application, you don't need this command.

The command is offline. It reads files, never provider credentials, and makes no
network calls. Collecting the three files is up to you, which keeps raw prompts
and secrets out of pull-request jobs and reports.

## Quickstart

The repository has ready-made comparisons under
[`testdata/drift/`](https://github.com/mockagents/mockagents/tree/main/testdata/drift).
From a clone:

```bash
mockagents drift --baseline testdata/drift/cohere/baseline.json
```

```text
# Provider drift: cohere.rerank

Adapter: `internal/adapter/cohere_rerank.go`

Baseline: `cohere-rerank` revision 1

No drift detected.
```

To compare your own files, name the operation (any label you like) and the three
documents:

```bash
mockagents drift \
  --operation cohere.rerank \
  --sdk sdk-shape.json \
  --provider scrubbed-provider-response.json \
  --mock mockagents-response.json
```

To make the three files: save a real response with secrets and personal data
removed (`--provider`), call the same endpoint on a running mock (`--mock`), and
write an example containing the fields your SDK or application needs (`--sdk`).

## Reading the result

The comparison looks at structure, not values: which fields exist, their types,
the shape of array items, and whether something is null. Findings are listed in
JSON-path order.

| Severity | Meaning |
|---|---|
| `critical` | A field the SDK needs is missing, or the SDK, provider and mock disagree on a type or on null |
| `warning` | A field exists only in the provider response, usually an addition the mock doesn't have yet |
| `info` | A field exists only in the mock |

The exit code is 2 when there is at least one critical finding, and also when the
command itself fails, for example on an unreadable file. It is 0 when there are
only warnings and informational findings. A report written with `--output` is
saved either way.

A field that the provider and the mock both have but the SDK document doesn't
produces no finding. Avoid empty arrays in the inputs: with no item to look at,
the item's fields count as missing on that side.

## Baselines

A baseline is a small manifest that names the files, so a comparison can be
checked in and repeated:

```json
{
  "version": "mockagents-drift-baseline/v1",
  "name": "cohere-rerank",
  "revision": 1,
  "operation": "cohere.rerank",
  "adapter": "internal/adapter/cohere_rerank.go",
  "sdk": "sdk.json",
  "provider": "provider.json",
  "mock": "mock.json"
}
```

Paths are relative to the manifest and can't leave its directory. `revision`
starts at 1; raise it when you accept a new provider shape. `adapter` and
`ignore_paths` (a list) are optional.

`--baseline` replaces `--operation`, `--sdk`, `--provider`, `--mock`,
`--adapter` and `--ignore-path`, and can't be combined with them. The other flags
still work.

## Ignoring volatile fields

Repeat `--ignore-path` to leave a path, and everything below it, out of all three
inputs. Use the notation from the report:

```bash
--ignore-path '$.created' --ignore-path '$.data[].request_id'
```

## Comparing more than the body

Four optional comparisons each take three files. Give all three or none.

| Flags | Each file contains | Reported under |
|---|---|---|
| `--sdk-headers`, `--provider-headers`, `--mock-headers` | An object of response headers. Names are compared in lowercase | `$headers.<name>` |
| `--sdk-enums`, `--provider-enums`, `--mock-enums` | Allowed values by path: `{"$.status":["queued","running","done"]}` | The path you give |
| `--sdk-events`, `--provider-events`, `--mock-events` | An array of stream event names, in order | `$events` |
| `--sdk-errors`, `--provider-errors`, `--mock-errors` | Error cases by name (below) | `$errors.<case>` |

- **Enums:** a value the SDK needs that is missing is critical, a provider-only
  value is a warning, and a mock-only value is informational.
- **Events:** any difference in order or count is critical. If an operation has
  no stable order, use `--ignore-path '$events'`.
- **Errors:** each case needs a `status`, a `code` and a `body`. A different
  status or code is critical, and the body is compared like a response:

```json
{"rate_limit":{"status":429,"code":"rate_limit","body":{"error":{"message":"wait"}}}}
```

## Temporary exceptions

`--exceptions exceptions.json` accepts a known difference for a limited time:

```json
{
  "version": "mockagents-drift-exceptions/v1",
  "exceptions": [
    {
      "operation": "cohere.rerank",
      "path": "$.meta.api_version",
      "rule": "provider-only-addition",
      "owner": "rerank-team",
      "expires": "2099-12-31"
    }
  ]
}
```

Each entry must match one finding's operation, path and rule exactly. A finding
on a nested field needs its own entry; accepting `$.meta` doesn't cover
`$.meta.api_version`. Copy the path and rule from the JSON report.

`expires` is the last day the exception applies (UTC). Pick a date close enough
that someone looks again: after it, the command fails with exit code 2 until you
remove or renew the entry. Accepted findings stay visible in the Markdown and
JSON reports. An entry that matches nothing is ignored without a message, so
check that yours took effect.

## Reports and CI

| `--format` | Use it for |
|---|---|
| `markdown` (default) | Reading, or a job summary |
| `json` | Automation |
| `sarif` | Code scanning. Add `--adapter path/to/file` so findings point at a file |
| `junit` | CI test reports |

`-o` / `--output` writes the report to a file instead of stdout:

```bash
mockagents drift --baseline testdata/drift/cohere/baseline.json \
  --format junit --output drift.xml
```

MockAgents runs this on itself in
[`provider-drift.yml`](https://github.com/mockagents/mockagents/blob/main/.github/workflows/provider-drift.yml),
weekly and on demand. The workflow checks the offline baselines for Cohere,
OpenAI moderation and Tavily. When the matching API key secret is set
(`COHERE_API_KEY`, `OPENAI_API_KEY`, `TAVILY_API_KEY`), it also makes a small
live request, removes request ids and billing data from the response, and
compares that; otherwise the live job is skipped with a notice. It's a working
example to copy if you want the same for your own fixtures.

## Finding rules

| Rule | Severity |
|---|---|
| `sdk-required-shape-missing` | critical |
| `sdk-provider-type-mismatch`, `sdk-mock-type-mismatch`, `provider-mock-type-mismatch` | critical |
| `provider-only-addition` | warning |
| `mock-only-field` | info |
| `sdk-required-enum-missing` | critical |
| `provider-only-enum-value` | warning |
| `mock-only-enum-value` | info |
| `sdk-required-error-case-missing` | critical |
| `provider-only-error-case` | warning |
| `mock-only-error-case` | info |
| `sdk-provider-error-status-mismatch`, `sdk-mock-error-status-mismatch`, `provider-mock-error-status-mismatch` | critical |
| `sdk-provider-error-code-mismatch`, `sdk-mock-error-code-mismatch`, `provider-mock-error-code-mismatch` | critical |
| `sdk-provider-event-order-mismatch`, `sdk-mock-event-order-mismatch`, `provider-mock-event-order-mismatch` | critical |
