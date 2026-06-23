---
slug: phase-03-e2e-script-fixes
status: resolved
trigger: "Phase 03 e2e scripts fail but the system under test is actually healthy — two separate script bugs (zero-loss JSON parse bug + WAL-generation throughput limit)."
created: 2026-06-22
updated: 2026-06-22
phase: 03-cdc-broker-plumbing
---

# Debug Session: phase-03-e2e-script-fixes

## Symptoms

- **Expected:** `scripts/e2e-consumer-zeroloss-check.sh` and `scripts/e2e-wal-safety-check.sh` both PASS against the live compose stack, closing Phase 03 human-verification criteria #2/#3/#4.
- **Actual:**
  - `[zeroloss FAIL] stream holds  msgs, expected >= 25` (note the blank where the count should be).
  - `[wal-e2e FAIL] slot never reached wal_status=lost within 240s (raise WAL_TARGET_BYTES/SLOT_WAIT_SECS, or the cap is higher than expected)`.
- **Error messages:** see above (verbatim from the two scripts' `fail()`).
- **Timeline:** First live run of these scripts on a host with adequate disk; previously deferred during autonomous execution.
- **Reproduction:** `bash scripts/e2e-consumer-zeroloss-check.sh` and `bash scripts/e2e-wal-safety-check.sh` with the docker compose stack up.

## Live evidence gathered (pre-investigation)

- `docker compose ps`: nats (Up, healthy), postgres (Up, healthy); debezium Exited 143 (the WAL script stopped it and bailed before restart).
- `SHOW max_slot_wal_keep_size` = **2GB**; `SHOW wal_segment_size` = **16MB** (config correct).
- `pg_replication_slots`: `heitsi_outbox_slot` active=f, wal_status=**reserved**, retained=**20 MB** (never approached the 2GB cap).
- `gateway.outbox_event` count = **27**.
- `nats stream report`: **HEITSI_EVENTS holds 27 messages, 1 consumer, 0 lost, 0 deleted** (zero-loss behavior is genuinely satisfied); HEITSI_CDC_CONTROL holds 21.
- `nats stream info HEITSI_EVENTS --json` prints `    "messages": 27,` (space after colon).
- Script extractor `echo "$RAW" | tr ',' '\n' | grep -o '"messages":[0-9]*' | head -1 | grep -o '[0-9]*'` → **empty**; whitespace-tolerant `grep -o '"messages": *[0-9]*' | grep -o '[0-9]*$'` → **27**.

## Root causes (confirmed)

### BUG 1 — zero-loss script: false failure (JSON parse bug)
The stream genuinely holds 27 ≥ 25 messages with a live consumer; zero-loss is satisfied. `nats stream info --json` pretty-prints `"messages": 27,` with a space after the colon, but the extractor `grep -o '"messages":[0-9]*'` requires no space, matching `"messages":` with zero trailing digits → empty string → `[[ "" -ge 25 ]]` false → fail with a blank count. Same brittle pattern repeats for `num_pending` / `ack_floor` (lines ~118, 133, 141, 157).
**Fix:** parse all NATS JSON fields whitespace-tolerantly (prefer `jq`; nats-box ships it) so counts are read correctly.

### BUG 2 — WAL script: real test-throughput limitation (config is correct)
Cap (2GB) and segment size (16MB) are correct; the slot only ever retained ~20MB. The WAL-generation loop does ~16MiB/round plus a full `CHECKPOINT` plus a fresh `docker exec` spawn every round — needs ~128 rounds to breach 2GB, which 240s can't reach. `WAL_TARGET_BYTES` (default 3GiB) is logged but never used as a loop bound (loop is purely time-bounded by `SLOT_WAIT_SECS`).
**Fix direction:** generate WAL fast in a server-side loop with NO per-round checkpoint (slot invalidation only needs a checkpoint AFTER retained WAL exceeds the cap); checkpoint periodically instead; honor `WAL_TARGET_BYTES`; avoid per-round docker-exec overhead.

## Current Focus

hypothesis: Three script bugs (not SUT bugs): (1) zero-loss mis-parses pretty-printed NATS JSON [FIXED via jq], (2) zero-loss drain assumes a clean durable consumer per run but the durable cursor + persistent stream accumulate stale events across runs, so a FIFO `--count N` drain pulls OLD events whose ids never match the current run's IDS[] -> delivered 0/N [NEW, exposed once BUG 1 fixed], (3) WAL generation too slow to breach 2GB in 240s.
next_action: Fix BUG 3 (zero-loss test isolation: drain ALL pending in a loop, count how many of the current run's IDS[] appear) and BUG 2 (fast server-side WAL gen), then re-verify both scripts PASS.

### BUG 3 — zero-loss drain test-isolation (exposed after BUG 1 fix)
reasoning_checkpoint:
  hypothesis: "The durable consumer 'zeroloss_probe' on the persistent HEITSI_EVENTS stream retains its cursor and the stream retains messages across script runs; a `nats consumer next --count N` drains the OLDEST N pending (FIFO), which on a re-run are stale events from prior runs, so none of the current run's freshly-minted IDS[] appear in DRAIN_OUT -> delivered 0/N."
  confirming_evidence:
    - "After BUG 1 fix, the messages-retained PASS now fires (STREAM_MSGS=27) but drain reports delivered 0/25."
    - "Live: stream has 54 messages, num_pending=26 (accumulated across runs); a captured `consumer next` returned event_id add68e17 (the SEED from a PRIOR run), not a current-run id."
    - "The drained message's Data payload DOES contain a valid event_id field, so the grep-match mechanism works — the ids simply don't match because the wrong (older) messages were pulled."
  falsification_test: "If draining ALL pending (loop until num_pending=0) and matching IDS[] still yields delivered<N, the hypothesis is wrong (real loss)."
  fix_rationale: "Zero-loss = none of THIS run's outage events were lost. Draining all pending and counting how many of IDS[] appear is the correct, isolation-robust assertion regardless of stale prior-run events in the shared durable/stream."
  blind_spots: "Drain count must allow for stale events ahead of the current ones; loop must terminate (bounded fetches with a timeout)."

## Evidence

- timestamp: 2026-06-22 — see "Live evidence gathered" above; both root causes reproduced directly against the running stack.
- timestamp: 2026-06-22 — BUG 1 fix verified: jq parse reads `.state.messages`=27 correctly; the messages-retained PASS now fires.
- timestamp: 2026-06-22 — BUG 3 discovered + fixed: drain-all-pending loop yields delivered 25/25, num_pending=0; zero-loss script EXIT=0. Committed a0ffb50.
- timestamp: 2026-06-22 — BUG 2 WAL-gen rate measured: old table-insert+truncate loop ~7 MiB/s (4KB rows) and ~3.7 MiB/s (1MB rows) — too slow for 2GB/240s. `pg_logical_emit_message(true,...)` generates 512 MiB in 0.55s (~1000x faster) AND keeps the data volume bounded (no table rows). Manually validated: 3GiB emit + 1 CHECKPOINT → slot wal_status reserved → **lost** (retained WAL reclaimed). This is the fix mechanism.
- timestamp: 2026-06-22 — BUG 2 fix verified live: Check 1 PASS (heartbeat), Check 2 PASS — "generated 3221225472 bytes of WAL in 4s", "wal_status=lost", data volume bounded at 1.0G. The WAL-throughput root cause is resolved.
- timestamp: 2026-06-22 — BUG 4 discovered (exposed once Check 2 truly reaches `lost`): Check 3 restarts debezium expecting a clean `no_data` resume, but an INVALIDATED (`lost`) slot cannot be resumed — debezium loops "Cannot obtain valid replication slot 'heitsi_outbox_slot'" (900 retries) because the invalid slot row still exists and blocks recreation. AND its persisted offset (/debezium/data/offsets.dat) points at an LSN that no longer exists -> "change stream no longer available" crash. Fix: drop the lost slot AND clear offsets.dat (volume docker_heitsi_dbzdata) before restarting; debezium then recreates a fresh slot and resumes at current LSN under no_data. Verified: "slot after recovery: wal_status=reserved".
- timestamp: 2026-06-22 — BUG 5 discovered via `bash -x`: Check 3's REPLAY_COUNT pipeline `grep -F ... | wc -l | tr -d ' '` aborts the script under `set -o pipefail` on the PASS path — a zero-match grep exits 1, the whole pipeline inherits exit 1, and the `set -e` assignment aborts BEFORE the `${REPLAY_COUNT:-0}` fallback. Trace showed `REPLAY_COUNT=0` then immediate `cleanup` (EXIT trap). Fix: guard grep with `{ grep ... || true; }` so the pipeline always exits 0. Distinct from the WR-07 issue the prior comment described.

## Resolution

root_cause: |
  Five script-level defects (the SUT was healthy throughout). Two were pre-confirmed;
  three more were exposed only after fixing the first ones (latent because the scripts
  failed early before reaching the later steps).
  - BUG 1 (zero-loss): brittle `grep -o '"messages":[0-9]*'` could not parse
    pretty-printed `nats --json` ("messages": 27 with a space) -> empty count -> false
    fail. Also affected num_pending / ack_floor extraction.
  - BUG 3 (zero-loss, exposed after BUG 1): the durable consumer + persistent stream
    retain state across runs; a FIFO `consumer next --count N` drained stale prior-run
    events whose ids never matched the current run's IDS[] -> delivered 0/N.
  - BUG 2 (WAL, the reported one): WAL-generation loop (~7 MiB/s via per-round
    INSERT+CHECKPOINT+TRUNCATE in a fresh docker exec) was far too slow to breach the
    2GB cap in 240s; WAL_TARGET_BYTES was unused as a bound.
  - BUG 4 (WAL, exposed once the slot truly reached 'lost'): an invalidated slot cannot
    be resumed — the dead slot row blocks recreation and the stale persisted offset
    points at a removed LSN -> Debezium loops / crashes; Check 3 could never pass.
  - BUG 5 (WAL, found via bash -x): the REPLAY_COUNT pipeline `grep | wc -l | tr`
    aborted under `set -o pipefail` on the zero-match PASS path before the :-0 fallback.
fix: |
  scripts/e2e-consumer-zeroloss-check.sh (commit a0ffb50):
    - Added nats_jq() helper (jq in nats-box) and replaced all brittle grep JSON
      extraction with correct jq paths (.state.messages, .num_pending,
      .ack_floor.stream_seq).
    - Drain ALL currently-pending messages in a bounded fetch loop and assert every
      outage event id is present (isolation-robust zero-loss assertion).
  scripts/e2e-wal-safety-check.sh (commit eee301c):
    - Generate WAL via a single server-side DO loop using pg_logical_emit_message
      (~3 GiB in ~4s, bounded data volume), honoring WAL_TARGET_BYTES; checkpoint after
      the target (and periodically) to invalidate the slot at the cap.
    - Check 3 recovery: drop the lost slot AND clear the persisted offset
      (offsets.dat in docker_heitsi_dbzdata) before restart; wait for a fresh non-lost
      slot, then assert no history replay.
    - Guard the REPLAY_COUNT grep with `{ grep ... || true; }` against pipefail.
verification: |
  Against the live docker compose stack (postgres healthy, nats up):
    - scripts/e2e-consumer-zeroloss-check.sh -> EXIT=0, "ALL CHECKS PASS",
      delivered 25/25, num_pending=0 after drain. Re-run after the WAL fix also PASS
      (no cross-interference).
    - scripts/e2e-wal-safety-check.sh -> EXIT=0, "ALL CHECKS PASS": Check 1 heartbeat
      advanced the slot; Check 2 generated 3221225472 bytes of WAL in ~4s, wal_status
      reserved -> lost, postgres data volume bounded at 1.0G; Check 3 slot recovered to
      'reserved' with 0 history-replay events.
files_changed:
  - scripts/e2e-consumer-zeroloss-check.sh
  - scripts/e2e-wal-safety-check.sh

## Eliminated

- hypothesis: Debezium → NATS publishing is broken / sink returns 503 — ELIMINATED: HEITSI_EVENTS holds all 27 outbox rows; Debezium streamed them before being stopped.
- hypothesis: max_slot_wal_keep_size is misconfigured (unbounded) — ELIMINATED: `SHOW` returns 2GB.
- hypothesis: Limits-retention is wrong (events deleted without a consumer) — ELIMINATED: stream report shows 0 deleted, 0 lost, 27 retained.
