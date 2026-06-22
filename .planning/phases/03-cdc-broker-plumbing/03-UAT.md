---
status: complete
phase: 03-cdc-broker-plumbing
source: [03-VERIFICATION.md]
started: 2026-06-21T08:06:37Z
updated: 2026-06-22T00:00:00Z
---

## Current Test

[testing complete]

## Tests

### 1. WAL-safety / slot-drop under connector outage
expected: Run `bash scripts/e2e-wal-safety-check.sh` (needs ≥8 GiB free disk + healthy sink). wal_status reaches `lost` while the postgres volume stays bounded; monitor logs warn→error; disk never fills.
result: pass
evidence: |
  Live run against the compose stack, EXIT=0 "ALL CHECKS PASS". Check 1 heartbeat
  advanced the slot in a quiet window; Check 2 generated 3221225472 bytes of WAL in ~4s
  (server-side pg_logical_emit_message), wal_status transitioned reserved → lost, and the
  postgres data volume stayed bounded at ~1.0G (96G of 135G free). Verified after the e2e
  script throughput/slot-recovery fixes were merged to master (commit 5140f6f; fixes
  a0ffb50, eee301c). Original failure was a test-script throughput limit, not a system
  defect — see resolved debug session phase-03-e2e-script-fixes.

### 2. Zero-loss for a downed durable consumer
expected: Run `bash scripts/e2e-consumer-zeroloss-check.sh`. The Limits-retention HEITSI_EVENTS stream holds N=25 events with no consumer running; on consumer restart it drains exactly N (zero loss).
result: pass
evidence: |
  Live run against the compose stack, EXIT=0 "ALL CHECKS PASS". HEITSI_EVENTS (LimitsPolicy,
  FileStorage) retained the events with no live consumer; the durable consumer drained
  25/25 of the outage events by event_id with num_pending=0 after drain. Original failure
  was a JSON-parse bug + cross-run test-isolation bug in the script (stream genuinely held
  the messages all along) — fixed and verified, see resolved debug session.

### 3. snapshot.mode=no_data — no historical replay on connector restart
expected: Check 3 of the WAL-safety script across a Debezium restart. After restart, there is no flood of historical telemetry republished as fresh events (only new inserts appear on subjects).
result: pass
evidence: |
  Live run, Check 3 of e2e-wal-safety-check.sh. After dropping the invalidated slot and
  clearing the stale persisted offset, Debezium recreated a fresh slot (wal_status reserved)
  and resumed at the current LSN under snapshot.mode=no_data with 0 history-replay events
  observed on telemetry.> across the restart.

## Summary

total: 3
passed: 3
issues: 0
pending: 0
skipped: 0

## Gaps

[none]
