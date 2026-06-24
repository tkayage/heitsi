---
status: testing
phase: 07-admin-write-path-api
source: [07-VERIFICATION.md]
started: 2026-06-24T00:00:00Z
updated: 2026-06-24T00:00:00Z
---

## Current Test

number: 1
name: End-to-end MC105 tracking link (success criterion #2)
expected: |
  After registering a device by serial and binding it to a vehicle/tenant via the
  admin API, driving a real or simulated MC105 frame through the gateway results in
  that device's telemetry resolving to its vehicle/tenant, and the vehicle appearing
  as a live location in tracking.
awaiting: user response

## Tests

### 1. End-to-end MC105 tracking link (success criterion #2)
expected: Bind a device serial via the admin API, then drive a real/simulated MC105 frame through the gateway. The bound device's telemetry resolves to its vehicle/tenant and the vehicle appears as live location in tracking.
result: [pending]

## Summary

total: 1
passed: 0
issues: 0
pending: 1
skipped: 0
blocked: 0

## Gaps
