"""Tests for binary resolution / download (RR-04)."""

from __future__ import annotations

import hashlib
import io
import os
import platform
import tarfile
from pathlib import Path

import pytest

from mockagents import _binary
from mockagents._binary import BinaryNotFoundError


def test_asset_name_and_ext():
    assert _binary._asset_name("0.1.0", "linux", "amd64") == "mockagents_0.1.0_linux_amd64.tar.gz"
    assert _binary._asset_name("v0.1.0", "darwin", "arm64") == "mockagents_0.1.0_darwin_arm64.tar.gz"
    assert _binary._asset_name("0.1.0", "windows", "amd64") == "mockagents_0.1.0_windows_amd64.zip"


def test_asset_os_arch_mapping(monkeypatch):
    monkeypatch.setattr(platform, "system", lambda: "Linux")
    monkeypatch.setattr(platform, "machine", lambda: "x86_64")
    assert _binary.asset_os_arch() == ("linux", "amd64")

    monkeypatch.setattr(platform, "system", lambda: "Darwin")
    monkeypatch.setattr(platform, "machine", lambda: "arm64")
    assert _binary.asset_os_arch() == ("darwin", "arm64")

    monkeypatch.setattr(platform, "machine", lambda: "sparc")
    with pytest.raises(BinaryNotFoundError):
        _binary.asset_os_arch()


def test_find_binary_honors_explicit_env(tmp_path, monkeypatch):
    fake = tmp_path / "mockagents"
    fake.write_text("#!/bin/sh\n")
    monkeypatch.setenv("MOCKAGENTS_BINARY", str(fake))
    assert _binary.find_binary() == str(fake.resolve())


SHEBANG = "#!/bin/sh" + chr(10)


def test_find_binary_honors_mockagents_bin_alias(tmp_path, monkeypatch):
    """MOCKAGENTS_BIN is what the TypeScript SDK and @mockagents/vitest read.

    Accepting only MOCKAGENTS_BINARY meant someone who learned the name in one
    language silently got no override in the other -- the env var was simply
    ignored and resolution fell through to PATH.
    """
    fake = tmp_path / "mockagents"
    fake.write_text(SHEBANG)
    monkeypatch.delenv("MOCKAGENTS_BINARY", raising=False)
    monkeypatch.setenv("MOCKAGENTS_BIN", str(fake))
    assert _binary.find_binary() == str(fake.resolve())


def test_mockagents_binary_wins_over_the_alias(tmp_path, monkeypatch):
    primary = tmp_path / "primary"
    alias = tmp_path / "alias"
    for f in (primary, alias):
        f.write_text(SHEBANG)
    monkeypatch.setenv("MOCKAGENTS_BINARY", str(primary))
    monkeypatch.setenv("MOCKAGENTS_BIN", str(alias))
    assert _binary.find_binary() == str(primary.resolve())


def test_find_binary_rejects_working_directory_candidates(tmp_path, monkeypatch):
    workdir = tmp_path / "work"
    workdir.mkdir()
    planted = workdir / _binary.binary_filename()
    planted.write_text(SHEBANG)
    planted.chmod(0o755)
    monkeypatch.chdir(workdir)
    monkeypatch.setenv("PATH", os.pathsep.join((".", str(workdir))))
    monkeypatch.delenv("MOCKAGENTS_BINARY", raising=False)
    monkeypatch.delenv("MOCKAGENTS_BIN", raising=False)
    monkeypatch.setattr(
        _binary, "_trusted_install_locations", lambda: ((workdir, workdir),)
    )

    assert _binary.find_binary() is None

    monkeypatch.setenv("MOCKAGENTS_BINARY", str(planted))
    assert _binary.find_binary() == str(planted.resolve())


def test_find_binary_accepts_trusted_install_candidate(tmp_path, monkeypatch):
    root = tmp_path / "install"
    bindir = root / "bin"
    bindir.mkdir(parents=True)
    installed = bindir / _binary.binary_filename()
    installed.write_text(SHEBANG)
    installed.chmod(0o755)
    workdir = tmp_path / "work"
    workdir.mkdir()
    monkeypatch.chdir(workdir)
    monkeypatch.setenv("PATH", str(workdir))
    monkeypatch.delenv("MOCKAGENTS_BINARY", raising=False)
    monkeypatch.delenv("MOCKAGENTS_BIN", raising=False)
    monkeypatch.setattr(_binary, "_trusted_install_locations", lambda: ((root, bindir),))

    assert _binary.find_binary() == str(installed.resolve())


