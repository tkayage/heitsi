// lib/auth.ts — Auth.js v5 server-side OIDC session against the Phase-6 Zitadel issuer.
//
// Security spine (08-RESEARCH.md Pattern 1 + Pitfalls 3 & 5):
//   - generic type:"oidc" provider against OIDC_ISSUER (robust vs provider-package drift)
//   - the jwt callback persists the Zitadel ACCESS token (NOT the id_token) + its expiry +
//     the refresh_token, so server code can forward a valid Bearer to admin-bff
//   - the session callback exposes `accessToken` to server-side `auth()` only
//
// The portal makes NO trust decisions — it forwards the user's access token; admin-bff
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

const ISSUER = process.env.OIDC_ISSUER;

/**
 * Refresh the Zitadel access token using the stored refresh_token (Pitfall 5).
 * Hits the issuer's discovered token endpoint. On any failure the token is flagged
 * with `error` so the session surfaces a re-auth requirement rather than a stale 403.
 */
async function refreshAccessToken(refreshToken: string): Promise<{
  accessToken: string;
  refreshToken: string;
  expiresAt: number;
}> {
  // Discover the token endpoint from the issuer's well-known config.
  const discoveryRes = await fetch(
    `${ISSUER}/.well-known/openid-configuration`,
    { cache: "no-store" },
  );
  if (!discoveryRes.ok) throw new Error("oidc discovery failed");
  const discovery = (await discoveryRes.json()) as { token_endpoint: string };

  const res = await fetch(discovery.token_endpoint, {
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

  const tokens = (await res.json()) as {
    access_token: string;
    refresh_token?: string;
    expires_in: number;
  };
  if (!res.ok) throw new Error("refresh_token grant failed");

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
      issuer: ISSUER, // SAME issuer the Phase-6 admin-bff verifies against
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
        token.expiresAt =
          typeof account.expires_at === "number"
            ? account.expires_at
            : undefined;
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
      } catch {
        token.error = "RefreshAccessTokenError";
      }
      return token;
    },
    async session({ session, token }) {
      // Expose the access token to server-side auth() only. Never serialized to the
      // browser as a NEXT_PUBLIC value or client prop (T-08-09).
      session.accessToken = token.accessToken;
      session.error = token.error;
      return session;
    },
  },
});
