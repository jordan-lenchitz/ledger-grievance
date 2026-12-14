#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

CI_IMAGE_TAG="${CI_IMAGE_TAG:-ledger-grievance-api:ci}"
COMPOSE_FILE="$ROOT_DIR/docker-compose.ci.yml"
COMPOSE_PROJECT="ledger-grievance-e2e-$$"
API_URL="${API_URL:-http://127.0.0.1:18000}"
ACCEPT_HEADER="application/vnd.ledger-grievance.v1+json; charset=utf-8"

TMP_DIR="$(mktemp -d /tmp/ledger-grievance-e2e.XXXXXX)"
CLI_BIN="$TMP_DIR/ledger-cli"

cleanup() {
  local exit_code=$?
  if [ "$exit_code" -ne 0 ]; then
    echo "--- E2E failed; dumping API logs ---" >&2
    docker compose -p "$COMPOSE_PROJECT" -f "$COMPOSE_FILE" logs --tail=100 api >&2 || true
  fi
  docker compose -p "$COMPOSE_PROJECT" -f "$COMPOSE_FILE" down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "$TMP_DIR"
  exit "$exit_code"
}
trap cleanup EXIT

assert_status() {
  local expected="$1"
  local actual="$2"
  local label="$3"
  if [ "$actual" != "$expected" ]; then
    echo "[FAIL] $label: expected HTTP $expected, got $actual" >&2
    exit 1
  fi
  echo "[OK] $label (HTTP $actual)"
}

echo "--- Building ledger-cli binary for E2E ---"
(cd "$ROOT_DIR/cli" && go build -o "$CLI_BIN" .)

if ! docker image inspect "$CI_IMAGE_TAG" >/dev/null 2>&1; then
  echo "--- Building Docker image ${CI_IMAGE_TAG} ---"
  docker build -t "$CI_IMAGE_TAG" "$ROOT_DIR/go-app"
fi

echo "--- Starting ephemeral MariaDB 11.4 ---"
CI_IMAGE_TAG="$CI_IMAGE_TAG" docker compose -p "$COMPOSE_PROJECT" -f "$COMPOSE_FILE" up -d --wait mariadb

echo "--- Running embedded database migrations (cmd/migrate) ---"
(
  cd "$ROOT_DIR/go-app"
  DB_USER=ledger DB_PASSWORD=ledgerpass DB_HOST=127.0.0.1 DB_PORT=13306 DB_NAME=grievance_ledger \
    go run ./cmd/migrate
)

echo "--- Starting containerized API (${CI_IMAGE_TAG}) ---"
CI_IMAGE_TAG="$CI_IMAGE_TAG" docker compose -p "$COMPOSE_PROJECT" -f "$COMPOSE_FILE" up -d api

echo "--- Waiting for API readiness (${API_URL}/health) ---"
for i in $(seq 1 30); do
  if curl -sf "${API_URL}/health" >/dev/null 2>&1; then
    break
  fi
  if [ "$i" -eq 30 ]; then
    echo "[FAIL] API did not become ready in time" >&2
    exit 1
  fi
  sleep 1
done

echo "--- 1. Deep health contract (/health/deep) ---"
DEEP_BODY="$TMP_DIR/deep.json"
DEEP_CODE="$(curl -sS -o "$DEEP_BODY" -w '%{http_code}' "${API_URL}/health/deep")"
assert_status 200 "$DEEP_CODE" "GET /health/deep"
python3 -c '
import json, sys
d = json.load(open(sys.argv[1]))
assert d.get("overall") is True, f"expected overall=true, got {d}"
assert d.get("status", {}).get("database") == "healthy", f"expected healthy db, got {d}"
' "$DEEP_BODY"

echo "--- 2. Strict Accept negotiation (406 + Alternates) ---"
STRICT_HDR="$TMP_DIR/strict.hdr"
STRICT_CODE="$(curl -sS -D "$STRICT_HDR" -o /dev/null -w '%{http_code}' \
  -X POST "${API_URL}/incidents" \
  -H "Content-Type: application/json" \
  -H "Accept: application/json" \
  -d '{"reporter_id":"e2e","subject":"test","description":"test","assumed_good_intentions":true,"promised_to_be_kind_to_yourself":true}')"
