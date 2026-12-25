"""Run the MockAgents workshop UI or check the same apps without a browser."""
import argparse
from contextlib import contextmanager, ExitStack
from functools import partial
import http.client
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time

from monitor import Monitor

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
CATALOG = json.loads((HERE / "catalog.json").read_text(encoding="utf-8"))
CASES = {(app["id"], case["id"]): case for app in CATALOG for case in app["cases"]}
ASSETS = {"/": ("index.html", "text/html"), "/style.css": ("style.css", "text/css"),
          "/workshop.js": ("workshop.js", "text/javascript")}
HOST = "127.0.0.1"
SUFFIX = ".exe" if os.name == "nt" else ""


def execute(args, env, timeout=20):
    result = subprocess.run(args, cwd=ROOT, env=env, stdin=subprocess.DEVNULL,
                            capture_output=True,
                            encoding="utf-8", errors="replace", timeout=timeout)
    if result.returncode:
        raise RuntimeError((result.stderr or result.stdout or "Command failed")[-1600:].strip())
    return result.stdout


def build(target, package):
    # No implicit module or toolchain downloads when a learner starts a lab.
    execute(["go", "build", "-o", target, package],
            {**os.environ, "GOPROXY": "off", "GOWORK": "off"}, timeout=600)
    return target


def runtime_env():
    # These clients need only local runtimes. Do not inherit cloud credentials,
    # provider URLs, proxy rules, deployment flags or telemetry exporters.
    keep = {"PATH", "SYSTEMROOT", "WINDIR", "COMSPEC", "TEMP", "TMP", "TMPDIR",
            "PATHEXT", "HOME", "USERPROFILE", "LOCALAPPDATA", "LANG"}
    return {k: v for k, v in os.environ.items() if k.upper() in keep}


@contextmanager
def server(binary, fixtures=None, *, port=0, state=None, origin=None):
    with tempfile.TemporaryDirectory(prefix="ma-case-") as tmp:
        directory = Path(tmp) / "fixtures"
        directory.mkdir()
        roots = [fixtures] if fixtures else [HERE / app["id"] / "fixtures" for app in CATALOG]
        for folder in roots:
            for file in folder.glob("*.yaml"):
                if file.name == "suite.yaml":
                    continue
                if (directory / file.name).exists():
                    raise RuntimeError(f"Duplicate fixture filename: {file.name}")
                shutil.copyfile(file, directory / file.name)
        # Never mistake a listener already on the requested port for our child.
        with socket.socket() as sock:
            sock.bind((HOST, port))
            port = sock.getsockname()[1]
        if state:
            state.mkdir(mode=0o700, parents=True, exist_ok=True)
        args = [binary, "start", "--host", HOST, "--port", str(port),
                "--agents-dir", directory, "--log-level", "warn"]
        if origin:
            args.extend(["--cors-origins", origin])
        with tempfile.TemporaryFile() as log:
            proc = subprocess.Popen(args, cwd=tmp, stdin=subprocess.DEVNULL,
                                    stdout=log, stderr=log,
                                    env={**runtime_env(), "MOCKAGENTS_DATA_DIR": str(state or tmp),
                                         "MOCKAGENTS_LOG_MAX_ROWS": "2000",
                                         "MOCKAGENTS_LOG_BODIES": "none"})
            try:
                deadline = time.monotonic() + 10
                while time.monotonic() < deadline:
                    if proc.poll() is not None:
                        log.seek(0)
                        raise RuntimeError(log.read(1500).decode(errors="replace"))
                    conn = http.client.HTTPConnection(HOST, port, timeout=0.5)
                    try:
                        conn.request("GET", "/api/v1/ready")
                        if conn.getresponse().status == 200 and proc.poll() is None:
                            break
                    except (OSError, http.client.HTTPException):
                        pass
                    finally:
                        conn.close()
                    time.sleep(0.05)
                else:
                    raise RuntimeError("MockAgents did not become ready within 10 seconds.")
                yield port, proc, directory
            finally:
                if proc.poll() is None:
                    proc.terminate()
                try:
                    proc.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()


