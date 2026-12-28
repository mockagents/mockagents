"""Fail-closed evidence validation for published-format candidate binaries."""
import argparse
import hashlib
import json
import math
from pathlib import Path
import re

HERE = Path(__file__).resolve().parent
CASES = ("mcp", "a2a", "rag", "providers", "replay", "chaos", "contracts", "tenants")
VERSION = r"(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?"


def digest(path):
    h = hashlib.sha256()
    with Path(path).open("rb") as f:
        for block in iter(lambda: f.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


def fixture_digest():
    paths = sorted([*HERE.glob("*.py"), *HERE.glob("fixtures/**/*"),
                    HERE.parents[2] / "examples/weather-mcp.yaml"])
    manifest = [(p.relative_to(HERE.parents[2]).as_posix(), digest(p))
                for p in paths if p.is_file()]
    return hashlib.sha256(json.dumps(manifest, separators=(",", ":")).encode()).hexdigest()



def is_source_version(version):
    """Go builds may report dev or a VCS-derived pseudo-version, never a tag."""
    return version == "dev" or bool(re.fullmatch(
        r"(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)-"
        r"(?:[0-9A-Za-z.-]+\.0\.|0\.)?[0-9]{14}-[0-9a-f]{12}(?:\+dirty)?",
        version,
    ))

def is_checkout_build(version):
    """A Go build of this checkout: a source version or, on the release tag, that release."""
    package = HERE.parents[2] / "sdk/npx/package.json"
    release = json.loads(package.read_text(encoding="utf-8"))["version"]
    return is_source_version(version) or version in (release, release + "+dirty")


def validate_identity(version, sha256, source_sha):
    if not re.fullmatch(VERSION, version or "") or (
        "-" in version and any(x.isdigit() and len(x) > 1 and x.startswith("0")
                               for x in version.split("-", 1)[1].split("."))
    ):
        raise ValueError("invalid expected candidate version")
    if not re.fullmatch(r"[0-9a-f]{64}", sha256 or ""):
        raise ValueError("expected binary SHA-256 is required")
    if not re.fullmatch(r"[0-9a-f]{40}", source_sha or ""):
        raise ValueError("expected source commit SHA is required")


def validate_report(report, version, sha256, source_sha):
    validate_identity(version, sha256, source_sha)
    expected = {"schema_version": 2, "track": "candidate",
                "version": f"mockagents version {version}", "binary_sha256": sha256,
                "source_sha": source_sha, "fixture_sha256": fixture_digest()}
    if any(report.get(k) != v for k, v in expected.items()):
        raise ValueError("candidate evidence identity differs")
    rows = report.get("results")
    if not isinstance(rows, list) or len(rows) != len(CASES):
        raise ValueError("expected all eight candidate cases")
    seen = set()
    for row in rows:
        if (not isinstance(row, dict) or set(row) != {"case", "result", "seconds"}
                or row["case"] not in CASES or row["case"] in seen or row["result"] != "PASS"
                or type(row["seconds"]) not in (float, int)
                or not math.isfinite(row["seconds"]) or row["seconds"] < 0):
            raise ValueError("invalid, duplicate, non-passing or limited case")
        seen.add(row["case"])


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("report", type=Path)
    p.add_argument("--version", required=True)
    p.add_argument("--sha256", required=True)
    p.add_argument("--source-sha", required=True)
    a = p.parse_args()
    try:
        validate_report(json.loads(a.report.read_text(encoding="utf-8")),
                        a.version, a.sha256, a.source_sha)
    except (OSError, ValueError, TypeError, AttributeError) as e:
        p.error(str(e))
    print("Verified eight passing candidate cases and exact evidence identity")


if __name__ == "__main__":
    main()
