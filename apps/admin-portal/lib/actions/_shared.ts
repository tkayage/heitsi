// lib/actions/_shared.ts — shared helpers + types for the six write-action modules
// (customers / users / fleets / vehicles / devices / subscriptions).
//
// Extracted from the per-file copies (WR-06 / IN-01) so the auth-token resolution,
// BFF-error normalization, and operator target_tenant_id plumbing live in ONE place.
// A future change to requireToken (e.g. adding a session.error check) now applies to
// every action group at once instead of needing six edits — closing the maintenance
// hazard the review flagged. Behavior is identical to the previous inline copies.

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
 * payload (e.g. registerDevice's RegisterResult, which adds an id on success). */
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

/** Append the operator override as ?target_tenant_id= on a path-addressed route. */
export function withTargetTenant(path: string, targetTenantId?: string | null): string {
  if (!targetTenantId) return path;
  const sep = path.includes("?") ? "&" : "?";
  return `${path}${sep}target_tenant_id=${encodeURIComponent(targetTenantId)}`;
}

/** RFC-4122 UUID matcher (any version). */
const UUID_RE =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * Validate the operator-only target_tenant_id BEFORE forwarding to the BFF (WR-05).
 * The value is entirely client-controlled; a malformed value would otherwise be
 * round-tripped to the BFF only to 400. Rejecting early returns a clean field error
 * and avoids the wasted hop. This does NOT relax isolation — the BFF's
 * resolveTargetTenant still ignores the override for non-operators.
 *
 * Returns an ActionError to surface as a field-level error, or null when valid/absent.
 */
export function validateTargetTenant(targetTenantId?: string | null): ActionError | null {
  if (!targetTenantId) return null; // absent is fine — the common (non-operator) case
  if (!UUID_RE.test(targetTenantId)) {
    return {
      ok: false,
      error: "Invalid target tenant.",
      code: "invalid_target_tenant_id",
      fields: { target_tenant_id: "Must be a valid tenant UUID." },
    };
  }
  return null;
}
