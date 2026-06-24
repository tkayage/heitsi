"use server";

// lib/actions/users.ts — Users & Roles write Server Actions (ADMIN-05 / MGMT-06).
//
// Like customers.ts: every mutation resolves the user's access token PER-REQUEST via auth()
// and forwards it through lib/bff.ts to the Phase-7 /admin/users* write endpoints. No direct
// read-model writes (T-08-16); no module-scoped token (T-08-15); the operator-only
// target_tenant_id override is forwarded verbatim and gated by the BFF (T-08-17 / Pitfall 2).
//
// Write contract verified against services/device-gateway/api/routes.go mountAdminWriteRoutes
// + admin_common.go DTOs:
//   - POST  /admin/users        body {target_tenant_id?, email, role}   (operator OR tenant-admin)
//   - PATCH /admin/users/{id}    body {role}  (?target_tenant_id=)        (operator OR tenant-admin)
//
// NOTE: there is NO remove/delete-user route in the Phase-7 write API (only create + role
// PATCH exist — see routes.go mountAdminWriteRoutes). Per the plan's explicit "verify each
// path/method/body against routes.go … do NOT guess", a removeUser action is intentionally
// NOT implemented here — fabricating a non-existent endpoint would violate the write contract.
// The UI surfaces invite + role-change only; remove is out of scope until the backend ships
// the route. Documented as a deviation in the plan SUMMARY.

import { revalidatePath } from "next/cache";
import { auth } from "@/lib/auth";
import { bffFetch, type BffError } from "@/lib/bff";

/** The list route revalidated after a successful user mutation. */
const USERS_PATH = "/users";

/** The server-side role vocabulary (mirrors admin_common.go allowedUserRoles). */
export type UserRole = "operator" | "tenant-admin" | "viewer";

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
 * inviteUser — POST /admin/users with {email, role} (+ target_tenant_id when an operator
 * targets a tenant). The BFF mints the row + role (allow-list validated server-side).
 */
export async function inviteUser(formData: FormData): Promise<ActionResult> {
  const email = String(formData.get("email") ?? "").trim();
  const role = String(formData.get("role") ?? "") as UserRole;
  const targetTenantId = (formData.get("target_tenant_id") as string | null) || undefined;

  const body: { email: string; role: string; target_tenant_id?: string } = { email, role };
  if (targetTenantId) body.target_tenant_id = targetTenantId;

  try {
    const token = await requireToken();
    await bffFetch("/admin/users", { token, method: "POST", body });
    revalidatePath(USERS_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}

/**
 * updateUserRole — PATCH /admin/users/{id} with {role}. The operator override rides the
 * query string (targetTenantFromQuery on the Go side); a tenant-admin is pinned to its own.
 */
export async function updateUserRole(formData: FormData): Promise<ActionResult> {
  const id = String(formData.get("id") ?? "");
  const role = String(formData.get("role") ?? "") as UserRole;
  const targetTenantId = (formData.get("target_tenant_id") as string | null) || undefined;

  try {
    const token = await requireToken();
    await bffFetch(withTargetTenant(`/admin/users/${id}`, targetTenantId), {
      token,
      method: "PATCH",
      body: { role },
    });
    revalidatePath(USERS_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}