class Workshop:
    def __init__(self, tmp, binary, prebuilt):
        self.lock = threading.Lock()
        self.prebuilt = prebuilt
        self.monitor = None
        self.live_fixtures = None

        def executable(name, package):
            if prebuilt:
                return HERE / "bin" / (name + SUFFIX)
            return build(tmp / (name + SUFFIX), package)

        self.binary = binary or executable("mockagents", "./cmd/mockagents")
        node = shutil.which("node")
        if not node or int(execute([node, "-p", "process.versions.node.split('.')[0]"],
                                   runtime_env()).strip()) < 24:
            raise RuntimeError("Use Node.js 24 or newer for native TypeScript support.")
        self.clients = {
            "invoices": [sys.executable, "-I", HERE / "invoices/app.py"],
            "dispatch": [node, HERE / "dispatch/app.mts"],
            "incident": [executable("incident", "./demo/workshop/incident")],
        }
        for app in self.clients:
            execute([self.binary, "validate", HERE / app / "fixtures"], runtime_env())

    def run(self, app, name):
        case = CASES[app, name]
        fixtures = HERE / app / "fixtures"
        started = time.monotonic()
        with ExitStack() as stack:
            if self.monitor:
                self.monitor.prepare(app, name)
                port = self.monitor.port
            else:
                port, _, _ = stack.enter_context(server(self.binary, fixtures))
            output = execute([*self.clients[app], name, "--port", str(port)], runtime_env())
        report = json.loads(output)
        if not report["events"] or not report["summary"]:
            raise RuntimeError("Missing client evidence")
        passed = report["decision"] == case["expected"]
        if app == "incident":
            events = report["events"]
            attempts = [event["data"]["status"] for event in events[1:-1]]
            passed &= attempts == ([503, 503, 200] if name == "retry" else [200])
            branch = "monitor" if name == "latency" else "lead"
            passed &= events[0]["data"]["pipeline"]["nodes"][1]["node_id"] == branch
            stream = events[-1]["data"]
            if name == "cut":
                passed &= stream["chunks"] == 3 and not stream["done"] and not stream["finish_reason"]
                passed &= bool(stream["text"]) and stream["text"] not in report["summary"]
            else:
                passed &= stream["done"] and stream["finish_reason"] == "stop"
                passed &= stream["text"] == report["summary"]
        if app == "invoices":
            results = report["events"][-1]["data"]["results"]
            passed &= results.get("INV-101") == "matched" and len(results) == 2
            passed &= report["events"][1]["data"]["request_counts"]["failed"] == int(name == "partial")
        result = {**report, "passed": passed, "elapsed": round((time.monotonic() - started) * 1000)}
        if self.monitor:
            self.monitor.record(app, name, result)
        return result

    def check(self):
        failures = []
        for app in self.clients:
            fx = HERE / app / "fixtures"
            print(execute([self.binary, "test", "--agents-dir", fx, fx / "suite.yaml"], runtime_env()))
            for key in (k for k in CASES if k[0] == app):
                try:
                    result = self.run(*key)
                    if not result["passed"]:
                        raise RuntimeError(f"Expected {CASES[key]['expected']}, observed {result}")
                    print("PASS", *key, result["summary"], flush=True)
                except (OSError, ValueError, RuntimeError, subprocess.TimeoutExpired) as exc:
                    print("FAIL", *key, exc, file=sys.stderr)
                    failures.append(key)
        print(f"{len(CASES)-len(failures)}/{len(CASES)} application scenarios passed")
        return int(bool(failures))


