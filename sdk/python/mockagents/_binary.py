"""Locate — or download — the MockAgents Go binary for the Python SDK.

The SDK drives the `mockagents` binary as a subprocess (see ``server.py``). A
fresh ``pip install mockagents`` ships no binary, so this module resolves one:

1. ``$MOCKAGENTS_BINARY`` if set,
2. the binary in a fixed platform install directory,
3. the SDK's per-user cache (populated by ``mockagents-install`` /
   ``auto_download``).

If none is found, :func:`ensure_binary` either downloads the matching release
asset (when ``auto_download`` is on or ``$MOCKAGENTS_AUTO_DOWNLOAD`` is truthy)
or raises :class:`BinaryNotFoundError` with copy-paste install guidance — never
a bare ``FileNotFoundError``.
"""

from __future__ import annotations

import hashlib
import io
import os
import platform
import shutil
import stat
import tarfile
import tempfile
import zipfile
from pathlib import Path
from typing import Optional

GITHUB_REPO = "mockagents/mockagents"


class BinaryNotFoundError(FileNotFoundError):
    """The mockagents binary is unavailable and was not (or could not be) downloaded."""


def _is_windows() -> bool:
    # platform.system() (not sys.platform) so tests can monkeypatch the target OS.
    return platform.system().lower() == "windows"


def binary_filename() -> str:
    return "mockagents.exe" if _is_windows() else "mockagents"


def asset_os_arch() -> tuple[str, str]:
    """Map the running platform to goreleaser's (os, arch) asset tokens."""
    os_map = {"linux": "linux", "darwin": "darwin", "windows": "windows"}
    sysname = platform.system().lower()
    if sysname not in os_map:
        raise BinaryNotFoundError(f"unsupported OS for auto-download: {platform.system()!r}")
    arch_map = {"x86_64": "amd64", "amd64": "amd64", "arm64": "arm64", "aarch64": "arm64"}
    machine = platform.machine().lower()
    if machine not in arch_map:
        raise BinaryNotFoundError(
            f"unsupported architecture for auto-download: {platform.machine()!r}"
        )
    return os_map[sysname], arch_map[machine]


def cache_dir() -> Path:
    """Per-user cache directory the SDK downloads the binary into."""
    if _is_windows():
        base = os.environ.get("LOCALAPPDATA") or str(Path.home() / "AppData" / "Local")
        return Path(base) / "mockagents"
    if platform.system().lower() == "darwin":
        return Path.home() / "Library" / "Caches" / "mockagents"
    base = os.environ.get("XDG_CACHE_HOME") or str(Path.home() / ".cache")
    return Path(base) / "mockagents"


def versioned_binary_path(version: str, root: Optional[Path] = None) -> Path:
    """Return the cache slot shared with the npx launcher."""
    os_tok, arch_tok = asset_os_arch()
    normalized = version.removeprefix("v")
    return (root or cache_dir()) / normalized / f"{os_tok}-{arch_tok}" / binary_filename()


def versioned_archive_path(version: str, root: Optional[Path] = None) -> Path:
    """Return the retained release archive used to authenticate cache reuse."""
    os_tok, arch_tok = asset_os_arch()
    return versioned_binary_path(version, root).with_name(_asset_name(version, os_tok, arch_tok))


#: A console-script wrapper is a small stub; the real Go binary is tens of MB.
#: Files above this size are never read looking for a wrapper marker.
_MAX_WRAPPER_BYTES = 1024 * 1024


def _looks_like_python_wrapper(path: str) -> bool:
    """Detect a pip/pipx console-script wrapper named ``mockagents``.

    Two forms, because pip generates different ones per platform:

    - **POSIX**: a text script with a ``#!.../python`` shebang.
    - **Windows**: a small PE launcher (``MZ...``) with the interpreter path
      embedded in an appended payload. It has no shebang at offset 0, so the
      original shebang-only check never fired there — and the resolver happily
      selected ``Scripts/mockagents.exe``, i.e. the launcher, as if it were the
      server. That turned "binary not found" into a ten-second TimeoutError
      with nothing explaining it.

    Getting this right matters twice over: the launcher must never resolve and
    re-exec itself (a fork bomb), and callers must not silently spawn a
    wrapper that then fails to find a real binary.
    """
    try:
        with open(path, "rb") as fh:
            head = fh.read(64)
    except OSError:
        return False
    if head[:2] == b"#!" and b"python" in head.lower():
        return True
    if head[:2] != b"MZ":
        return False
    # Windows PE. Only a stub is worth inspecting: the real binary is ~37 MB
    # and contains no interpreter path, so the size guard alone excludes it
    # without reading tens of megabytes on every PATH probe.
    try:
        if os.path.getsize(path) > _MAX_WRAPPER_BYTES:
            return False
        with open(path, "rb") as fh:
            return b"python.exe" in fh.read().lower()
    except OSError:
        return False


