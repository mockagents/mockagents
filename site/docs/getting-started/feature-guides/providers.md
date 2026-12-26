# Normalize provider completion, not just response text

**Goal:** migrate a release-review client without accidentally treating
an incomplete stream as an approved decision. The [provider lab](../labs/providers.md)
compares seven nonstreaming routes and the same parcel response. This project
uses native stream termination and a version-sensitive Gemini route.

**Time:** 20 minutes. **Track:** v0.5.0 for baseline checks, main for the Gemini
`/v1` alias. [Setup](index.md#setup-once).

## Run it

```sh
python demo/workshop/feature-guides/run.py providers --bin ./mockagents --track main
```

Expected on main:

```text
Providers: Anthropic message_stop, OpenAI [DONE], Ollama done, Gemini v1beta + v1; missing Anthropic key → 401
providers: PASS
1/1 passed
```

The release track does not probe the new Gemini alias. Replace `--bin` and
`--track` together when switching.

## Integrate with the native wire contract

`fixtures/provider.yaml` returns the exact decision `HOLD`. Open
`providers()` and `complete_chat_stream()` in `run.py`. Each adapter has its
own terminal signal and status parsing; a client should translate that into
an internal completed/failed result only when the complete contract holds.

| Provider | Request or stream | Assertion |
| --- | --- | --- |
| OpenAI Chat | POST `/v1/chat/completions`, stream:true | SSE delta text, finish_reason stop, final [DONE] |
| Anthropic Messages | POST `/v1/messages`, stream:true; mock key and version headers | text deltas, final message_stop; missing key gives 401 |
| Ollama | POST `/api/chat`, stream:true | NDJSON text, last done:true |
| Gemini | POST `/v1beta/models/lab-advice:generateContent` | Candidate text HOLD |
| Gemini (main addition) | same operation under `/v1` | Candidate text HOLD |

The runner deliberately uses wire HTTP, avoiding an SDK version as a hidden
dependency. It validates the stream sequence after reading it, not real-time
incremental UX. The single-choice text Chat oracle requires a consistent
chunk ID/model, choice index zero, an explicit successful finish, final `[DONE]`
and complete SSE frames without trailing data. The Messages and Ollama oracles
check typed event/block order and exactly one successful terminator. They reject
unsupported tool deltas rather than treating them as text. These are deliberately
narrow text-decision oracles, not general provider SDK parsers. The normal Gemini response is not a stream.

## Map this to existing SDK integrations

| Client | Existing setup guide | Boundaries to test next |
| --- | --- | --- |
| OpenAI Responses | [OpenAI](../../guides/providers/openai.md) | output items and terminal response events differ from Chat |
| Azure OpenAI | [Azure](../../guides/providers/azure-openai.md) | deployment path and API-version; no Azure batches |
| AWS SDK | [Bedrock](../../guides/providers/bedrock.md) | Converse and ConverseStream only, not InvokeModel; signed credentials do not select a MockAgents tenant |
| Anthropic SDK | [Anthropic](../../guides/providers/anthropic.md) | content block/tool deltas, stop reason, simulated key |
| Google Gen AI SDK | [Gemini](../../guides/providers/gemini.md) | release uses v1beta; main supports v1 alias |
| Ollama SDK | [Ollama](../../guides/providers/ollama.md) | native chat NDJSON; no model pulls |

These next checks are reference links, not verified SDK execution in this project.
Run the published [provider API lab](../labs/providers.md) for raw Azure,
Bedrock and Responses comparisons. Use the [feature matrix](../../reference/feature-matrix.md)
for unsupported flags and partial surfaces. The release's SDK packages are not
assumed registry-published; use a verified checkout or real provider SDK as
documented in the relevant guide.

## Failure exercise

Change the expected decision to `APPROVE` in a disposable copy of the runner,
then verify the command fails. Restore it. Use the model in
`fixtures/interrupted.yaml` to test `complete_chat_stream()` on HTTP 200 with
no [DONE]; that check is automated in the [chaos project](chaos.md). An absent
Anthropic key must be handled as a configuration problem, not retried as a
temporary overload. A missing Gemini route should prompt a route/version check.

## Acceptance and troubleshooting

If different protocols produce the same words but one lacks its terminator,
do not publish. This exercise asserts native markers and a typed error status;
it does not establish full provider SDK parity, token equivalence, or service
availability. Keep real-provider integration checks opt-in, separate and
cost-limited; never send real credentials to these local mocks.
