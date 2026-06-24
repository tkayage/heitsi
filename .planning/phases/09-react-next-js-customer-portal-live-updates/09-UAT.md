---
status: testing
phase: 09-react-next-js-customer-portal-live-updates
source: [09-VERIFICATION.md]
started: 2026-06-24T20:05:00Z
updated: 2026-06-24T20:05:00Z
---

## Current Test

number: 1
name: OIDC login round-trip against live Zitadel
expected: |
  OIDC login succeeds, server-side session established, dashboard renders;
  customer-bff accepts the access token (no 401) — the client-audience round-trip works end to end.
awaiting: user response

## Tests

### 1. OIDC login round-trip against live Zitadel
expected: Log in to the customer portal against Zitadel with the customer-portal confidential OIDC client; a tenant user lands on the dashboard and the access-token `aud` is accepted by customer-bff (no 401).
result: [pending]

### 2. Live map — marker movement + staleness pill transitions
expected: Open /map with a live device emitting positions; markers reposition in place without flicker/churn, and the staleness pill cycles Live → Stale, and (on killing SSE) → Reconnecting → Polling, with polling fallback keeping the map fresh.
result: [pending]

### 3. Trip replay scope (WR-01 — product decision)
expected: On /trips, select a vehicle then an individual trip and play the replay. Confirm it is acceptable for v1.1 that the replay shows the whole-vehicle route (GET /vehicles/{id}/route is keyed on vehicle_id, not trip.id — the BFF exposes no per-trip route endpoint), OR schedule a per-trip-scoped fix. SC3 wording is "per-vehicle route," which is delivered; the UX labels it "trip replay."
result: [pending]

### 4. Alert ack UI consistency under a live stream (WR-02 / WR-03)
expected: Acknowledge several alerts, including Acknowledge-all, while the alarm SSE stream is active. Acked rows show the Ack badge and do not revert; a mid-batch Acknowledge-all failure does not leave already-acked rows shown as open.
result: [pending]

## Summary

total: 4
passed: 0
issues: 0
pending: 4
skipped: 0
blocked: 0

## Gaps
