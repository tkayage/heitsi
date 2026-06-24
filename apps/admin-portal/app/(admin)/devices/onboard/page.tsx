// app/(admin)/devices/onboard/page.tsx — Device Onboarding stepper (ADMIN-03 / MGMT-04).
//
// THE serial register + bind flow that makes a real MC105 appear in tracking. Server Component:
// resolves the token PER-REQUEST via auth() and fetches GET /admin/vehicles (the bind targets for
// step 2) through the lib/bff.ts chokepoint with the FORWARDED user token (ADMIN-06 / T-08-19).
// The stepper drives registerDevice (step 1) then bindDevice (step 2) — both Server Actions to the
// Phase-7 /admin/devices* API; the portal issues no direct read-model writes (T-08-20).
import { redirect } from "next/navigation";
import { auth } from "@/lib/auth";
import { bffFetch } from "@/lib/bff";
import { OnboardClient, type VehicleOption } from "@/components/screens/OnboardClient";

export const dynamic = "force-dynamic";

interface VehicleRow {
  id: string;
  plate: string | null;
}

export default async function OnboardPage() {
  const session = await auth();
  const token = session?.accessToken;
  if (!token) redirect("/api/auth/signin");

  const vehicles = await bffFetch<VehicleRow[]>("/admin/vehicles", { token });
  const options: VehicleOption[] = vehicles.map((v) => ({ id: v.id, plate: v.plate }));

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
      <h1 className="h2" style={{ fontSize: 18 }}>Device Onboarding</h1>
      <p className="t3" style={{ margin: "0 0 8px" }}>
        Register an MC105 by serial, then bind it to a vehicle.
      </p>
      <OnboardClient vehicles={options} />
    </div>
  );
}
