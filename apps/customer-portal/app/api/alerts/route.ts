// app/api/alerts/route.ts — same-origin alert-feed read for the live-prepend refetch (PORTAL-03).
//
// The alert inbox prepends new alerts live: when a `telemetry.alarm.created` frame arrives over the
// SSE stream, the client re-reads the feed. The browser holds no token (T-09-15), so it cannot call
// customer-bff directly — it calls THIS same-origin route, which resolves the session server-side via
// the bffFetch chokepoint and forwards the user's Bearer to GET /alerts (the SAME endpoint the RSC
// uses for the initial render). The token never reaches the browser and is never placed in a URL.
//
// Mirrors app/api/locations/route.ts exactly (the SSE polling-fallback precedent).
import { auth } from "@/lib/auth";
import { bffFetch } from "@/lib/bff";

export const dynamic = "force-dynamic";

export async function GET(): Promise<Response> {
  const session = await auth();
  // Match requireSessionToken's gate: never forward a stale/failed-refresh token.
  if (!session || session.error || !session.accessToken) {
    return new Response(JSON.stringify({ error: "unauthorized" }), {
      status: 401,
      headers: { "Content-Type": "application/json" },
    });
  }

  try {
    const rows = await bffFetch<unknown[]>("/alerts", {
      token: session.accessToken,
    });
    return new Response(JSON.stringify(rows), {
      status: 200,
      headers: { "Content-Type": "application/json", "Cache-Control": "no-store" },
    });
  } catch (err) {
    const status = (err as { status?: number }).status ?? 502;
    return new Response(JSON.stringify({ error: "alerts_unavailable" }), {
      status,
      headers: { "Content-Type": "application/json" },
    });
  }
}
