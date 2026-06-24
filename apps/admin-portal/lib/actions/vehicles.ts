"use server";

// lib/actions/vehicles.ts — Vehicles write Server Actions (ADMIN-03 / MGMT-03).
//
// Like customers.ts / users.ts: every mutation resolves the user's access token PER-REQUEST
// via auth() and forwards it through the lib/bff.ts chokepoint to the Phase-7 /admin/vehicles*
// write endpoints. No direct read-model writes (T-08-20); no module-scoped token (T-08-19);
// the operator-only target_tenant_id override is forwarded verbatim and gated by the BFF
// (T-08-22 / Pitfall 2).
//
// Write contract verified against services/device-gateway/api/routes.go mountAdminWriteRoutes
// + admin_common.go DTOs:
//   - POST  /admin/vehicles        body {target_tenant_id?, fleet_id?, plate?}  (operator OR tenant-admin)
//   - PATCH /admin/vehicles/{id}    body {fleet_id?, plate?}  (?target_tenant_id=) (operator OR tenant-admin)
//
// fleet_id + plate are both OPTIONAL on the Go DTO (createVehicleRequest{FleetID *string, Plate *string});
// they are sent only when provided so the BFF leaves an unset field as NULL rather than coercing "".
//
// NOTE: there is NO delete-vehicle route in the Phase-7 write API (only POST create + PATCH update —
// see routes.go). Per the plan's "verify against routes.go … do NOT guess" + the 08-04 precedent,
// a deleteVehicle action is intentionally NOT implemented. Documented as a deviation in the SUMMARY.

import { revalidatePath } from "next/cache";
import { auth } from "@/lib/auth";
import { bffFetch, type BffError } from "@/lib/bff";

/** The list route revalidated after a successful vehicle mutation. */
const VEHICLES_PATH = "/vehicles";

export type ActionResult =
  | { ok: true }
  | { ok: false; error: string; code?: string; fields?: Record<string, string> };

async function requireToken(): Promise<string> {
  const session = await auth();
  const token = session?.accessToken;
  if (!token) throw new Error("unauthenticated");
  return token;
}

function toActionError(err: unknown): ActionResult {
  const bff = (err as { bff?: BffError })?.bff;
  if (bff) {
    return { ok: false, error: bff.error, code: bff.code, fields: bff.fields };
  }
  const message = err instanceof Error ? err.message : "Something went wrong";
  return { ok: false, error: message };
}

function withTargetTenant(path: string, targetTenantId?: string | null): string {
  if (!targetTenantId) return path;
  const sep = path.includes("?") ? "&" : "?";
  return `${path}${sep}target_tenant_id=${encodeURIComponent(targetTenantId)}`;
}

/**
 * createVehicle — POST /admin/vehicles with {fleet_id?, plate?} (+ target_tenant_id when an
 * operator targets a tenant). Both fleet_id and plate are optional; only provided fields are sent.
 */
export async function createVehicle(formData: FormData): Promise<ActionResult> {
  const fleetId = (String(formData.get("fleet_id") ?? "").trim()) || undefined;
  const plate = (String(formData.get("plate") ?? "").trim()) || undefined;
  const targetTenantId = (formData.get("target_tenant_id") as string | null) || undefined;

  const body: { fleet_id?: string; plate?: string; target_tenant_id?: string } = {};
  if (fleetId) body.fleet_id = fleetId;
  if (plate) body.plate = plate;
  if (targetTenantId) body.target_tenant_id = targetTenantId;

  try {
    const token = await requireToken();
    await bffFetch("/admin/vehicles", { token, method: "POST", body });
    revalidatePath(VEHICLES_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}

/**
 * updateVehicle — PATCH /admin/vehicles/{id} with {fleet_id?, plate?}. The operator override
 * rides the query string; only provided fields are sent.
 */
export async function updateVehicle(formData: FormData): Promise<ActionResult> {
  const id = String(formData.get("id") ?? "");
  const fleetId = (String(formData.get("fleet_id") ?? "").trim()) || undefined;
  const plate = (String(formData.get("plate") ?? "").trim()) || undefined;
  const targetTenantId = (formData.get("target_tenant_id") as string | null) || undefined;

  const body: { fleet_id?: string; plate?: string } = {};
  if (fleetId) body.fleet_id = fleetId;
  if (plate) body.plate = plate;

  try {
    const token = await requireToken();
    await bffFetch(withTargetTenant(`/admin/vehicles/${id}`, targetTenantId), {
      token,
      method: "PATCH",
      body,
    });
    revalidatePath(VEHICLES_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}
