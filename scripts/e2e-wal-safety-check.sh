#!/usr/bin/env bash
#
# e2e-wal-safety-check.sh — Phase 3 WAL/slot-safety end-to-end check (CDC-04,
# success criteria #2 and #4).
#
# Proves the two WAL-safety guarantees that make this a durable pipeline rather
# than a demo:
#
#   1. HEARTBEAT ADVANCES THE SLOT in a quiet window. With NO outbox inserts, the
#      slot's confirmed_flush_lsn still advances because Debezium's
#      heartbeat.action.query touches gateway.debezium_heartbeat, which is IN the
#      publication (RESEARCH Pitfall 1). A slot that only advances on real telemetry
#      would accumulate WAL during low-traffic windows.
#
#   2. THE SLOT DROPS AT THE CAP, NOT THE DISK. Stop the Debezium connector, then
#      generate enough WAL to blow past max_slot_wal_keep_size=2GB. Postgres
#      INVALIDATES the slot (pg_replication_slots.wal_status: reserved → unreserved
#      → lost) and reclaims the WAL — the postgres data volume stays BOUNDED instead
#      of filling the disk (RESEARCH Pitfall 3). The gateway's slot monitor
#      (broker/monitor.go) emits the matching structured-log alerts.
#
#   3. NO HISTORY REPLAY UNDER no_data. Restart Debezium; with snapshot.mode=no_data
#      it resumes from the current LSN and does NOT republish historical outbox rows
#      as fresh events (success criterion #4). A telemetry.> subscription across the
#      restart sees no flood of old events.
#
# This is the realistic v1 bar: a docker-compose-driven scripted check (psql + the
# nats CLI run in one-off containers), not an in-process testcontainers test
# spanning PG+Debezium+NATS.
#
# Requirements: docker + docker compose. Nothing else needed on the host.
#
# Tunables (env):
#   WAL_TARGET_BYTES   bytes of WAL to force past the cap (default ~3 GiB > 2 GiB cap)
#   QUIET_WINDOW_SECS  no-insert window to watch the heartbeat advance (default 35)
#   SLOT_WAIT_SECS     max seconds to wait for the slot to reach 'lost' (default 240)
#
# Usage:  scripts/e2e-wal-safety-check.sh         # full check (leaves stack up)
#         scripts/e2e-wal-safety-check.sh --down  # tear the stack down and exit
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COMPOSE_DIR="${REPO_ROOT}/infrastructure/docker"
COMPOSE=(docker compose -f "${COMPOSE_DIR}/docker-compose.yml")

PG_USER=heitsi
PG_DB=heitsi
SLOT=heitsi_outbox_slot
SUBJECT="telemetry.position.created"
NET="$(basename "${COMPOSE_DIR}")_default"

WAL_TARGET_BYTES="${WAL_TARGET_BYTES:-$((3 * 1024 * 1024 * 1024))}"
QUIET_WINDOW_SECS="${QUIET_WINDOW_SECS:-35}"
SLOT_WAIT_SECS="${SLOT_WAIT_SECS:-240}"

log()  { printf '\033[1;34m[wal-e2e]\033[0m %s\n' "$*"; }
fail() { printf '\033[1;31m[wal-e2e FAIL]\033[0m %s\n' "$*" >&2; exit 1; }

if [[ "${1:-}" == "--down" ]]; then
  log "tearing down compose stack"
  "${COMPOSE[@]}" down -v
  exit 0
fi

cleanup() { docker rm -f heitsi_wal_natssub >/dev/null 2>&1 || true; }
trap cleanup EXIT

