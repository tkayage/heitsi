// lib/actions/_shared.ts — shared helpers + types for the customer write-action modules
// (e.g. alert acknowledgement in Wave 2).
//
// Cloned from apps/admin-portal/lib/actions/_shared.ts so the auth-token resolution and
// BFF-error normalization live in ONE place. A future change to requireToken (e.g. adding a
// session.error check) applies to every action group at once.
//
// DELIBERATE OMISSION vs the admin copy: the operator cross-tenant override helpers
// (withTargetTenant / validateTargetTenant) are admin-only. The customer portal is
// single-tenant — a customer user only ever acts within their own claim-derived tenant —
// so there is no target_tenant_id plumbing here.

import { auth } from "@/lib/auth";
import { type BffError } from "@/lib/bff";

/**
 * The shape every write Server Action returns to the client screen. On success the
 * form clears + a toast fires; on a BFF error the {error,code,fields} envelope drives
 * field-level error rendering (UI-SPEC form-validation contract).
 */
export type ActionResult =
  | { ok: true }
  | { ok: false; error: string; code?: string; fields?: Record<string, string> };

/** The {ok:false,...} half of ActionResult — reused by actions with a richer success
 * payload that adds fields on success. */
export type ActionError = {
  ok: false;
  error: string;
  code?: string;
  fields?: Record<string, string>;
};

/** Resolve the logged-in user's access token per-request. Never a module variable. */
export async function requireToken(): Promise<string> {
  const session = await auth();
  const token = session?.accessToken;
  if (!token) throw new Error("unauthenticated");
  return token;
}

/** Normalize a thrown BffFetchError into the field-level ActionError the form renders. */
export function toActionError(err: unknown): ActionError {
  const bff = (err as { bff?: BffError })?.bff;
  if (bff) {
    return { ok: false, error: bff.error, code: bff.code, fields: bff.fields };
  }
  const message = err instanceof Error ? err.message : "Something went wrong";
  return { ok: false, error: message };
}
