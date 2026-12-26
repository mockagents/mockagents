# Load-test your LLM app for free

Load-testing an app that calls an LLM is painful: every run burns tokens, trips
rate limits, and racks up a bill — and generic HTTP load tools mis-measure LLMs
because they don't understand **time-to-first-token (TTFT)** or **inter-token
latency (ITL)**.

MockAgents flips it around: it's the **target**, not the generator. Point
[k6](https://k6.io) or [Locust](https://locust.io) at the mock and it serves
**realistic, long-tailed streaming latency** — so your client sees
production-like timing with **zero tokens and zero cost**.

> Don't build a load *generator* — use the one you already know (k6/Locust) and
> let the mock supply the LLM physics.

## 1. Define a realistic target

Give a streaming agent **latency percentiles** instead of a single fixed delay.
The mock samples each delay from a lognormal fit to your p50/p95, matching the
long-tailed shape of real LLM latency:

```yaml
streaming:
  chunk_size: 1         # one word per chunk, so ITL is per word
  ttft_p50_ms: 350      # median time-to-first-token
  ttft_p95_ms: 1400     # p95 TTFT (the long tail)
  itl_p50_ms: 20        # median delay between chunks
  itl_p95_ms: 60        # p95 delay between chunks
```

These override the fixed `ttft_ms` and `tokens_per_sec` / `chunk_delay_ms`. Set
both halves of a pair. A ready-made target ships
at [`examples/load-target-agent.yaml`](https://github.com/mockagents/mockagents/blob/main/examples/load-target-agent.yaml).

!!! warning "Percentile timing applies to three streaming endpoints"
    OpenAI Chat Completions, Anthropic Messages, and Gemini (`?alt=sse`) streams
    are paced this way. The OpenAI Responses API honors only `chunk_size` and
    `chunk_delay_ms`, Ollama and Bedrock streams arrive at once, and so do
    non-streamed responses. To slow those down, add
    [`chaos.latency`](chaos.md#the-explicit-knobs).

```bash
mockagents start --agents-dir examples
```

## 2. Point your load tool at it

### k6

```bash
k6 run examples/loadtest/k6.js
# tune: VUS=50 DURATION=1m BASE=http://127.0.0.1:8080 k6 run examples/loadtest/k6.js
```

The [script](https://github.com/mockagents/mockagents/blob/main/examples/loadtest/k6.js)
streams `model: load-target-model` and records the **total streamed completion
time** (`http_req_duration` = TTFT + every inter-token delay) as `stream_total_ms`,
asserting every response is an SSE stream that ends with `[DONE]`. Thresholds fail
the run if the error rate exceeds 1% or p95 total latency exceeds 8s.

> k6's plain HTTP client buffers the whole response, so it can't isolate TTFT
> from the full stream (TTFB/`http_req_waiting` is the 200 headers, which flush
> *before* the time-to-first-token delay). Use Locust below if you need TTFT
> broken out.

### Locust

```bash
locust -f examples/loadtest/locustfile.py --host http://127.0.0.1:8080
# headless:
locust -f examples/loadtest/locustfile.py --host http://127.0.0.1:8080 \
       --headless -u 20 -r 5 -t 30s
```

The [locustfile](https://github.com/mockagents/mockagents/blob/main/examples/loadtest/locustfile.py)
consumes the stream line-by-line. Because the mock applies the configured TTFT
*before* the first SSE frame, the first line arrives after ≈TTFT — Locust reports
that as a dedicated **`TTFT`** entry in the stats table, and fails any request
whose stream doesn't terminate with `[DONE]`.

> The other row, `POST /v1/chat/completions (stream)`, shows a few milliseconds.
> That is expected: with `stream=True` Locust times a request until its *headers*
> arrive, which happens before the first token. Read `TTFT` here, and use the k6
> script for the full stream time.

## 3. Turn up the pressure with chaos

Because it's the same mock, you can compose load with [failure injection](chaos.md).
Under load, pick a fault that keeps recurring:

```yaml
chaos:
  rate_limit: { requests: 100, window_ms: 1000 }   # 429 above 100 requests/s
  errors: { rate: 0.02, status_code: 503 }         # 2% of requests fail
```

The presets are blunter: `rate-limited` fails *every* request, and `flaky` fails
only the first two requests the agent ever receives, so neither says much about a
long run. You're now load-testing the **unhappy path** too — something you can't
safely do against a real provider.

## What this does and doesn't do

- ✅ Realistic TTFT + inter-token timing, streamed, at the concurrency your load
  tool drives. The delays are random samples, so two runs match in distribution,
  not request by request.
- ✅ Compose with chaos/faults to load-test error handling.
- ❌ Not a load *generator*: bring k6/Locust (or Gatling, Vegeta, …).
- ❌ Not a model: token *counts* are approximate; this measures your app's HTTP
  + streaming path, not model quality.
