// lib/auth.ts — Auth.js v5 server-side OIDC session against the Phase-6 Zitadel issuer.
//
// Security spine (08-RESEARCH.md Pattern 1 + Pitfalls 3 & 5), copied 1:1 from the admin portal.
// The customer portal authenticates against the SAME Zitadel issuer but with its OWN confidential
// client (OIDC_CLIENT_ID/SECRET env values differ; nothing else):
//   - generic type:"oidc" provider against OIDC_ISSUER (robust vs provider-package drift)
//   - the jwt callback persists the Zitadel ACCESS token (NOT the id_token) + its expiry +
//     the refresh_token, so server code can forward a valid Bearer to customer-bff
//   - the session callback exposes `accessToken` to server-side `auth()` only
//
// The portal makes NO trust decisions — it forwards the user's access token; customer-bff
// (Phase 6 OIDCAuthenticator) verifies sig/iss/aud/exp and derives tenant_id + role.
import NextAuth from "next-auth";

// Shape of the extra fields we stash on the Auth.js JWT. The JWT interface lives in
// @auth/core/jwt (next-auth/jwt only `export *`s it, which TS can't augment), so augment
// the canonical module directly.
declare module "@auth/core/jwt" {
  interface JWT {
    accessToken?: string;
    refreshToken?: string;
    // epoch seconds when the access token expires
    expiresAt?: number;
    // set when a refresh attempt fails so callers can force re-auth
    error?: "RefreshAccessTokenError";
  }
}

declare module "next-auth" {
  interface Session {
    accessToken?: string;
    error?: "RefreshAccessTokenError";
  }
}

// A missing OIDC_ISSUER is a deployment misconfiguration, not a runtime
// token-revocation, and must surface loudly (CR-01) — but LAZILY, at request
// time, not at module load. Throwing at import breaks `next build` page-data
// collection (the build environment has no IdP env), so resolve the issuer on
// first use instead: `requireIssuer()` throws a RefreshConfigError if unset,
// which the jwt callback logs. `ISSUER` may be undefined at build time; the
// generic OIDC provider only discovers on a real request.
const ISSUER = process.env.OIDC_ISSUER;

/** Marker thrown when OIDC discovery cannot proceed (unset issuer, proxy 5xx,
 * non-JSON body) so the jwt callback can distinguish a genuine config/transport
 * failure from routine refresh-token revocation. Both still surface re-auth, but
 * config failures are logged so they are observable. */
class RefreshConfigError extends Error {}

/** Resolve the issuer at runtime, failing loudly if it is unset (CR-01). */
function requireIssuer(): string {
  if (!ISSUER) {
    throw new RefreshConfigError(
      "OIDC_ISSUER is not set — the customer portal cannot discover the token endpoint. Set OIDC_ISSUER to the Zitadel issuer URL.",
    );
  }
  return ISSUER;
}

/**
 * Refresh the Zitadel access token using the stored refresh_token (Pitfall 5).
 * Hits the issuer's discovered token endpoint. On any failure the token is flagged
 * with `error` so the session surfaces a re-auth requirement rather than a stale 403.
 *
 * Order of operations (CR-01): the response status is checked BEFORE the body is
 * parsed, and the body is validated, so a non-2xx refresh (expired/revoked refresh
 * token) or a non-JSON proxy error page yields a deterministic error rather than a
 * stray SyntaxError. Discovery/transport failures throw RefreshConfigError so the
 * caller can log them as misconfiguration rather than silent re-auth churn.
 */
