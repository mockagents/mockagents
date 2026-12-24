#!/usr/bin/env bash
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/bin" "$tmp/work/candidate/images" "$tmp/work/scripts"
cp "$repo/scripts/publish-candidate-images.sh" "$tmp/work/scripts/"
hex_amd64=$(printf 'a%.0s' {1..64})
hex_arm64=$(printf 'b%.0s' {1..64})
# One archive in each layout Docker writes: OCI blobs, and the legacy <hex>.json.
printf '[{"Config":"blobs/sha256/%s"}]' "$hex_amd64" > "$tmp/manifest.json"
tar -C "$tmp" -cf "$tmp/work/candidate/images/linux-amd64.tar" manifest.json
printf '[{"Config":"%s.json"}]' "$hex_arm64" > "$tmp/manifest.json"
tar -C "$tmp" -cf "$tmp/work/candidate/images/linux-arm64.tar" manifest.json
export hex_amd64 hex_arm64
cd "$tmp/work"

cat > "$tmp/bin/docker" <<'FAKE'
#!/usr/bin/env bash
set -euo pipefail
echo "$*" >> "$FAKE_LOG"
case "$1 ${2:-}" in
  'image inspect')
    # Docker 29's containerd store reports the manifest digest here, so the
    # script must not use it as the config digest.
    echo sha256:manifest-digest ;;
  'manifest inspect')
    ref="${*: -1}"; hex=$hex_arm64; [[ "$ref" == *amd64 ]] && hex=$hex_amd64
    if grep -qxF "$ref" "$FAKE_STATE" 2>/dev/null; then
      printf '{"config":{"digest":"sha256:%s"}}\n' "$hex"
      exit
    fi
    case "${FAKE_MODE:-missing}" in
      missing) exit 1 ;;
      mismatch) printf '{"config":{"digest":"sha256:wrong"}}\n' ;;
      *) printf '{"config":{"digest":"sha256:%s"}}\n' "$hex" ;;
    esac ;;
  'buildx imagetools')
    if [[ "$*" == *'--format'* ]]; then
      case "$*" in *amd64*) echo '{"digest":"sha256:manifest-amd64"}';; *) echo '{"digest":"sha256:manifest-arm64"}';; esac
    elif [[ "$*" == *'--raw'* ]]; then
      if [[ "${FAKE_MODE:-missing}" == missing ]] && [[ "$*" == *':1.2.3 '* ]]; then
        if grep -qxF "index:${4}" "$FAKE_STATE" 2>/dev/null; then
          printf '{"manifests":[{"digest":"sha256:manifest-amd64"},{"digest":"sha256:manifest-arm64"}]}\n'
          exit
        fi
        exit 1
      fi
      [[ "${FAKE_MODE:-missing}" == identical ]] || exit 1
      printf '{"manifests":[{"digest":"sha256:manifest-amd64"},{"digest":"sha256:manifest-arm64"}]}\n'
    elif [[ "${3:-}" == create && "${4:-}" == --tag && "${5:-}" == *:1.2.3 ]]; then
      echo "index:${5}" >> "$FAKE_STATE"
    fi ;;
  push*)
    echo "${*: -1}" >> "$FAKE_STATE" ;;
esac
FAKE
chmod +x "$tmp/bin/docker"
cat > "$tmp/bin/jq" <<'FAKE_JQ'
#!/usr/bin/env bash
grep -oE '(sha256:|blobs/sha256/|[0-9a-f]{64}\.json)[^"}]*'
FAKE_JQ
chmod +x "$tmp/bin/jq"

run_publish() {
  PATH="$tmp/bin:$PATH" FAKE_LOG="$tmp/log" FAKE_STATE="$tmp/state" FAKE_MODE="$1" \
    VERSION=1.2.3 GITHUB_SHA=abc GITHUB_REPOSITORY=mockagents/mockagents \
    RELEASE_TAGS=$'mockagents/mockagents:1.2.3\nmockagents/mockagents:latest\nghcr.io/mockagents/mockagents:1.2.3\nghcr.io/mockagents/mockagents:latest' \
    bash scripts/publish-candidate-images.sh
}

: > "$tmp/log"
: > "$tmp/state"
run_publish missing >/dev/null
grep -q 'push mockagents/mockagents:1.2.3-amd64' "$tmp/log"
grep -q 'create --tag mockagents/mockagents:1.2.3 ' "$tmp/log"
grep -q 'create --tag mockagents/mockagents:latest ' "$tmp/log"

: > "$tmp/log"
: > "$tmp/state"
run_publish identical >/dev/null
! grep -q '^push ' "$tmp/log"
! grep -q 'create --tag mockagents/mockagents:1.2.3 ' "$tmp/log"
grep -q 'create --tag mockagents/mockagents:latest ' "$tmp/log"

: > "$tmp/log"
: > "$tmp/state"
if run_publish mismatch >/dev/null 2>&1; then
  echo 'mismatched immutable tag was replaced' >&2
  exit 1
fi
! grep -q '^push ' "$tmp/log"
echo 'candidate image immutability verified'
