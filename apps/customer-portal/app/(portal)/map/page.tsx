// app/(portal)/map/page.tsx — Live Map (PORTAL-02 / SSE-01), RSC initial render.
//
// Server Component: resolves the user's access token PER-REQUEST via requireSessionToken() and
// fetches the batch GET /vehicles/locations (09-01) through the lib/bff.ts chokepoint with the
// FORWARDED user token (never a service token — T-09-10). The initial fleet is handed to the
// client-only MapLibre view; the SERVER forwards the token, the CLIENT never holds it (T-09-15).
//
// MapLibre touches `window`, so the view is loaded via next/dynamic({ ssr:false }) — the import
// lives in MapClient (a thin "use client" boundary) because next/dynamic with ssr:false is not
// allowed in a Server Component.
import { bffFetch } from "@/lib/bff";
import { requireSessionToken } from "@/lib/auth-session";
import { MapClient } from "./MapClient";

// Always render per-request (tenant-scoped read, cache:"no-store" at the chokepoint).
export const dynamic = "force-dynamic";

/** The batch locations row as customer-bff serializes it (snake_case, nullable position). */
interface VehicleLocationRow {
  vehicle_id: string;
  device_id?: string;
  latitude: number | null;
  longitude: number | null;
  speed: number | null;
  heading: number | null;
  last_position_at?: string | null;
}

export default async function MapPage() {
  // Redirects on missing token OR a failed-refresh sentinel — never forwards a stale token (WR-03).
  const token = await requireSessionToken();

  const rows = await bffFetch<VehicleLocationRow[]>("/vehicles/locations", {
    token,
  });

  // Project to the client-safe shape (no token, no internal ids the map doesn't need).
  const initial = rows.map((r) => ({
    vehicle_id: r.vehicle_id,
    latitude: r.latitude,
    longitude: r.longitude,
    speed: r.speed,
    heading: r.heading,
  }));

  return <MapClient initial={initial} />;
}