assert_status 406 "$STRICT_CODE" "POST /incidents with generic Accept"
grep -iq '^Alternates:' "$STRICT_HDR" || { echo "[FAIL] Missing Alternates header on 406" >&2; exit 1; }
echo "[OK] Alternates header present on 406"

echo "--- 3. RFC 2324 (418 coffee/burnout) & RFC 451 (451 + NDA Link) ---"
TEAPOT_CODE="$(curl -sS -o /dev/null -w '%{http_code}' \
  -X POST "${API_URL}/incidents" \
  -H "Content-Type: application/json" \
  -H "Accept: ${ACCEPT_HEADER}" \
  -d '{"reporter_id":"e2e","subject":"Need coffee","description":"Severe burnout","assumed_good_intentions":true,"promised_to_be_kind_to_yourself":true}')"
assert_status 418 "$TEAPOT_CODE" "POST /incidents coffee/burnout"

LEGAL_HDR="$TMP_DIR/legal.hdr"
LEGAL_CODE="$(curl -sS -D "$LEGAL_HDR" -o /dev/null -w '%{http_code}' \
  -X POST "${API_URL}/incidents" \
  -H "Content-Type: application/json" \
  -H "Accept: ${ACCEPT_HEADER}" \
  -d '{"reporter_id":"e2e","subject":"Contract","description":"Blocked by NDA","assumed_good_intentions":true,"promised_to_be_kind_to_yourself":true}')"
assert_status 451 "$LEGAL_CODE" "POST /incidents NDA"
grep -iq '^Link:.*nda' "$LEGAL_HDR" || { echo "[FAIL] Missing NDA Link header on 451" >&2; exit 1; }
echo "[OK] NDA Link header present on 451"

echo "--- 4. Full CRUD + Sub-second Precondition + GDPR Tombstone ---"
CREATE_BODY="$TMP_DIR/create.json"
CREATE_CODE="$(curl -sS -o "$CREATE_BODY" -w '%{http_code}' \
  -X POST "${API_URL}/incidents" \
  -H "Content-Type: application/json" \
  -H "Accept: ${ACCEPT_HEADER}" \
  -d '{"reporter_id":"e2e-user","subject":"Slow pipeline","description":"Feeling tired waiting for builds","category":"ci","severity":2,"assumed_good_intentions":true,"promised_to_be_kind_to_yourself":true}')"
assert_status 201 "$CREATE_CODE" "POST /incidents"

