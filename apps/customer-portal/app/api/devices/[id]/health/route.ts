// app/api/devices/[id]/health/route.ts — same-origin device-health read for the Health screen
// (PORTAL-05).
//
// The browser holds no token (T-09-15), so it cannot call customer-bff directly — it calls THIS
// same-origin route, which resolves the session server-side via the bffFetch chokepoint and forwards
// the user's Bearer to GET /devices/{id}/health (the SAME endpoint the RSC uses for the first
// device). The token never reaches the browser and is never placed in a URL.
//
// Mirrors app/api/locations/route.ts. The {id} is UUID-validated before the upstream call. A 404 from
// the BFF (no health snapshot yet) is surfaced verbatim so the client renders the no-data state.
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
    return new Response(JSON.stringify({ error: "invalid_device_id" }), {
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
    const snapshot = await bffFetch<unknown>(`/devices/${id}/health`, {
      token: session.accessToken,
    });
    return new Response(JSON.stringify(snapshot), {
      status: 200,
      headers: { "Content-Type": "application/json", "Cache-Control": "no-store" },
    });
  } catch (err) {
    const status = (err as { status?: number }).status ?? 502;
    return new Response(JSON.stringify({ error: "health_unavailable" }), {
      status,
      headers: { "Content-Type": "application/json" },
    });
  }
}