def test_find_binary_rejects_candidate_outside_trusted_root(tmp_path, monkeypatch):
    trusted_root = tmp_path / "trusted"
    outside = tmp_path / "outside"
    trusted_root.mkdir()
    outside.mkdir()
    candidate = outside / _binary.binary_filename()
    candidate.write_text(SHEBANG)
    candidate.chmod(0o755)

    assert (
        _binary._find_installed_binary(
            _binary.binary_filename(), set(), ((trusted_root, outside),)
        )
        is None
    )


def test_find_binary_skips_windows_console_wrapper(tmp_path, monkeypatch):
    """A pip console script on Windows is a PE launcher, not a shebang script.

    The shebang-only check never fired there, so the resolver selected
    ``Scripts/mockagents.exe`` -- the launcher -- and callers spawned it as if
    it were the server. With no real binary to delegate to, that surfaced as a
    ten-second TimeoutError instead of "binary not found".
    """
    bindir = tmp_path / "Scripts"
    bindir.mkdir()
    wrapper = bindir / _binary.binary_filename()
    # Shape of a real pip wrapper: PE header, interpreter path in the payload.
    wrapper.write_bytes(b"MZ" + bytes(600) + b"c:/python312/python.exe" + bytes(64))
    cwd = tmp_path / "cwd"
    cwd.mkdir()
    monkeypatch.chdir(cwd)
    monkeypatch.setenv("PATH", str(bindir))
    monkeypatch.delenv("MOCKAGENTS_BINARY", raising=False)
    monkeypatch.delenv("MOCKAGENTS_BIN", raising=False)
    monkeypatch.setattr(_binary, "_trusted_install_locations", lambda: ((tmp_path, bindir),))

    assert _binary._looks_like_python_wrapper(str(wrapper)) is True
    assert _binary.find_binary() is None


def test_a_real_binary_is_not_mistaken_for_a_wrapper(tmp_path):
    """The size guard and the marker must not reject the actual Go binary --
    a PE with no interpreter path in it."""
    real = tmp_path / _binary.binary_filename()
    real.write_bytes(b"MZ" + b"go build id here" + bytes(4096))
    assert _binary._looks_like_python_wrapper(str(real)) is False


def test_ensure_binary_raises_actionable_error(monkeypatch):
    monkeypatch.setattr(_binary, "find_binary", lambda **kw: None)
    monkeypatch.delenv("MOCKAGENTS_AUTO_DOWNLOAD", raising=False)
    with pytest.raises(BinaryNotFoundError) as exc:
        _binary.ensure_binary()
    msg = str(exc.value)
    # The error must teach the user how to fix it, not just say "not found".
    assert "brew install mockagents/tap/mockagents" in msg
    assert "MOCKAGENTS_BINARY" in msg
    assert "auto_download" in msg


def test_find_binary_skips_python_console_wrapper(tmp_path, monkeypatch):
    # Regression for the fork-bomb: a pip/pipx console-script wrapper named like
    # the binary must NOT be selected, or `mockagents` would re-exec itself.
    bindir = tmp_path / "bin"
    bindir.mkdir()
    wrapper = bindir / _binary.binary_filename()
    wrapper.write_text("#!/usr/bin/python\nimport sys\n")
    wrapper.chmod(0o755)
    cwd = tmp_path / "cwd"
    cwd.mkdir()
    monkeypatch.chdir(cwd)
    monkeypatch.setenv("PATH", str(bindir))
    monkeypatch.delenv("MOCKAGENTS_BINARY", raising=False)
    monkeypatch.delenv("MOCKAGENTS_BIN", raising=False)
    monkeypatch.setattr(_binary, "_trusted_install_locations", lambda: ((tmp_path, bindir),))

    assert _binary.find_binary() is None
    assert _binary.find_binary(exclude=[str(wrapper)]) is None


