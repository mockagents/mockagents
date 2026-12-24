"""A stand-in for the mockagents binary, for process-lifecycle tests.

``MockAgentServer`` runs ``<binary_path> start --port N ...``. With
``binary_path=sys.executable`` that is ``python start --port N ...``, so a
script called ``start`` in the working directory becomes the server. No shebang
or build step is needed, and it works on every platform.
"""

from __future__ import annotations

import textwrap
from pathlib import Path

FAKE_SERVER = textwrap.dedent(
    """
    import json, os, signal, socketserver, sys
    from http.server import BaseHTTPRequestHandler

    args = sys.argv[1:]
    # The tests pass the behaviour through the agents directory's name.
    mode = os.path.basename(args[args.index("--agents-dir") + 1])
    print("args " + json.dumps(args), flush=True)

    if mode == "invalid-agents":
        print("fake server: agents dir is invalid", file=sys.stderr, flush=True)
        sys.exit(3)

    def on_term(*_):
        print("got SIGTERM", flush=True)
        if mode != "stubborn":
            os._exit(0)

    signal.signal(signal.SIGTERM, on_term)

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            if self.path == "/crash":
                os._exit(4)
            self.send_response(503 if mode == "unhealthy" else 200)
            self.end_headers()
            self.wfile.write(b'{"status": "ok"}')

        def log_message(self, *_):
            pass

    class Server(socketserver.ThreadingTCPServer):
        allow_reuse_address = True
        daemon_threads = True

    Server(("127.0.0.1", int(args[args.index("--port") + 1])), Handler).serve_forever()
    """
)


def install(directory: Path) -> None:
    """Write the fake server so ``python start`` finds it in ``directory``."""
    (directory / "start").write_text(FAKE_SERVER, encoding="utf-8")
