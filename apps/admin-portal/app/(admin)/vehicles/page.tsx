// app/(admin)/vehicles/page.tsx — Vehicles list (ADMIN-03 / MGMT-03), RSC read.
//
// Server Component: resolves the token PER-REQUEST via auth() and fetches GET /admin/vehicles
// through the lib/bff.ts chokepoint with the FORWARDED user token (ADMIN-06 / T-08-19). Rows go to
// VehiclesClient, which owns the create modal / detail drawer — every WRITE is a Server Action to
// the Phase-7 /admin/vehicles* API.
import { redirect } from "next/navigation";
import { auth } from "@/lib/auth";
import { bffFetch } from "@/lib/bff";
import { VehiclesClient, type Vehicle } from "@/components/screens/VehiclesClient";

export const dynamic = "force-dynamic";

export default async function VehiclesPage() {
  const session = await auth();
  const token = session?.accessToken;
  if (!token) redirect("/api/auth/signin");

  const vehicles = await bffFetch<Vehicle[]>("/admin/vehicles", { token });

  return <VehiclesClient initialVehicles={vehicles} />;
}