def test_ensure_binary_auto_download_via_env(monkeypatch):
    monkeypatch.setattr(_binary, "find_binary", lambda **kw: None)
    monkeypatch.setenv("MOCKAGENTS_AUTO_DOWNLOAD", "1")
    called = {}

    def fake_download(version):
        called["version"] = version
        return "/cache/mockagents"

    monkeypatch.setattr(_binary, "download_binary", lambda v: fake_download(v))
    assert _binary.ensure_binary(version="0.1.0") == "/cache/mockagents"
    assert called["version"] == "0.1.0"


def test_download_binary_extracts_and_verifies(tmp_path, monkeypatch):
    responses = pytest.importorskip("responses")

    monkeypatch.setattr(platform, "system", lambda: "Linux")
    monkeypatch.setattr(platform, "machine", lambda: "x86_64")

    payload = b"#!/bin/sh\necho mock-binary\n"
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as tf:
        info = tarfile.TarInfo(name="mockagents")
        info.size = len(payload)
        tf.addfile(info, io.BytesIO(payload))
    archive = buf.getvalue()

    version = "0.1.0"
    asset = "mockagents_0.1.0_linux_amd64.tar.gz"
    base = f"https://github.com/mockagents/mockagents/releases/download/v{version}"
    sha = hashlib.sha256(archive).hexdigest()

    with responses.RequestsMock() as rsps:
        rsps.add(responses.GET, f"{base}/{asset}", body=archive, status=200)
        rsps.add(responses.GET, f"{base}/checksums.txt", body=f"{sha}  {asset}\n", status=200)
        path = _binary.download_binary(version, dest_dir=tmp_path)

    assert os.path.basename(path) == "mockagents"
    with open(path, "rb") as fh:
        assert fh.read() == payload
    assert Path(path).parts[-3:-1] == ("0.1.0", "linux-amd64")
    assert _binary.versioned_archive_path(version, tmp_path).read_bytes() == archive


def test_download_binary_404_is_actionable(tmp_path, monkeypatch):
    responses = pytest.importorskip("responses")
    monkeypatch.setattr(platform, "system", lambda: "Linux")
    monkeypatch.setattr(platform, "machine", lambda: "x86_64")

    version = "9.9.9"
    asset = "mockagents_9.9.9_linux_amd64.tar.gz"
    base = f"https://github.com/mockagents/mockagents/releases/download/v{version}"
    with responses.RequestsMock() as rsps:
        rsps.add(responses.GET, f"{base}/{asset}", status=404)
        with pytest.raises(BinaryNotFoundError) as exc:
            _binary.download_binary(version, dest_dir=tmp_path)
    assert "may not be published yet" in str(exc.value)


def _linux_targz(payload: bytes) -> bytes:
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as tf:
        info = tarfile.TarInfo(name="mockagents")
        info.size = len(payload)
        tf.addfile(info, io.BytesIO(payload))
    return buf.getvalue()


def test_download_binary_checksum_mismatch_refuses(tmp_path, monkeypatch):
    responses = pytest.importorskip("responses")
    monkeypatch.setattr(platform, "system", lambda: "Linux")
    monkeypatch.setattr(platform, "machine", lambda: "x86_64")

    archive = _linux_targz(b"tampered binary")
    asset = "mockagents_0.1.0_linux_amd64.tar.gz"
    base = "https://github.com/mockagents/mockagents/releases/download/v0.1.0"
    with responses.RequestsMock() as rsps:
        rsps.add(responses.GET, f"{base}/{asset}", body=archive, status=200)
        # checksums.txt advertises a DIFFERENT hash -> must refuse.
        rsps.add(responses.GET, f"{base}/checksums.txt", body=f"{'0' * 64}  {asset}\n", status=200)
        with pytest.raises(BinaryNotFoundError, match="checksum mismatch"):
            _binary.download_binary("0.1.0", dest_dir=tmp_path)


def test_download_binary_fails_closed_when_checksums_missing(tmp_path, monkeypatch):
    responses = pytest.importorskip("responses")
    monkeypatch.setattr(platform, "system", lambda: "Linux")
    monkeypatch.setattr(platform, "machine", lambda: "x86_64")

    archive = _linux_targz(b"unverifiable binary")
    asset = "mockagents_0.1.0_linux_amd64.tar.gz"
    base = "https://github.com/mockagents/mockagents/releases/download/v0.1.0"
    with responses.RequestsMock() as rsps:
        rsps.add(responses.GET, f"{base}/{asset}", body=archive, status=200)
        rsps.add(responses.GET, f"{base}/checksums.txt", status=404)  # no checksums
        with pytest.raises(BinaryNotFoundError, match="[Rr]efusing to install"):
            _binary.download_binary("0.1.0", dest_dir=tmp_path)