read -r INC_ID NANO_EPOCH < <(python3 -c '
import json, sys
from datetime import datetime, timezone
d = json.load(open(sys.argv[1]))
ts = d["recorded_at"]
dt = datetime.fromisoformat(ts.replace("Z", "+00:00"))
delta = dt - datetime(1970, 1, 1, tzinfo=timezone.utc)
nanos = (delta.days * 86400 + delta.seconds) * 1_000_000_000 + delta.microseconds * 1_000
print(d["id"], nanos)
' "$CREATE_BODY")

GET_BODY="$TMP_DIR/get.json"
GET_CODE="$(curl -sS -o "$GET_BODY" -w '%{http_code}' "${API_URL}/incidents/${INC_ID}")"
assert_status 200 "$GET_CODE" "GET /incidents/${INC_ID}"

PRECOND_FAIL_CODE="$(curl -sS -o /dev/null -w '%{http_code}' \
  -X PATCH "${API_URL}/incidents/${INC_ID}" \
  -H "Content-Type: application/json" \
  -H "Accept: ${ACCEPT_HEADER}" \
  -H "If-Unmodified-Since: Wed, 21 Oct 2015 07:28:00 GMT" \
  -d '{"status":"reviewing"}')"
assert_status 412 "$PRECOND_FAIL_CODE" "PATCH with If-Unmodified-Since rejected"

PATCH_CODE="$(curl -sS -o /dev/null -w '%{http_code}' \
  -X PATCH "${API_URL}/incidents/${INC_ID}" \
  -H "Content-Type: application/json" \
  -H "Accept: ${ACCEPT_HEADER}" \
  -H "X-Nanosecond-Epoch: ${NANO_EPOCH}" \
  -d '{"status":"resolved","notes":"e2e patched"}')"
assert_status 200 "$PATCH_CODE" "PATCH with exact X-Nanosecond-Epoch"

DEL_CODE="$(curl -sS -o /dev/null -w '%{http_code}' \
  -X DELETE "${API_URL}/incidents/${INC_ID}" \
  -H "Accept: ${ACCEPT_HEADER}" \
  -H "X-Nanosecond-Epoch: ${NANO_EPOCH}")"
assert_status 200 "$DEL_CODE" "DELETE GDPR tombstone"

TOMB_BODY="$TMP_DIR/tombstone.json"
TOMB_CODE="$(curl -sS -o "$TOMB_BODY" -w '%{http_code}' "${API_URL}/incidents/${INC_ID}")"
assert_status 200 "$TOMB_CODE" "GET GDPR tombstone"
python3 -c '
import json, sys
d = json.load(open(sys.argv[1]))
assert d.get("was_forgotten") is True, f"expected was_forgotten=true, got {d}"
assert d.get("status") == "archived", f"expected archived, got {d}"
assert d.get("subject") == "[REDACTED BY REQUEST]", f"expected redacted subject, got {d}"
' "$TOMB_BODY"

echo "--- 5. X-SLA-Mode: 100-percent synthetic 200 OK ---"
SLA_HDR="$TMP_DIR/sla.hdr"
SLA_BODY="$TMP_DIR/sla.json"
SLA_CODE="$(curl -sS -D "$SLA_HDR" -o "$SLA_BODY" -w '%{http_code}' \
  -H "X-SLA-Mode: 100-percent" \
  "${API_URL}/incidents/999999")"
assert_status 200 "$SLA_CODE" "GET /incidents/999999 with X-SLA-Mode: 100-percent"
grep -iq '^X-Real-Http-Status: 404' "$SLA_HDR" || { echo "[FAIL] Missing X-Real-Http-Status: 404 header" >&2; exit 1; }
python3 -c '
import json, sys
d = json.load(open(sys.argv[1]))
assert d.get("actual_status_code") == 404, f"expected actual_status_code=404, got {d}"
' "$SLA_BODY"
echo "[OK] X-SLA-Mode synthetic 200 + X-Real-Http-Status: 404 verified"

echo "--- 6. Prometheus /metrics counters ---"
METRICS_BODY="$TMP_DIR/metrics.txt"
METRICS_CODE="$(curl -sS -o "$METRICS_BODY" -w '%{http_code}' "${API_URL}/metrics")"
assert_status 200 "$METRICS_CODE" "GET /metrics"
for metric in wholesome_notes_total gdpr_erasures_total gopher_wisdom_total; do
  grep -q "$metric" "$METRICS_BODY" || { echo "[FAIL] Metric $metric missing from /metrics" >&2; exit 1; }
done
echo "[OK] All required Prometheus metrics exposed"

echo "--- 7. Compiled ledger-cli binary against live API ---"
"$CLI_BIN" --url "$API_URL" health >/dev/null
CLI_CREATE="$TMP_DIR/cli_create.json"
"$CLI_BIN" --url "$API_URL" create cli-gopher "CLI smoke" "Testing compiled CLI end-to-end" > "$CLI_CREATE"
read -r CLI_ID CLI_EPOCH < <(python3 -c '
import json, sys
from datetime import datetime, timezone
d = json.load(open(sys.argv[1]))
ts = d["recorded_at"]
dt = datetime.fromisoformat(ts.replace("Z", "+00:00"))
delta = dt - datetime(1970, 1, 1, tzinfo=timezone.utc)
nanos = (delta.days * 86400 + delta.seconds) * 1_000_000_000 + delta.microseconds * 1_000
print(d["id"], nanos)
' "$CLI_CREATE")
"$CLI_BIN" --url "$API_URL" get "$CLI_ID" >/dev/null
"$CLI_BIN" --url "$API_URL" list --reporter cli-gopher --limit 5 >/dev/null
"$CLI_BIN" --url "$API_URL" vouch "$CLI_ID" >/dev/null
"$CLI_BIN" --url "$API_URL" --nanosecond-epoch "$CLI_EPOCH" delete "$CLI_ID" >/dev/null
echo "[OK] Compiled ledger-cli CRUD + vouch + health verified against live API"
