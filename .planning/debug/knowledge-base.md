# GSD Debug Knowledge Base

Resolved debug sessions. Used by `gsd-debugger` to surface known-pattern hypotheses at the start of new investigations.

---

## debezium-heartbeat-503 — Debezium Server exits ~10s after start with 503 No Responders on idle CDC stack
- **Date:** 2026-06-21
- **Error patterns:** 503 No Responders Available For Request, NatsJetStreamChangeConsumer Failed to publish batch, EventRouterDelegate Unexpected update message received and ignored, Received request to stop the engine, __debezium-heartbeat, heartbeat.interval.ms, TimeoutException, Debezium Exited 0
- **Root cause:** Debezium's `heartbeat.interval.ms` emits an INTERNAL heartbeat MESSAGE on subject `__debezium-heartbeat.<prefix>` (distinct from the `heartbeat.action.query` table UPDATE). The nats-jetstream sink 3.5.2.Final has no `skip.heartbeat.messages` property (Redis-sink-only) so it forwards the message to NATS, but no JetStream stream captured `__debezium-heartbeat.>` → 503 No Responders → connector stops the engine at the first heartbeat tick (~10s) on an idle stack. The heartbeat-TABLE UPDATE was a red herring: dropped by the Outbox SMT, never published.
- **Fix:** Provision a dedicated `HEITSI_CDC_CONTROL` JetStream stream capturing `__debezium-heartbeat.>` (file storage, limits retention, max-age 1h, max-bytes 16MB) in both owners — `broker.EnsureStream` (prod) and the dev `provision-stream` compose service. Keeps `HEITSI_EVENTS` as `telemetry.>`+`device.>` only; WAL-safety (CDC-04) preserved via `heartbeat.action.query`.
- **Files changed:** services/device-gateway/broker/provision.go, services/device-gateway/broker/provision_test.go, infrastructure/docker/docker-compose.yml, infrastructure/docker/debezium/application.properties
---