def test_download_binary_windows_zip(tmp_path, monkeypatch):
    import hashlib
    import zipfile

    responses = pytest.importorskip("responses")
    monkeypatch.setattr(platform, "system", lambda: "Windows")
    monkeypatch.setattr(platform, "machine", lambda: "AMD64")

    payload = b"MZ fake windows exe"
    zbuf = io.BytesIO()
    with zipfile.ZipFile(zbuf, "w") as zf:
        zf.writestr("mockagents.exe", payload)
    archive = zbuf.getvalue()

    asset = "mockagents_0.1.0_windows_amd64.zip"
    base = "https://github.com/mockagents/mockagents/releases/download/v0.1.0"
    sha = hashlib.sha256(archive).hexdigest()
    with responses.RequestsMock() as rsps:
        rsps.add(responses.GET, f"{base}/{asset}", body=archive, status=200)
        rsps.add(responses.GET, f"{base}/checksums.txt", body=f"{sha}  {asset}\n", status=200)
        path = _binary.download_binary("0.1.0", dest_dir=tmp_path)

    assert os.path.basename(path) == "mockagents.exe"
    with open(path, "rb") as fh:
        assert fh.read() == payload


def test_interrupted_extraction_never_publishes_partial_binary(tmp_path, monkeypatch):
    responses = pytest.importorskip("responses")
    monkeypatch.setattr(platform, "system", lambda: "Linux")
    monkeypatch.setattr(platform, "machine", lambda: "x86_64")
    archive = _linux_targz(b"complete binary")
    asset = "mockagents_0.1.0_linux_amd64.tar.gz"
    base = "https://github.com/mockagents/mockagents/releases/download/v0.1.0"
    sha = hashlib.sha256(archive).hexdigest()

    def interrupted(_asset, _data, out):
        out.write_bytes(b"partial")
        raise OSError("interrupted")

    monkeypatch.setattr(_binary, "_extract_binary", interrupted)
    with responses.RequestsMock() as rsps:
        rsps.add(responses.GET, f"{base}/{asset}", body=archive, status=200)
        rsps.add(responses.GET, f"{base}/checksums.txt", body=f"{sha}  {asset}\n", status=200)
        with pytest.raises(OSError, match="interrupted"):
            _binary.download_binary("0.1.0", dest_dir=tmp_path)

    assert not _binary.versioned_binary_path("0.1.0", tmp_path).exists()
    assert not _binary.versioned_archive_path("0.1.0", tmp_path).exists()
    assert not list((tmp_path / "0.1.0" / "linux-amd64").glob(".install-*"))


def test_unverified_legacy_cache_is_not_reused(tmp_path, monkeypatch):
    monkeypatch.setattr(platform, "system", lambda: "Linux")
    monkeypatch.setattr(platform, "machine", lambda: "x86_64")
    monkeypatch.setattr(_binary, "cache_dir", lambda: tmp_path)
    monkeypatch.setattr(_binary, "_trusted_install_locations", lambda: ())
    workdir = tmp_path / "work"
    workdir.mkdir()
    monkeypatch.chdir(workdir)
    monkeypatch.setenv("PATH", "")
    monkeypatch.delenv("MOCKAGENTS_BINARY", raising=False)
    monkeypatch.delenv("MOCKAGENTS_BIN", raising=False)
    old = _binary.versioned_binary_path("0.4.0")
    old.parent.mkdir(parents=True)
    old.write_bytes(b"old release")

    assert _binary.find_binary(version="0.4.0") is None
    assert _binary.find_binary(version="0.5.0") is None