def _is_own_launcher(path: str) -> bool:
    """Detect this package's ``mockagents`` console script, however pip wrote it.

    Every installer embeds ``from mockagents.launcher import main``: in the
    script itself on POSIX, and uncompressed at the end of the .exe on Windows.
    Matching that, and not just "a Python script", keeps a user's own wrapper
    usable through ``$MOCKAGENTS_BINARY``.
    """
    try:
        if os.path.getsize(path) > _MAX_WRAPPER_BYTES:
            return False
        with open(path, "rb") as fh:
            return b"mockagents.launcher" in fh.read()
    except OSError:
        return False


def _acceptable(path: str, skip: set) -> bool:
    return (
        os.path.isfile(path)
        and os.path.realpath(path) not in skip
        and not _looks_like_python_wrapper(path)
    )


def _is_within_directory(path: Path, root: Path) -> bool:
    try:
        path.relative_to(root)
        return True
    except ValueError:
        return False


def _trusted_install_locations() -> tuple[tuple[Path, Path], ...]:
    """Return fixed (trust root, binary directory) pairs for this platform."""
    system = platform.system().lower()
    if system == "darwin":
        roots = (Path("/opt/homebrew"), Path("/usr/local"), Path("/usr"))
    elif system == "windows":
        roots = (Path(r"C:\Program Files\MockAgents"), Path(r"C:\Program Files (x86)\MockAgents"))
    else:
        roots = (Path("/home/linuxbrew/.linuxbrew"), Path("/usr/local"), Path("/usr"))
    return tuple((root, root / "bin") for root in roots)


def _find_installed_binary(name: str, skip: set, locations=None) -> Optional[str]:
    selected_locations = _trusted_install_locations() if locations is None else locations
    try:
        cwd = Path.cwd().resolve(strict=True)
    except (OSError, RuntimeError):
        return None
    for root, directory in selected_locations:
        try:
            resolved_root = root.resolve(strict=True)
            resolved = (directory / name).resolve(strict=True)
        except (OSError, RuntimeError):
            continue
        if (
            _is_within_directory(resolved, resolved_root)
            and not _is_within_directory(resolved, cwd)
            and os.access(resolved, os.X_OK)
            and _acceptable(str(resolved), skip)
        ):
            return str(resolved)
    return None


def find_binary(exclude: Optional[list] = None, version: Optional[str] = None) -> Optional[str]:
    """Return a path to the mockagents Go binary, or ``None`` if not resolvable.

    Search order: ``$MOCKAGENTS_BINARY`` (or ``$MOCKAGENTS_BIN``, the name the
    TypeScript SDK uses), fixed platform install directories, then the requested
    version's SDK cache when ``version`` is supplied. ``exclude`` is a list of
    paths to ignore (the ``mockagents`` console-script launcher passes its own
    path so it never selects itself). ``PATH`` is deliberately ignored.

    Raises :class:`BinaryNotFoundError` when the variable names this package's
    own ``mockagents`` command. That command reads the same variable, so running
    it would start it again without end.
    """
    skip = {os.path.realpath(p) for p in (exclude or []) if p}

    # MOCKAGENTS_BIN is the name the TypeScript SDK and @mockagents/vitest use.
    # Accepting both means someone who learned one name does not hit a wall in
    # the other language; MOCKAGENTS_BINARY keeps precedence for back-compat.
    variable = "MOCKAGENTS_BINARY" if os.environ.get("MOCKAGENTS_BINARY") else "MOCKAGENTS_BIN"
    explicit = os.environ.get(variable)
    if explicit and Path(explicit).is_file():
        if os.path.realpath(explicit) in skip or _is_own_launcher(explicit):
            raise BinaryNotFoundError(
                f"{variable} is set to {explicit}, which is the Python package's own "
                "'mockagents' command and not the MockAgents binary.\n"
                f"Set {variable} to the full path of the binary. Or unset it and run "
                "'mockagents-install' to download one."
            )
        return str(Path(explicit).resolve())

    name = binary_filename()
    installed = _find_installed_binary(name, skip)
    if installed:
        return installed

    if version:
        cached = versioned_binary_path(version)
        if cached.is_file() and os.path.realpath(cached) not in skip:
            try:
                _verify_cached_binary(version, cached)
            except BinaryNotFoundError:
                return None
            return str(cached.resolve())

    return None


