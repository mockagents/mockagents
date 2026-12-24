#!/usr/bin/env bash
# Tests for the scripts behind the Homebrew, npm and install-check channels.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fail() { echo "install-channels: $*" >&2; exit 1; }

# --- Homebrew formula ---------------------------------------------------
i=0
for target in darwin_arm64 darwin_amd64 linux_arm64 linux_amd64; do
  i=$((i + 1))
  printf '%064d  mockagents_1.2.3_%s.tar.gz\n' "$i" "$target"
done > "$tmp/checksums.txt"
bash scripts/render-homebrew-formula.sh 1.2.3 "$tmp/checksums.txt" > "$tmp/mockagents.rb"
grep -q '^class Mockagents < Formula$' "$tmp/mockagents.rb" || fail 'not a formula'
i=0
for target in darwin_arm64 darwin_amd64 linux_arm64 linux_amd64; do
  i=$((i + 1))
  # Each URL must be followed by the checksum of that same archive.
  grep -A1 "download/v1.2.3/mockagents_1.2.3_$target.tar.gz\"" "$tmp/mockagents.rb" \
    | grep -q "sha256 \"$(printf '%064d' "$i")\"" || fail "wrong checksum for $target"
done
grep -v linux_arm64 "$tmp/checksums.txt" > "$tmp/partial.txt"
if bash scripts/render-homebrew-formula.sh 1.2.3 "$tmp/partial.txt" >/dev/null 2>&1; then
  fail 'rendered a formula without every checksum'
fi

# --- npm authentication -------------------------------------------------
mkdir "$tmp/bin"
printf '#!/usr/bin/env bash\ncase "${*: -1}" in */mockagents) printf "%%s" "$LAUNCHER";; *) printf 200;; esac\n' > "$tmp/bin/curl"
chmod +x "$tmp/bin/curl"
npm_auth() { PATH="$tmp/bin:$PATH" LAUNCHER="$1" NPM_TOKEN="$2" bash scripts/check-npm-auth.sh >/dev/null 2>&1; }
npm_auth 200 '' || fail 'token demanded although every package exists'
npm_auth 404 tok || fail 'first publish with a token rejected'
if npm_auth 404 ''; then fail 'first publish allowed without a token'; fi
if npm_auth 503 tok; then fail 'registry error treated as an answer'; fi

# --- smoke-start --------------------------------------------------------
cat > "$tmp/server.py" <<'PY'
import http.server, sys
class H(http.server.BaseHTTPRequestHandler):
    def reply(self, body):
        self.send_response(200); self.end_headers(); self.wfile.write(body)
    def do_GET(self): self.reply(b"ok")
    def do_POST(self): self.reply(sys.argv[2].encode())
    def log_message(self, *a): pass
http.server.HTTPServer.allow_reuse_address = True
http.server.HTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()
PY
py=$(command -v python3 || command -v python)
SMOKE_PORT=$("$py" -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')
export SMOKE_PORT SMOKE_WAIT_SECONDS=15
out=$(bash scripts/smoke-start.sh "$py" "$tmp/server.py" "$SMOKE_PORT" '{"choices":[]}' 2>/dev/null) || fail 'healthy server rejected'
[ -z "$out" ] || fail 'smoke-start wrote to stdout'
# A wrapper that runs the server as a child, as npx does, must leave nothing behind.
bash scripts/smoke-start.sh bash -c '"$@"; true' _ "$py" "$tmp/server.py" "$SMOKE_PORT" '{"choices":[]}' 2>/dev/null || fail 'wrapped server rejected'
if curl -s -o /dev/null --max-time 2 "http://127.0.0.1:$SMOKE_PORT/"; then fail 'server left running'; fi
if bash scripts/smoke-start.sh "$py" "$tmp/server.py" "$SMOKE_PORT" '{}' 2>/dev/null; then fail 'bad reply accepted'; fi
if bash scripts/smoke-start.sh false 2>/dev/null; then fail 'command that exits accepted'; fi
"$py" "$tmp/server.py" "$SMOKE_PORT" '{"choices":[]}' & other=$!
sleep 1
if bash scripts/smoke-start.sh sleep 5 2>/dev/null; then fail 'accepted a server it did not start'; fi
kill "$other"
echo 'install channel scripts verified'
