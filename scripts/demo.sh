#!/usr/bin/env bash
set -euo pipefail

BASE_URL="${BASE_URL:-http://localhost:8080}"
RUN_TAG="$(date +%s)-$$"
DEMO_DATE="$(python3 -c 'import datetime, time; d = datetime.date(2027, 7, 1) + datetime.timedelta(days=int(time.time()) % 365); print(d.isoformat())')"

LONDON_WORKSHOP="11111111-1111-1111-1111-111111111111"
MANCHESTER_WORKSHOP="11111111-1111-1111-1111-111111111112"
GOLF_VEHICLE="22222222-2222-2222-2222-222222222222"
TESLA_VEHICLE="22222222-2222-2222-2222-222222222223"
BMW_VEHICLE="22222222-2222-2222-2222-222222222224"
OIL_CHANGE="33333333-3333-3333-3333-333333333333"
EV_DIAG="33333333-3333-3333-3333-333333333334"

TMP_HEADERS="$(mktemp)"
TMP_BODY="$(mktemp)"
trap 'rm -f "$TMP_HEADERS" "$TMP_BODY"' EXIT

request() {
  local method="$1"
  local path="$2"
  local body="${3:-}"
  local extra_header="${4:-}"

  local args=(-sS -D "$TMP_HEADERS" -o "$TMP_BODY" -w "%{http_code}" -X "$method" "${BASE_URL}${path}")
  if [[ -n "$extra_header" ]]; then
    args+=(-H "$extra_header")
  fi
  if [[ -n "$body" ]]; then
    args+=(-H "Content-Type: application/json" -d "$body")
  fi

  HTTP_STATUS="$(curl "${args[@]}")"
}

assert_status() {
  local expected="$1"
  local label="$2"
  if [[ "$HTTP_STATUS" != "$expected" ]]; then
    echo "FAIL [$label]: expected HTTP $expected, got $HTTP_STATUS" >&2
    cat "$TMP_BODY" >&2
    exit 1
  fi
  echo "OK   [$label] -> HTTP $HTTP_STATUS"
}

echo "=== Car Service Scheduler Demo (BASE_URL=$BASE_URL, DEMO_DATE=$DEMO_DATE) ==="

# 1. Health check
request GET "/health"
assert_status "200" "GET /health"
cat "$TMP_BODY"

# 2. Book standard appointment with Idempotency-Key (201 Created)
IDEM_KEY="demo-oil-${RUN_TAG}"
OIL_PAYLOAD="$(cat <<JSON
{
  "workshop_id": "${LONDON_WORKSHOP}",
  "vehicle_id": "${GOLF_VEHICLE}",
  "service_type_id": "${OIL_CHANGE}",
  "start_time": "${DEMO_DATE}T10:00:00Z"
}
JSON
)"
request POST "/api/v1/appointments" "$OIL_PAYLOAD" "Idempotency-Key: ${IDEM_KEY}"
assert_status "201" "POST /api/v1/appointments (fresh booking)"

APPT_ID="$(python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); print(d["id"]); print("  bay:", d["service_bay"]["code"], "| tech:", d["technician"]["name"], "| customer_id:", d["customer"]["id"])' "$TMP_BODY" | head -n 1)"
python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); print("  -> id:", d["id"], "| bay:", d["service_bay"]["code"], "| tech:", d["technician"]["name"], "| derived_customer:", d["customer"]["id"])' "$TMP_BODY"

# 3. Replay identical Idempotency-Key (200 OK + X-Idempotency-Replayed: true)
request POST "/api/v1/appointments" "$OIL_PAYLOAD" "Idempotency-Key: ${IDEM_KEY}"
assert_status "200" "POST /api/v1/appointments (idempotent replay)"
if ! grep -qi "^X-Idempotency-Replayed: true" "$TMP_HEADERS"; then
  echo "FAIL: missing X-Idempotency-Replayed: true header" >&2
  exit 1
fi
REPLAY_ID="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["id"])' "$TMP_BODY")"
if [[ "$REPLAY_ID" != "$APPT_ID" ]]; then
  echo "FAIL: replayed ID ($REPLAY_ID) != original ID ($APPT_ID)" >&2
  exit 1
fi
echo "  -> replayed same appointment id: $REPLAY_ID"

