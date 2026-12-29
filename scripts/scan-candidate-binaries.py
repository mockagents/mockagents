#!/usr/bin/env python3
"""Fail closed when any of the five release binaries cannot be scanned."""
import argparse
import json
import pathlib
import shutil
import subprocess
import tarfile
import tempfile
import zipfile

PLATFORMS = (
    ("linux", "amd64"), ("linux", "arm64"),
    ("darwin", "amd64"), ("darwin", "arm64"),
    ("windows", "amd64"),
)


def extract_binary(archive, member, destination):
    # Read only the exact expected member, never extract paths from an archive.
    if archive.suffix == ".zip":
        with zipfile.ZipFile(archive) as source:
            matches = [item for item in source.infolist() if item.filename == member]
            if len(matches) != 1 or matches[0].is_dir():
                raise ValueError(f"{archive}: missing or ambiguous {member}")
            with source.open(matches[0]) as binary, destination.open("wb") as out:
                shutil.copyfileobj(binary, out)
    else:
        with tarfile.open(archive, "r:gz") as source:
            matches = [item for item in source.getmembers() if item.name == member]
            if len(matches) != 1 or not matches[0].isfile():
                raise ValueError(f"{archive}: missing or ambiguous {member}")
            with source.extractfile(matches[0]) as binary, destination.open("wb") as out:
                shutil.copyfileobj(binary, out)
    if not destination.stat().st_size:
        raise ValueError(f"{archive}: empty binary")


def scan(root, version, report, syft=None, sbom_dir=None):
    if (syft is None) != (sbom_dir is None):
        raise ValueError("SBOM scanner and output directory must be supplied together")
    if sbom_dir is not None:
        sbom_dir.mkdir(parents=True, exist_ok=True)
    with report.open("w", encoding="utf-8") as evidence:
        for os_name, arch in PLATFORMS:
            windows = os_name == "windows"
            member = "mockagents.exe" if windows else "mockagents"
            suffix = "zip" if windows else "tar.gz"
            archive = root / f"mockagents_{version}_{os_name}_{arch}.{suffix}"
            evidence.write(f"\n=== {os_name}/{arch}: {archive.name} ===\n")
            evidence.flush()
            with tempfile.TemporaryDirectory() as tmp:
                binary = pathlib.Path(tmp) / member
                extract_binary(archive, member, binary)
                subprocess.run(
                    ["govulncheck", "-mode=binary", str(binary)],
                    stdout=evidence, stderr=subprocess.STDOUT, check=True,
                )
                if syft is not None:
                    sbom = sbom_dir / f"binary-{os_name}-{arch}.cdx.json"
                    subprocess.run([str(syft), f"file:{binary}", "-o", f"cyclonedx-json={sbom}"],
                                   check=True)
                    value = json.loads(sbom.read_text(encoding="utf-8"))
                    if value.get("bomFormat") != "CycloneDX" or not value.get("components"):
                        raise ValueError(f"incomplete binary SBOM: {sbom}")
        evidence.write("\nAll five candidate binaries passed govulncheck.\n")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("archives", type=pathlib.Path)
    parser.add_argument("version")
    parser.add_argument("report", type=pathlib.Path)
    parser.add_argument("--syft", type=pathlib.Path)
    parser.add_argument("--sbom-dir", type=pathlib.Path)
    args = parser.parse_args()
    scan(args.archives, args.version, args.report, args.syft, args.sbom_dir)
