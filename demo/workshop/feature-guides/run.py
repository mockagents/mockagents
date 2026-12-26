"""Independent, loopback-only application checks for MockAgents (Python 3.10+)."""
import argparse
from contextlib import contextmanager, ExitStack
from dataclasses import dataclass
import hashlib
import http.client
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import tempfile
import time

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
FIX = HERE / "fixtures"
EX = ROOT / "examples"


def require(condition, explanation):
    if not condition:
        raise AssertionError(explanation)


@dataclass
class Reply:
    status: int
    headers: dict
    body: object


def request(port, path, body=None, *, headers=None, method=None):
    """No redirects, proxy, provider key, or hidden SDK retries."""
    require(path.startswith("/") and not path.startswith("//"), "relative path required")
    c = http.client.HTTPConnection("127.0.0.1", port, timeout=8)
    try:
        c.request(method or ("POST" if body is not None else "GET"), path,
                  json.dumps(body).encode() if body is not None else None,
                  {"Content-Type": "application/json", **(headers or {})})
        r = c.getresponse()
        raw = r.read().decode("utf-8")
        try:
            data = json.loads(raw)
        except json.JSONDecodeError:
            data = raw
        return Reply(r.status, {k.lower(): v for k, v in r.getheaders()}, data)
    finally:
        c.close()


def status(r, expected):
    require(r.status == expected, f"expected HTTP {expected}, got {r.status}")
    return r.body


def sse(body):
    require(isinstance(body, str), "expected SSE text")
    events = []
    # Only complete SSE frames are events; EOF alone is not a delimiter.
    for frame in body.replace("\r\n", "\n").split("\n\n")[:-1]:
        lines = [line[5:].lstrip() for line in frame.splitlines() if line.startswith("data:")]
        if lines:
            events.append("\n".join(lines))
    return events


def complete_chat_stream(r):
    """Never commit partial output (even when HTTP status is 200)."""
    if r.status != 200:
        return None
    events = sse(r.body)
    if not events or events[-1] != "[DONE]":
        return None
    text, finished = [], False
    try:
        for event in events[:-1]:
            for choice in json.loads(event)["choices"]:
                text.append(choice.get("delta", {}).get("content") or "")
                finished |= choice.get("finish_reason") == "stop"
    except (KeyError, TypeError, ValueError):
        return None
    return "".join(text) if finished else None


def payload(model, prompt, **kwargs):
    return {"model": model, "messages": [{"role": "user", "content": prompt}], **kwargs}


def chat(port, model, prompt="review", **kwargs):
    return request(port, "/v1/chat/completions", payload(model, prompt, **kwargs))


def answer(r):
    return status(r, 200)["choices"][0]["message"]["content"]


def rpc(port, number, method, params=None, *, path="/", headers=None):
    body = {"jsonrpc": "2.0", "method": method}
    if number is not None:
        body["id"] = number
    if params is not None:
        body["params"] = params
    return request(port, path, body, headers=headers)


def rpc_result(reply, number):
    body = status(reply, 200)
    require(body.get("id") == number and "error" not in body, "JSON-RPC result/id mismatch")
    return body["result"]