# 4. Reuse Idempotency-Key with different payload (409 IDEMPOTENCY_KEY_MISMATCH)
MISMATCH_PAYLOAD="$(cat <<JSON
{
  "workshop_id": "${LONDON_WORKSHOP}",
  "vehicle_id": "${GOLF_VEHICLE}",
  "service_type_id": "${OIL_CHANGE}",
  "start_time": "${DEMO_DATE}T11:00:00Z"
}
JSON
)"
request POST "/api/v1/appointments" "$MISMATCH_PAYLOAD" "Idempotency-Key: ${IDEM_KEY}"
assert_status "409" "POST /api/v1/appointments (idempotency mismatch)"

# 5. Exhaust London's single active EV bay -> second EV booking returns 409 NO_AVAILABLE_BAY
EV_PAYLOAD_1="$(cat <<JSON
{
  "workshop_id": "${LONDON_WORKSHOP}",
  "vehicle_id": "${TESLA_VEHICLE}",
  "service_type_id": "${EV_DIAG}",
  "start_time": "${DEMO_DATE}T10:00:00Z"
}
JSON
)"
request POST "/api/v1/appointments" "$EV_PAYLOAD_1" "Idempotency-Key: demo-ev1-${RUN_TAG}"
assert_status "201" "POST /api/v1/appointments (London single active EV bay)"

EV_PAYLOAD_2="$(cat <<JSON
{
  "workshop_id": "${LONDON_WORKSHOP}",
  "vehicle_id": "${BMW_VEHICLE}",
  "service_type_id": "${EV_DIAG}",
  "start_time": "${DEMO_DATE}T10:00:00Z"
}
JSON
)"
request POST "/api/v1/appointments" "$EV_PAYLOAD_2" "Idempotency-Key: demo-ev2-${RUN_TAG}"
assert_status "409" "POST /api/v1/appointments (NO_AVAILABLE_BAY)"

# 6. Manchester EV bay has no EV_CERTIFIED technician -> 409 NO_QUALIFIED_TECHNICIAN
MCR_EV_PAYLOAD="$(cat <<JSON
{
  "workshop_id": "${MANCHESTER_WORKSHOP}",
  "vehicle_id": "${BMW_VEHICLE}",
  "service_type_id": "${EV_DIAG}",
  "start_time": "${DEMO_DATE}T10:00:00Z"
}
JSON
)"
request POST "/api/v1/appointments" "$MCR_EV_PAYLOAD" "Idempotency-Key: demo-mcr-ev-${RUN_TAG}"
assert_status "409" "POST /api/v1/appointments (NO_QUALIFIED_TECHNICIAN)"

# 7. Validation (unknown customer_id field -> 400) & outside hours (422)
BAD_PAYLOAD="$(cat <<JSON
{
  "workshop_id": "${LONDON_WORKSHOP}",
  "customer_id": "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa1",
  "vehicle_id": "${GOLF_VEHICLE}",
  "service_type_id": "${OIL_CHANGE}",
  "start_time": "${DEMO_DATE}T12:00:00Z"
}
JSON
)"
request POST "/api/v1/appointments" "$BAD_PAYLOAD"
assert_status "400" "POST /api/v1/appointments (rejects client customer_id)"

LATE_PAYLOAD="$(cat <<JSON
{
  "workshop_id": "${LONDON_WORKSHOP}",
  "vehicle_id": "${GOLF_VEHICLE}",
  "service_type_id": "${OIL_CHANGE}",
  "start_time": "${DEMO_DATE}T17:30:00Z"
}
JSON
)"
request POST "/api/v1/appointments" "$LATE_PAYLOAD"
assert_status "422" "POST /api/v1/appointments (OUTSIDE_BUSINESS_HOURS)"

# 8. Get by ID and List
request GET "/api/v1/appointments/${APPT_ID}"
assert_status "200" "GET /api/v1/appointments/{id}"

request GET "/api/v1/appointments?workshop_id=${LONDON_WORKSHOP}&date=${DEMO_DATE}&limit=10&offset=0"
assert_status "200" "GET /api/v1/appointments (filtered list)"
python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); print("  -> list count:", len(d["data"]), "| total:", d["pagination"]["total"])' "$TMP_BODY"

# 9. Prometheus metrics
request GET "/metrics"
assert_status "200" "GET /metrics"
grep "appointments_booking_outcomes_total" "$TMP_BODY"

echo "=== Demo completed successfully ==="
