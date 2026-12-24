"""MockAgentServer against a real child process (see fake_server.py)."""

from __future__ import annotations

import json
import sys
import time

import pytest
import requests

from mockagents.server import MockAgentServer
from mockagents.types import ServerError

from . import fake_server


@pytest.fixture
def make_server(tmp_path, monkeypatch):
    fake_server.install(tmp_path)
    monkeypatch.chdir(tmp_path)
    servers = []

    def make(mode: str, **kwargs) -> MockAgentServer:
        server = MockAgentServer(agents_dir=mode, binary_path=sys.executable, **kwargs)
        servers.append(server)
        return server

    yield make
    for server in servers:
        server.stop()


def _is_serving(server: MockAgentServer) -> bool:
    try:
        requests.get(f"{server.url}/api/v1/health", timeout=2)
        return True
    except requests.ConnectionError:
        return False


def _eventually(condition) -> bool:
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        if condition():
            return True
        time.sleep(0.01)
    return False


def test_context_manager_starts_serves_and_stops(make_server, tmp_path):
    with make_server("healthy", log_level="debug") as server:
        assert server.is_running
        with server.client() as client:
            assert client.health() == {"status": "ok"}
        with pytest.raises(ServerError, match="already running"):
            server.start()
    assert not server.is_running
    assert not _is_serving(server)
    want = ["--port", str(server.port), "--log-level", "debug",
            "--agents-dir", str(tmp_path / "healthy")]
    assert f"args {json.dumps(want)}" in "".join(server.logs)
    server.stop()  # idempotent


def test_context_manager_stops_when_the_body_raises(make_server):
    server = make_server("healthy")
    with pytest.raises(RuntimeError, match="test failed"):
        with server:
            raise RuntimeError("test failed")
    assert not server.is_running
    assert not _is_serving(server)


def test_restart_resets_logs(make_server):
    server = make_server("healthy")
    server.start()
    server.stop()
    if sys.platform != "win32":
        assert "got SIGTERM" in "".join(server.logs)
    server.start()
    assert _is_serving(server)
    assert "got SIGTERM" not in "".join(server.logs)


@pytest.mark.skipif(sys.platform == "win32", reason="terminate() always kills on Windows")
def test_stop_kills_a_child_that_ignores_sigterm(make_server, monkeypatch):
    server = make_server("stubborn")
    server.start()
    proc = server._process
    # Shorten the grace period; the escalation itself is untouched.
    real_wait = proc.wait
    monkeypatch.setattr(proc, "wait", lambda timeout=None: real_wait(0.3 if timeout == 5 else timeout))
    server.stop()
    assert proc.returncode == -9
    assert "got SIGTERM" in "".join(server.logs)
    assert not server.is_running
    assert not _is_serving(server)


def test_is_running_notices_a_crash_and_stop_allows_a_restart(make_server):
    server = make_server("healthy")
    server.start()
    with pytest.raises(requests.ConnectionError):
        requests.get(f"{server.url}/crash", timeout=5)
    assert _eventually(lambda: not server.is_running)
    server.stop()
    server.start()
    assert _is_serving(server)


def test_start_times_out_and_reaps_an_unhealthy_child(make_server):
    server = make_server("unhealthy")
    with pytest.raises(TimeoutError, match=rf"not ready after 1.5s on port {server.port}"):
        server.start(timeout=1.5)
    assert not server.is_running
    assert not _is_serving(server)


def test_start_reports_exit_code_and_output_of_a_dead_child(make_server):
    server = make_server("invalid-agents")
    start = time.monotonic()
    with pytest.raises(ServerError, match=r"exited with code 3: [\s\S]*agents dir is invalid"):
        server.start(timeout=60)
    assert time.monotonic() - start < 30, "a dead child must not wait out the timeout"
    assert not server.is_running


def test_start_with_a_missing_binary(tmp_path):
    server = MockAgentServer(binary_path=str(tmp_path / "no-such-binary"))
    with pytest.raises(ServerError, match="Failed to start server"):
        server.start()
    assert not server.is_running
    server.stop()


def test_captured_logs_keep_a_bounded_tail(monkeypatch):
    from mockagents import server as server_module

    class Stream:
        def __init__(self):
            self.chunks = [b"old-prefix", b"x" * 60, b"tail\xff" + b"y" * 60, b""]

        def read(self, _size):
            return self.chunks.pop(0)

    monkeypatch.setattr(server_module, "_MAX_LOG_BYTES", 100)
    server = MockAgentServer(binary_path="unused")
    server._drain_stream(Stream())
    # Undecodable bytes are replaced, never raised inside the reader thread.
    assert server.logs == ["tail\ufffd" + "y" * 60]


def test_from_config_removes_its_temp_dir_when_construction_fails(tmp_path, monkeypatch):
    import tempfile

    from mockagents import _binary
    from mockagents import server as server_module

    config = tmp_path / "agent.yaml"
    config.write_text("apiVersion: mockagents/v1\nkind: Agent\n", encoding="utf-8")
    scratch = tmp_path / "scratch"
    scratch.mkdir()
    monkeypatch.setattr(tempfile, "tempdir", str(scratch))

    def missing(**_kwargs):
        raise _binary.BinaryNotFoundError("nope")

    monkeypatch.setattr(server_module, "ensure_binary", missing)
    with pytest.raises(_binary.BinaryNotFoundError):
        MockAgentServer.from_config(str(config))
    assert list(scratch.iterdir()) == []