def _release_base(version: str) -> str:
    tag = version if version.startswith("v") else f"v{version}"
    return f"https://github.com/{GITHUB_REPO}/releases/download/{tag}"


def _asset_name(version: str, os_tok: str, arch_tok: str) -> str:
    ver = version[1:] if version.startswith("v") else version
    ext = "zip" if os_tok == "windows" else "tar.gz"
    return f"mockagents_{ver}_{os_tok}_{arch_tok}.{ext}"


def download_binary(version: str, dest_dir: Optional[Path] = None, *, verify: bool = True) -> str:
    """Download the release binary for this platform into the cache; return its path."""
    import requests  # local import: only needed when actually downloading

    os_tok, arch_tok = asset_os_arch()
    asset = _asset_name(version, os_tok, arch_tok)
    base = _release_base(version)
    url = f"{base}/{asset}"

    resp = requests.get(url, timeout=60)
    if resp.status_code == 404:
        raise BinaryNotFoundError(
            f"no release asset at {url}\n"
            f"Version {version!r} may not be published yet.\n\n" + install_hint()
        )
    resp.raise_for_status()
    data = resp.content

    if verify:
        _verify_checksum(base, asset, data)

    out = versioned_binary_path(version, dest_dir)
    archive_out = versioned_archive_path(version, dest_dir)
    out.parent.mkdir(parents=True, exist_ok=True)
    temp_dir = Path(tempfile.mkdtemp(prefix=".install-", dir=out.parent))
    temp_out = temp_dir / binary_filename()
    temp_archive = temp_dir / asset
    try:
        temp_archive.write_bytes(data)
        _extract_binary(asset, data, temp_out)
        if not _is_windows():
            temp_out.chmod(temp_out.stat().st_mode | stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)
        # Publish the authenticated archive first and the executable last. A
        # concurrent or interrupted reader either sees no binary or detects a
        # binary/archive mismatch and fails closed.
        os.replace(temp_archive, archive_out)
        os.replace(temp_out, out)
    finally:
        shutil.rmtree(temp_dir, ignore_errors=True)
    return str(out)


def _verify_checksum(base: str, asset: str, data: bytes) -> None:
    """Fail-CLOSED sha256 check against the release ``checksums.txt``.

    The downloaded file is executed as a subprocess, so the checksum is the only
    integrity gate. goreleaser always publishes ``checksums.txt`` for a real
    release, so any failure to fetch, parse, or locate the asset's line is
    treated as a verification failure — we refuse to install rather than run an
    unverified binary. Callers that genuinely want no verification pass
    ``verify=False`` (only reached via that explicit opt-out).
    """
    import requests

    try:
        r = requests.get(f"{base}/checksums.txt", timeout=30)
    except requests.RequestException as exc:
        raise BinaryNotFoundError(
            f"could not fetch checksums.txt to verify {asset}: {exc}. "
            f"Refusing to install unverified (pass verify=False to override)."
        ) from exc
    if r.status_code != 200:
        raise BinaryNotFoundError(
            f"checksums.txt unavailable (HTTP {r.status_code}); refusing to install "
            f"{asset} unverified (pass verify=False to override)."
        )

    want: Optional[str] = None
    for line in r.text.splitlines():
        parts = line.split()
        # goreleaser format: "<sha256>  <asset>" (the "*" prefix marks binary mode).
        if len(parts) >= 2 and parts[-1].lstrip("*") == asset:
            want = parts[0]
            break
    if want is None:
        raise BinaryNotFoundError(
            f"no checksum for {asset} in checksums.txt; refusing to install unverified."
        )
    got = hashlib.sha256(data).hexdigest()
    if got != want:
        raise BinaryNotFoundError(
            f"checksum mismatch for {asset}: expected {want}, got {got}. Refusing to install."
        )


