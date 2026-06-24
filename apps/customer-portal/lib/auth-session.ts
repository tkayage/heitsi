// lib/auth-session.ts — the single server-side session gate for RSC reads + the layout.
//
// Centralizes the auth redirect (WR-03). Previously each RSC page re-implemented
// `const token = session?.accessToken; if (!token) redirect(...)`, and NONE of them
// checked `session.error`. A session whose refresh failed but still carries a stale
// `accessToken` would pass that check and forward a known-bad token to the BFF — which
// 401s and surfaces as a generic "internal error" instead of a clean re-auth.
//
// requireSessionToken() redirects on a missing token OR a refresh-error sentinel, so a
// stale token is never forwarded. The (portal) layout uses requireSession() for the same
// error-aware gate before rendering the shell chrome.

import { redirect } from "next/navigation";
import { auth } from "@/lib/auth";

const SIGN_IN = "/api/auth/signin";

/**
 * Resolve the user's access token for an RSC read, redirecting to sign-in when the
 * session is missing, carries a refresh-error sentinel, or has no access token. The
 * returned token is always safe to forward to the BFF chokepoint.
 */
export async function requireSessionToken(): Promise<string> {
  const session = await auth();
  // A failed refresh (RefreshAccessTokenError) must force re-auth even if a stale
  // accessToken is still attached — never forward a known-bad token (WR-03).
  if (!session || session.error || !session.accessToken) {
    redirect(SIGN_IN);
  }
  return session.accessToken;
}

/**
 * Error-aware session gate for the (portal) layout, which only needs to decide whether
 * to render the shell (it does not forward a token itself). Redirects on a missing
 * session or a refresh-error sentinel so the gate matches requireSessionToken().
 */
export async function requireSession(): Promise<void> {
  const session = await auth();
  if (!session || session.error) {
    redirect(SIGN_IN);
  }
}
