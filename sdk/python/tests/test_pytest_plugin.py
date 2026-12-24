"""Tests for the pytest plugin: configuration resolution (RR-12) and fixtures."""

from __future__ import annotations

import sys

import pytest

from mockagents import pytest_plugin

from . import fake_server


class _Cfg:
    """Minimal stand-in for pytest.Config exposing getoption/getini."""

    def __init__(self, opt=None, ini="./agents"):
        self._opt = opt
        self._ini = ini

    def getoption(self, _name):
        return self._opt

    def getini(self, _name):
        return self._ini


def test_resolve_agents_dir_precedence(monkeypatch):
    # 1. CLI option wins over everything.
    monkeypatch.setenv("MOCKAGENTS_AGENTS_DIR", "/env/agents")
    assert pytest_plugin._resolve_agents_dir(_Cfg(opt="/cli/agents")) == "/cli/agents"

    # 2. Then the env var.
    assert pytest_plugin._resolve_agents_dir(_Cfg(opt=None)) == "/env/agents"

    # 3. Then the ini option.
    monkeypatch.delenv("MOCKAGENTS_AGENTS_DIR", raising=False)
    assert pytest_plugin._resolve_agents_dir(_Cfg(opt=None, ini="/ini/agents")) == "/ini/agents"

    # 4. Finally the default.
    assert pytest_plugin._resolve_agents_dir(_Cfg(opt=None, ini="")) == "./agents"


# --- the fixtures, in a real nested pytest session ---

pytest_plugins = ["pytester"]


@pytest.mark.parametrize("configure", ["cli", "ini"])
def test_fixtures_redirect_provider_sdks_for_one_test(pytester, monkeypatch, configure):
    monkeypatch.setenv("OPENAI_BASE_URL", "https://real.example/v1")
    monkeypatch.delenv("MOCKAGENTS_AGENTS_DIR", raising=False)
    monkeypatch.delenv("ANTHROPIC_BASE_URL", raising=False)
    fake_server.install(pytester.path)
    args = [f"--mockagents-binary={sys.executable}"]
    if configure == "cli":
        args.append("--mockagents-agents-dir=healthy-agents")
    else:
        pytester.makeini("[pytest]\nmockagents_agents_dir = healthy-agents\n")
    pytester.makepyfile(
        """
        import os

        seen = {}

        def test_redirects(mockagents, mockagents_client, mockagents_server):
            seen["server"] = mockagents
            assert mockagents is mockagents_server and mockagents.is_running
            assert os.path.basename(mockagents.agents_dir) == "healthy-agents"
            assert mockagents_client.base_url == mockagents.url
            assert mockagents_client.health() == {"status": "ok"}
            assert os.environ["OPENAI_BASE_URL"] == mockagents.url + "/v1"
            assert os.environ["ANTHROPIC_BASE_URL"] == mockagents.url
            assert os.environ["GOOGLE_GEMINI_BASE_URL"] == mockagents.url
            for key in ("OPENAI", "ANTHROPIC", "GEMINI", "GOOGLE"):
                assert os.environ[key + "_API_KEY"] == "mock-key"

        def test_restored_between_tests_and_server_shared(mockagents_server):
            assert os.environ["OPENAI_BASE_URL"] == "https://real.example/v1"
            assert "ANTHROPIC_BASE_URL" not in os.environ
            assert mockagents_server is seen["server"] and mockagents_server.is_running
        """
    )
    pytester.makeconftest(
        """
        import pytest

        @pytest.hookimpl(hookwrapper=True)
        def pytest_sessionfinish(session):
            import sys
            yield
            server = sys.modules["test_fixtures_redirect_provider_sdks_for_one_test"].seen["server"]
            print("STOPPED" if not server.is_running else "LEAKED")
        """
    )
    result = pytester.runpytest_inprocess("-s", *args)
    result.assert_outcomes(passed=2)
    result.stdout.fnmatch_lines(["*STOPPED*"])


def test_server_fixture_reports_a_server_that_cannot_start(pytester):
    fake_server.install(pytester.path)
    pytester.makepyfile("def test_x(mockagents_server): pass")
    result = pytester.runpytest_inprocess(
        f"--mockagents-binary={sys.executable}", "--mockagents-agents-dir=invalid-agents"
    )
    result.assert_outcomes(errors=1)
    result.stdout.fnmatch_lines(["*ServerError: Server process exited with code 3*"])
