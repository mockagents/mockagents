#!/usr/bin/env python3
"""Freeze third-party runtime dependencies from the prepared Python wheel resolution."""
import argparse
import email
import zipfile
import json
import pathlib
import re

NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9_.-]*")
VERSION = re.compile(r"[A-Za-z0-9][A-Za-z0-9.+!_-]*")


def requirements(report):
    entries = report.get("install")
    if not isinstance(entries, list):
        raise ValueError("missing install resolution")
    roots = []
    packages = {}
    for entry in entries:
        meta = entry["metadata"]
        name, version = meta["name"], meta["version"]
        if not NAME.fullmatch(name) or not VERSION.fullmatch(version):
            raise ValueError("invalid package identity")
        key = re.sub(r"[-_.]+", "-", name).lower()
        if entry.get("requested"):
            if key != "mockagents" or not entry.get("is_direct"):
                raise ValueError("unexpected root package")
            roots.append(key)
            continue
        if key == "mockagents" or key in packages or entry.get("is_direct"):
            raise ValueError("ambiguous or unsupported third-party resolution")
        packages[key] = version
    if roots != ["mockagents"] or not {"requests", "pyyaml"}.issubset(packages):
        raise ValueError("incomplete SDK runtime dependency resolution")
    return "".join(f"{name}=={version}\n" for name, version in sorted(packages.items()))


def minimums(wheel, extra=""):
    from packaging.requirements import Requirement
    from packaging.version import Version

    with zipfile.ZipFile(wheel) as source:
        metadata = [name for name in source.namelist() if name.endswith(".dist-info/METADATA")]
        if len(metadata) != 1:
            raise ValueError("wheel metadata missing or ambiguous")
        message = email.message_from_bytes(source.read(metadata[0]))
    if message["Name"].lower() != "mockagents":
        raise ValueError("unexpected wheel identity")
    if extra and extra not in message.get_all("Provides-Extra", []):
        raise ValueError(f"wheel does not provide requested extra: {extra}")
    packages = {}
    extra_dependencies = 0
    for value in message.get_all("Requires-Dist", []):
        requirement = Requirement(value)
        if requirement.marker and not requirement.marker.evaluate({"extra": extra}):
            continue
        if extra and requirement.marker and not requirement.marker.evaluate({"extra": ""}):
            extra_dependencies += 1
        floors = [s.version for s in requirement.specifier if s.operator in (">=", "==")]
        if not floors or requirement.url or requirement.extras or any("*" in floor for floor in floors):
            raise ValueError(f"unsupported direct minimum: {requirement}")
        minimum = str(max(map(Version, floors)))
        if not requirement.specifier.contains(minimum, prereleases=True):
            raise ValueError(f"unusable direct minimum: {requirement}")
        key = re.sub(r"[-_.]+", "-", requirement.name).lower()
        if key in packages:
            raise ValueError(f"ambiguous minimum: {key}")
        packages[key] = minimum
    if not {"requests", "pyyaml"}.issubset(packages):
        raise ValueError("missing SDK runtime dependency minimum")
    if extra and not extra_dependencies:
        raise ValueError(f"no active dependencies for requested extra: {extra}")
    return "".join(f"{name}=={version}\n" for name, version in sorted(packages.items()))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("report", type=pathlib.Path)
    parser.add_argument("requirements", type=pathlib.Path)
    parser.add_argument("--wheel", type=pathlib.Path, required=True)
    parser.add_argument("--minimums", type=pathlib.Path, required=True)
    parser.add_argument("--extra", choices=["", "dev", "langchain", "crewai"], default="")
    args = parser.parse_args()
    args.requirements.write_text(requirements(json.loads(args.report.read_text())), encoding="utf-8")
    args.minimums.write_text(minimums(args.wheel, args.extra), encoding="utf-8")
