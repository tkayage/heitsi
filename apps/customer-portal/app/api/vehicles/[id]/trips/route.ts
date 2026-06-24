// app/api/vehicles/[id]/trips/route.ts — same-origin trip-history read for the Trips screen
// (PORTAL-03).
//
// The browser holds no token (T-09-15), so it cannot call customer-bff directly — it calls THIS
// same-origin route, which resolves the session server-side via the bffFetch chokepoint and forwards
// the user's Bearer to GET /vehicles/{id}/trips (the SAME endpoint the RSC uses for the first
// vehicle). The token never reaches the browser and is never placed in a URL.
//
// Mirrors app/api/locations/route.ts (the SSE polling-fallback precedent). The {id} is UUID-validated
// before the upstream call so a malformed path segment can never be interpolated into the BFF URL.
import { auth } from "@/lib/auth";
import { bffFetch } from "@/lib/bff";

export const dynamic = "force-dynamic";

const UUID_RE =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

export async function GET(
  _req: Request,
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

  try {
    const rows = await bffFetch<unknown[]>(`/vehicles/${id}/trips`, {
      token: session.accessToken,
    });
    return new Response(JSON.stringify(rows), {
      status: 200,
      headers: { "Content-Type": "application/json", "Cache-Control": "no-store" },
    });
  } catch (err) {
    const status = (err as { status?: number }).status ?? 502;
    return new Response(JSON.stringify({ error: "trips_unavailable" }), {
      status,
      headers: { "Content-Type": "application/json" },
    });
  }
}
