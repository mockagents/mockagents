#!/usr/bin/env bash
# Print the Homebrew formula for a release.
#
# Usage: render-homebrew-formula.sh <version> <checksums.txt> [download-base-url]
#
# A formula rather than a cask: Homebrew quarantines cask downloads and the
# binaries are not signed or notarized, so Gatekeeper would block them. A
# formula also installs on Linux.
set -euo pipefail
version="${1:?version is required}"
checksums="${2:?checksums.txt is required}"
base="${3:-https://github.com/mockagents/mockagents/releases/download/v${version}}"

sha() {
  local file="mockagents_${version}_$1.tar.gz" value
  value=$(awk -v file="$file" '$2 == file {print $1}' "$checksums")
  [[ "$value" =~ ^[0-9a-f]{64}$ ]] || {
    echo "render-homebrew-formula: no single sha256 for $file" >&2
    return 1
  }
  printf '%s' "$value"
}

# Assigned separately so that a missing checksum stops the script.
darwin_arm64=$(sha darwin_arm64)
darwin_amd64=$(sha darwin_amd64)
linux_arm64=$(sha linux_arm64)
linux_amd64=$(sha linux_amd64)

cat <<EOF
class Mockagents < Formula
  desc "Mock server for OpenAI, Anthropic, Gemini, MCP and A2A APIs"
  homepage "https://github.com/mockagents/mockagents"
  version "${version}"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "${base}/mockagents_${version}_darwin_arm64.tar.gz"
      sha256 "${darwin_arm64}"
    end
    on_intel do
      url "${base}/mockagents_${version}_darwin_amd64.tar.gz"
      sha256 "${darwin_amd64}"
    end
  end

  on_linux do
    on_arm do
      url "${base}/mockagents_${version}_linux_arm64.tar.gz"
      sha256 "${linux_arm64}"
    end
    on_intel do
      url "${base}/mockagents_${version}_linux_amd64.tar.gz"
      sha256 "${linux_amd64}"
    end
  end

  def install
    bin.install "mockagents"
    doc.install "THIRD_PARTY_NOTICES.md" if File.exist?("THIRD_PARTY_NOTICES.md")
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/mockagents --version")
  end
end
EOF