def _verify_cached_binary(version: str, cached: Path) -> None:
    """Authenticate a cached executable against the official release on every reuse."""
    os_tok, arch_tok = asset_os_arch()
    asset = _asset_name(version, os_tok, arch_tok)
    archive = versioned_archive_path(version)
    if not archive.is_file():
        raise BinaryNotFoundError(
            f"cached binary {cached} has no retained verified release archive; "
            "refusing to reuse it."
        )
    try:
        archive_data = archive.read_bytes()
        cached_data = cached.read_bytes()
    except OSError as exc:
        raise BinaryNotFoundError(f"could not read cached binary verification data: {exc}") from exc

    # The local archive is user-writable and is not trusted by itself. Fetching
    # the official checksum on every lookup authenticates it before its binary
    # payload is compared with the executable that will be launched.
    _verify_checksum(_release_base(version), asset, archive_data)
    try:
        expected = _read_binary_from_archive(asset, archive_data)
    except (OSError, tarfile.TarError, zipfile.BadZipFile) as exc:
        raise BinaryNotFoundError(
            f"could not inspect retained release archive {archive}: {exc}"
        ) from exc
    if hashlib.sha256(cached_data).digest() != hashlib.sha256(expected).digest():
        raise BinaryNotFoundError(
            f"cached binary {cached} does not match the verified {asset}; refusing to reuse it."
        )


def _read_binary_from_archive(asset: str, data: bytes) -> bytes:
    want = binary_filename()
    if asset.endswith(".zip"):
        with zipfile.ZipFile(io.BytesIO(data)) as zf:
            member = _match_member(zf.namelist(), want)
            return zf.read(member)
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as tf:
        member = _match_member(tf.getnames(), want)
        src = tf.extractfile(member)
        if src is None:
            raise BinaryNotFoundError(f"archive {asset} did not contain {want}")
        with src:
            return src.read()


def _extract_binary(asset: str, data: bytes, out: Path) -> None:
    out.write_bytes(_read_binary_from_archive(asset, data))


def _match_member(names, want: str) -> str:
    for n in names:
        if Path(n).name == want:
            return n
    for n in names:
        if Path(n).name in ("mockagents", "mockagents.exe"):
            return n
    raise BinaryNotFoundError(f"could not find {want} in the downloaded archive")


def install_hint() -> str:
    return (
        "Install the mockagents binary with one of:\n"
        "  brew install mockagents/tap/mockagents\n"
        "  docker run -p 8080:8080 mockagents/mockagents\n"
        "For a custom install, select its absolute path explicitly:\n"
        "  go install github.com/mockagents/mockagents/cmd/mockagents@latest\n"
        "  export MOCKAGENTS_BINARY=/absolute/path/to/go/bin/mockagents\n"
        "Or let the SDK fetch it for you:\n"
        "  python -m mockagents.install              # download + cache the binary\n"
        "  MockAgentServer(..., auto_download=True)   # fetch on first use\n"
        "  export MOCKAGENTS_AUTO_DOWNLOAD=1          # same, via env\n"
        "Or point the SDK at an existing binary:\n"
        "  MockAgentServer(..., binary_path='/path/to/mockagents')\n"
        "  export MOCKAGENTS_BINARY=/path/to/mockagents"
    )


def _env_truthy(name: str) -> bool:
    return os.environ.get(name, "").strip().lower() in ("1", "true", "yes", "on")


def ensure_binary(
    version: Optional[str] = None,
    *,
    auto_download: bool = False,
    exclude: Optional[list] = None,
) -> str:
    """Return a path to the mockagents binary, downloading it if permitted.

    ``exclude`` is forwarded to :func:`find_binary` (the launcher passes its own
    path). Raises :class:`BinaryNotFoundError` with actionable install guidance
    when the binary is absent and auto-download is disabled (or fails).
    """
    from . import __version__ as pkg_version

    desired_version = version or pkg_version
    found = find_binary(exclude=exclude, version=desired_version)
    if found:
        return found

    if auto_download or _env_truthy("MOCKAGENTS_AUTO_DOWNLOAD"):
        return download_binary(desired_version)

    raise BinaryNotFoundError(
        "the 'mockagents' binary was not found.\n\n" + install_hint()
    )
