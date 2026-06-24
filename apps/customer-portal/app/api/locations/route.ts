// app/api/locations/route.ts — same-origin locations read for the polling fallback (SSE-01).
//
// The browser cannot call customer-bff directly (it holds no token — T-09-15). When SSE is
// unavailable, useLiveLocations polls THIS same-origin route, which resolves the session
// server-side via the bffFetch chokepoint and forwards the user's Bearer to GET /vehicles/locations
// (the same endpoint the RSC uses for the initial render). The token never reaches the browser and
// is never placed in a URL.
import { auth } from "@/lib/auth";
import { bffFetch } from "@/lib/bff";

export const dynamic = "force-dynamic";

interface VehicleLocationRow {
  vehicle_id: string;
  latitude: number | null;
  longitude: number | null;
  speed: number | null;
  heading: number | null;
}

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
    const rows = await bffFetch<VehicleLocationRow[]>("/vehicles/locations", {
      token: session.accessToken,
    });
    const projected = rows.map((r) => ({
      vehicle_id: r.vehicle_id,
      latitude: r.latitude,
      longitude: r.longitude,
      speed: r.speed,
      heading: r.heading,
    }));
    return new Response(JSON.stringify(projected), {
      status: 200,
      headers: { "Content-Type": "application/json", "Cache-Control": "no-store" },
    });
  } catch (err) {
    const status = (err as { status?: number }).status ?? 502;
    return new Response(JSON.stringify({ error: "locations_unavailable" }), {
      status,
      headers: { "Content-Type": "application/json" },
    });
  }
}