async function refreshAccessToken(refreshToken: string): Promise<{
  accessToken: string;
  refreshToken: string;
  expiresAt: number;
}> {
  // Discover the token endpoint from the issuer's well-known config. A discovery
  // failure (proxy 5xx, DNS, non-JSON body) is a CONFIG/transport problem, not a
  // revoked refresh token — flag it so the caller can log it (CR-01).
  let tokenEndpoint: string;
  try {
    const discoveryRes = await fetch(
      `${requireIssuer()}/.well-known/openid-configuration`,
      { cache: "no-store" },
    );
    if (!discoveryRes.ok) {
      throw new RefreshConfigError(`oidc discovery failed: ${discoveryRes.status}`);
    }
    const discovery = (await discoveryRes.json()) as { token_endpoint?: string };
    if (!discovery.token_endpoint) {
      throw new RefreshConfigError("oidc discovery returned no token_endpoint");
    }
    tokenEndpoint = discovery.token_endpoint;
  } catch (err) {
    if (err instanceof RefreshConfigError) throw err;
    // fetch/JSON-parse threw (network down, HTML error page) — still a config/transport failure.
    throw new RefreshConfigError(
      `oidc discovery transport error: ${err instanceof Error ? err.message : String(err)}`,
    );
  }

  const res = await fetch(tokenEndpoint, {
    method: "POST",
    headers: { "Content-Type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({
      grant_type: "refresh_token",
      refresh_token: refreshToken,
      client_id: process.env.OIDC_CLIENT_ID!,
      client_secret: process.env.OIDC_CLIENT_SECRET!,
    }),
    cache: "no-store",
  });

  // Check status BEFORE parsing the body (CR-01). A non-2xx response on the
  // refresh grant is the routine expired/revoked/rotated-away case; reading the
  // body first risks a SyntaxError on a non-JSON proxy error page that would
  // masquerade as something other than "refresh failed".
  if (!res.ok) {
    throw new Error(`refresh_token grant failed: ${res.status}`);
  }

  const tokens = (await res.json()) as {
    access_token?: string;
    refresh_token?: string;
    expires_in?: number;
  };
  if (!tokens.access_token || typeof tokens.expires_in !== "number") {
    throw new Error("refresh_token grant returned no access_token");
  }

  return {
    accessToken: tokens.access_token,
    // Zitadel may rotate the refresh token; keep the old one if none returned.
    refreshToken: tokens.refresh_token ?? refreshToken,
    expiresAt: Math.floor(Date.now() / 1000) + tokens.expires_in,
  };
}

export const { auth, handlers, signIn, signOut } = NextAuth({
  providers: [
    {
      id: "zitadel",
      name: "Zitadel",
      type: "oidc",
      issuer: ISSUER, // SAME issuer the Phase-6 customer-bff verifies against
      clientId: process.env.OIDC_CLIENT_ID,
      clientSecret: process.env.OIDC_CLIENT_SECRET,
      // Request offline_access for refresh; the portal client must be granted the BFF
      // project audience in Zitadel so the access token's `aud` passes the verifier
      // (Pitfall 3 / Open Q3 — live-token audience check is a manual VALIDATION gate).
      authorization: {
        params: { scope: "openid profile email offline_access" },
      },
    },
  ],
  callbacks: {
    async jwt({ token, account }) {
      // First sign-in: persist the Zitadel access token (NOT id_token), expiry, refresh token.
      if (account) {
        token.accessToken = account.access_token;
        token.refreshToken = account.refresh_token;
        // Derive expiry deterministically (WR-01). Some IdPs omit `expires_at`
        // but return `expires_in`; without this, expiresAt would be undefined and
        // every subsequent request would treat a perfectly valid token as expired
        // and burn a refresh round-trip. Prefer the absolute `expires_at`, fall
        // back to now + `expires_in`, and only leave it undefined if neither is present.
        if (typeof account.expires_at === "number") {
          token.expiresAt = account.expires_at;
        } else if (typeof account.expires_in === "number") {
          token.expiresAt = Math.floor(Date.now() / 1000) + account.expires_in;
        } else {
          token.expiresAt = undefined;
        }
        return token;
      }

      // Subsequent calls: refresh if expired and we have a refresh token (Pitfall 5).
      if (
        token.expiresAt &&
        Date.now() / 1000 < token.expiresAt
      ) {
        return token; // still valid
      }
      if (!token.refreshToken) {
        return token; // no way to refresh — let the BFF reject and surface re-auth
      }
      try {
        const refreshed = await refreshAccessToken(token.refreshToken);
        token.accessToken = refreshed.accessToken;
        token.refreshToken = refreshed.refreshToken;
        token.expiresAt = refreshed.expiresAt;
        delete token.error;
      } catch (err) {
        // A config/transport failure (unset issuer caught at module load, proxy
        // 5xx, DNS) is distinct from routine refresh-token revocation: log it so a
        // misconfiguration is observable rather than silently surfacing as re-auth
        // churn (CR-01). Both still set the re-auth sentinel for the session.
        if (err instanceof RefreshConfigError) {
          console.error("[auth] token refresh blocked by OIDC config/transport error:", err.message);
        }
        token.error = "RefreshAccessTokenError";
      }
      return token;
    },
    async session({ session, token }) {
      // Expose the access token to server-side auth() only. Never serialized to the
      // browser as a NEXT_PUBLIC value or client prop (T-09-11).
      session.accessToken = token.accessToken;
      session.error = token.error;
      return session;
    },
  },
});
