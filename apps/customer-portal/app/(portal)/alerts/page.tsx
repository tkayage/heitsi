// app/(portal)/alerts/page.tsx — Alert inbox (PORTAL-03), RSC initial read.
//
// Server Component: resolves the user's access token PER-REQUEST via requireSessionToken() and fetches
// GET /alerts through the lib/bff.ts chokepoint with the FORWARDED user token (never a service token —
// T-09-20). The rows seed AlertsClient, which owns the per-row + bulk Acknowledge (the only write —
// via the alerts Server Action) and the live prepend of new alarm frames from the SSE stream.
import { bffFetch } from "@/lib/bff";
import { requireSessionToken } from "@/lib/auth-session";
import { AlertsClient, type Alert } from "./alerts-client";

// Always render per-request (tenant-scoped read, cache:"no-store" at the chokepoint).
export const dynamic = "force-dynamic";

export default async function AlertsPage() {
  // Redirects on missing token OR a failed-refresh sentinel — never forwards a stale token (WR-03).
  const token = await requireSessionToken();

  const alerts = await bffFetch<Alert[]>("/alerts", { token });

  return <AlertsClient initial={alerts} />;
}
