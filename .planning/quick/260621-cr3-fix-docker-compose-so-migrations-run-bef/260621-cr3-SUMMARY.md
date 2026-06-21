---
task: 260621-cr3
title: Fix docker-compose so migrations run before Debezium connects
type: quick
status: complete
requirements: [CR3-DOCKER-MIGRATE]
subsystem: infrastructure/docker
tags: [docker-compose, debezium, goose-migrations, cdc]
key-files:
  created: []
  modified:
    - infrastructure/docker/docker-compose.yml
decisions:
  - "One-shot migrate service reuses the gateway image (heitsi/device-gateway:local) built from the repo-root go.work context, run with -migrate; no separate migration tool or volume mount needed since migrations are embedded."
  - "Debezium gated via depends_on condition service_completed_successfully on migrate, alongside the preserved postgres (service_healthy) and nats (service_started) conditions."
metrics:
  duration: "~5min"
  tasks: 2
  files: 1
  completed: "2026-06-21"
---

# Quick Task 260621-cr3: Fix docker-compose so migrations run before Debezium connects Summary

One-liner: A plain `docker compose up` now runs a one-shot `migrate` service that applies the embedded goose migrations (including 00009's `debezium` role + `heitsi_outbox_pub` publication) before Debezium Server starts, eliminating the role-authentication failure that previously crashed Debezium on a fresh bring-up.

## What Changed

`infrastructure/docker/docker-compose.yml` (single file, compose/packaging only — no application code touched):

1. **Added a one-shot `migrate` service** between `nats` and `debezium`:
   - `build.context: ../..` (repository root, the go.work workspace) + `dockerfile: services/device-gateway/Dockerfile`; `image: heitsi/device-gateway:local` so the built image is named and reusable.
   - `command: ["-migrate"]` — the Dockerfile ENTRYPOINT is the gateway binary; `-migrate` opens `DATABASE_URL`, runs the embedded goose up-migrations, logs "migrations applied", and exits 0.
   - `environment.DATABASE_URL: postgres://heitsi:heitsi_dev@postgres:5432/heitsi?sslmode=disable` — host is the compose service name `postgres`; credentials/db match the postgres service env; `sslmode=disable` mirrors the e2e DSN (local PG has no TLS). NATS_URL deliberately left unset since `-migrate` returns before any NATS provisioning.
   - `depends_on: { postgres: { condition: service_healthy } }` and `restart: "no"` so the run waits for a healthy DB and is not relaunched after exit.

2. **Gated `debezium` on the migrate service** by adding `migrate: { condition: service_completed_successfully }` to its existing `depends_on`, preserving `postgres: service_healthy` and `nats: service_started`. Debezium now waits for the one-shot migrate container to exit 0 before authenticating, guaranteeing the `debezium` role and `heitsi_outbox_pub` publication exist.

Inline comments added in the existing NON-SECRET dev-only voice; all existing comments and dev-default credentials preserved.

## Tasks Completed

| Task | Name | Commit | Files |
| ---- | ---- | ------ | ----- |
| 1+2 | Add one-shot migrate service + gate debezium on its completion | bba1c8b | infrastructure/docker/docker-compose.yml |

Both tasks edit the same single file with interdependent changes (Task 2 references the service introduced in Task 1), so they were committed together as one atomic compose change.

## Verification

- `docker compose -f infrastructure/docker/docker-compose.yml config` parses without error (valid YAML + compose schema).
- `migrate` service has the correct `DATABASE_URL` (grep assertion passed).
- `debezium.depends_on` resolves to all three conditions — postgres=service_healthy, nats=service_started, migrate=service_completed_successfully (Python YAML assertion passed `OK`).
- No application code changed; comments and dev-default credentials preserved.
- End-to-end `compose up --build` not run here (requires Docker daemon; out of scope for static gates).

## Deviations from Plan

None - plan executed exactly as written.

## Self-Check: PASSED

- FOUND: infrastructure/docker/docker-compose.yml
- FOUND commit: bba1c8b
