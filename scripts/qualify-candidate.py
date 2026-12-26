#!/usr/bin/env python3
"""Exercise the exact release archive from an identity-verified candidate bundle."""
import argparse
import json
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
GUIDES = ROOT / "demo/workshop/feature-guides"
sys.path.insert(0, str(GUIDES))
import qualification as q


def read_sums(path, directory):
    entries = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        sha, name = line.split("  ", 1)
        p = Path(name)
        if (not name.startswith("candidate/") or p.is_absolute() or p.drive or ".." in p.parts or "\\" in name
                or name in entries or len(sha) != 64
                or any(c not in "0123456789abcdef" for c in sha)):
            raise ValueError("unsafe or invalid checksum entry")
        entries[name] = sha
        if q.digest(directory / p) != sha:
            raise ValueError(f"checksum mismatch: {name}")
    return entries


def verify_bundle(candidate, tag, version, commit):
    roots = read_sums(candidate / "SHA256SUMS.root", candidate.parent)
    if set(roots) != {"candidate/SHA256SUMS", "candidate/candidate-manifest.txt"}:
        raise ValueError("unexpected root manifest")
    sums = read_sums(candidate / "SHA256SUMS", candidate.parent)
    paths = {p.relative_to(candidate.parent).as_posix() for p in candidate.rglob("*")
             if p.is_file()}
    if paths != set(sums) | set(roots) | {"candidate/SHA256SUMS.root"}:
        raise ValueError("candidate manifest does not cover the exact file set")
    manifest = {}
    for line in (candidate / "candidate-manifest.txt").read_text().splitlines():
        k, v = line.split("=", 1)
        if k in manifest:
            raise ValueError("duplicate candidate identity")
        manifest[k] = v
    if any(manifest.get(k) != v for k, v in
           {"tag": tag, "version": version, "commit": commit}.items()):
        raise ValueError("candidate identity mismatch")
    return sums


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--candidate", type=Path, default=Path("candidate"))
    p.add_argument("--tag", required=True)
    p.add_argument("--version", required=True)
    p.add_argument("--commit", required=True)
    p.add_argument("--platform", choices=["linux_amd64", "linux_arm64", "darwin_amd64",
                                         "darwin_arm64", "windows_amd64"], required=True)
    p.add_argument("--report", required=True, type=Path)
    a = p.parse_args()
    candidate = a.candidate.resolve()
    q.validate_identity(a.version, "0" * 64, a.commit)
    if a.tag != f"v{a.version}":
        p.error("tag/version mismatch")
    sums = verify_bundle(candidate, a.tag, a.version, a.commit)
    suffix = "zip" if a.platform.startswith("windows") else "tar.gz"
    archive_name = f"mockagents_{a.version}_{a.platform}.{suffix}"
    archive = candidate / "binaries" / archive_name
    archive_hash = q.digest(archive)
    if sums.get(f"candidate/binaries/{archive_name}") != archive_hash:
        p.error("archive missing from manifest")
    # Extract only one expected member, never arbitrary archive paths.
    name = "mockagents.exe" if suffix == "zip" else "mockagents"
    with tempfile.TemporaryDirectory(prefix="mockagents-candidate-") as tmp:
        binary = Path(tmp) / name
        if suffix == "zip":
            with zipfile.ZipFile(archive) as z:
                if z.namelist().count(name) != 1:
                    p.error("missing or duplicate executable member")
                binary.write_bytes(z.read(name))
        else:
            with tarfile.open(archive, "r:gz") as t:
                members = [m for m in t.getmembers() if m.name == name]
                if len(members) != 1 or not members[0].isfile():
                    p.error("missing or invalid executable member")
                binary.write_bytes(t.extractfile(members[0]).read())
            binary.chmod(0o700)
        binary_hash = q.digest(binary)
        subprocess.run([sys.executable, str(GUIDES / "run.py"), "all", "--bin", str(binary),
                        "--track", "candidate", "--expected-version", a.version,
                        "--expected-sha256", binary_hash, "--source-sha", a.commit,
                        "--report", str(a.report.resolve())], check=True)
        q.validate_report(json.loads(a.report.read_text()), a.version, binary_hash, a.commit)
        a.report.with_suffix(".archive.json").write_text(json.dumps({
            "archive": archive_name, "archive_sha256": archive_hash,
            "binary_sha256": binary_hash, "tag": a.tag, "commit": a.commit,
        }, indent=2) + "\n")


if __name__ == "__main__":
    main()
