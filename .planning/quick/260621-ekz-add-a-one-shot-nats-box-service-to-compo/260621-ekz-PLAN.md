---
phase: quick-260621-ekz
plan: 01
type: execute
wave: 1
depends_on: []
files_modified:
  - infrastructure/docker/docker-compose.yml
autonomous: true
requirements:
  - QUICK-260621-ekz
must_haves:
  truths:
    - "docker compose config parses with no errors after the edits"
    - "A one-shot provision-stream service creates HEITSI_EVENTS (telemetry.> + device.>) and exits 0, even on re-run when the stream already exists"
    - "debezium does not start until provision-stream has completed successfully"
    - "The nats service healthcheck passes because monitoring is enabled on 8222"
  artifacts:
    - path: "infrastructure/docker/docker-compose.yml"
      provides: "provision-stream one-shot service, debezium gating on it, nats -m 8222 monitoring"
      contains: "provision-stream"
  key_links:
    - from: "infrastructure/docker/docker-compose.yml (debezium.depends_on)"
      to: "infrastructure/docker/docker-compose.yml (provision-stream service)"
      via: "service_completed_successfully condition"
      pattern: "provision-stream"
    - from: "infrastructure/docker/docker-compose.yml (provision-stream command)"
      to: "scripts/e2e-cdc-check.sh stream add command"
      via: "identical nats stream add HEITSI_EVENTS flags"
      pattern: "stream add"
---

<objective>
Make `docker compose up` bring up a self-contained, stable CDC pipeline.

Three compose-only changes to `infrastructure/docker/docker-compose.yml`:
1. Add a one-shot `provision-stream` service (image `natsio/nats-box:latest`) that creates the `HEITSI_EVENTS` JetStream stream before Debezium publishes, mirroring `scripts/e2e-cdc-check.sh:88-94` exactly. Without the stream, JetStream returns `503 No Responders` and Debezium dies.
2. Gate `debezium` on `provision-stream` completing successfully (preserving its existing postgres/nats/migrate gates).
3. Enable NATS monitoring with `-m 8222` so the existing healthcheck on `http://127.0.0.1:8222/healthz` actually passes, and upgrade `nats` dependency conditions from `service_started` to `service_healthy`.

Purpose: `docker compose up` should yield a CDC pipeline that stays up, with no manual nats-box step.
Output: Updated docker-compose.yml. No application/Go code changes.
</objective>

<execution_context>
@$HOME/.claude/gsd-core/workflows/execute-plan.md
@$HOME/.claude/gsd-core/templates/summary.md
</execution_context>

<context>
@.planning/STATE.md
@infrastructure/docker/docker-compose.yml
@scripts/e2e-cdc-check.sh
@services/device-gateway/broker/provision.go

Design note (STATE.md decision): "Go owns the HEITSI_EVENTS JetStream stream; Debezium sink create-stream=false to avoid subject-overlap." In PROD the gateway provisions the stream on boot via broker.Provision/EnsureStream. The DEV compose stack does NOT run the gateway as a service (only postgres, nats, debezium, migrate), so nothing creates the stream — hence the 503. Mirroring the e2e script's nats-box provisioning in compose is the accepted, documented DEV-ONLY substitute for the Go provisioner. A comment in the compose file must make this conscious choice explicit.

Stream config is identical across all three sources of truth (keep it that way):
- broker/provision.go: HEITSI_EVENTS, subjects telemetry.> + device.>, LimitsPolicy, FileStorage, 7d / 1GiB.
- e2e-cdc-check.sh:90-93: `nats stream add HEITSI_EVENTS --subjects 'telemetry.>' --subjects 'device.>' --storage file --retention limits --max-age 7d --max-bytes 1GB --discard old --dupe-window 2m --replicas 1 --defaults`.
</context>

<tasks>

<task type="auto">
  <name>Task 1: Add provision-stream one-shot service + gate Debezium on it</name>
  <files>infrastructure/docker/docker-compose.yml</files>
  <action>