class Lab:
    def __init__(self, binary, tmp, track):
        self.binary, self.tmp, self.track = binary, Path(tmp), track
        # Do not inherit server config, real provider credentials, or proxy settings.
        self.env = {k: v for k, v in os.environ.items()
                    if k.upper() in {"PATH", "SYSTEMROOT", "WINDIR", "TEMP", "TMP", "LANG"}}
        self.env["HOME"] = str(self.tmp)
        self.env["USERPROFILE"] = str(self.tmp)

    def fixtures(self, name, *paths):
        folder = self.tmp / name
        folder.mkdir()
        for p in paths:
            shutil.copyfile(p, folder / p.name)
        return folder

    def cli(self, *args, expected=0):
        p = subprocess.run([str(self.binary), *map(str, args)], cwd=self.tmp,
                           env=self.env, capture_output=True, text=True, timeout=30)
        require(p.returncode == expected,
                f"CLI {args[0]}: expected exit {expected}, got {p.returncode}\n{p.stdout}\n{p.stderr}")
        return p.stdout

    @contextmanager
    def server(self, command, *args, env=None, readiness=None):
        # Allocate an ephemeral loopback port. Another process could bind between
        # allocation and spawn; fail on early child exit rather than using it.
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        data = self.tmp / f"data-{port}"
        data.mkdir()
        with tempfile.TemporaryFile(mode="w+b") as log:
            proc = subprocess.Popen([str(self.binary), command, "--port", str(port), *map(str, args)],
                                    cwd=self.tmp, env={**self.env, "MOCKAGENTS_DATA_DIR": str(data),
                                                       **(env or {})}, stdout=log, stderr=log)
            try:
                deadline = time.monotonic() + 12
                while time.monotonic() < deadline:
                    require(proc.poll() is None, f"{command} exited before readiness")
                    try:
                        if readiness:
                            ready = request(port, readiness).status == 200
                        else:
                            with socket.create_connection(("127.0.0.1", port), timeout=.25):
                                ready = True
                        if ready:
                            break
                    except (OSError, http.client.HTTPException):
                        pass
                    time.sleep(.05)
                else:
                    raise AssertionError(f"{command} readiness timed out")
                require(proc.poll() is None, f"{command} died at readiness")
                yield port, data
            finally:
                if proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait(timeout=5)


def mcp(lab):
    folder = lab.fixtures("mcp", EX / "weather-mcp.yaml")
    with lab.server("mcp", "--bind", "127.0.0.1", "--agents-dir", folder,
                    readiness="/healthz") as (port, _):
        hdr = {"Accept": "application/json"}
        def call(n, method, params=None):
            return rpc(port, n, method, params, path="/mcp", headers=hdr)
        start = call(1, "initialize", {"protocolVersion": "2025-11-25", "capabilities": {},
                                      "clientInfo": {"name": "policy-client", "version": "1"}})
        init = rpc_result(start, 1)
        hdr["Mcp-Session-Id"] = start.headers["mcp-session-id"]
        hdr["MCP-Protocol-Version"] = init["protocolVersion"]
        status(call(None, "notifications/initialized"), 202)
        resource = rpc_result(call(2, "resources/read", {"uri": "mock://weather/today"}), 2)
        require(resource["contents"][0]["text"] == "Global outlook: mostly clear.", "resource context wrong")
        prompt = rpc_result(call(3, "prompts/get", {"name": "greet", "arguments": {"name": "Lee"}}), 3)
        require(prompt["messages"][0]["content"]["text"] == "Hello Lee, want a forecast?", "prompt args wrong")
        missing = status(call(4, "resources/read", {"uri": "mock://weather/missing"}), 200)
        require("error" in missing and missing["id"] == 4, "missing resource must be RPC error")
        status(request(port, "/mcp", headers=hdr, method="DELETE"), 200)
        status(call(5, "tools/list"), 404)
        old_session = hdr.pop("Mcp-Session-Id")
        hdr.pop("MCP-Protocol-Version")
        restart = call(6, "initialize", {"protocolVersion": "2025-11-25", "capabilities": {},
                                        "clientInfo": {"name": "policy-client", "version": "1"}})
        init = rpc_result(restart, 6)
        hdr["Mcp-Session-Id"] = restart.headers["mcp-session-id"]
        hdr["MCP-Protocol-Version"] = init["protocolVersion"]
        require(hdr["Mcp-Session-Id"] != old_session, "session was not replaced")
        status(call(None, "notifications/initialized"), 202)
        resources = rpc_result(call(7, "resources/list"), 7)["resources"]
        require(any(r["uri"] == "mock://weather/today" for r in resources), "recovery lost resource")
        print("MCP: resource + expanded prompt; missing resource RPC error; closed session HTTP 404; reinitialized")


