"use server";

// lib/actions/subscriptions.ts — Subscription-assignment Server Action (ADMIN-04 / MGMT-05).
//
// assignSubscription POSTs ONLY to /admin/subscriptions. The portal does NOT touch the read model:
// the BFF writes the gateway source table AND emits the CDC outbox row in one tx, and CDC projects
// the change to read_model.tenant_subscription (T-08-20 — no read-model write from the portal).
// The token is resolved PER-REQUEST via auth() (T-08-19, no module-scoped token); the operator-only
// target_tenant_id override is forwarded verbatim and gated by the BFF (Pitfall 2).
//
// Write contract verified against services/device-gateway/api/routes.go mountAdminWriteRoutes
// + admin_subscription_handler.go (assignSubscriptionRequest):
//   - POST /admin/subscriptions  body {target_tenant_id?, plan_code}  (operator-only)
//
// plan_code is allow-list-validated server-side against subscription_plan.code (basic/pro/enterprise);
// an unknown code → 400 with the {fields:{plan_code}} envelope.

import { revalidatePath } from "next/cache";
import { auth } from "@/lib/auth";
import { bffFetch, type BffError } from "@/lib/bff";

/** The list route revalidated after a successful subscription assignment. */
const SUBSCRIPTIONS_PATH = "/subscriptions";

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

/**
 * assignSubscription — POST /admin/subscriptions with {plan_code} (+ target_tenant_id when an
 * operator targets a tenant). The action ONLY POSTs; the BFF owns the source write + CDC outbox emit
 * in one tx (no read-model write from the portal). On success the BFF returns {id, plan_code, status}.
 */
export async function assignSubscription(formData: FormData): Promise<ActionResult> {
  const planCode = String(formData.get("plan_code") ?? "").trim();
  const targetTenantId = (formData.get("target_tenant_id") as string | null) || undefined;

  const body: { plan_code: string; target_tenant_id?: string } = { plan_code: planCode };
  if (targetTenantId) body.target_tenant_id = targetTenantId;

  try {
    const token = await requireToken();
    await bffFetch("/admin/subscriptions", { token, method: "POST", body });
    revalidatePath(SUBSCRIPTIONS_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}
