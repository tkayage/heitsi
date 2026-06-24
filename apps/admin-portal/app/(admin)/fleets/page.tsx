// app/(admin)/fleets/page.tsx — Fleets list (ADMIN-03 / MGMT-02), RSC read.
//
// Server Component: resolves the user's access token PER-REQUEST via auth() and fetches the
// Plan-08-01 read endpoint GET /admin/fleets through the lib/bff.ts chokepoint with the FORWARDED
// user token (never a service token — ADMIN-06 / T-08-19). Rows go to FleetsClient, which owns the
// create modal / detail drawer — every WRITE is a Server Action to the Phase-7 /admin/fleets* API.
import { redirect } from "next/navigation";
import { auth } from "@/lib/auth";
import { bffFetch } from "@/lib/bff";
import { FleetsClient, type Fleet } from "@/components/screens/FleetsClient";

export const dynamic = "force-dynamic";

export default async function FleetsPage() {
  const session = await auth();
  const token = session?.accessToken;
  if (!token) redirect("/api/auth/signin");

  const fleets = await bffFetch<Fleet[]>("/admin/fleets", { token });

  return <FleetsClient initialFleets={fleets} />;
}