def a2a(lab):
    folder = lab.fixtures("a2a", FIX / "delegation.yaml")
    with lab.server("a2a", "--bind", "127.0.0.1", "--agents-dir", folder, readiness="/healthz") as (port, _):
        card = status(request(port, "/.well-known/agent-card.json"), 200)
        require(card["name"] == "Booking peer", "wrong card")
        def send(n, text, task=None, method="message/send"):
            msg = {"role": "user", "messageId": f"m{n}", "parts": [{"kind": "text", "text": text}]}
            if task:
                msg["taskId"] = task
            return rpc(port, n, method, {"message": msg})
        draft = rpc_result(send(1, "reserve"), 1)
        require(draft["status"]["state"] == "input-required", "premature commitment")
        result = rpc_result(send(2, "Paris", draft["id"]), 2)
        require(result["id"] == draft["id"] and result["status"]["state"] == "completed", "lost task")
        parts = result["artifacts"][-1]["parts"]
        require(any(p.get("data", {}).get("confirmation") == "draft" for p in parts), "missing structured draft")
        bad = status(send(3, "Paris", draft["id"]), 200)
        require(bad["error"]["code"] == -32602, "terminal task must reject continuation")
        open_task = rpc_result(send(4, "reserve"), 4)
        canceled = rpc_result(rpc(port, 5, "tasks/cancel", {"id": open_task["id"]}), 5)
        require(canceled["status"]["state"] == "canceled", "cancel failed")
        bare = rpc_result(send(6, "ping"), 6)
        require(bare["kind"] == "message" and "status" not in bare, "bare Message is not a Task")
        events = [json.loads(e)["result"] for e in sse(status(send(7, "Paris", method="message/stream"), 200))]
        require([e["kind"] for e in events] == ["task", "status-update", "artifact-update", "status-update"]
                and events[-1]["final"] and events[-1]["status"]["state"] == "completed", "unfinished stream")
        print("A2A: input-required → completed; terminal rejects -32602; canceled; bare message; 4 SSE events")


def select_authorized(hits, audience):
    return [hit for hit in hits if hit.get("payload", {}).get("audience") == audience]


def rag(lab):
    folder = lab.fixtures("rag", FIX / "policies.yaml", FIX / "decision.yaml")
    with lab.server("start", "--host", "127.0.0.1", "--agents-dir", folder,
                    readiness="/api/v1/ready") as (port, _):
        path = "/collections/policy-access/points/search"
        def search(audience=None):
            q = {"vector": [1, 0, 0], "limit": 2}
            if audience:
                q["filter"] = {"must": [{"key": "audience", "match": {"value": audience}}]}
            return status(request(port, path, q), 200)["result"]
        require(search()[0]["id"] == "private-refund", "test requires unauthorized top match")
        allowed = select_authorized(search("support"), "support")
        require([h["id"] for h in allowed] == ["public-return"], "retrieval scope failure")
        require(select_authorized(search("unknown"), "unknown") == [], "empty scope must abstain")
        calls = 0
        def decide(hits, prompt):
            nonlocal calls
            docs = select_authorized(hits, "support")
            if not docs:
                return "ABSTAIN"
            calls += 1
            policies = [h["payload"]["policy"] for h in docs]
            output = answer(chat(port, "lab-policy", prompt + "\n" + "\n".join(policies)))
            return output if output in policies else "REVIEW"
        require(decide(allowed, "refund") == "30 days", "valid claim rejected")
        require(decide(allowed, "simulate wrong claim") == "REVIEW", "unsupported claim leaked")
        require(decide([search()[0]], "refund") == "ABSTAIN" and calls == 2, "unauthorized evidence used")
        print("RAG: private top hit excluded; 30 days / REVIEW / ABSTAIN; no generation on denied evidence")


