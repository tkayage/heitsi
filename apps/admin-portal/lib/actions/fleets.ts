"use server";

// lib/actions/fleets.ts — Fleets write Server Actions (ADMIN-03 / MGMT-02).
//
// Like customers.ts / users.ts: every mutation resolves the user's access token PER-REQUEST
// via auth() and forwards it through the lib/bff.ts chokepoint to the Phase-7 /admin/fleets*
// write endpoints. No direct read-model writes (T-08-20); no module-scoped token (T-08-19);
// the operator-only target_tenant_id override is forwarded verbatim and gated by the BFF
// (T-08-22 / Pitfall 2) — the portal never derives a tenant.
//
// Write contract verified against services/device-gateway/api/routes.go mountAdminWriteRoutes
// + admin_common.go DTOs:
//   - POST  /admin/fleets        body {target_tenant_id?, customer_id, name}  (operator OR tenant-admin)
//   - PATCH /admin/fleets/{id}    body {name}  (?target_tenant_id=)             (operator OR tenant-admin)
//
// NOTE: there is NO delete/deactivate-fleet route in the Phase-7 write API (only POST create +
// PATCH update exist — see routes.go mountAdminWriteRoutes). Per the plan's explicit "verify each
// path/method/body against routes.go … do NOT guess" and the 08-04 precedent (removeUser), a
// deleteFleet action is intentionally NOT implemented — fabricating a non-existent endpoint would
// violate the write contract. Documented as a deviation in the plan SUMMARY.

import { revalidatePath } from "next/cache";
import { auth } from "@/lib/auth";
import { bffFetch, type BffError } from "@/lib/bff";

/** The list route revalidated after a successful fleet mutation. */
const FLEETS_PATH = "/fleets";

export type ActionResult =
  | { ok: true }
  | { ok: false; error: string; code?: string; fields?: Record<string, string> };

/** Resolve the logged-in user's access token per-request. Never a module variable. */
async function requireToken(): Promise<string> {
  const session = await auth();
  const token = session?.accessToken;
  if (!token) throw new Error("unauthenticated");
  return token;
}

/** Normalize a thrown BffFetchError into the field-level ActionResult the form renders. */
function toActionError(err: unknown): ActionResult {
  const bff = (err as { bff?: BffError })?.bff;
  if (bff) {
    return { ok: false, error: bff.error, code: bff.code, fields: bff.fields };
  }
  const message = err instanceof Error ? err.message : "Something went wrong";
  return { ok: false, error: message };
}

/** Append the operator override as ?target_tenant_id= on a path-addressed route. */
function withTargetTenant(path: string, targetTenantId?: string | null): string {
  if (!targetTenantId) return path;
  const sep = path.includes("?") ? "&" : "?";
  return `${path}${sep}target_tenant_id=${encodeURIComponent(targetTenantId)}`;
}

/**
 * createFleet — POST /admin/fleets with {customer_id, name} (+ target_tenant_id when an operator
 * targets a tenant). customer_id is the in-tenant parent (composite FK customer_id+tenant_id).
 */
export async function createFleet(formData: FormData): Promise<ActionResult> {
  const customerId = String(formData.get("customer_id") ?? "").trim();
  const name = String(formData.get("name") ?? "").trim();
  const targetTenantId = (formData.get("target_tenant_id") as string | null) || undefined;

  const body: { customer_id: string; name: string; target_tenant_id?: string } = {
    customer_id: customerId,
    name,
  };
  if (targetTenantId) body.target_tenant_id = targetTenantId;

  try {
    const token = await requireToken();
    await bffFetch("/admin/fleets", { token, method: "POST", body });
    revalidatePath(FLEETS_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}

/**
 * updateFleet — PATCH /admin/fleets/{id} with {name}. The operator override rides the query
 * string (targetTenantFromQuery on the Go side); a tenant-admin is pinned to its own tenant.
 */
export async function updateFleet(formData: FormData): Promise<ActionResult> {
  const id = String(formData.get("id") ?? "");
  const name = String(formData.get("name") ?? "").trim();
  const targetTenantId = (formData.get("target_tenant_id") as string | null) || undefined;

  try {
    const token = await requireToken();
    await bffFetch(withTargetTenant(`/admin/fleets/${id}`, targetTenantId), {
      token,
      method: "PATCH",
      body: { name },
    });
    revalidatePath(FLEETS_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}
