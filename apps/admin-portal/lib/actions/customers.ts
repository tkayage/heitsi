"use server";

// lib/actions/customers.ts — Customers write Server Actions (ADMIN-02 / MGMT-01).
//
// Every mutation in the portal is a Server Action that resolves the user's access token
// PER-REQUEST via auth() and forwards it through the lib/bff.ts chokepoint to the Phase-7
// /admin/customers* write endpoints. The UI issues NO direct read-model writes (threat
// T-08-16); the token is never a module-scoped variable (threat T-08-15); and the portal
// never derives a tenant — the operator-only target_tenant_id override is passed through
// verbatim and gated by the BFF's resolveTargetTenant (threat T-08-17 / Pitfall 2).
//
// Write contract verified against services/device-gateway/api/routes.go mountAdminWriteRoutes
// + admin_common.go DTOs:
//   - POST  /admin/customers                  body {target_tenant_id?, name}    (operator-only)
//   - PATCH /admin/customers/{id}             body {name}  (?target_tenant_id=)  (operator-only)
//   - POST  /admin/customers/{id}/deactivate  no body      (?target_tenant_id=)  (operator-only)
//
// For the path-addressed (update/deactivate) routes the operator override rides the query
// string (targetTenantFromQuery); for create it rides the body DTO — matching the Go handlers.

import { revalidatePath } from "next/cache";
import { bffFetch } from "@/lib/bff";
import {
  type ActionResult,
  requireToken,
  toActionError,
  withTargetTenant,
  validateTargetTenant,
} from "@/lib/actions/_shared";

export type { ActionResult };

/** The list route revalidated after a successful customer mutation. */
const CUSTOMERS_PATH = "/customers";

/**
 * createCustomer — POST /admin/customers with {name} (+ target_tenant_id when an operator
 * targets a tenant). Operator-only at the BFF; the portal forwards the token + override only.
 */
export async function createCustomer(formData: FormData): Promise<ActionResult> {
  const name = String(formData.get("name") ?? "").trim();
  const targetTenantId = (formData.get("target_tenant_id") as string | null) || undefined;

  const invalidTenant = validateTargetTenant(targetTenantId);
  if (invalidTenant) return invalidTenant;

  const body: { name: string; target_tenant_id?: string } = { name };
  if (targetTenantId) body.target_tenant_id = targetTenantId;

  try {
    const token = await requireToken();
    await bffFetch("/admin/customers", { token, method: "POST", body });
    revalidatePath(CUSTOMERS_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}

/**
 * updateCustomer — PATCH /admin/customers/{id} with {name}. The operator override rides
 * the query string (targetTenantFromQuery on the Go side).
 */
export async function updateCustomer(formData: FormData): Promise<ActionResult> {
  const id = String(formData.get("id") ?? "");
  const name = String(formData.get("name") ?? "").trim();
  const targetTenantId = (formData.get("target_tenant_id") as string | null) || undefined;

  const invalidTenant = validateTargetTenant(targetTenantId);
  if (invalidTenant) return invalidTenant;

  try {
    const token = await requireToken();
    await bffFetch(withTargetTenant(`/admin/customers/${id}`, targetTenantId), {
      token,
      method: "PATCH",
      body: { name },
    });
    revalidatePath(CUSTOMERS_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}

/**
 * deactivateCustomer — POST /admin/customers/{id}/deactivate (soft-deactivate, no body).
 * The destructive confirm in the UI gates this; the BFF flips status to 'inactive'.
 */
export async function deactivateCustomer(formData: FormData): Promise<ActionResult> {
  const id = String(formData.get("id") ?? "");
  const targetTenantId = (formData.get("target_tenant_id") as string | null) || undefined;

  const invalidTenant = validateTargetTenant(targetTenantId);
  if (invalidTenant) return invalidTenant;

  try {
    const token = await requireToken();
    await bffFetch(
      withTargetTenant(`/admin/customers/${id}/deactivate`, targetTenantId),
      { token, method: "POST" },
    );
    revalidatePath(CUSTOMERS_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}
