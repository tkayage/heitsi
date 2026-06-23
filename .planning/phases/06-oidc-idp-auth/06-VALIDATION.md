---
phase: 06
slug: oidc-idp-auth
status: approved
nyquist_compliant: true
wave_0_complete: false
created: 2026-06-23
---

# Phase 06 — Validation Strategy

> Per-phase validation contract for feedback sampling during execution.

---

## Test Infrastructure

| Property | Value |
|----------|-------|
| **Framework** | Go `testing` + `stretchr/testify` + `testcontainers-go` (Postgres) — existing infra in `internal/testsupport` |
| **Config file** | none (standard `go test`); testcontainers via `internal/testsupport.StartPostgres`/`Migrate` |
| **Quick run command** | `cd services/device-gateway && go test ./api/... -short -count=1` |
| **Full suite command** | `cd services/device-gateway && go test ./... -count=1` |
| **Estimated runtime** | ~5s quick (mock-JWKS crypto cases, no containers); ~60-90s full (testcontainers two-tenant proof) |

---

## Sampling Rate

- **After every task commit:** Run `go test ./api/... -short -count=1` (and `go build ./...` for wiring tasks)
- **After every plan wave:** Run `go test ./... -count=1` (includes the testcontainers real-token isolation proof)
- **Before `/gsd-verify-work`:** Full suite must be green
- **Max feedback latency:** ~5s (quick) / ~90s (full)

---

## Per-Task Verification Map

| Task ID | Plan | Wave | Requirement | Threat Ref | Secure Behavior | Test Type | Automated Command | File Exists | Status |
|---------|------|------|-------------|------------|-----------------|-----------|-------------------|-------------|--------|
| 06-01-01 | 01 | 1 | AUTH-05 | T-06-02 | role CHECK = operator\|tenant-admin\|viewer; migration reversible | schema (goose round-trip) | `go test ./db/... -run Migrat -count=1` | ✅ exists (db schema test) | ⬜ pending |
| 06-01-02 | 01 | 1 | AUTH-03 | T-06-01 | org→tenant lookup is the sole tenant source; miss = fail closed | build/typecheck | `sqlc generate && go build ./db/...` | ✅ existing toolchain | ⬜ pending |
| 06-02-01 | 02 | 2 | AUTH-02 | T-06-04/05/10 | verify-before-claim; tenant only from signed org claim; no token logging | build/vet | `go build ./api/... && go vet ./api/` | ✅ existing | ⬜ pending |
| 06-02-02 | 02 | 2 | AUTH-02/03/04 | T-06-04/05/06/07 | forged→reject, expired→reject, rotation→survive, unmapped→fail closed, cross-tenant→404 | unit (mock JWKS) + integration (testcontainers) | `go test ./api/... -run 'OIDCAuthenticator\|TestBFFTenantIsolation_OIDC' -count=1` | ❌ Wave 0 (new file + extend bff_isolation_test.go) | ⬜ pending |
| 06-02-03 | 02 | 2 | AUTH-05 | T-06-09 | tenant-admin admitted, viewer denied; vocabulary consistent | unit (route stack) | `go test ./api/... -count=1` | ✅ extend middleware_test.go + handler tests | ⬜ pending |
| 06-03-01 | 03 | 3 | AUTH-02/04 | T-06-11 | AUTH_MODE=oidc fails closed on discovery error; default header preserved | build/vet | `go build ./cmd/... && go vet ./cmd/...` | ✅ existing | ⬜ pending |
| 06-03-02 | 03 | 3 | AUTH-01 | T-06-SC/12 | concrete-tag IdP; masterkey not committed; reproducible bootstrap | compose validate | `cd infrastructure/docker && docker compose config` | ✅ existing compose | ⬜ pending |
| 06-03-2b | 03 | 3 | AUTH-01/02 | T-06-SC | image-tag legitimacy + real-token A1/A2/A3 spike | human-check (blocking) | manual (see checkpoint) | n/a | ⬜ pending |
| 06-03-03 | 03 | 3 | AUTH-02 | — | auth surface documented (DoD) | grep | `grep -c 'AUTH_MODE' services/device-gateway/README.md` | ✅ README exists | ⬜ pending |

*Status: ⬜ pending · ✅ green · ❌ red · ⚠️ flaky*

---

## Wave 0 Requirements

The mock-JWKS token-minting harness and the OIDC test cases do not yet exist — they are created as the FIRST work in Plan 02 Task 2 (before / alongside the authenticator), satisfying the Nyquist contract:

- [ ] `api/oidc_authenticator_test.go` — mock-JWKS harness (RSA keypair + httptest issuer/JWKS + real `oidc.NewProvider`) + cases: `_ForgedSig`, `_Expiry`, `_Rotation` (AUTH-02/04), `_Valid`/`_UnmappedTenant` via container (AUTH-02/03)
- [ ] Extend `api/bff_isolation_test.go` — `TestBFFTenantIsolation_OIDC`: two-tenant proof driven by REAL minted tokens through the OIDC authenticator + seeded `idp_org_map` rows (AUTH-03)
- [ ] Extend `api/middleware_test.go` + handler tests — RequireRole + role headers under the new `operator|tenant-admin|viewer` vocabulary (AUTH-05)
- [ ] Shared RS256 mint + JWKS-serve test helper (golang-jwt v5 — first direct use) lives in `oidc_authenticator_test.go`

Existing infrastructure (testcontainers Postgres, `internal/testsupport`, the goose migration round-trip test) covers the schema and wiring tasks.

---

## Manual-Only Verifications

| Behavior | Requirement | Why Manual | Test Instructions |
|----------|-------------|------------|-------------------|
| Zitadel image tag is a real current v4 release (supply-chain gate) | AUTH-01 | Pulling/verifying a third-party image tag is an external, human-judgment gate (T-06-SC, not auto-approvable) | Plan 03 checkpoint step 1: visit zitadel releases / `docker pull` the pinned tag |
| Real Zitadel access token is a JWT carrying the resource-owner org claim + nested project-roles (A1/A2/A3) | AUTH-01/02 | Requires a running IdP + a real issued token; the mock-JWKS tests prove the verify path but cannot prove Zitadel's actual claim shape | Plan 03 checkpoint step 3: decode one real token, confirm JWT + claim names/shape |

The deployed-portal end-to-end login (browser → session cookie) is OUT OF SCOPE for Phase 6 (Phases 8/9); Phase 6's automated tests prove the Go-side verification path fully.

---

## Validation Sign-Off

- [x] All tasks have `<automated>` verify or a Wave 0 dependency (the one human-check task is the legitimately-manual supply-chain + real-token gate)
- [x] Sampling continuity: no 3 consecutive tasks without automated verify
- [x] Wave 0 covers all MISSING references (the OIDC test harness + cases)
- [x] No watch-mode flags
- [x] Feedback latency < 90s (full) / < 5s (quick)
- [x] `nyquist_compliant: true` set in frontmatter

**Approval:** approved 2026-06-23
