import { Badge, Dot, Ico, Stat, Table, type Column } from "@heitsi/ui";

// Dashboard (ADMIN-01). Composes the shared kit — a KPI .stat row + a recent-activity
// .card + .table — inside the (admin) AdminShell. KPI values are placeholder/derived this
// phase: there is no backend dashboard aggregate yet (that is Phase 13 DASH). The layout and
// components are real (not a stub); Wave-3 list screens swap the sample rows for bffFetch reads.

interface ActivityRow {
  id: string;
  when: string;
  entity: string;
  event: string;
  status: "ok" | "warn" | "crit";
}

const ACTIVITY: ActivityRow[] = [
  { id: "1", when: "2m ago", entity: "MC105-A1B2C3", event: "Device online", status: "ok" },
  { id: "2", when: "14m ago", entity: "Fleet · North Route", event: "Vehicle added", status: "ok" },
  { id: "3", when: "1h ago", entity: "MC105-D4E5F6", event: "Heartbeat degraded", status: "warn" },
  { id: "4", when: "3h ago", entity: "Acme Logistics", event: "Plan assigned", status: "ok" },
  { id: "5", when: "5h ago", entity: "MC105-99XZ01", event: "Bind conflict", status: "crit" },
];

const STATUS_LABEL: Record<ActivityRow["status"], string> = {
  ok: "OK",
  warn: "Degraded",
  crit: "Failed",
};

const ACTIVITY_COLUMNS: Column<ActivityRow>[] = [
  { key: "when", header: "When", render: (r) => r.when, mono: true },
  { key: "entity", header: "Entity", render: (r) => r.entity, strong: true, mono: true },
  { key: "event", header: "Event", render: (r) => r.event },
  {
    key: "status",
    header: "Status",
    render: (r) => (
      <Badge variant={r.status}>
        <Dot variant={r.status} />
        {STATUS_LABEL[r.status]}
      </Badge>
    ),
  },
];

export default function DashboardPage() {
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 24 }}>
      <section
        style={{
          display: "grid",
          gridTemplateColumns: "repeat(auto-fit, minmax(220px, 1fr))",
          gap: 16,
        }}
      >
        <Stat
          label="Customers"
          value="—"
          icon={<Ico name="users" size={16} />}
          delta="+0"
          deltaDirection="flat"
          foot="this week"
        />
        <Stat
          label="Vehicles"
          value="—"
          icon={<Ico name="truck" size={16} />}
          delta="+0"
          deltaDirection="flat"
          foot="this week"
        />
        <Stat
          label="Devices online"
          value="—"
          icon={<Ico name="cpu" size={16} />}
          delta="0%"
          deltaDirection="flat"
          foot="of fleet"
        />
        <Stat
          label="Open alerts"
          value="—"
          icon={<Ico name="alert" size={16} />}
          delta="0"
          deltaDirection="flat"
          foot="last 24h"
        />
      </section>

      <section className="card">
        <div className="chead">
          <h3>Recent activity</h3>
          <span className="sub">Latest events across this tenant</span>
        </div>
        <div className="cbody" style={{ padding: 0 }}>
          <Table<ActivityRow>
            columns={ACTIVITY_COLUMNS}
            rows={ACTIVITY}
            rowKey={(r) => r.id}
          />
        </div>
      </section>
    </div>
  );
}