def test_verified_cache_is_revalidated_and_reused(tmp_path, monkeypatch):
    responses = pytest.importorskip("responses")
    monkeypatch.setattr(platform, "system", lambda: "Linux")
    monkeypatch.setattr(platform, "machine", lambda: "x86_64")
    monkeypatch.setattr(_binary, "cache_dir", lambda: tmp_path)
    monkeypatch.setattr(_binary, "_trusted_install_locations", lambda: ())
    monkeypatch.delenv("MOCKAGENTS_BINARY", raising=False)
    monkeypatch.delenv("MOCKAGENTS_BIN", raising=False)

    version = "0.5.0"
    payload = b"trusted cached binary"
    archive = _linux_targz(payload)
    cached = _binary.versioned_binary_path(version)
    retained = _binary.versioned_archive_path(version)
    cached.parent.mkdir(parents=True)
    cached.write_bytes(payload)
    retained.write_bytes(archive)
    asset = "mockagents_0.5.0_linux_amd64.tar.gz"
    checksum = hashlib.sha256(archive).hexdigest()
    base = "https://github.com/mockagents/mockagents/releases/download/v0.5.0"

    with responses.RequestsMock() as rsps:
        rsps.add(
            responses.GET,
            f"{base}/checksums.txt",
            body=f"{checksum}  {asset}\n",
            status=200,
        )
        assert _binary.find_binary(version=version) == str(cached.resolve())


def test_tampered_cache_ignores_adjacent_checksum(tmp_path, monkeypatch):
    responses = pytest.importorskip("responses")
    monkeypatch.setattr(platform, "system", lambda: "Linux")
    monkeypatch.setattr(platform, "machine", lambda: "x86_64")
    monkeypatch.setattr(_binary, "cache_dir", lambda: tmp_path)
    monkeypatch.setattr(_binary, "_trusted_install_locations", lambda: ())
    monkeypatch.delenv("MOCKAGENTS_BINARY", raising=False)
    monkeypatch.delenv("MOCKAGENTS_BIN", raising=False)

    version = "0.5.0"
    trusted_payload = b"trusted cached binary"
    tampered_payload = b"tampered cached binary"
    archive = _linux_targz(trusted_payload)
    cached = _binary.versioned_binary_path(version)
    retained = _binary.versioned_archive_path(version)
    cached.parent.mkdir(parents=True)
    cached.write_bytes(tampered_payload)
    retained.write_bytes(archive)
    (cached.parent / "checksums.txt").write_text(
        f"{hashlib.sha256(tampered_payload).hexdigest()}  {cached.name}\n"
    )
    asset = "mockagents_0.5.0_linux_amd64.tar.gz"
    checksum = hashlib.sha256(archive).hexdigest()
    base = "https://github.com/mockagents/mockagents/releases/download/v0.5.0"

    with responses.RequestsMock() as rsps:
        rsps.add(
            responses.GET,
            f"{base}/checksums.txt",
            body=f"{checksum}  {asset}\n",
            status=200,
        )
        assert _binary.find_binary(version=version) is None


def test_cached_binary_fails_closed_without_official_checksum(tmp_path, monkeypatch):
    responses = pytest.importorskip("responses")
    monkeypatch.setattr(platform, "system", lambda: "Linux")
    monkeypatch.setattr(platform, "machine", lambda: "x86_64")
    monkeypatch.setattr(_binary, "cache_dir", lambda: tmp_path)
    monkeypatch.setattr(_binary, "_trusted_install_locations", lambda: ())
    monkeypatch.delenv("MOCKAGENTS_BINARY", raising=False)
    monkeypatch.delenv("MOCKAGENTS_BIN", raising=False)

    version = "0.5.0"
    payload = b"cached binary"
    cached = _binary.versioned_binary_path(version)
    cached.parent.mkdir(parents=True)
    cached.write_bytes(payload)
    _binary.versioned_archive_path(version).write_bytes(_linux_targz(payload))
    base = "https://github.com/mockagents/mockagents/releases/download/v0.5.0"

    with responses.RequestsMock() as rsps:
        rsps.add(responses.GET, f"{base}/checksums.txt", status=404)
        assert _binary.find_binary(version=version) is None


def test_versioned_cache_layout_matches_npx_launcher(tmp_path, monkeypatch):
    monkeypatch.setattr(platform, "system", lambda: "Linux")
    monkeypatch.setattr(platform, "machine", lambda: "x86_64")
    assert _binary.versioned_binary_path("v0.5.0", tmp_path) == (
        tmp_path / "0.5.0" / "linux-amd64" / "mockagents"
    )
    assert _binary.versioned_archive_path("v0.5.0", tmp_path) == (
        tmp_path / "0.5.0" / "linux-amd64" / "mockagents_0.5.0_linux_amd64.tar.gz"
    )
