# Release verification

To install MockAgents, choose a version from [GitHub Releases](https://github.com/mockagents/mockagents/releases)
and follow the [installation guide](../site/docs/getting-started/installation.md#binary-download).
Compare the SHA-256 of the downloaded archive with its entry in the same release's
`checksums.txt` before extracting it. Run `mockagents --version` to confirm
which binary your shell uses.

The [changelog](../CHANGELOG.md) distinguishes released changes from work on
`main`. Check the [installation table](../README.md#install) for available
channels. A successful build alone does not establish registry availability.

## What the release checks cover

The [read-only qualification workflow](../.github/workflows/qualification.yml)
checks a candidate without publishing it. The [release workflow](../.github/workflows/release.yml)
repeats these checks for the tagged commit before publication.

1. [Verify the source](../.github/workflows/verify.yml) and check that the SDK
   and launcher versions agree with the proposed binary version.
2. [Prepare the artifacts](../.github/workflows/prepare-artifacts.yml) once.
   The candidate bundle records the source commit, toolchains and SHA-256 digests.
3. [Test the prepared artifacts](../.github/workflows/qualify-artifacts.yml).
   The workflow installs the Python and npm packages, starts both Linux images
   and runs all eight [integration projects](../site/docs/getting-started/feature-guides/index.md)
   three times on each supported platform. The binary targets are Linux and
   macOS on AMD64 and ARM64, plus Windows on AMD64.

The `candidate-guides-<platform>-<commit>` reports identify the version,
source commit, binary and fixture digests, and test durations. The companion
archive report ties each result to its download. These results apply only to
the tested build. A release candidate can differ from the latest stable release.

After publication, the [installation checks](https://github.com/mockagents/mockagents/actions/workflows/install-paths.yml)
test public distribution channels separately. For a problem with a specific
download, include the version, operating system, architecture and installation
method in a [bug report](https://github.com/mockagents/mockagents/issues/new/choose).

## K3s and local checks

See the [K3s deployment guide](../homelabsetup/DEPLOY_MOCKAGENTS.md#verify)
for image verification and multi-tenant checks on a running cluster.
The Helm checks in the verification workflow cover the default topology,
authenticated metrics and rejection of unsupported replica settings.

Run the record/replay and A2A tests from the repository root with
`go test ./internal/recording ./internal/a2a -count=1`.
