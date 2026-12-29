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

## Phase 2: container and Python clearance

- A prepared Python wheel is resolved without installing it. Audit its exact
  representative runtime resolution and the direct declared minimum versions.
  A known vulnerability or failed lookup blocks preparation (no severity bypass).
  Generate a CycloneDX SBOM for the resolved dependencies.
- Generate CycloneDX SBOMs from the three npm SDK lockfiles.
- Scan both exact prepared Docker archives using Syft and Grype downloaded at
  reviewed, checksum-pinned release versions. Grype updates and validates the
  vulnerability DB; high/critical findings and scanner failures block preparation.
- Preserve reports in the checksummed candidate bundle and upload diagnostic
  evidence from failed preparation runs. Diagnostic artifacts are not clearance.

The initial direct Requests minimum (2.28.0) returned four unique advisories
(duplicate scanner entries deduplicated): CVE-2023-32681, CVE-2024-35195,
CVE-2024-47081 and CVE-2026-25645. The verified 2.33.0 floor returned no
known vulnerabilities in the same audit; the upstream metadata still supports
Python >=3.10. This does not certify every consumer's transitive resolution.

## Remaining clearance requirements

Before claiming complete clearance, verify live scans of both candidate image
archives, produce SBOMs for remaining release artifacts, audit Python transitive
minimums and other supported Python/platform resolutions, review development/build
dependencies and optional SDK integrations, and review current known-exploited
advisories and existing security alerts. Inspect the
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