class Handler(BaseHTTPRequestHandler):
    def __init__(self, *args, workshop, **kwargs):
        self.workshop = workshop
        super().__init__(*args, **kwargs)

    def setup(self):
        super().setup()
        self.connection.settimeout(8)

    def reply(self, data, status=200, kind="application/json"):
        body = json.dumps(data).encode() if kind == "application/json" else data
        self.send_response(status)
        self.send_header("Content-Type", kind + "; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; "
                         "object-src 'none'; base-uri 'none'; form-action 'none'")
        self.end_headers()
        self.wfile.write(body)

    @property
    def address(self):
        return f"{HOST}:{self.server.server_port}"

    def do_GET(self):
        if self.headers.get("Host") != self.address:
            return self.reply({"error": "Use the printed loopback URL."}, 403)
        if self.path in ASSETS:
            file, kind = ASSETS[self.path]
            return self.reply((HERE / "web" / file).read_bytes(), kind=kind)
        if self.path == "/platform":
            if self.workshop.monitor is None:
                return self.reply({"mode": "isolated"})
            try:
                return self.reply(self.workshop.monitor.snapshot())
            except (RuntimeError, OSError, ValueError, http.client.HTTPException) as exc:
                return self.reply({"error": str(exc)}, 503)
        if self.path == "/catalog":
            fixtures = {f"{app}/{name}": ((self.workshop.live_fixtures or HERE / app / "fixtures")
                                          / (case["fixture"] + ".yaml"))
                        .read_text(encoding="utf-8") for (app, name), case in CASES.items()}
            return self.reply({"apps": CATALOG, "fixtures": fixtures,
                               "prebuilt": self.workshop.prebuilt, "suffix": SUFFIX,
                               "persistent": self.workshop.monitor is not None})
        self.reply({"error": "Unknown page"}, 404)

    def do_POST(self):
        if (self.headers.get("Host") != self.address
                or self.headers.get("Origin") != "http://" + self.address
                or self.headers.get("X-Workshop") != "run"):
            return self.reply({"error": "Only the local workshop can run a case."}, 403)
        key = tuple(self.path.split("/")[2:])
        if not self.path.startswith("/run/") or key not in CASES:
            return self.reply({"error": "Unknown scenario."}, 404)
        if not self.workshop.lock.acquire(blocking=False):
            return self.reply({"error": "Another scenario is running. Try again shortly."}, 409)
        try:
            result = self.workshop.run(*key)
        except (OSError, ValueError, RuntimeError, subprocess.TimeoutExpired, http.client.HTTPException) as exc:
            return self.reply({"error": str(exc)}, 500)
        finally:
            self.workshop.lock.release()
        self.reply(result)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", nargs="?", choices=["serve", "check", "run"], default="serve")
    parser.add_argument("case", nargs="*", help="app and scenario IDs for run")
    binaries = parser.add_mutually_exclusive_group()
    binaries.add_argument("--binary", type=Path, help="existing local MockAgents executable")
    binaries.add_argument("--prebuilt", action="store_true", help="use the staged classroom binaries")
    parser.add_argument("--port", type=int, default=7071)
    parser.add_argument("--until-eof", action="store_true", help="stop when a supervising process closes stdin")
    parser.add_argument("--isolated", action="store_true", help="start a new mock per UI run")
    parser.add_argument("--mock-port", type=int, default=0, help="fixed local API port (default: auto)")
    parser.add_argument("--data-dir", type=Path, help="keep metadata logs under DIR/workshop-state")
    args = parser.parse_args()
    if not (0 <= args.port <= 65535 and 0 <= args.mock_port <= 65535):
        parser.error("Ports must be between 0 and 65535.")
    if args.action != "serve" and (args.until_eof or args.isolated or args.data_dir or args.mock_port):
        parser.error("Server options apply to serve only. CLI checks always use isolated servers.")
    if args.isolated and (args.data_dir or args.mock_port):
        parser.error("Use --data-dir and --mock-port only with the persistent server.")
    if args.action == "run" and tuple(args.case) not in CASES:
        parser.error("Choose a case: " + ", ".join(" ".join(key) for key in CASES))
    if args.action != "run" and args.case:
        parser.error("Only run accepts case IDs.")
    with tempfile.TemporaryDirectory(prefix="ma-workshop-") as tmp:
        workshop = Workshop(Path(tmp), args.binary.resolve() if args.binary else None, args.prebuilt)
        if args.action == "check":
            return workshop.check()
        if args.action == "run":
            result = workshop.run(*args.case)
            print(json.dumps(result, indent=2))
            return int(not result["passed"])
        with ExitStack() as stack:
            httpd = ThreadingHTTPServer((HOST, args.port), partial(Handler, workshop=workshop))
            httpd.daemon_threads = False
            address = f"http://{HOST}:{httpd.server_port}"
            try:
                if not args.isolated:
                    state = args.data_dir.resolve() / "workshop-state" if args.data_dir else None
                    port, proc, directory = stack.enter_context(
                        server(workshop.binary, port=args.mock_port, state=state, origin=address))
                    workshop.monitor = Monitor(port, proc, bool(state))
                    workshop.live_fixtures = directory
                    snapshot = workshop.monitor.snapshot()
                    if len(snapshot["agents"]) != 9 or len(snapshot["pipelines"]) != 1:
                        raise RuntimeError("Expected nine agents and one pipeline. Check your fixtures.")
                print(f"Workshop ready at {address} (Ctrl+C to stop)", flush=True)
                if workshop.monitor:
                    print(f"MockAgents API at http://{HOST}:{port}", flush=True)
                if args.until_eof:
                    def supervise():
                        while os.read(sys.stdin.fileno(), 1):
                            pass
                        httpd.shutdown()

                    threading.Thread(target=supervise, daemon=True).start()
                httpd.serve_forever()
            finally:
                httpd.server_close()


if __name__ == "__main__":
    sys.stdout.reconfigure(errors="backslashreplace")
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        pass
    except (OSError, RuntimeError, subprocess.TimeoutExpired) as error:
        sys.exit(str(error))
