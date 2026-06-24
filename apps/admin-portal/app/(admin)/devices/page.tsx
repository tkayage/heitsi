// app/(admin)/devices/page.tsx — Devices list (ADMIN-03 / MGMT-04), RSC read.
//
// Server Component: resolves the token PER-REQUEST via auth() and fetches BOTH GET /admin/devices
// (the device rows) AND GET /admin/vehicles (the bind targets for the bind/unbind drawer) through
// the lib/bff.ts chokepoint with the FORWARDED user token (ADMIN-06 / T-08-19). Rows go to
// DevicesClient, which owns the register modal + bind/unbind drawer — every WRITE is a Server Action
// to the Phase-7 /admin/devices* API. Serials render in the .mono font.
import { redirect } from "next/navigation";
import { auth } from "@/lib/auth";
import { bffFetch } from "@/lib/bff";
import {
  DevicesClient,
  type Device,
  type VehicleOption,
} from "@/components/screens/DevicesClient";

export const dynamic = "force-dynamic";

interface VehicleRow {
  id: string;
  plate: string | null;
}

export default async function DevicesPage() {
  const session = await auth();
  const token = session?.accessToken;
  if (!token) redirect("/api/auth/signin");

  // Devices + vehicles (the bind targets) both via the forwarded user token.
  const [devices, vehicles] = await Promise.all([
    bffFetch<Device[]>("/admin/devices", { token }),
    bffFetch<VehicleRow[]>("/admin/vehicles", { token }),
  ]);

  const vehicleOptions: VehicleOption[] = vehicles.map((v) => ({ id: v.id, plate: v.plate }));

  return <DevicesClient initialDevices={devices} vehicles={vehicleOptions} />;
}
