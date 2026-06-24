"use server";

// lib/actions/devices.ts — Devices write Server Actions (ADMIN-03 / MGMT-04).
//
// Device Onboarding is THE link that makes a real MC105 appear in tracking: registerDevice by
// globally-unique serial, then bindDevice to a vehicle. Every mutation resolves the user's access
// token PER-REQUEST via auth() and forwards it through lib/bff.ts to the Phase-7 /admin/devices*
// write endpoints. No direct read-model writes (T-08-20); no module-scoped token (T-08-19); the
// portal forwards the signed token only — the BFF's resolveTargetTenant + tenant-scoped bind enforce
// isolation, so a device can never be bound to a foreign tenant's vehicle (T-08-22 / Pitfall 2).
//
// Write contract verified against services/device-gateway/api/routes.go mountAdminWriteRoutes,
// admin_common.go DTOs, and admin_device_handler.go:
//   - POST /admin/devices              body {target_tenant_id?, serial}  (operator-only)
//   - POST /admin/devices/{id}/bind    body {vehicle_id}  (?target_tenant_id=)  (operator OR tenant-admin)
//   - POST /admin/devices/{id}/unbind  no body            (?target_tenant_id=)  (operator OR tenant-admin)
//   - POST /admin/devices/{id}/deactivate  no body        (?target_tenant_id=)  (operator-only)
//
// register/bind are the onboarding flow; the BFF returns a bind-conflict / serial-already-registered
// error via the {error,code} envelope (409 → the UI surfaces the bind-conflict copy).

import { revalidatePath } from "next/cache";
import { auth } from "@/lib/auth";
import { bffFetch, type BffError } from "@/lib/bff";

/** The list route revalidated after a successful device mutation. */
const DEVICES_PATH = "/devices";

export type ActionResult =
  | { ok: true }
  | { ok: false; error: string; code?: string; fields?: Record<string, string> };

/**
 * registerDevice returns the new device id on success so the onboarding stepper can carry it
 * into the bind step without a re-fetch.
 */
export type RegisterResult =
  | { ok: true; id: string }
  | { ok: false; error: string; code?: string; fields?: Record<string, string> };

async function requireToken(): Promise<string> {
  const session = await auth();
  const token = session?.accessToken;
  if (!token) throw new Error("unauthenticated");
  return token;
}

function toActionError(err: unknown): { ok: false; error: string; code?: string; fields?: Record<string, string> } {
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
 * registerDevice — POST /admin/devices with {serial} (+ target_tenant_id when an operator targets
 * a tenant). Operator-only at the BFF. Registration is idempotent on the globally-unique serial;
 * a duplicate serial → 409 (the BFF returns "serial already registered"). Returns the new id so the
 * onboarding stepper can bind it next.
 */
export async function registerDevice(formData: FormData): Promise<RegisterResult> {
  const serial = String(formData.get("serial") ?? "").trim();
  const targetTenantId = (formData.get("target_tenant_id") as string | null) || undefined;

  const body: { serial: string; target_tenant_id?: string } = { serial };
  if (targetTenantId) body.target_tenant_id = targetTenantId;

  try {
    const token = await requireToken();
    const res = await bffFetch<{ id: string }>("/admin/devices", {
      token,
      method: "POST",
      body,
    });
    revalidatePath(DEVICES_PATH);
    return { ok: true, id: res.id };
  } catch (err) {
    return toActionError(err);
  }
}

/**
 * bindDevice — POST /admin/devices/{id}/bind with {vehicle_id}. The operator override rides the
 * query string. This is the MC105→tracking link: once bound, the serial resolves to the tenant's
 * vehicle. A serial already bound elsewhere / unknown device → the BFF returns the conflict envelope
 * which the onboarding UI renders as the bind-conflict copy.
 */
export async function bindDevice(formData: FormData): Promise<ActionResult> {
  const id = String(formData.get("id") ?? "");
  const vehicleId = String(formData.get("vehicle_id") ?? "").trim();
  const targetTenantId = (formData.get("target_tenant_id") as string | null) || undefined;

  try {
    const token = await requireToken();
    await bffFetch(withTargetTenant(`/admin/devices/${id}/bind`, targetTenantId), {
      token,
      method: "POST",
      body: { vehicle_id: vehicleId },
    });
    revalidatePath(DEVICES_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}

/**
 * unbindDevice — POST /admin/devices/{id}/unbind (no body). The operator override rides the query
 * string. Clears vehicle_id so the device stops appearing in tracking until rebound.
 */
export async function unbindDevice(formData: FormData): Promise<ActionResult> {
  const id = String(formData.get("id") ?? "");
  const targetTenantId = (formData.get("target_tenant_id") as string | null) || undefined;

  try {
    const token = await requireToken();
    await bffFetch(withTargetTenant(`/admin/devices/${id}/unbind`, targetTenantId), {
      token,
      method: "POST",
    });
    revalidatePath(DEVICES_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}

/**
 * deactivateDevice — POST /admin/devices/{id}/deactivate (no body, operator-only at the BFF).
 * Soft-deactivate (status→'inactive'), never delete. The operator override rides the query string.
 */
export async function deactivateDevice(formData: FormData): Promise<ActionResult> {
  const id = String(formData.get("id") ?? "");
  const targetTenantId = (formData.get("target_tenant_id") as string | null) || undefined;

  try {
    const token = await requireToken();
    await bffFetch(withTargetTenant(`/admin/devices/${id}/deactivate`, targetTenantId), {
      token,
      method: "POST",
    });
    revalidatePath(DEVICES_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}
