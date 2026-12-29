# Third-party vulnerability clearance

This document describes an incremental release gate, not a security certification.

## Phase 1: existing gates and expanded candidate checks

- GitHub dependency review blocks newly introduced high/critical advisories.
- Source govulncheck and GUI production npm audit remain unchanged.
- Candidate verification audits TypeScript, vitest and npx production dependency
  graphs. Candidate preparation repeats the audit and includes JSON reports in
  the checksummed internal candidate bundle.
- Candidate preparation scans the actual Linux amd64/arm64, macOS amd64/arm64,
  and Windows amd64 release binaries (not merely their source tree).
- Any missing or malformed artifact, failed scanner, or blocking finding stops
  candidate preparation before qualification or publication. The existing
  binary-govulncheck.txt release evidence now describes all five binaries.

The SDK audits cover the current lockfiles, not every possible dependency
resolution on a consumer machine or all build/development dependencies.

## Remaining clearance requirements

Before claiming complete clearance, scan both exact prepared Linux container
archives (OS and embedded binaries), produce per-artifact SBOMs, audit the
published Python SDK dependency bounds and representative resolved environments,
review development/build dependencies and optional SDK integrations, and review
current known-exploited advisories and existing security alerts. Inspect the
Docker builder toolchain independently of the go.mod toolchain; they can differ.

Record each finding with CVE/advisory, package/version, artifact digest, severity,
applicability evidence, disposition, fix PR or approved exception, reviewer and
expiration date. Do not mark an unpatched or unscanned artifact clean.
No permanent suppression, global exception, or release publication is authorized
by this document. Existing SECURITY.md commitments remain unchanged.

## Validation

`python -m unittest discover -s scripts -p test_scan_candidate_binaries.py -v`

Then run the read-only qualification workflow against the exact proposed release
commit and verify report contents, artifact identity and absence of publication.
