#!/usr/bin/env bash
set -euo pipefail
candidate=$1
out="$candidate/clearance"
mkdir -p "$out"
shopt -s nullglob
wheels=("$candidate/python"/mockagents-*.whl)
[[ ${#wheels[@]} -eq 1 ]] || { echo "expected exactly one SDK wheel" >&2; exit 1; }
tools=$(mktemp -d)
trap 'rm -rf "$tools"' EXIT
python -m venv "$tools/venv"
"$tools/venv/bin/python" -m pip install --disable-pip-version-check 'pip-audit==2.10.1'
"$tools/venv/bin/python" -m pip install --dry-run --ignore-installed --only-binary=:all: \
  --report "$out/python-resolution.json" "${wheels[0]}"
"$tools/venv/bin/python" scripts/python-audit-requirements.py "$out/python-resolution.json" "$out/python-requirements.txt" \
  --wheel "${wheels[0]}" --minimums "$out/python-minimums.txt"
# pip-audit does not supply a reliable severity gate across all advisory
# sources: fail on any vulnerability or skipped/failed dependency lookup.
"$tools/venv/bin/python" -m pip_audit --version > "$out/pip-audit-version.txt"
"$tools/venv/bin/python" -m pip_audit --strict --no-deps --disable-pip \
  -r "$out/python-requirements.txt" --format=json --output="$out/python-audit.json"
"$tools/venv/bin/python" -m pip_audit --strict --no-deps --disable-pip \
  -r "$out/python-minimums.txt" --format=json --output="$out/python-minimums-audit.json"
"$tools/venv/bin/python" -m pip_audit --strict --no-deps --disable-pip \
  -r "$out/python-requirements.txt" --format=cyclonedx-json --output="$out/python.cdx.json"
