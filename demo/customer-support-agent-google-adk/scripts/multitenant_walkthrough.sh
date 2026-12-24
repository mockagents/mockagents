#!/usr/bin/env bash
# Multi-tenancy + quota + cost walkthrough (native Gemini surface).
#
# Prereqs:
#   * MockAgents started in multi-tenant mode (MOCKAGENTS_MULTI_TENANT=1).
#   * The bootstrap PLATFORM key from the server logs on first start:
#       docker compose logs mockagents | grep "Bootstrap admin key"
#     Pass it in:  BOOTSTRAP_KEY=<key> ./scripts/multitenant_walkthrough.sh
#   * jq on PATH.
#
# The Gemini calls send the tenant key as `x-goog-api-key`, exactly as the genai
# client does with `api_key=`, and quota/cost attribute to that tenant. The key
# is not read from a `?key=` query parameter.
set -euo pipefail

BASE="${BASE:-http://localhost:8080}"
: "${BOOTSTRAP_KEY:?Set BOOTSTRAP_KEY to the platform key printed in the server logs}"
PLAT=(-H "authorization: Bearer ${BOOTSTRAP_KEY}")
JSON=(-H "content-type: application/json")
MODEL="gemini-2.0-flash"

command -v jq >/dev/null || { echo "jq is required"; exit 1; }
say() { printf '\n\033[36m=== %s ===\033[0m\n' "$1"; }

say "1. Find the default tenant id (the bootstrap key's tenant)"
TENANT_ID=$(curl -fsS "${BASE}/api/v1/tenants" "${PLAT[@]}" | jq -r '.[] | select(.name=="default") | .id')
echo "default tenant id: ${TENANT_ID}"

say "2. Mint an editor app key on the default tenant"
TENANT_KEY=$(curl -fsS "${BASE}/api/v1/tenants/${TENANT_ID}/keys" "${PLAT[@]}" "${JSON[@]}" \
  -d '{"name":"adk-app","role":"editor"}' | jq -r '.plaintext // .Plaintext')
echo "app key: ${TENANT_KEY:0:12}..."
TEN=(-H "authorization: Bearer ${TENANT_KEY}")   # management API
GEM=(-H "x-goog-api-key: ${TENANT_KEY}")         # Gemini surface

say "3. Set a tiny quota (2 req/s, burst 3, \$0.00003/month — Gemini is cheap)"
curl -fsS -X PUT "${BASE}/api/v1/tenants/${TENANT_ID}/quota" "${PLAT[@]}" "${JSON[@]}" \
  -d '{"rate_per_sec":2,"rate_burst":3,"monthly_spend_usd":0.00003}' | jq .

say "4. Burst 10 generateContent requests — expect 429 (rate) and/or 402 (spend)"
for i in $(seq 1 10); do
  code=$(curl -s -o /dev/null -w '%{http_code}' "${BASE}/v1beta/models/${MODEL}:generateContent" \
    "${GEM[@]}" "${JSON[@]}" \
    -d '{"contents":[{"role":"user","parts":[{"text":"hello there how are you today"}]}]}')
  echo "  request ${i}: HTTP ${code}"
done
echo "  (200 = ok, 429 = rate limited, 402 = monthly spend cap exceeded)"

say "5. Tenant quota + usage"
curl -fsS "${BASE}/api/v1/quota" "${TEN[@]}" | jq .

say "6. Cost aggregate for the tenant"
curl -fsS "${BASE}/api/v1/costs" "${TEN[@]}" | jq '{total_requests, total_cost_usd, by_model}'

printf '\n\033[32mMulti-tenant walkthrough complete.\033[0m\n'
