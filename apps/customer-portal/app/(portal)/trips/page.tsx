// app/(portal)/trips/page.tsx — Trips: history + GPS route replay (PORTAL-03), RSC initial read.
//
// Server Component: resolves the user's access token PER-REQUEST via requireSessionToken() and reads
// through the lib/bff.ts chokepoint with the FORWARDED user token (never a service token — T-09-20).
// It first reads the batch GET /vehicles/locations to pick the fleet's vehicles (the customer-bff has
// no standalone vehicle-list endpoint — the latest-location read model IS the fleet roster), then
// reads GET /vehicles/{id}/trips for the first vehicle to seed the history list. Selecting another
// vehicle or trip re-fetches client-side through the same-origin proxies (the browser holds no token).
import { bffFetch } from "@/lib/bff";
import { requireSessionToken } from "@/lib/auth-session";
import { TripsClient, type Trip, type VehicleRef } from "./trips-client";

// Always render per-request (tenant-scoped read, cache:"no-store" at the chokepoint).
export const dynamic = "force-dynamic";

/** A latest-location row — the customer-bff exposes the fleet roster via this read model. */
interface VehicleLocationRow {
  vehicle_id: string;
  latitude: number | null;
  longitude: number | null;
}

export default async function TripsPage() {
  // Redirects on missing token OR a failed-refresh sentinel — never forwards a stale token (WR-03).
  const token = await requireSessionToken();

  const locations = await bffFetch<VehicleLocationRow[]>("/vehicles/locations", {
    token,
  });

  const vehicles: VehicleRef[] = locations.map((v) => ({
    vehicle_id: v.vehicle_id,
  }));

  const firstVehicle = vehicles[0]?.vehicle_id ?? null;

  // Seed the history list for the first vehicle; the client re-fetches on vehicle change.
  const trips: Trip[] = firstVehicle
    ? await bffFetch<Trip[]>(`/vehicles/${firstVehicle}/trips`, { token })
    : [];

  return (
    <TripsClient
      vehicles={vehicles}
      initialVehicleId={firstVehicle}
      initialTrips={trips}
    />
  );
}
