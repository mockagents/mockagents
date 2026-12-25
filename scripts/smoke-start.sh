#!/usr/bin/env bash
# Prove that an advertised `start` command really serves, as a new user runs it:
# from an empty directory with nothing set up.
#
# Usage: smoke-start.sh <command...>
#
# The command must serve on 127.0.0.1:8080. All output goes to stderr so callers
# can read a version from stdout. Works with macOS's bash 3.2 and no `timeout`.
set -euo pipefail
[ "$#" -gt 0 ] || { echo "usage: smoke-start.sh <command...>" >&2; exit 2; }
exec 1>&2

url="http://127.0.0.1:${SMOKE_PORT:-8080}"
wait_seconds="${SMOKE_WAIT_SECONDS:-120}"

# A server that is already there would make this check pass for the wrong reason.
if curl -s -o /dev/null --max-time 2 "$url/"; then
  echo "smoke-start: something is already listening at $url"
  exit 1
fi

work=$(mktemp -d)
pid=
cleanup() {
  if [ -n "$pid" ]; then
    # The whole process group: npx and pipx run the server as a child.
    kill -TERM -- "-$pid" 2>/dev/null || true
    for _ in 1 2 3 4 5 6 7 8 9 10; do
      kill -0 -- "-$pid" 2>/dev/null || break
      sleep 1
    done
    kill -KILL -- "-$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  rm -rf "$work"
}
trap cleanup EXIT

set -m # give the background job its own process group
(cd "$work" && exec "$@") &
pid=$!
set +m

deadline=$((SECONDS + wait_seconds))
until curl -fsS -o /dev/null --max-time 2 "$url/api/v1/health" 2>/dev/null; do
  if ! kill -0 "$pid" 2>/dev/null; then
    echo "smoke-start: command exited before serving: $*"
    exit 1
  fi
  if [ "$SECONDS" -ge "$deadline" ]; then
    echo "smoke-start: not healthy after ${wait_seconds}s: $*"
    exit 1
  fi
  sleep 1
done

reply=$(curl -fsS --max-time 10 "$url/v1/chat/completions" -H 'content-type: application/json' \
  -d '{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}]}')
case "$reply" in
  *'"choices"'*) echo "smoke-start: ok: $*" ;;
  *) echo "smoke-start: unexpected reply: $reply"; exit 1 ;;
esac
