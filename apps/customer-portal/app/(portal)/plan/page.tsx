// app/(portal)/plan/page.tsx — Plan & Usage / Entitlements (PORTAL-06), RSC read.
//
// Server Component: resolves the user's token PER-REQUEST and reads GET /entitlements through the
// lib/bff.ts chokepoint with the FORWARDED user token (T-09-20). The BFF resolves the caller tenant's
// active subscription + plan limits from the read model (RLS-scoped); the portal renders chrome only
// and self-authorizes nothing. Entitlements is a single resolved object, so this screen is a pure RSC
// — no client interaction needed beyond the kit's presentation.
import { Badge, Dot, Ico, Stat } from "@heitsi/ui";
import { bffFetch } from "@/lib/bff";
import { requireSessionToken } from "@/lib/auth-session";

// Always render per-request (tenant-scoped read, cache:"no-store" at the chokepoint).
export const dynamic = "force-dynamic";

/** The resolved entitlements as customer-bff serializes subscription.Entitlements (snake_case). */
interface Entitlements {
  plan_code: string;
  display_name: string;
  status: string;
  gps_tracking: boolean;
  ai_alerts: boolean;
  notifications: boolean;
  video: boolean;
  api_access: boolean;
  max_vehicles: number | null;
  max_devices: number | null;
  retention_days: number | null;
  notification_volume_limit: number | null;
  notification_volume_window: string;
}

const FEATURES: { key: keyof Entitlements; label: string }[] = [
  { key: "gps_tracking", label: "GPS tracking" },
  { key: "ai_alerts", label: "AI alerts" },
  { key: "notifications", label: "Notifications" },
  { key: "video", label: "Video" },
  { key: "api_access", label: "API access" },
];

function fmtLimit(n: number | null): string {
  return n == null ? "Unlimited" : String(n);
}

export default async function PlanPage() {
  // Redirects on missing token OR a failed-refresh sentinel — never forwards a stale token (WR-03).
  const token = await requireSessionToken();

  const ent = await bffFetch<Entitlements>("/entitlements", { token });

  const planActive = ent.status === "active";
  // NOTE: vehicles-used / devices-used are stubbed — there is no per-tenant usage-count aggregate in
  // the BFF yet (Phase 13 DASH owns aggregates). We show the LIMIT and mark used as "—".
  const vehiclesUsed = "—";
  const devicesUsed = "—";

  return (
    <div
      style={{
        maxWidth: 1280,
        margin: "0 auto",
        display: "flex",
        flexDirection: "column",
        gap: 16,
      }}
    >
      <div style={{ display: "flex", alignItems: "center", gap: 12, flexWrap: "wrap" }}>
        <h1 className="h1" style={{ fontSize: 22 }}>
          Plan &amp; usage
        </h1>
        <Badge variant={planActive ? "ok" : "warn"}>
          <Dot variant={planActive ? "ok" : "warn"} />
          {ent.display_name || ent.plan_code || "No plan"} · {ent.status || "inactive"}
        </Badge>
      </div>

      {/* Usage tiles — limits are real; used counts are stubbed pending the Phase-13 usage aggregate. */}
      <section
        style={{
          display: "grid",
          gridTemplateColumns: "repeat(auto-fit, minmax(220px, 1fr))",
          gap: 16,
        }}
      >
        <Stat
          label="Vehicles"
          value={`${vehiclesUsed} / ${fmtLimit(ent.max_vehicles)}`}
          icon={<Ico name="truck" size={16} />}
          foot="used vs limit"
        />
        <Stat
          label="Devices"
          value={`${devicesUsed} / ${fmtLimit(ent.max_devices)}`}
          icon={<Ico name="cpu" size={16} />}
          foot="used vs limit"
        />
        <Stat
          label="Retention"
          value={ent.retention_days == null ? "—" : `${ent.retention_days} days`}
          icon={<Ico name="layers" size={16} />}
          foot="data retained"
        />
        <Stat
          label="Notification cap"
          value={ent.notification_volume_limit == null ? "Unlimited" : String(ent.notification_volume_limit)}
          icon={<Ico name="bell" size={16} />}
          foot={ent.notification_volume_window || "per window"}
        />
      </section>

      <section className="card">
        <div className="chead">
          <div>
            <h3>Entitlements</h3>
            <span className="sub">Features enabled on your plan</span>
          </div>
        </div>
        <div className="cbody">
          <div style={{ display: "flex", flexWrap: "wrap", gap: 10 }}>
            {FEATURES.map((f) => {
              const on = Boolean(ent[f.key]);
              return (
                <Badge key={f.key} variant={on ? "ok" : "default"}>
                  <Dot variant={on ? "ok" : "warn"} />
                  {f.label}
                  {on ? "" : " · off"}
                </Badge>
              );
            })}
          </div>
        </div>
      </section>
    </div>
  );
}
