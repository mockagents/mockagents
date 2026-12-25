"""Read a fixed set of loopback APIs. Never proxy arbitrary paths or log bodies."""
from collections import deque
from datetime import datetime, timezone
import http.client
import json
from threading import Lock

LOG_FIELDS = ("id", "timestamp", "agent_name", "scenario_name", "response_status",
              "latency_ms", "tool_calls_count", "streaming", "source", "request_path",
              "chaos_action", "chaos_source")
AGENT_FIELDS = ("name", "model", "protocol", "scenario_count", "tool_count", "file")
PIPELINE_FIELDS = ("name", "topology", "agent_count", "edge_count")


def select(rows, fields):
    return [{key: row[key] for key in fields if key in row} for row in rows]


def summarize(app, case, report):
    """Project client evidence without saving prompts, responses or user inputs."""
    events = report["events"]
    record = {
        "app": app, "case": case, "passed": report["passed"], "decision": report["decision"],
        "elapsed": report["elapsed"], "time": datetime.now(timezone.utc).isoformat(),
        "nodes": [], "statuses": [], "fault": "",
    }
    if app == "invoices":
        # Subrequests dispatched inside a batch are absent from the HTTP interaction log.
        rows = events[2]["data"]
        replies = [row["response"] for row in rows if row.get("response")]
        usage = [r["body"].get("usage") for r in replies]
        record["statuses"] = [r["status_code"] for r in replies]
        record["batch"] = events[1]["data"]["request_counts"]
        record["fault"] = {"partial": "Rejected line", "refusal": "Refusal",
                           "mismatch": "Amount mismatch"}.get(case, "")
    elif app == "dispatch":
        replies = [event["data"] for event in events if "status" in event["data"]]
        usage = [r["json"].get("usage") for r in replies]
        record["statuses"] = [r["status"] for r in replies]
        record["fault"] = {"malformed": "Invalid JSON", "orphan": "Wrong call ID"}.get(case, "")
    else:
        stream = events[-1]["data"]
        usage = [stream.get("usage")]
        record["nodes"] = [n["node_id"] for n in events[0]["data"]["pipeline"]["nodes"]]
        record["statuses"] = [e["data"]["status"] for e in events[1:-1]]
        record["chunks"] = stream["chunks"]
        record["done"] = stream["done"]
        if not stream["done"]:
            record["fault"] = "Cut stream"
        elif 503 in record["statuses"]:
            record["fault"] = "Injected 503"
    blocks = [u for u in usage if u and "prompt_tokens" in u and "completion_tokens" in u]
    record["usage"] = ({k: sum(u[k] for u in blocks)
                        for k in ("prompt_tokens", "completion_tokens")} if blocks else None)
    return record


class Monitor:
    def __init__(self, port, process, keep_logs):
        self.port = port
        self.process = process
        self.keep_logs = keep_logs
        self.history = deque(maxlen=50)
        self.lock = Lock()

    def call(self, path, method="GET"):
        if self.process.poll() is not None:
            raise RuntimeError("The workshop's MockAgents process stopped. Restart the workshop.")
        conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=3)
        try:
            conn.request(method, "/api/v1/" + path)
            response = conn.getresponse()
            if response.status != 200:
                raise RuntimeError(f"MockAgents {path} returned HTTP {response.status}.")
            return json.loads(response.read(2_000_000))
        finally:
            conn.close()

    def prepare(self, app, case):
        self.call("ready")
        if (app, case) == ("incident", "retry"):
            # Only this agent has a fail_first counter. Keep all other state and logs.
            result = self.call("agents/incident-degraded/reload", "POST")
            if result.get("status") != "reloaded":
                raise RuntimeError("Could not rearm the overload fixture.")

    def record(self, app, case, report):
        row = summarize(app, case, report)
        with self.lock:
            self.history.appendleft(row)

    def snapshot(self):
        ready = self.call("ready")
        agents = select(self.call("agents"), AGENT_FIELDS)
        pipelines = select(self.call("pipelines"), PIPELINE_FIELDS)
        logs = select(self.call("logs?limit=100&fields=meta"), LOG_FIELDS)
        with self.lock:
            runs = list(self.history)
        return {"mode": "persistent", "port": self.port, "status": ready["status"],
                "agents": agents, "pipelines": pipelines, "logs": logs, "runs": runs,
                "keepLogs": self.keep_logs}
