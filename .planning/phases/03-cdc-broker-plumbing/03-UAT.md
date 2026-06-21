---
status: testing
phase: 03-cdc-broker-plumbing
source: [03-VERIFICATION.md]
started: 2026-06-21T08:06:37Z
updated: 2026-06-21T08:06:37Z
---

## Current Test

number: 1
name: WAL-safety / slot-drop under connector outage
expected: |
  With the Debezium connector stopped and inserts continuing, pg_replication_slots
  wal_status progresses reserved → unreserved → lost while the postgres data volume
  stays bounded (slot drops at max_slot_wal_keep_size=2GB rather than filling disk).
  The slot monitor logs escalate warn → error.
awaiting: user response

## Tests

### 1. WAL-safety / slot-drop under connector outage
expected: Run `bash scripts/e2e-wal-safety-check.sh` (needs ≥8 GiB free disk + healthy sink). wal_status reaches `lost` while the postgres volume stays bounded; monitor logs warn→error; disk never fills.
result: [pending]

### 2. Zero-loss for a downed durable consumer
expected: Run `bash scripts/e2e-consumer-zeroloss-check.sh`. The Limits-retention HEITSI_EVENTS stream holds N=25 events with no consumer running; on consumer restart it drains exactly N (zero loss).
result: [pending]

### 3. snapshot.mode=no_data — no historical replay on connector restart
expected: Check 3 of the WAL-safety script across a Debezium restart. After restart, there is no flood of historical telemetry republished as fresh events (only new inserts appear on subjects).
result: [pending]

## Summary

total: 3
passed: 0
issues: 0
pending: 3
skipped: 0
blocked: 0

## Gaps