def providers(lab):
    folder = lab.fixtures("providers", FIX / "provider.yaml")
    with lab.server("start", "--host", "127.0.0.1", "--agents-dir", folder,
                    readiness="/api/v1/ready") as (port, _):
        messages = payload("lab-advice", "review")["messages"]
        a = request(port, "/v1/messages", {"model": "lab-advice", "messages": messages, "max_tokens": 8},
                    headers={"x-api-key": "mock", "anthropic-version": "2023-06-01"})
        require(status(a, 200)["content"][0]["text"] == "HOLD", "Anthropic mapping failed")
        o = chat(port, "lab-advice", stream=True)
        require(complete_chat_stream(o) == "HOLD", "OpenAI stream incomplete")
        astr = request(port, "/v1/messages", {"model": "lab-advice", "messages": messages, "max_tokens": 8, "stream": True},
                       headers={"x-api-key": "mock", "anthropic-version": "2023-06-01"})
        aevents = [json.loads(e) for e in sse(status(astr, 200))]
        require(aevents[-1]["type"] == "message_stop" and
                "".join(e["delta"].get("text", "") for e in aevents if e["type"] == "content_block_delta") == "HOLD",
                "Anthropic stream missing stop or text")
        ollama = status(request(port, "/api/chat", {"model": "lab-advice", "messages": messages, "stream": True}), 200)
        lines = [json.loads(line) for line in ollama.splitlines() if line.strip()]
        require(lines[-1]["done"] and "".join(line["message"]["content"] for line in lines) == "HOLD",
                "Ollama NDJSON missing done or text")
        g = {"contents": [{"role": "user", "parts": [{"text": "review"}]}]}
        for version in ["v1beta"] + (["v1"] if lab.track == "main" else []):
            r = request(port, f"/{version}/models/lab-advice:generateContent", g)
            require(status(r, 200)["candidates"][0]["content"]["parts"][0]["text"] == "HOLD",
                    "Gemini route/extraction failed")
        bad = request(port, "/v1/messages", {"model": "lab-advice", "messages": messages, "max_tokens": 8})
        status(bad, 401)
        print("Providers: Anthropic message_stop, OpenAI [DONE], Ollama done, Gemini v1beta" +
              (" + v1" if lab.track == "main" else "") + "; missing Anthropic key → 401")


def replay(lab):
    folder = lab.fixtures("record", FIX / "provider.yaml")
    cassette = lab.tmp / "synthetic.jsonl"
    p = payload("lab-advice", "review build", stream=True)
    with lab.server("start", "--host", "127.0.0.1", "--agents-dir", folder,
                    readiness="/api/v1/ready") as (up, _):
        with lab.server("record", "--bind", "127.0.0.1", "--upstream", f"http://127.0.0.1:{up}",
                        "--cassette", cassette, "--redact") as (port, _):
            original = request(port, "/v1/chat/completions", p)
            require(complete_chat_stream(original) == "HOLD", "recorded stream incomplete")
    require(cassette.is_file() and len(cassette.read_text().splitlines()) == 1, "cassette incomplete")
    before = cassette.read_bytes()
    with lab.server("replay", "--bind", "127.0.0.1", "--cassette", cassette, "--strict") as (port, _):
        reordered = dict(reversed(list(p.items())))
        hit = request(port, "/v1/chat/completions", reordered)
        require(hit.headers.get("x-mockagents-replay") == "hit-streaming" and
                complete_chat_stream(hit) == "HOLD", "stream replay missed or incomplete")
        changed = request(port, "/v1/chat/completions", {**p, "model": "unrecorded"})
        status(changed, 503)
        require(changed.headers.get("x-mockagents-replay") == "miss-strict", "not a strict miss")
    require(cassette.read_bytes() == before, "replay mutated cassette")
    print("Replay: hit-streaming with reordered JSON; changed model 503 miss-strict; cassette unchanged")


def chaos(lab):
    folder = lab.fixtures("chaos", FIX / "unavailable.yaml", FIX / "provider.yaml",
                          FIX / "interrupted.yaml")
    with lab.server("start", "--host", "127.0.0.1", "--agents-dir", folder,
                    readiness="/api/v1/ready") as (port, _):
        attempts = []
        for _ in range(2):
            primary = chat(port, "lab-unavailable")
            attempts.append(primary.status)
            require(primary.status == 503, "unexpected primary state")
        fallback = chat(port, "lab-advice", stream=True)
        attempts.append(fallback.status)
        require(attempts == [503, 503, 200] and complete_chat_stream(fallback) == "HOLD", "fallback failed")
        cut = chat(port, "lab-interrupted", stream=True)
        require(cut.status == 200 and complete_chat_stream(cut) is None, "published partial result")
        print("Chaos: 503, 503 → fallback 200 HOLD; truncated HTTP 200 withheld")


