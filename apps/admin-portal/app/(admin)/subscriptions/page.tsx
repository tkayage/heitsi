// app/(admin)/subscriptions/page.tsx — Subscriptions (ADMIN-04 / MGMT-05), RSC read.
//
// READ SOURCE (verified, see SubscriptionsClient header): there is NO GET /admin/subscriptions
// endpoint by design (08-01 scoped it out). The accepted display source is GET /entitlements
// (read_model.tenant_subscription JOIN subscription_plan — resolved plan/tier + feature flags +
// limits). This RSC fetches it through the lib/bff.ts chokepoint with the FORWARDED user token
// (ADMIN-06 / T-08-19). The WRITE path stays POST /admin/subscriptions via the assignSubscription
// Server Action — the portal NEVER writes the read model (T-08-20).
//
// A tenant with no active subscription returns an empty-entitlements 200 (plan_code === ""), which
// the client renders as the "No plan assigned" empty state.
import { redirect } from "next/navigation";
import { auth } from "@/lib/auth";
import { bffFetch } from "@/lib/bff";
import {
  SubscriptionsClient,
  type Entitlements,
} from "@/components/screens/SubscriptionsClient";

export const dynamic = "force-dynamic";

export default async function SubscriptionsPage() {
  const session = await auth();
  const token = session?.accessToken;
  if (!token) redirect("/api/auth/signin");

  // The accepted read source — /entitlements, NOT a (non-existent) GET /admin/subscriptions.
  const entitlements = await bffFetch<Entitlements>("/entitlements", { token });

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
      <h1 className="h2" style={{ fontSize: 18 }}>Subscriptions</h1>
      <SubscriptionsClient entitlements={entitlements} />
    </div>
  );
}
