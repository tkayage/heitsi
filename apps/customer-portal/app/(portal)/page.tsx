// app/(portal)/page.tsx — Customer Dashboard landing (PORTAL-01), RSC read.
//
// Server Component: resolves the user's token PER-REQUEST and reads through the lib/bff.ts chokepoint
// with the FORWARDED user token (T-09-20). It composes a KPI Stat row + an embedded live-map preview
// (reusing the same MapClient as the Map screen, with the same staleness pill) + a recent-alerts list.
//
// KPI derivation: vehicle count, active count, and open-alert count are derived from the REAL reads
// (/vehicles/locations + /alerts). "Distance today" has NO backend aggregate yet, so it is STUBBED
// ("—") — Phase 13 DASH owns the per-tenant aggregates (noted in SUMMARY). The layout/components are
// real (not a stub); only that one value is a placeholder.
import Link from "next/link";
import { Badge, Dot, Ico, Stat } from "@heitsi/ui";
import { bffFetch } from "@/lib/bff";
import { requireSessionToken } from "@/lib/auth-session";
import { MapClient } from "./map/MapClient";

// Always render per-request (tenant-scoped read, cache:"no-store" at the chokepoint).
export const dynamic = "force-dynamic";

interface VehicleLocationRow {
  vehicle_id: string;
  latitude: number | null;
  longitude: number | null;
  speed: number | null;
  heading: number | null;
}

interface AlertRow {
  id: string;
  vehicle_id: string;
  alert_type: string;
  severity: string;
  status: string;
  opened_at: string | null;
}

function relativeTime(iso: string | null): string {
  if (!iso) return "—";
  const then = Date.parse(iso);
  if (Number.isNaN(then)) return "—";
  const s = Math.max(0, Math.round((Date.now() - then) / 1000));
  if (s < 60) return `${s}s ago`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m}m ago`;
  const h = Math.round(m / 60);
  if (h < 24) return `${h}h ago`;
  return `${Math.round(h / 24)}d ago`;
}

function severityTone(severity: string): "crit" | "warn" | "accent" {
  const s = severity.toLowerCase();
  if (/(critical|crit|sos|high)/.test(s)) return "crit";
  if (/(warning|warn|medium)/.test(s)) return "warn";
  return "accent";
}

function titleFor(a: AlertRow): string {
  const raw = a.alert_type || "Alert";
  const spaced = raw.replace(/[_-]+/g, " ").trim();
  return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}

export default async function DashboardPage() {
  // Redirects on missing token OR a failed-refresh sentinel — never forwards a stale token (WR-03).
  const token = await requireSessionToken();

  // Both reads are REAL BFF endpoints; failures bubble to error.tsx.
  const [locations, alerts] = await Promise.all([
    bffFetch<VehicleLocationRow[]>("/vehicles/locations", { token }),
    bffFetch<AlertRow[]>("/alerts", { token }),
  ]);

  const vehicleCount = locations.length;
  const activeCount = locations.filter((v) => (v.speed ?? 0) > 3).length;
  const openAlerts = alerts.filter((a) => a.status === "new").length;

  const mapInitial = locations.map((r) => ({
    vehicle_id: r.vehicle_id,
    latitude: r.latitude,
    longitude: r.longitude,
    speed: r.speed,
    heading: r.heading,
  }));

  const recent = alerts.slice(0, 5);

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 24 }}>
      {/* KPI row — vehicle/active/open-alert counts are derived from the real reads; distance is
          stubbed pending the Phase-13 aggregate. */}
      <section
        style={{
          display: "grid",
          gridTemplateColumns: "repeat(auto-fit, minmax(220px, 1fr))",
          gap: 16,
        }}
      >
        <Stat
          label="Vehicles"
          value={String(vehicleCount)}
          icon={<Ico name="truck" size={16} />}
          foot="in your fleet"
        />
        <Stat
          label="Distance today"
          value="—"
          icon={<Ico name="activity" size={16} />}
          foot="aggregate pending"
        />
        <Stat
          label="Active now"
          value={String(activeCount)}
          icon={<Ico name="activity" size={16} />}
          deltaDirection="up"
          foot="moving"
        />
        <Stat
          label="Open alerts"
          value={String(openAlerts)}
          icon={<Ico name="alert" size={16} />}
          deltaDirection={openAlerts > 0 ? "down" : "flat"}
          foot="need attention"
        />
      </section>

      <div
        style={{
          display: "grid",
          gridTemplateColumns: "1fr minmax(280px, 380px)",
          gap: 24,
          alignItems: "stretch",
        }}
      >
        {/* Live-map preview — reuses the Map screen's MapClient (same staleness pill). */}
        <section className="card" style={{ padding: 0, display: "flex", flexDirection: "column" }}>
          <div className="chead">
            <div>
              <h3>Live map</h3>
              <span className="sub">Your fleet, right now</span>
            </div>
            <Link href="/map" className="btn sm ghost" style={{ marginLeft: "auto", fontSize: 12 }}>
              Open map
            </Link>
          </div>
          <div style={{ height: 380, minHeight: 380, position: "relative" }}>
            <MapClient initial={mapInitial} />
          </div>
        </section>

        {/* Recent alerts list. */}
        <section className="card" style={{ padding: 0, display: "flex", flexDirection: "column" }}>
          <div className="chead">
            <div>
              <h3>Recent alerts</h3>
              <span className="sub">Latest across your fleet</span>
            </div>
            <Link href="/alerts" className="btn sm ghost" style={{ marginLeft: "auto", fontSize: 12 }}>
              View all
            </Link>
          </div>
          <div className="cbody" style={{ padding: 0 }} role="list">
            {recent.length === 0 ? (
              <div className="t3" style={{ padding: 28, textAlign: "center", fontSize: 13 }}>
                No alerts. All clear.
              </div>
            ) : (
              recent.map((a, i) => {
                const tone = severityTone(a.severity);
                return (
                  <div
                    key={a.id}
                    role="listitem"
                    style={{
                      display: "flex",
                      alignItems: "center",
                      gap: 11,
                      padding: "13px 16px",
                      borderBottom: i < recent.length - 1 ? "1px solid var(--border)" : "none",
                    }}
                  >
                    <Dot variant={tone} />
                    <div style={{ flex: 1, minWidth: 0 }}>
                      <div style={{ fontSize: 13, fontWeight: 700 }}>{titleFor(a)}</div>
                      <div className="t3 mono" style={{ fontSize: 11.5 }}>
                        {a.vehicle_id}
                      </div>
                    </div>
                    <span className="t4 mono" style={{ fontSize: 11 }}>
                      {relativeTime(a.opened_at)}
                    </span>
                    {a.status === "new" ? (
                      <Badge variant={tone}>Open</Badge>
                    ) : (
                      <Badge variant="warn">Ack</Badge>
                    )}
                  </div>
                );
              })
            )}
          </div>
        </section>
      </div>
    </div>
  );
}