def contracts(lab):
    folder = lab.fixtures("contracts", FIX / "contract.yaml")
    original = folder / "contract.yaml"
    baseline = lab.tmp / "contract.json"
    lab.cli("contract", "extract", original, "-o", baseline)
    candidate = lab.tmp / "candidate.yaml"
    source = original.read_text()
    candidate.write_text(source.replace("required: [build]", "required: [build]\n        additionalProperties: false"))
    lab.cli("contract", "diff", baseline, candidate, expected=1 if lab.track == "main" else 0)
    print("Schema tightening: " + ("exit 1" if lab.track == "main" else
                                  "exit 0 (KNOWN RELEASE LIMITATION: tightening not detected)"))
    candidate.write_text(source.replace("required: [build]", "  region: {type: string}\n        required: [build, region]"))
    lab.cli("contract", "diff", baseline, candidate, expected=1)
    candidate.write_text(source.replace("required: [build]", "required: []"))
    lab.cli("contract", "diff", baseline, candidate)
    lab.cli("test", "--agents-dir", folder, FIX / "contract-suite.yaml")
    original.write_text(source.replace("Manual approval required.", "Approved."))
    lab.cli("contract", "diff", baseline, original)
    lab.cli("test", "--agents-dir", folder, FIX / "contract-suite.yaml", expected=1)
    print("Contracts: newly required region exit 1; relaxed exit 0; behavior mutation contract 0 / suite 1")


def tenants(lab):
    folder = lab.fixtures("tenants", FIX / "provider.yaml")
    with lab.server("start", "--host", "127.0.0.1", "--agents-dir", folder,
                    env={"MOCKAGENTS_MULTI_TENANT": "1", "MOCKAGENTS_LOG_BODIES": "none"},
                    readiness="/api/v1/ready") as (port, data):
        bootstrap = (data / "bootstrap-admin.key").read_text().strip()
        def headers(key):
            return {"Authorization": "Bearer " + key} if key else {}
        def api(path, key, body=None, method=None):
            return request(port, "/api/v1/" + path, body, headers=headers(key), method=method)
        def create_team(name):
            tid = status(api("tenants", bootstrap, {"name": name}), 201)["id"]
            editor = status(api(f"tenants/{tid}/keys", bootstrap, {"name": "editor", "role": "editor"}), 201)
            reader = status(api(f"tenants/{tid}/keys", bootstrap, {"name": "reader", "role": "viewer"}), 201)
            return tid, editor["plaintext"], reader["plaintext"]
        aid, ae, av = create_team("support")
        bid, be, bv = create_team("finance")
        def agent(name, model, text):
            return {"apiVersion": "mockagents/v1", "kind": "Agent", "metadata": {"name": name},
                    "spec": {"protocol": "openai-chat-completions", "model": model,
                             "behavior": {"scenarios": [{"name": "default", "response": {"content": text}}]}}}
        status(api("agents", ae, agent("private-a", "tenant-advice", "SUPPORT ONLY")), 201)
        status(api("agents", be, agent("private-b", "tenant-advice", "FINANCE ONLY")), 201)
        for key, tid, expected, other in [(av, aid, "SUPPORT ONLY", "private-b"),
                                           (bv, bid, "FINANCE ONLY", "private-a")]:
            identity = status(api("identity", key), 200)
            require(identity["tenant_id"] == tid and identity["role"] == "viewer", "scope wrong")
            require(answer(request(port, "/v1/chat/completions", payload("tenant-advice", "review"),
                                   headers=headers(key))) == expected, "cross-tenant model resolution")
            status(api(f"agents/{other}", key), 404)
            status(api("agents", key, agent("forbidden", "forbidden", "no")), 403)
        status(api("agents", None), 401)
        # Anonymous provider traffic has shared-only visibility, not blanket 401.
        anon = request(port, "/v1/chat/completions", payload("tenant-advice", "review"))
        # Unknown selectors can fall back to a visible shared agent. Never require
        # a particular provider error status; enforce visibility of content.
        require(anon.status == 404 or (anon.status == 200 and answer(anon) == "HOLD"),
                "anonymous private data exposure")
        require(answer(chat(port, "lab-advice")) == "HOLD", "shared model must remain visible")
        # Poll only metadata: persistence is asynchronous.
        deadline = time.monotonic() + 5
        while True:
            arows = status(api("logs?agent=private-a&fields=meta", av), 200)
            brows = status(api("logs?agent=private-b&fields=meta", bv), 200)
            if arows and brows:
                break
            require(time.monotonic() < deadline, "tenant metadata logs did not arrive")
            time.sleep(.1)
        require(all(r["tenant_id"] == aid and r["agent_name"] == "private-a" for r in arows), "bad support log scope")
        require(all(r["tenant_id"] == bid and r["agent_name"] == "private-b" for r in brows), "bad finance log scope")
        status(api(f"logs/{brows[0]['id']}", av), 404)
        admin = status(api(f"tenants/{aid}/keys", bootstrap, {"name": "audit", "role": "admin"}), 201)["plaintext"]
        audit = status(api("audit?kind=agent.created", admin), 200)
        require(any(e["target"] == "private-a" for e in audit) and
                all(e["actor"]["tenant_id"] == aid and e["target"] != "private-b" for e in audit),
                "audit scope incorrect")
        status(api("audit", av), 403)
        status(api("keys/me/burn", av, method="POST"), 204)
        status(api("identity", av), 401)
        require(answer(request(port, "/v1/chat/completions", payload("tenant-advice", "review"),
                               headers=headers(bv))) == "FINANCE ONLY", "revocation crossed tenant boundary")
        print(f"Tenants: anonymous private selector HTTP {anon.status}; cross-agent/log 404; viewer 403; scoped audit; revoked key 401")


