"""Reconcile a two-line invoice batch against a local purchase ledger."""
import argparse
import http.client
import json
import time
from urllib.parse import quote

CHAT = "/v1/chat/completions"
LEDGER = {"INV-101": 6400, "INV-102": 2850, "INV-103": 4200, "INV-104": 1150}
CASES = {"clean": "INV-102", "mismatch": "INV-103", "refusal": "INV-104", "partial": "INV-102"}
FORMAT = {
    "type": "json_schema",
    "json_schema": {
        "name": "invoice", "strict": True,
        "schema": {
            "type": "object", "additionalProperties": False,
            "properties": {"invoice": {"type": "string"}, "cents": {"type": "integer"}},
            "required": ["invoice", "cents"],
        },
    },
}


def request(port, path, body=None, headers=None):
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=4)
    try:
        if isinstance(body, dict):
            headers = {"Content-Type": "application/json", **(headers or {})}
            body = json.dumps(body)
        conn.request("GET" if body is None else "POST", path, body, headers or {})
        response = conn.getresponse()
        raw = response.read(1_000_000)
        if response.status != 200:
            raise RuntimeError(f"{path} returned {response.status}: {raw[:250]!r}")
        if path.endswith("/content"):
            return [json.loads(line) for line in raw.splitlines() if line]
        return json.loads(raw)
    finally:
        conn.close()


def line(key, broken=False):
    return {
        "custom_id": key, "method": "POST", "url": "/v1/embeddings" if broken else CHAT,
        "body": {"model": "workshop-invoices", "response_format": FORMAT,
                 "messages": [{"role": "user", "content": f"Extract {key} from the scan."}]},
    }


def reconcile(keys, rows):
    """Join by identity, never by output order. No line is booked on incomplete evidence."""
    pending = set(keys)
    results = {}
    for row in rows:
        key = row["custom_id"]
        if key not in pending:
            raise ValueError("Unexpected or duplicate invoice ID")
        pending.remove(key)
        if row.get("error"):
            results[key] = "invalid-request"
            continue
        response = row["response"]
        if response["status_code"] != 200:
            results[key] = "provider-error"
            continue
        choice = response["body"]["choices"][0]
        if choice["message"].get("refusal"):
            results[key] = "refused"
            continue
        try:
            data = json.loads(choice["message"]["content"])
        except (ValueError, TypeError, KeyError):
            data = None
        if (choice["finish_reason"] != "stop" or not isinstance(data, dict)
                or set(data) != {"invoice", "cents"} or data["invoice"] != key
                or type(data["cents"]) is not int):
            results[key] = "invalid-output"
        elif data["cents"] != LEDGER[key]:
            results[key] = "mismatch"
        else:
            results[key] = "matched"
    if pending:
        raise ValueError("Missing invoices in batch output")
    return results


def run(case, port):
    events = []

    def log(title, detail, data):
        events.append(dict(title=title, detail=detail, data=data))

    keys = ["INV-101", CASES[case]]
    lines = [line(keys[0]), line(keys[1], broken=case == "partial")]
    records = "".join(json.dumps(row) + "\n" for row in lines)
    form = (
        '--workshop\r\nContent-Disposition: form-data; name="purpose"\r\n\r\nbatch\r\n'
        '--workshop\r\nContent-Disposition: form-data; name="file"; filename="invoices.jsonl"\r\n'
        'Content-Type: application/jsonl\r\n\r\n' + records + '\r\n--workshop--\r\n'
    )
    upload = request(port, "/v1/files", form.encode(),
                     {"Content-Type": "multipart/form-data; boundary=workshop"})
    log("Upload two invoices", "POST /v1/files · JSONL with a unique custom_id per line",
        {"requests": lines, "file": upload})
    job = request(port, "/v1/batches",
                  {"input_file_id": upload["id"], "endpoint": CHAT, "completion_window": "24h"},
                  {"X-Mockagents-Batch-Delay-Ms": "120"})
    states = [job["status"]]
    deadline = time.monotonic() + 4
    while job["status"] in ("in_progress", "validating", "finalizing") and time.monotonic() < deadline:
        time.sleep(0.06)
        job = request(port, "/v1/batches/" + quote(job["id"], safe=""))
        if states[-1] != job["status"]:
            states.append(job["status"])
    if job["status"] != "completed":
        raise RuntimeError(f"Batch did not complete: {states}")
    counts = job["request_counts"]
    log("Poll the batch", " → ".join(states) + f" · Failed requests: {counts['failed']}", job)
    rows = []
    for field in ("output_file_id", "error_file_id"):
        if job.get(field):
            rows.extend(request(port, "/v1/files/" + quote(job[field], safe="") + "/content"))
    log("Collect output and errors", "Join both files by custom_id before checking the amounts.", rows)
    verdicts = reconcile(keys, rows)
    log("Compare with the ledger", "Values are integer cents. A refusal contains no payable amount.",
        {"expected_cents": {key: LEDGER[key] for key in keys}, "results": verdicts})
    held = [key for key in keys if verdicts[key] != "matched"]
    if not held:
        decision, summary = "matched", "Both invoices match the ledger. The batch is ready for review."
    else:
        decision = verdicts[held[0]]
        summary = "Hold " + ", ".join(f"{k} ({verdicts[k]})" for k in held) + ". No payment was made."
    return dict(decision=decision, summary=summary, events=events)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("case", choices=CASES)
    parser.add_argument("--port", type=int, default=8080)
    args = parser.parse_args()
    print(json.dumps(run(args.case, args.port)))
