"use server";

// lib/actions/alerts.ts — Alert acknowledgement Server Actions (PORTAL-03).
//
// This is the ONLY write path in the customer portal. Every other surface is a read. acknowledgeAlert
// resolves the logged-in user's access token PER-REQUEST via auth() (never a module variable — T-09-15)
// and forwards it through lib/bff.ts to POST /alerts/{id}/ack — never a service/god-mode token (T-09-18).
// The customer-bff's RequireRole + WithTenant gate the write, so a customer can never ack another
// tenant's alert (the portal self-authorizes nothing).
//
// Write contract verified against services/device-gateway/api/routes.go mountAlertRoutes (~299-306) and
// alert_handler.go AcknowledgeAlert:
//   - POST /alerts/{id}/ack   (no body)   tenant-admin OR operator
//   The BFF exposes NO bulk-ack route — so acknowledgeAll iterates per open-alert id, calling the same
//   per-row POST for each. Do NOT fabricate a bulk route (precedent: Phase-8 removeUser).
//
// The {id} is parsed/validated as a UUID BEFORE the network call (T-09-19); a bad id returns an
// ActionError with no request issued. A BFF {error,code,fields} envelope surfaces via toActionError.

import { revalidatePath } from "next/cache";
import { bffFetch } from "@/lib/bff";
import {
  type ActionResult,
  requireToken,
  toActionError,
} from "@/lib/actions/_shared";

export type { ActionResult };

/** The alert-inbox list route revalidated after a successful ack so the row flips to its Ack badge. */
const ALERTS_PATH = "/alerts";

// RFC-4122 canonical UUID matcher. The alert id is a uuid (read_model.alert.id); validating it client-
// side before the call mirrors the BFF's uuid.Parse gate and turns a malformed id into a clean
// field error instead of a wasted 400 round-trip (T-09-19).
const UUID_RE =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

function invalidId(): ActionResult {
  return {
    ok: false,
    error: "Invalid alert id.",
    code: "invalid_id",
    fields: { id: "Invalid alert id." },
  };
}

/**
 * acknowledgeAlert — POST /alerts/{id}/ack with the forwarded user token. Transitions the caller's own
 * 'new' alert → 'acknowledged'. Returns {ok:true} on success (and revalidates the inbox); a BFF error
 * (404 not-found / 409 already-acked / 403 role) surfaces via the {error,code,fields} envelope.
 */
export async function acknowledgeAlert(id: string): Promise<ActionResult> {
  if (!UUID_RE.test(id)) return invalidId();

  try {
    const token = await requireToken();
    await bffFetch(`/alerts/${id}/ack`, { token, method: "POST" });
    revalidatePath(ALERTS_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}

/**
 * acknowledgeAll — acknowledge every supplied open-alert id by iterating the per-row
 * POST /alerts/{id}/ack (the BFF has NO bulk-ack route). All ids are UUID-validated up front, so a
 * single bad id rejects the whole batch before any network call. The acks run sequentially; the FIRST
 * failure short-circuits and its envelope is returned (the already-acked rows stay acked — the
 * operation is idempotent at the BFF). The inbox is revalidated once on success.
 */
export async function acknowledgeAll(ids: string[]): Promise<ActionResult> {
  if (ids.some((id) => !UUID_RE.test(id))) return invalidId();
  if (ids.length === 0) return { ok: true };

  try {
    const token = await requireToken();
    for (const id of ids) {
      await bffFetch(`/alerts/${id}/ack`, { token, method: "POST" });
    }
    revalidatePath(ALERTS_PATH);
    return { ok: true };
  } catch (err) {
    return toActionError(err);
  }
}
