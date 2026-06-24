// app/api/vehicles/[id]/route/route.ts — same-origin GPS-route read for the Trips replay (PORTAL-03).
//
// The browser holds no token (T-09-15), so it cannot call customer-bff directly — it calls THIS
// same-origin route, which resolves the session server-side via the bffFetch chokepoint and forwards
// the user's Bearer to GET /vehicles/{id}/route (the cursor-paginated route_point polyline). The token
// never reaches the browser and is never placed in a URL.
//
// Mirrors app/api/locations/route.ts (the SSE polling-fallback precedent). The {id} is UUID-validated
// before the upstream call; the optional ?after RFC3339 cursor + ?limit are forwarded verbatim (the
// BFF re-validates them) so the client can page the polyline.
import { auth } from "@/lib/auth";
import { bffFetch } from "@/lib/bff";

export const dynamic = "force-dynamic";

const UUID_RE =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

export async function GET(
  req: Request,
  { params }: { params: Promise<{ id: string }> },
): Promise<Response> {
  const { id } = await params;
  if (!UUID_RE.test(id)) {
    return new Response(JSON.stringify({ error: "invalid_vehicle_id" }), {
      status: 400,
      headers: { "Content-Type": "application/json" },
    });
  }

  const session = await auth();
  // Match requireSessionToken's gate: never forward a stale/failed-refresh token.
  if (!session || session.error || !session.accessToken) {
    return new Response(JSON.stringify({ error: "unauthorized" }), {
      status: 401,
      headers: { "Content-Type": "application/json" },
    });
  }

  // Forward only the recognized cursor params (after/limit); ignore anything else.
  const url = new URL(req.url);
  const qs = new URLSearchParams();
  const after = url.searchParams.get("after");
  const limit = url.searchParams.get("limit");
  if (after) qs.set("after", after);
  if (limit) qs.set("limit", limit);
  const suffix = qs.toString() ? `?${qs.toString()}` : "";

  try {
    const rows = await bffFetch<unknown[]>(`/vehicles/${id}/route${suffix}`, {
      token: session.accessToken,
    });
    return new Response(JSON.stringify(rows), {
      status: 200,
      headers: { "Content-Type": "application/json", "Cache-Control": "no-store" },
    });
  } catch (err) {
    const status = (err as { status?: number }).status ?? 502;
    return new Response(JSON.stringify({ error: "route_unavailable" }), {
      status,
      headers: { "Content-Type": "application/json" },
    });
  }
}
