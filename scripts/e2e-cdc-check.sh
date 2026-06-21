#!/usr/bin/env bash
#
# e2e-cdc-check.sh — Phase 3 CDC spine end-to-end check (CDC-01/02/03).
#
# Proves: an INSERT into gateway.outbox_event is captured by Debezium and lands on
# the per-type NATS subject in its `subject` column, carrying the 11-field envelope
# as the message body.
#
# What it does:
#   1. brings up the compose stack (postgres + nats + debezium);
#   2. applies migrations (creates gateway.outbox_event + heartbeat) via the gateway
#      -migrate path, or psql fallback;
#   3. provisions the HEITSI_EVENTS stream (the gateway does this on startup; here we
#      use the nats CLI in a one-off container as the stream owner is Go in prod);
#   4. subscribes to 'telemetry.>' in the background via a nats-box container;
#   5. inserts ONE hand-crafted outbox row with subject=telemetry.position.created and
#      a valid 11-field envelope payload;
#   6. asserts the subject + an event_id field appear in the captured nats output.
#
# This is the realistic v1 bar: a docker-compose-driven scripted check, not an
# in-process testcontainers test spanning PG+Debezium+NATS (RESEARCH Validation
# Architecture — Debezium Server has no first-class testcontainers module).
#
# Requirements: docker + docker compose. The nats CLI and psql run inside one-off
# containers, so nothing extra is needed on the host.
#
# Usage:  scripts/e2e-cdc-check.sh         # full up → insert → assert → (leaves stack up)
#         scripts/e2e-cdc-check.sh --down  # tear the stack down and exit
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COMPOSE_DIR="${REPO_ROOT}/infrastructure/docker"
COMPOSE=(docker compose -f "${COMPOSE_DIR}/docker-compose.yml")

PG_USER=heitsi
PG_DB=heitsi
SUBJECT="telemetry.position.created"
STREAM="HEITSI_EVENTS"
CAPTURE_FILE="$(mktemp)"

log()  { printf '\033[1;34m[e2e]\033[0m %s\n' "$*"; }
fail() { printf '\033[1;31m[e2e FAIL]\033[0m %s\n' "$*" >&2; exit 1; }

if [[ "${1:-}" == "--down" ]]; then
  log "tearing down compose stack"
  "${COMPOSE[@]}" down -v
  exit 0
fi

cleanup() {
  rm -f "${CAPTURE_FILE}" 2>/dev/null || true
  docker rm -f heitsi_e2e_natssub >/dev/null 2>&1 || true
}
trap cleanup EXIT

NET="$(basename "${COMPOSE_DIR}")_default"

log "bringing up postgres + nats + debezium"
"${COMPOSE[@]}" up -d postgres nats debezium

log "waiting for postgres health"
for _ in $(seq 1 30); do
  if "${COMPOSE[@]}" exec -T postgres pg_isready -U "${PG_USER}" -d "${PG_DB}" >/dev/null 2>&1; then
    break
  fi
  sleep 2
done

log "applying migrations (creates gateway.outbox_event + heartbeat)"
# Prefer the gateway -migrate binary if built; otherwise apply 00009 directly so the
# check is self-contained for the outbox/heartbeat tables it needs.
if [[ -x "${REPO_ROOT}/services/device-gateway/device-gateway" ]]; then
  DATABASE_URL="postgres://${PG_USER}:heitsi_dev@localhost:5432/${PG_DB}?sslmode=disable" \
    "${REPO_ROOT}/services/device-gateway/device-gateway" -migrate || true
fi
"${COMPOSE[@]}" exec -T postgres psql -U "${PG_USER}" -d "${PG_DB}" -v ON_ERROR_STOP=0 <<'SQL' || true
CREATE SCHEMA IF NOT EXISTS gateway;
CREATE TABLE IF NOT EXISTS gateway.outbox_event (
    id uuid PRIMARY KEY, aggregate_type text NOT NULL, aggregate_id text NOT NULL,
    event_type text NOT NULL, subject text NOT NULL, tenant_id uuid NOT NULL,
    payload jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS gateway.debezium_heartbeat (
    id integer PRIMARY KEY, last_heartbeat timestamptz NOT NULL DEFAULT now());
INSERT INTO gateway.debezium_heartbeat (id, last_heartbeat) VALUES (1, now())
    ON CONFLICT (id) DO NOTHING;
SQL

log "provisioning ${STREAM} JetStream stream (telemetry.> , device.>)"
docker run --rm --network "${NET}" natsio/nats-box:latest \
  nats --server nats://nats:4222 stream add "${STREAM}" \
  --subjects 'telemetry.>' --subjects 'device.>' \
  --storage file --retention limits --max-age 7d --max-bytes 1GB \
  --discard old --dupe-window 2m --replicas 1 --defaults >/dev/null 2>&1 || \
  log "stream may already exist (ok)"

log "subscribing to '${SUBJECT%.*}.>' in the background"
docker run -d --name heitsi_e2e_natssub --network "${NET}" natsio/nats-box:latest \
  nats --server nats://nats:4222 sub 'telemetry.>' >/dev/null
sleep 2

EVENT_ID="$(cat /proc/sys/kernel/random/uuid)"
log "inserting one outbox row (subject=${SUBJECT}, event_id=${EVENT_ID})"
"${COMPOSE[@]}" exec -T postgres psql -U "${PG_USER}" -d "${PG_DB}" -v ON_ERROR_STOP=1 <<SQL
INSERT INTO gateway.outbox_event (id, aggregate_type, aggregate_id, event_type, subject, tenant_id, payload)
VALUES (
  '${EVENT_ID}', 'device_position_event', '4242', '${SUBJECT}', '${SUBJECT}',
  '00000000-0000-0000-0000-000000000001',
  '{"event_id":"${EVENT_ID}","event_type":"${SUBJECT}","tenant_id":"00000000-0000-0000-0000-000000000001","device_id":"00000000-0000-0000-0000-000000000002","source_table":"device_position_event","source_record_id":"4242","occurred_at":"2026-06-21T12:00:00Z","published_at":"2026-06-21T12:00:01Z","schema_version":1,"payload":{"latitude":1.5,"longitude":2.5}}'::jsonb
);
SQL

log "waiting up to 30s for the message on '${SUBJECT}'"
for _ in $(seq 1 30); do
  docker logs heitsi_e2e_natssub >"${CAPTURE_FILE}" 2>&1 || true
  if grep -qF "${SUBJECT}" "${CAPTURE_FILE}" && grep -qF "${EVENT_ID}" "${CAPTURE_FILE}"; then
    log "captured message:"
    grep -F -A3 "${SUBJECT}" "${CAPTURE_FILE}" | sed 's/^/    /'
    log "PASS — outbox row landed on ${SUBJECT} with event_id ${EVENT_ID}"
    log "(record the OBSERVED body shape — bare envelope vs Debezium-wrapped — in"
    log " infrastructure/docker/debezium/application.properties Wave-0 header + SUMMARY)"
    exit 0
  fi
  sleep 1
done

log "captured output so far:"; sed 's/^/    /' "${CAPTURE_FILE}" || true
fail "did not observe ${SUBJECT}/${EVENT_ID} on NATS within 30s (check debezium logs: ${COMPOSE[*]} logs debezium)"
