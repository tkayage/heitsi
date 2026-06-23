---
status: testing
phase: 06-oidc-idp-auth
source: [06-VERIFICATION.md]
started: 2026-06-23T22:10:00Z
updated: 2026-06-23T22:10:00Z
---

## Current Test

number: 1
name: One-real-token A1/A2/A3 spike against live Zitadel
expected: |
  (A1) the access token is a JWT (three dot-separated decodable segments), not opaque — confirms Auth Token Type = JWT took effect;
  (A2) claim urn:zitadel:iam:user:resourceowner:id is present and equals the owning org id;
  (A3) claim urn:zitadel:iam:org:project:roles is a nested object keyed by role name (map[string]map[string]string).
  If any diverge, adjust the Plan-02 claim struct / mapRole before flipping AUTH_MODE=oidc.
awaiting: user response

## Tests

### 1. One-real-token A1/A2/A3 spike against live Zitadel
expected: Bring up zitadel + zitadel-db with a 32-char ZITADEL_MASTERKEY (infrastructure/docker/zitadel/bootstrap.md step 6), complete the bootstrap, issue ONE real access token for a test user, decode it, and confirm A1 (JWT not opaque), A2 (resourceowner org id), A3 (nested project-roles map). The Go verify path is proven against a mock JWKS IdP; this confirms Zitadel's actual emitted claim shape.
result: [pending — deferred at the T-06-SC blocking-human checkpoint; run before flipping any deployed BFF to AUTH_MODE=oidc]

### 2. Phase 6 SC1/SC4 browser-session halves (portal login)
expected: A portal user logs in, receives a server-side SSR session backed by an HttpOnly cookie, can log out, and refresh-token rotation occurs silently; the portal forwards a Bearer token to the Go BFF (the BFF half is already proven).
result: [pending — intentionally OUT OF SCOPE for Phase 6; actionable closure is in Phases 8/9 per 06-CONTEXT.md. Listed for traceability only.]

## Summary

total: 2
passed: 0
issues: 0
pending: 2
skipped: 0
blocked: 0

## Gaps