Add a new one-shot service `provision-stream` (place it after the `migrate` service, before `debezium`). Use image `natsio/nats-box:latest`. Its command must run `nats --server nats://nats:4222 stream add HEITSI_EVENTS` with EXACTLY the flags from scripts/e2e-cdc-check.sh:90-93 — `--subjects 'telemetry.>' --subjects 'device.>' --storage file --retention limits --max-age 7d --max-bytes 1GB --discard old --dupe-window 2m --replicas 1 --defaults`. Make it idempotent on re-run: `nats stream add` exits non-zero when the stream already exists, so wrap the invocation so the container still exits 0 (e.g. run via `command: ["sh","-c","nats ... || true"]`, matching the e2e script's tolerance of "already exists"). Set `restart: "no"` so compose treats it as a true one-shot (same pattern as the existing `migrate` service). Gate it on nats via `depends_on: { nats: { condition: service_healthy } }` (service_healthy is correct here because Task 2 makes the nats healthcheck real).

Add a comment block above the service explaining this is a DEV-ONLY substitute for the Go provisioner: in prod the gateway owns HEITSI_EVENTS via broker.EnsureStream (Debezium sink create-stream=false), but the gateway is not a service in this compose stack, so this mirrors scripts/e2e-cdc-check.sh to create the stream before Debezium publishes (else JetStream returns 503 No Responders and Debezium exits).

Then update the existing `debezium` service: add `provision-stream: { condition: service_completed_successfully }` to its `depends_on`, preserving the existing postgres (service_healthy) and migrate (service_completed_successfully) conditions. Also change debezium's nats condition from `service_started` to `service_healthy` (the healthcheck becomes real in Task 2).

Do NOT modify any Go or application code. Keep the `migrate` service and its gating exactly as-is.
  </action>
  <verify>
    <automated>cd /home/tonny/heitsi/infrastructure/docker && docker compose config >/dev/null && grep -q 'provision-stream' docker-compose.yml && grep -q 'service_completed_successfully' docker-compose.yml</automated>
  </verify>
  <done>provision-stream service exists with the exact nats-box stream-add command (idempotent on re-run), gated on nats service_healthy; debezium depends_on includes provision-stream: service_completed_successfully with postgres/migrate gates preserved; `docker compose config` parses.</done>
</task>

<task type="auto">
  <name>Task 2: Enable NATS monitoring so the healthcheck passes</name>
  <files>infrastructure/docker/docker-compose.yml</files>
  <action>
Edit the `nats` service `command` from `["-js", "-sd", "/data"]` to add the monitoring port flag: `["-js", "-sd", "/data", "-m", "8222"]`. This makes `http://127.0.0.1:8222/healthz` respond, so the existing healthcheck (already probing 8222) passes instead of always falling back to the nc check. Update the inline comment on the nats service to reflect that monitoring is now enabled on 8222 (remove the "without it we probe the client port" framing, since -m is now set). Exposing 8222 in `ports` is optional and NOT required — do not add it unless trivial; the healthcheck runs inside the container against 127.0.0.1.

Confirm the `nats` dependency condition in the new `provision-stream` service (Task 1) is `service_healthy` — now justified because the healthcheck is real and confirms JetStream is actually serving before the stream-add runs.
  </action>
  <verify>
    <automated>cd /home/tonny/heitsi/infrastructure/docker && docker compose config >/dev/null && grep -Eq '"-m".*"8222"|-m.*8222' docker-compose.yml</automated>
  </verify>
  <done>nats command includes `-m 8222`; `docker compose config` parses; healthcheck on 8222 will now succeed; provision-stream and debezium both gate on nats service_healthy.</done>
</task>

</tasks>

<verification>
Automated (fast, no containers):
- `cd infrastructure/docker && docker compose config` exits 0 (valid YAML + schema).
- `grep -q 'provision-stream' docker-compose.yml` and `grep -q 'service_completed_successfully' docker-compose.yml`.
- nats command contains `-m 8222`.

Manual (documented, run once to confirm the fix end-to-end):
1. `cd infrastructure/docker && docker compose up -d --build`
2. `docker compose ps` — nats shows `(healthy)`; migrate and provision-stream show `Exited (0)`; debezium shows `Up`.
3. Confirm the stream exists: `docker run --rm --network docker_default natsio/nats-box:latest nats --server nats://nats:4222 stream info HEITSI_EVENTS` (network name is `<compose-dir>_default`, i.e. `docker_default`) — reports subjects telemetry.> and device.>.
4. `docker compose logs debezium --since 2m` — no `503 No Responders` / `Error Publishing`; connector stays up.
5. Idempotency: `docker compose up -d` again — provision-stream re-runs and still exits 0 despite the stream already existing.
</verification>

<success_criteria>
- docker compose config parses cleanly.
- A one-shot provision-stream service creates HEITSI_EVENTS (telemetry.> + device.>, file/limits/7d/1GiB/old/2m/1) and exits 0, idempotently.
- debezium gates on provision-stream (service_completed_successfully) plus its preserved postgres/migrate gates and the upgraded nats service_healthy gate.
- nats runs with -m 8222 and its healthcheck passes.
- A dev-only-vs-prod-Go-owned comment documents the stream-provisioning choice in the compose file.
- No Go/application code changed.
</success_criteria>

<output>
Create `.planning/quick/260621-ekz-add-a-one-shot-nats-box-service-to-compo/260621-ekz-SUMMARY.md` when done.
</output>
