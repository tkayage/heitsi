// middleware.ts — redirect unauthenticated requests to the Auth.js sign-in flow.
//
// Uses the Auth.js v5 middleware pattern: wrapping `auth` gives each request its session
// (resolved per-request from the encrypted cookie — no module state). The portal forwards the
// user's token to customer-bff, which remains the authoritative role/tenant gate (V4: the UI is
// not the access-control authority — it only gates *visibility* and login).
import { auth } from "@/lib/auth";

export default auth((req) => {
  // Already handled by the matcher, but guard the auth routes explicitly.
  const { pathname } = req.nextUrl;
  if (pathname.startsWith("/api/auth")) return;

  if (!req.auth) {
    const signInUrl = new URL("/api/auth/signin", req.nextUrl.origin);
    signInUrl.searchParams.set("callbackUrl", req.nextUrl.href);
    return Response.redirect(signInUrl);
  }
});

export const config = {
  // Run on everything except Next internals, static assets, and the auth routes themselves.
  matcher: ["/((?!api/auth|_next/static|_next/image|favicon.ico).*)"],
};