CASES = {f.__name__: f for f in (mcp, a2a, rag, providers, replay, chaos, contracts, tenants)}


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("case", choices=["all", *CASES])
    p.add_argument("--bin", required=True, type=Path, help="explicit trusted MockAgents binary")
    p.add_argument("--track", choices=["release", "main"], required=True)
    p.add_argument("--report", type=Path, help="optional JSON result file (no secrets/bodies)")
    args = p.parse_args()
    binary = args.bin.resolve(strict=True)
    version = subprocess.run([str(binary), "--version"], text=True, capture_output=True, check=True, timeout=10).stdout.strip()
    print(version)
    if (args.track == "release") != (version == "mockagents version 0.5.0"):
        p.error("The release track is pinned to v0.5.0; main requires a source-built binary.")
    results = []
    for name in CASES if args.case == "all" else [args.case]:
        if name == "a2a" and args.track == "release":
            reason = "v0.5.0 binds A2A to all interfaces; no loopback --bind flag"
            results.append({"case": name, "result": "SKIP", "reason": reason})
            print(f"{name}: SKIP — {reason}", flush=True)
            continue
        start = time.monotonic()
        try:
            with tempfile.TemporaryDirectory(prefix="mockagents-feature-") as tmp:
                CASES[name](Lab(binary, tmp, args.track))
            outcome = "PASS"
        except Exception as e:
            outcome = "FAIL"
            print(f"{name}: {type(e).__name__}: {e}")
        results.append({"case": name, "result": outcome, "seconds": round(time.monotonic() - start, 3)})
        print(f"{name}: {outcome}", flush=True)
    if args.track == "release":
        for entry in results:
            if entry["case"] == "contracts" and entry["result"] == "PASS":
                entry["limitations"] = ["additionalProperties false was not flagged (exit 0)"]
    report = {"track": args.track, "version": version,
              "binary_sha256": hashlib.sha256(binary.read_bytes()).hexdigest(), "results": results}
    if args.report:
        args.report.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    print(f"{sum(r['result']=='PASS' for r in results)}/{len(results)} passed")
    if any(r["result"] == "SKIP" for r in results):
        print("Release-only skip is not a passing check.")
    return int(any(r["result"] == "FAIL" for r in results) or (args.case != "all" and any(r["result"] == "SKIP" for r in results)))


if __name__ == "__main__":
    raise SystemExit(main())
