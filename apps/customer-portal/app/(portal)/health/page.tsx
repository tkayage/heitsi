// app/(portal)/health/page.tsx — Device Health (PORTAL-05), RSC initial read.
//
// Server Component: resolves the user's token PER-REQUEST and reads through the lib/bff.ts chokepoint
// with the FORWARDED user token (T-09-20). The customer-bff exposes per-device health at
// GET /devices/{id}/health; the fleet roster (and its device ids) comes from the batch
// GET /vehicles/locations read model. We seed the first device's health snapshot; selecting another
// device re-reads client-side through the same-origin proxy (the browser holds no token).
import { bffFetch } from "@/lib/bff";
import { requireSessionToken } from "@/lib/auth-session";
import {
  HealthClient,
  type DeviceHealth,
  type DeviceRef,
} from "./health-client";

// Always render per-request (tenant-scoped read, cache:"no-store" at the chokepoint).
export const dynamic = "force-dynamic";

/** Latest-location row — the customer-bff's fleet roster, carrying each vehicle's device id. */
interface VehicleLocationRow {
  vehicle_id: string;
  device_id: string;
}

export default async function HealthPage() {
  // Redirects on missing token OR a failed-refresh sentinel — never forwards a stale token (WR-03).
  const token = await requireSessionToken();

  const locations = await bffFetch<VehicleLocationRow[]>("/vehicles/locations", {
    token,
  });

  const devices: DeviceRef[] = locations
    .filter((v) => v.device_id)
    .map((v) => ({ device_id: v.device_id, vehicle_id: v.vehicle_id }));

  const firstDevice = devices[0]?.device_id ?? null;

  // Seed the first device's snapshot. A 404 (no health row yet) surfaces as "no data" in the client.
  let initial: DeviceHealth | null = null;
  if (firstDevice) {
    try {
      initial = await bffFetch<DeviceHealth>(`/devices/${firstDevice}/health`, {
        token,
      });
    } catch {
      initial = null;
    }
  }

  return (
    <HealthClient devices={devices} initialDeviceId={firstDevice} initial={initial} />
  );
}