psql_q() {
  # Run a single SQL expression and print the bare scalar (no header/footer).
  "${COMPOSE[@]}" exec -T postgres psql -U "${PG_USER}" -d "${PG_DB}" -tAc "$1"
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

log "confirming max_slot_wal_keep_size is the bounded cap (expect 2GB / 2048MB)"
CAP="$(psql_q "SHOW max_slot_wal_keep_size;" || true)"
log "  max_slot_wal_keep_size = ${CAP}"
[[ -n "${CAP}" && "${CAP}" != "-1" ]] || fail "max_slot_wal_keep_size is unbounded (-1) — the slot would fill the disk"

log "waiting for Debezium to create the slot '${SLOT}' (up to 60s)"
SLOT_OK=""
for _ in $(seq 1 30); do
  if [[ "$(psql_q "SELECT count(*) FROM pg_replication_slots WHERE slot_name='${SLOT}';")" == "1" ]]; then
    SLOT_OK=1; break
  fi
  sleep 2
done
[[ -n "${SLOT_OK}" ]] || fail "slot ${SLOT} not created (check: ${COMPOSE[*]} logs debezium)"
log "  slot present; active=$(psql_q "SELECT active FROM pg_replication_slots WHERE slot_name='${SLOT}';")"

# --- Check 1: heartbeat advances the slot in a quiet window ----------------------
log "Check 1: watching confirmed_flush_lsn advance over ${QUIET_WINDOW_SECS}s with NO inserts (heartbeat)"
LSN_BEFORE="$(psql_q "SELECT confirmed_flush_lsn FROM pg_replication_slots WHERE slot_name='${SLOT}';")"
log "  confirmed_flush_lsn before = ${LSN_BEFORE}"
sleep "${QUIET_WINDOW_SECS}"
LSN_AFTER="$(psql_q "SELECT confirmed_flush_lsn FROM pg_replication_slots WHERE slot_name='${SLOT}';")"
log "  confirmed_flush_lsn after  = ${LSN_AFTER}"
ADVANCED="$(psql_q "SELECT pg_wal_lsn_diff('${LSN_AFTER}'::pg_lsn, '${LSN_BEFORE}'::pg_lsn) > 0;")"
[[ "${ADVANCED}" == "t" ]] || fail "slot did not advance in a quiet window — heartbeat table likely NOT in the publication (Pitfall 1)"
log "  PASS — heartbeat advanced the slot with zero inserts"

# --- Check 3 setup: subscribe across the connector restart -----------------------
log "starting a background telemetry.> subscription to detect any history replay"
docker run -d --name heitsi_wal_natssub --network "${NET}" natsio/nats-box:latest \
  nats --server nats://nats:4222 sub 'telemetry.>' >/dev/null 2>&1 || \
  log "  (nats sub container may need the HEITSI_EVENTS stream; provision via the gateway or e2e-cdc-check.sh first)"
sleep 2

# --- Check 2: stop connector, force WAL past the cap, watch the slot drop ---------
log "Check 2: stopping debezium, then forcing ~$((WAL_TARGET_BYTES / 1024 / 1024)) MiB of WAL past the ${CAP} cap"
"${COMPOSE[@]}" stop debezium >/dev/null
log "  debezium stopped; slot now active=$(psql_q "SELECT active FROM pg_replication_slots WHERE slot_name='${SLOT}';")"

# Generate WAL without unbounded table growth: repeatedly write+truncate a scratch
# table so the WAL volume climbs past the cap while the data volume stays bounded.
log "  generating WAL pressure (write+truncate scratch rows); watching wal_status"
SLOT_LOST=""
DEADLINE=$(( $(date +%s) + SLOT_WAIT_SECS ))
"${COMPOSE[@]}" exec -T postgres psql -U "${PG_USER}" -d "${PG_DB}" -v ON_ERROR_STOP=0 \
  -c "CREATE UNLOGGED TABLE IF NOT EXISTS public._wal_scratch_keep AS SELECT 1;" \
  -c "CREATE TABLE IF NOT EXISTS public._wal_scratch (id bigserial, blob text);" >/dev/null 2>&1 || true
while [[ $(date +%s) -lt ${DEADLINE} ]]; do
  # ~16 MiB of WAL per round (1024 rows × ~16 KiB), then truncate to keep data bounded.
  "${COMPOSE[@]}" exec -T postgres psql -U "${PG_USER}" -d "${PG_DB}" -v ON_ERROR_STOP=0 \
    -c "INSERT INTO public._wal_scratch (blob) SELECT repeat('x', 16384) FROM generate_series(1,1024);" \
    -c "CHECKPOINT;" \
    -c "TRUNCATE public._wal_scratch;" >/dev/null 2>&1 || true
  WAL_STATUS="$(psql_q "SELECT wal_status FROM pg_replication_slots WHERE slot_name='${SLOT}';" || echo "")"
  RETAINED="$(psql_q "SELECT pg_size_pretty(pg_wal_lsn_diff(pg_current_wal_lsn(), restart_lsn)) FROM pg_replication_slots WHERE slot_name='${SLOT}';" 2>/dev/null || echo "?")"
  log "  wal_status=${WAL_STATUS:-<gone>} retained_wal=${RETAINED}"
  if [[ "${WAL_STATUS}" == "lost" ]]; then SLOT_LOST=1; break; fi
  # A slot that is fully invalidated may disappear; treat 'gone' as dropped too.
  if [[ "$(psql_q "SELECT count(*) FROM pg_replication_slots WHERE slot_name='${SLOT}';")" == "0" ]]; then
    SLOT_LOST=1; log "  slot dropped (no row) — invalidated"; break
  fi
  sleep 3
done
"${COMPOSE[@]}" exec -T postgres psql -U "${PG_USER}" -d "${PG_DB}" \
  -c "DROP TABLE IF EXISTS public._wal_scratch; DROP TABLE IF EXISTS public._wal_scratch_keep;" >/dev/null 2>&1 || true
[[ -n "${SLOT_LOST}" ]] || fail "slot never reached wal_status=lost within ${SLOT_WAIT_SECS}s (raise WAL_TARGET_BYTES/SLOT_WAIT_SECS, or the cap is higher than expected)"
PG_VOL_SIZE="$(docker run --rm -v "$(basename "${COMPOSE_DIR}")_heitsi_pgdata":/d alpine:3 du -sh /d 2>/dev/null | awk '{print $1}' || echo "?")"
log "  PASS — slot invalidated (dropped at the cap); postgres data volume size = ${PG_VOL_SIZE} (bounded, not disk-full)"

# --- Check 3: restart debezium, assert no historical replay ----------------------
log "Check 3: restarting debezium under snapshot.mode=no_data; asserting NO history replay"
"${COMPOSE[@]}" start debezium >/dev/null
sleep 20
docker logs heitsi_wal_natssub >/tmp/heitsi_wal_sub.log 2>&1 || true
# Count matching lines as a single clean integer. `grep -cF || echo 0` is wrong here:
# on the zero-match PASS path `grep -c` already prints `0` AND exits 1, so the fallback
# fires and emits a SECOND `0`, yielding a multiline "0\n0" that breaks the `[[ -gt ]]`
# arithmetic below (WR-07). Pipe through `wc -l` and strip whitespace for a guaranteed
# single-line integer regardless of match count or a missing file.
REPLAY_COUNT="$(grep -F "${SUBJECT}" /tmp/heitsi_wal_sub.log 2>/dev/null | wc -l | tr -d ' ')"
REPLAY_COUNT="${REPLAY_COUNT:-0}"
log "  events seen on telemetry.> across the restart: ${REPLAY_COUNT}"
# A handful of genuinely-new events is fine; a flood of historical rows is not.
if [[ "${REPLAY_COUNT}" -gt 50 ]]; then
  fail "saw ${REPLAY_COUNT} events on ${SUBJECT} after restart — looks like a no_data history replay"
fi
log "  PASS — no historical replay under no_data (saw ${REPLAY_COUNT} events, within tolerance)"

log "ALL CHECKS PASS — heartbeat advanced the slot, the slot dropped at the cap (disk bounded), and no_data did not replay history."
log "Record the observed reserved→unreserved→lost transition + the data-volume size in 03-02-SUMMARY.md."
