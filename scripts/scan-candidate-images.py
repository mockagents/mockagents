#!/usr/bin/env python3
"""Inventory and scan both immutable Docker archives before publication."""
import argparse
import json
import os
import pathlib
import subprocess

PLATFORMS = ("linux-amd64", "linux-arm64")


def require_list(path, key, *, nonempty=False):
    data = json.loads(path.read_text(encoding="utf-8"))
    value = data.get(key)
    if not isinstance(value, list) or (nonempty and not value):
        raise ValueError(f"{path}: missing or incomplete {key}")
    return data


def kev_ids(path):
    data = json.loads(path.read_text(encoding="utf-8"))
    entries = data.get("vulnerabilities")
    if not isinstance(entries, list) or not entries or data.get("count") != len(entries) or not data.get("catalogVersion"):
        raise ValueError("missing or invalid KEV catalog")
    ids = {entry["cveID"] for entry in entries}
    if any(not isinstance(cve, str) or not cve.startswith("CVE-") for cve in ids):
        raise ValueError("invalid KEV catalog CVE identity")
    return ids


def known_exploited(report, kev):
    found = set()
    for match in report["matches"]:
        for vuln in [match["vulnerability"], *match.get("relatedVulnerabilities", [])]:
            if vuln["id"] in kev:
                found.add(vuln["id"])
    return sorted(found)


def scan(images, output, tools, catalog=None):
    output.mkdir(parents=True, exist_ok=True)
    kev = kev_ids(catalog) if catalog is not None else None
    syft = str(tools.resolve() / "syft")
    grype = str(tools.resolve() / "grype")
    env = dict(os.environ, GRYPE_DB_AUTO_UPDATE="true", GRYPE_DB_VALIDATE_AGE="true",
               GRYPE_DB_MAX_ALLOWED_BUILT_AGE="120h")
    with (output / "container-scanner-versions.txt").open("w", encoding="utf-8") as log:
        for executable in (syft, grype):
            subprocess.run([executable, "version"], stdout=log, stderr=subprocess.STDOUT, check=True)
    subprocess.run([grype, "db", "update"], env=env, check=True)
    with (output / "grype-db-status.json").open("w", encoding="utf-8") as log:
        subprocess.run([grype, "db", "status", "-o", "json"], env=env, stdout=log, check=True)

    for platform in PLATFORMS:
        image = images / f"{platform}.tar"
        if not image.is_file() or not image.stat().st_size:
            raise ValueError(f"missing or empty candidate image: {image}")
        native = output / f"{platform}.syft.json"
        cyclonedx = output / f"{platform}.cdx.json"
        report = output / f"{platform}.grype.json"
        subprocess.run(
            [syft, f"docker-archive:{image}", "-o", f"syft-json={native}",
             "-o", f"cyclonedx-json={cyclonedx}"], check=True,
        )
        require_list(native, "artifacts", nonempty=True)
        cdx = require_list(cyclonedx, "components", nonempty=True)
        if cdx.get("bomFormat") != "CycloneDX":
            raise ValueError(f"{cyclonedx}: unexpected SBOM format")
        with report.open("w", encoding="utf-8") as log:
            subprocess.run([grype, f"sbom:{native}", "--fail-on", "high", "-o", "json"],
                           env=env, stdout=log, check=True)
        data = require_list(report, "matches")
        if kev is not None:
            exploited = known_exploited(data, kev)
            (output / f"{platform}.kev.json").write_text(json.dumps({"matches": exploited}, indent=2) + "\n")
            if exploited:
                raise ValueError(f"applicable known-exploited vulnerabilities in {platform}: {exploited}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("images", type=pathlib.Path)
    parser.add_argument("output", type=pathlib.Path)
    parser.add_argument("tools", type=pathlib.Path)
    parser.add_argument("--kev", type=pathlib.Path, required=True)
    args = parser.parse_args()
    scan(args.images, args.output, args.tools, args.kev)
