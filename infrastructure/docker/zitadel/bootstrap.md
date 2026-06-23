# Zitadel IdP bootstrap (Phase 6 — AUTH-01)

Reproducible setup for the self-hosted Zitadel OIDC IdP that issues the JWT access
tokens the three heitsi BFFs verify when `AUTH_MODE=oidc`. The instance, the first
Organization, the `heitsi-platform` project, the `operator | tenant-admin | viewer`
roles, and the `heitsi-bff` OIDC application (**Auth Token Type = JWT**) are declared
in [`init-steps.yaml`](./init-steps.yaml) and applied idempotently by
`start-from-init`. This file documents the operator-only steps that Zitadel's
first-instance config cannot express: the masterkey, the SECOND Organization, the
`gateway.idp_org_map` rows, and the issuer/audience values to export.

> Why a separate Postgres (`zitadel-db`)? Zitadel v4 is PostgreSQL-only. Its schema
> is kept off the heitsi gateway DB so the gateway's CDC/RLS surface is unaffected.

---

## 1. Generate the masterkey (32 chars, from your secret store — NEVER commit it)

`ZITADEL_MASTERKEY` must be **exactly 32 characters**. Once set it **cannot be
changed** without losing all data Zitadel encrypted with it (client secrets, signing
keys). Generate once and store in your secret manager:

```bash
export ZITADEL_MASTERKEY="$(openssl rand -base64 24 | head -c 32)"
echo "$ZITADEL_MASTERKEY" | wc -c   # must print 33 (32 chars + newline)
```

The compose file references it as `${ZITADEL_MASTERKEY}` — it is never a literal in
`docker-compose.yml`.

## 2. Bring the IdP up

From `infrastructure/docker/` (with `ZITADEL_MASTERKEY` exported):

```bash
docker compose up -d zitadel-db zitadel
docker compose logs -f zitadel        # wait for "server is listening" / ready
```

The console is then reachable at <http://localhost:8080/ui/console>. Sign in as the
bootstrap admin from `init-steps.yaml`:

- Username: `admin@heitsi.local` (or `admin`)
- Password: `Heitsi-Admin-1!` — **you will be forced to change it on first login.**

Confirm the bootstrap created the `heitsi-platform` project, the three roles
(`operator`, `tenant-admin`, `viewer`), and the `heitsi-bff` application whose
**Token Type is JWT** (Project → Applications → heitsi-bff → Token Settings →
*Auth Token Type = JWT*). If it is not JWT, the access token would be opaque and
go-oidc could not verify it locally (Pitfall 1) — fix it here.

## 3. Create the SECOND Organization (the two-tenant fail-closed test needs two real orgs)

Zitadel's first-instance config declares only ONE org (`heitsi-tenant-a`). Create the
second org in the console (Organizations → **+ New** → name `heitsi-tenant-b`), or via
the Management API with an admin PAT:

```bash
# Console steps are simplest; API equivalent for reproducibility:
curl -sS -X POST "http://localhost:8080/management/v1/orgs" \
  -H "Authorization: Bearer ${ZITADEL_ADMIN_PAT}" \
  -H "Content-Type: application/json" \
  -d '{"name":"heitsi-tenant-b"}'   # 409/already-exists is tolerated (idempotent in spirit)
```

Record **each org id** (Organizations list → the org → its resource id). These are the
`urn:zitadel:iam:user:resourceowner:id` claim values the BFF maps to a tenant.

## 4. Seed the `gateway.idp_org_map` rows (org id → heitsi tenant_id)

The OIDCAuthenticator derives `tenant_id` SOLELY from the signed resource-owner org
claim via `gateway.idp_org_map` (a miss fails closed → 403). For each Zitadel org,
insert one mapping row (matching the two tenant ids the Plan-02 two-tenant isolation
test / dev login uses). Run against the heitsi gateway DB as the owner:

```sql
-- Replace the org ids with the real Zitadel resource ids from step 3, and the
-- tenant_ids with the heitsi tenants they represent. ON CONFLICT keeps it idempotent.
INSERT INTO gateway.idp_org_map (idp_org_id, tenant_id) VALUES
  ('<zitadel-org-id-tenant-a>', '<heitsi-tenant-a-uuid>'),
  ('<zitadel-org-id-tenant-b>', '<heitsi-tenant-b-uuid>')
ON CONFLICT (idp_org_id) DO NOTHING;
```

> Record the exact org ids ↔ tenant_id pairs you used in the Plan-06-03 SUMMARY so the
> two-tenant test is reproducible.

## 5. Export the issuer + audience for the BFFs

- `OIDC_ISSUER` = the Zitadel discovery base URL = `http://localhost:8080` in dev
  (the BFF appends `/.well-known/openid-configuration`). In deploy it is the public
  HTTPS URL of the instance.
- `OIDC_AUDIENCE` = the `heitsi-bff` application's **client id** (Project →
  Applications → heitsi-bff → *Client ID*). The verifier enforces this as `aud`
  (`provider.Verifier(&oidc.Config{ClientID: OIDC_AUDIENCE})` — `SkipClientIDCheck`
  is never set), so it MUST match what Plan 02's verifier expects (see
  `06-02-SUMMARY.md`: the harness pinned `heitsi-bff`).

Flip a deployed BFF to real auth with:

```bash
AUTH_MODE=oidc OIDC_ISSUER=http://localhost:8080 OIDC_AUDIENCE=<heitsi-bff-client-id>
```

## 6. One-real-token spike (validates research assumptions A1/A2/A3)

Obtain ONE real access token for a test user (client-credentials grant, or a token
issued from the console), then decode the payload:

```bash
echo "<jwt>" | cut -d. -f2 | base64 -d 2>/dev/null | python3 -m json.tool
```

Confirm:

- **A1** — the token is a **JWT** (three dot-separated segments, decodable), not an
  opaque string (Auth Token Type = JWT worked).
- **A2** — the claim `urn:zitadel:iam:user:resourceowner:id` is present and equals the
  owning org id (the value `idp_org_map` maps to a tenant).
- **A3** — the claim `urn:zitadel:iam:org:project:roles` is a **nested object** keyed
  by role name (`map[string]map[string]string`), matching what `mapRole` flattens.

If any differ, record the actual shape in the SUMMARY so the Plan-02 claim struct /
`mapRole` can be adjusted in a follow-up gap-closure edit.
