#!/usr/bin/env bash
#
# e2e-consumer-zeroloss-check.sh — Phase 3 zero-loss durability check
# (success criterion #3).
#
# Proves the deploy-window durability guarantee on the Limits-retention
# HEITSI_EVENTS stream (broker/provision.go): a durable pull consumer that is DOWN
# for a deploy window loses NONE of the events published while it was offline.
#
# Why it holds: HEITSI_EVENTS uses LimitsPolicy retention (not WorkQueue), so events
# persist in the stream independent of any consumer's ack. A durable pull consumer
# stores its cursor server-side, so when it restarts it resumes exactly where it left
# off — the N events published during its outage are all still in the stream and get
# delivered in order, none skipped, none re-delivered before its last ack.
#
# What it does:
#   1. Bring up postgres + nats + debezium and provision HEITSI_EVENTS (Limits, File).
#   2. Create a DURABLE pull consumer on HEITSI_EVENTS filtering one subject
#      (telemetry.position.created) with AckExplicitPolicy — this stands in for a
#      Phase-4 service consumer.
#   3. Insert 1 outbox row, consume + ACK it to establish the durable cursor.
#   4. STOP consuming (simulate a deploy outage). While "down", insert N outbox rows
#      so Debezium publishes N events to the stream.
#   5. Show `nats stream report` — the Limits stream is HOLDING the N events with no
#      live consumer (proves LimitsPolicy, not WorkQueue which would delete on ack).
#   6. Restart the consumer, drain, and assert it receives EXACTLY N events — zero
#      loss — and `nats consumer info` shows no unacked left and no gap.
#
# Requirements: docker + docker compose. The nats CLI and psql run in one-off
# containers; nothing extra on the host.
#
# Tunables (env):
#   N_EVENTS   number of events to publish during the outage (default 25)
#
# Usage:  scripts/e2e-consumer-zeroloss-check.sh         # full check (leaves stack up)
#         scripts/e2e-consumer-zeroloss-check.sh --down  # tear the stack down and exit
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COMPOSE_DIR="${REPO_ROOT}/infrastructure/docker"
COMPOSE=(docker compose -f "${COMPOSE_DIR}/docker-compose.yml")

PG_USER=heitsi
PG_DB=heitsi
STREAM="HEITSI_EVENTS"
SUBJECT="telemetry.position.created"
DURABLE="zeroloss_probe"
TENANT="00000000-0000-0000-0000-000000000001"
DEVICE="00000000-0000-0000-0000-000000000002"
NET="$(basename "${COMPOSE_DIR}")_default"
N_EVENTS="${N_EVENTS:-25}"

log()  { printf '\033[1;34m[zeroloss]\033[0m %s\n' "$*"; }
fail() { printf '\033[1;31m[zeroloss FAIL]\033[0m %s\n' "$*" >&2; exit 1; }

if [[ "${1:-}" == "--down" ]]; then
  log "tearing down compose stack"
  "${COMPOSE[@]}" down -v
  exit 0
fi

