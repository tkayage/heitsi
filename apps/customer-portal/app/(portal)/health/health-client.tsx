"use client";

// app/(portal)/health/health-client.tsx — Device Health (PORTAL-05). Composes Card + Stat + Dot
// status tiles for GPS fix, signal/network, battery/power, last-seen, and SD/storage (UI-SPEC §4),
// surfacing offline/stale-device state clearly. A device selector re-reads the snapshot via the
// same-origin /api/devices/{id}/health proxy (the browser holds no token — T-09-15).
//
// Composes @heitsi/ui primitives (Stat / Badge / Dot / Ico) — no one-off re-implementations.
import { useState } from "react";
import { Badge, Dot, Ico, Stat } from "@heitsi/ui";

/** A device-health snapshot as customer-bff serializes read_model.device_health (snake_case). */
export interface DeviceHealth {
  device_id: string;
  vehicle_id: string;
  online: boolean;
  gps_status: string | null;
  network_status: string | null;
  network_type: string | null;
  recording_status: string | null;
  storage_status: string | null;
  storage_capacity: number | null;
  storage_available: number | null;
  firmware_version: string | null;
  battery_or_power_status: string | null;
  last_status_at: string | null;
  updated_at: string | null;
}

export interface DeviceRef {
  device_id: string;
  vehicle_id: string;
}

type Tone = "ok" | "warn" | "crit" | "accent";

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

/** A coarse tone from a free-form status string (ok/good/fixed → ok, weak/degraded → warn, else crit). */
function statusTone(status: string | null): Tone {
  if (!status) return "warn";
  const s = status.toLowerCase();
  if (/(ok|good|fix|3d|online|nominal|full|active)/.test(s)) return "ok";
  if (/(weak|degraded|partial|low|stale)/.test(s)) return "warn";
  if (/(none|off|fault|error|fail|lost)/.test(s)) return "crit";
  return "accent";
}

function fmtBytes(n: number | null): string {
  if (n == null) return "—";
  if (n >= 1 << 30) return `${(n / (1 << 30)).toFixed(1)} GB`;
  if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(0)} MB`;
  return `${n} B`;
}

export function HealthClient({
  devices,
  initialDeviceId,
  initial,
}: {
  devices: DeviceRef[];
  initialDeviceId: string | null;
  initial: DeviceHealth | null;
}) {
  const [deviceId, setDeviceId] = useState<string | null>(initialDeviceId);
  const [health, setHealth] = useState<DeviceHealth | null>(initial);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const onSelect = (id: string) => {
    if (id === deviceId) return;
    setDeviceId(id);
    setLoading(true);
    setError(null);
    void (async () => {
      try {
        const res = await fetch(`/api/devices/${id}/health`, { cache: "no-store" });
        if (res.status === 404) {
          setHealth(null);
          setError(null);
          return;
        }
        if (!res.ok) throw new Error(`health ${res.status}`);
        setHealth((await res.json()) as DeviceHealth);
      } catch {
        setHealth(null);
        setError("Couldn’t load device health. Try again.");
      } finally {
        setLoading(false);
      }
    })();
  };

  const online = health?.online ?? false;
  const storagePct =
    health && health.storage_capacity && health.storage_available != null
      ? Math.round(
          ((health.storage_capacity - health.storage_available) / health.storage_capacity) * 100,
        )
      : null;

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
          Device health
        </h1>
        {health ? (
          online ? (
            <Badge variant="ok">
              <Dot variant="ok" pulse />
              Online
            </Badge>
          ) : (
            <Badge variant="crit">
              <Dot variant="crit" />
              Offline
            </Badge>
          )
        ) : null}
        {devices.length > 0 && (
          <div style={{ marginLeft: "auto", display: "flex", alignItems: "center", gap: 8 }}>
            <label className="t3" htmlFor="health-device" style={{ fontSize: 12 }}>
              Device
            </label>
            <select
              id="health-device"
              className="input"
              value={deviceId ?? ""}
              onChange={(e) => onSelect(e.currentTarget.value)}
              style={{ fontSize: 13 }}
            >
              {devices.map((d) => (
                <option key={d.device_id} value={d.device_id}>
                  {d.vehicle_id} · {d.device_id.slice(0, 8)}
                </option>
              ))}
            </select>
          </div>
        )}
      </div>

      {loading ? (
        <div className="card t3" style={{ padding: 32, textAlign: "center", fontSize: 13 }} role="status">
          Loading device health…
        </div>
      ) : error ? (
        <div className="card t3" style={{ padding: 32, textAlign: "center", fontSize: 13 }}>
          {error}
        </div>
      ) : !health ? (
        <div className="card t3" style={{ padding: 32, textAlign: "center", fontSize: 13 }}>
          No health snapshot for this device yet.
        </div>
      ) : (
        <section
          style={{
            display: "grid",
            gridTemplateColumns: "repeat(auto-fit, minmax(220px, 1fr))",
            gap: 16,
          }}
        >
          <Stat
            label="GPS fix"
            value={health.gps_status ?? "—"}
            icon={<Ico name="activity" size={16} color={`var(--${statusTone(health.gps_status)})`} />}
            foot="positioning"
          />
          <Stat
            label="Network"
            value={health.network_status ?? "—"}
            icon={<Ico name="link" size={16} color={`var(--${statusTone(health.network_status)})`} />}
            foot={health.network_type ?? "signal"}
          />
          <Stat
            label="Power"
            value={health.battery_or_power_status ?? "—"}
            icon={<Ico name="cpu" size={16} color={`var(--${statusTone(health.battery_or_power_status)})`} />}
            foot="battery / power"
          />
          <Stat
            label="Last seen"
            value={relativeTime(health.last_status_at)}
            icon={<Ico name="bell" size={16} color={`var(--${online ? "ok" : "crit"})`} />}
            foot={online ? "device online" : "device offline"}
          />
          <Stat
            label="Storage"
            value={storagePct == null ? (health.storage_status ?? "—") : `${storagePct}% used`}
            icon={<Ico name="layers" size={16} color={`var(--${statusTone(health.storage_status)})`} />}
            foot={
              health.storage_capacity == null
                ? "SD / storage"
                : `${fmtBytes(health.storage_available)} free of ${fmtBytes(health.storage_capacity)}`
            }
          />
          <Stat
            label="Firmware"
            value={health.firmware_version ?? "—"}
            icon={<Ico name="shield" size={16} />}
            foot="installed version"
          />
        </section>
      )}
    </div>
  );
}