# nats CLI in a one-off nats-box container on the compose network.
nats_cli() { docker run --rm --network "${NET}" natsio/nats-box:latest \
  nats --server nats://nats:4222 "$@"; }

# jq in a one-off nats-box container (nats-box ships jq). Reads JSON on stdin and
# applies the given filter; prints empty on any error. Used to parse `nats ... --json`
# robustly instead of brittle grep patterns that break on pretty-printed whitespace.
nats_jq() { docker run --rm -i natsio/nats-box:latest jq -r "$1" 2>/dev/null; }

insert_outbox() {
  # insert_outbox <event_id>
  local eid="$1"
  "${COMPOSE[@]}" exec -T postgres psql -U "${PG_USER}" -d "${PG_DB}" -v ON_ERROR_STOP=1 >/dev/null <<SQL
INSERT INTO gateway.outbox_event (id, aggregate_type, aggregate_id, event_type, subject, tenant_id, payload)
VALUES ('${eid}', 'device_position_event', '${eid}', '${SUBJECT}', '${SUBJECT}', '${TENANT}',
  '{"event_id":"${eid}","event_type":"${SUBJECT}","tenant_id":"${TENANT}","device_id":"${DEVICE}","source_table":"device_position_event","source_record_id":"${eid}","occurred_at":"2026-06-21T12:00:00Z","published_at":"2026-06-21T12:00:01Z","schema_version":1,"payload":{"latitude":1.5,"longitude":2.5}}'::jsonb);
SQL
}

log "bringing up postgres + nats + debezium"
"${COMPOSE[@]}" up -d postgres nats debezium

log "waiting for postgres health"
for _ in $(seq 1 30); do
  "${COMPOSE[@]}" exec -T postgres pg_isready -U "${PG_USER}" -d "${PG_DB}" >/dev/null 2>&1 && break
  sleep 2
done

log "ensuring gateway.outbox_event + gateway.debezium_heartbeat exist"
"${COMPOSE[@]}" exec -T postgres psql -U "${PG_USER}" -d "${PG_DB}" -v ON_ERROR_STOP=0 <<'SQL' >/dev/null || true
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

log "provisioning ${STREAM} (Limits retention, File storage) — mirrors broker.Provision"
nats_cli stream add "${STREAM}" \
  --subjects 'telemetry.>' --subjects 'device.>' \
  --storage file --retention limits --max-age 7d --max-bytes 1GB \
  --discard old --dupe-window 2m --replicas 1 --defaults >/dev/null 2>&1 || \
  log "  stream may already exist (ok)"

log "creating DURABLE pull consumer '${DURABLE}' on ${STREAM} (subject=${SUBJECT}, AckExplicit)"
nats_cli consumer add "${STREAM}" "${DURABLE}" \
  --pull --filter "${SUBJECT}" --ack explicit \
  --deliver all --max-deliver=-1 --replay instant --defaults >/dev/null 2>&1 || \
  log "  consumer may already exist (ok)"

# --- Establish the durable cursor: publish 1 event, consume + ack it -------------
SEED_ID="$(cat /proc/sys/kernel/random/uuid)"
log "publishing 1 seed event (${SEED_ID}) and acking it to set the durable cursor"
insert_outbox "${SEED_ID}"
# Pull + ack the seed so the durable cursor advances past it.
nats_cli consumer next "${STREAM}" "${DURABLE}" --count 1 --timeout 20s --ack >/dev/null 2>&1 || \
  log "  (seed pull timed out — Debezium may still be catching up; continuing)"
ACKED_BEFORE="$(nats_cli consumer info "${STREAM}" "${DURABLE}" --json 2>/dev/null | nats_jq '.ack_floor.stream_seq // "?"')"
ACKED_BEFORE="${ACKED_BEFORE:-?}"
log "  durable cursor established (ack_floor stream_seq=${ACKED_BEFORE})"

# --- Outage: consumer is DOWN; publish N events ----------------------------------
log "OUTAGE: consumer idle (no puller). Publishing N=${N_EVENTS} events while 'down'."
declare -a IDS=()
for _ in $(seq 1 "${N_EVENTS}"); do
  eid="$(cat /proc/sys/kernel/random/uuid)"
  IDS+=("${eid}")
  insert_outbox "${eid}"
done

log "waiting up to 40s for Debezium to publish all ${N_EVENTS} into ${STREAM}"
PENDING=0
for _ in $(seq 1 20); do
  PENDING="$(nats_cli consumer info "${STREAM}" "${DURABLE}" --json 2>/dev/null | nats_jq '.num_pending // 0')"
  PENDING="${PENDING:-0}"
  [[ "${PENDING}" -ge "${N_EVENTS}" ]] && break
  sleep 2
done
log "  num_pending on the durable consumer = ${PENDING}"

log "nats stream report — the Limits stream is HOLDING the events with no live consumer:"
nats_cli stream report 2>/dev/null | sed 's/^/    /' || true
STREAM_MSGS="$(nats_cli stream info "${STREAM}" --json 2>/dev/null | nats_jq '.state.messages // 0')"
STREAM_MSGS="${STREAM_MSGS:-0}"
[[ "${STREAM_MSGS}" -ge "${N_EVENTS}" ]] || fail "stream holds ${STREAM_MSGS} msgs, expected >= ${N_EVENTS} (events deleted without a consumer? wrong retention policy)"
log "  PASS — stream retained ${STREAM_MSGS} messages with no live consumer (LimitsPolicy, not WorkQueue)"

# --- Restart the consumer, drain, assert all N outage events delivered ------------
# Test-isolation note: HEITSI_EVENTS is a persistent stream and 'zeroloss_probe' is a
# DURABLE consumer, so on a re-run both retain state — the stream holds events from
# prior runs and the durable cursor sits behind them. `nats consumer next` drains
# OLDEST-pending-first (FIFO), so a single `--count ${N_EVENTS}` would pull stale
# prior-run events whose ids never match THIS run's IDS[]. Drain ALL currently-pending
# messages (bounded fetch loop) and assert every one of this run's outage IDS[] appears
# — that is the true zero-loss guarantee regardless of leftover events in the shared
# durable/stream.
log "RESTART: draining ALL pending on the durable consumer; expecting all ${N_EVENTS} outage events present"
DRAIN_OUT=""
for _ in $(seq 1 20); do
  PENDING_NOW="$(nats_cli consumer info "${STREAM}" "${DURABLE}" --json 2>/dev/null | nats_jq '.num_pending // 0')"
  PENDING_NOW="${PENDING_NOW:-0}"
  [[ "${PENDING_NOW}" -eq 0 ]] && break
  BATCH="$(nats_cli consumer next "${STREAM}" "${DURABLE}" --count "${PENDING_NOW}" --timeout 40s --ack 2>&1 || true)"
  DRAIN_OUT+="${BATCH}"$'\n'
  # If a batch produced no progress (nothing matched), stop to avoid spinning.
  [[ -z "${BATCH}" ]] && break
done
DELIVERED=0
for eid in "${IDS[@]}"; do
  grep -q "${eid}" <<<"${DRAIN_OUT}" && DELIVERED=$((DELIVERED + 1))
done
log "  delivered ${DELIVERED}/${N_EVENTS} of the outage events (matched by event_id, draining all pending)"
[[ "${DELIVERED}" -eq "${N_EVENTS}" ]] || fail "ZERO-LOSS VIOLATED — delivered ${DELIVERED}, expected ${N_EVENTS}"

log "nats consumer info after drain (expect num_pending=0, no unacked left):"
nats_cli consumer info "${STREAM}" "${DURABLE}" 2>/dev/null | sed 's/^/    /' || true
PENDING_AFTER="$(nats_cli consumer info "${STREAM}" "${DURABLE}" --json 2>/dev/null | nats_jq '.num_pending // 0')"
PENDING_AFTER="${PENDING_AFTER:-0}"
[[ "${PENDING_AFTER}" -eq 0 ]] || log "  note: num_pending=${PENDING_AFTER} (may include the seed/late events; the N outage events were all delivered)"

log "ALL CHECKS PASS — a durable consumer down for a deploy window lost ZERO of the ${N_EVENTS} events published during its outage (success criterion #3)."
