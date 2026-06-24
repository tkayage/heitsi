"use client";

// app/(portal)/alerts/alerts-client.tsx — the Alert inbox (PORTAL-03), ported 1:1 from the Hi-Fi
// CustAlerts prototype (design/heitsi-hifi/hifi-customer3.jsx).
//
// Owns the inbox interaction:
//   - the alert feed (severity icon, title, vehicle, relative time)
//   - per-row Acknowledge → the acknowledgeAlert Server Action → POST /alerts/{id}/ack
//   - Acknowledge-all → acknowledgeAll, which iterates the per-row POST (NO bulk route exists)
//   - the All / Critical / Open segmented filter + the open-count header badge + the per-row Ack badge
//   - LIVE prepend: a same-origin EventSource on /api/stream listens for `telemetry.alarm.created`
//     frames and re-reads /alerts via the /api/alerts proxy; the arrival is announced via an
//     aria-live="polite" region (the token never reaches the browser — both hops forward it server-side).
//
// Composes @heitsi/ui primitives (Badge / Dot / Btn / Ico) — no one-off re-implementations.
import { useEffect, useMemo, useRef, useState, useTransition } from "react";
import { Badge, Btn, Dot, Ico, ToastProvider, useToast } from "@heitsi/ui";
import { acknowledgeAlert, acknowledgeAll } from "@/lib/actions/alerts";

/** The alert row as customer-bff serializes read_model.alert (snake_case). */
export interface Alert {
  id: string;
  vehicle_id: string;
  device_id: string;
  alert_source: string;
  alert_type: string;
  severity: string;
  status: string; // 'new' | 'acknowledged' | 'resolved'
  opened_at: string | null;
  acknowledged_at: string | null;
  resolved_at: string | null;
  detail?: unknown;
}

type Tone = "crit" | "warn" | "accent";
type Tab = "All" | "Critical" | "Open";
const TABS: Tab[] = ["All", "Critical", "Open"];

/** Map an alert severity to the kit's tone (crit/warn/accent). Unknown → accent. */
function toneFor(severity: string): Tone {
  const s = severity.toLowerCase();
  if (s === "critical" || s === "crit" || s === "sos" || s === "high") return "crit";
  if (s === "warning" || s === "warn" || s === "medium") return "warn";
  return "accent";
}

/** A glyph by tone — crit/warn use the alert triangle, others a flag-like activity glyph. */
function iconFor(tone: Tone): "alert" | "activity" {
  return tone === "accent" ? "activity" : "alert";
}

/** Humanize an ISO timestamp to a compact relative label (e.g. "2m ago"). */
function relativeTime(iso: string | null): string {
  if (!iso) return "—";
  const then = Date.parse(iso);
  if (Number.isNaN(then)) return "—";
  const diff = Math.max(0, Date.now() - then);
  const s = Math.round(diff / 1000);
  if (s < 60) return `${s}s ago`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m}m ago`;
  const h = Math.round(m / 60);
  if (h < 24) return `${h}h ago`;
  return `${Math.round(h / 24)}d ago`;
}

/** A readable title from the alert_type (e.g. "harsh_braking" → "Harsh braking"). */
function titleFor(a: Alert): string {
  const raw = a.alert_type || a.alert_source || "Alert";
  const spaced = raw.replace(/[_-]+/g, " ").trim();
  return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}

const isOpen = (a: Alert) => a.status === "new";

/**
 * AlertsClient — wraps the inbox in the ToastProvider so ack success/error feedback can fire.
 * The RSC page passes the server-fetched alerts in via `initial`.
 */
export function AlertsClient({ initial }: { initial: Alert[] }) {
  return (
    <ToastProvider>
      <AlertsScreen initial={initial} />
    </ToastProvider>
  );
}

function AlertsScreen({ initial }: { initial: Alert[] }) {
  const [alerts, setAlerts] = useState<Alert[]>(initial);
  const [tab, setTab] = useState<Tab>("All");
  const [pendingId, setPendingId] = useState<string | null>(null);
  const [bulkPending, startBulk] = useTransition();
  const [liveMessage, setLiveMessage] = useState("");
  const toast = useToast();

  // Keep the latest alerts in a ref so the SSE prepend can dedupe against current ids without
  // re-subscribing on every state change.
  const alertsRef = useRef(alerts);
  alertsRef.current = alerts;

  const openCount = alerts.filter(isOpen).length;

  const visible = useMemo(
    () =>
      alerts.filter((a) => {
        if (tab === "All") return true;
        if (tab === "Open") return isOpen(a);
        return toneFor(a.severity) === "crit"; // Critical
      }),
    [alerts, tab],
  );

  // LIVE prepend — open a same-origin EventSource and refetch /alerts on each alarm frame.
  useEffect(() => {
    if (typeof window === "undefined" || !("EventSource" in window)) return;

    let disposed = false;
    const es = new EventSource("/api/stream");

    const refetch = async () => {
      try {
        const res = await fetch("/api/alerts", { cache: "no-store" });
        if (!res.ok || disposed) return;
        const rows = (await res.json()) as Alert[];
        if (disposed) return;
        const prevIds = new Set(alertsRef.current.map((a) => a.id));
        const added = rows.filter((r) => !prevIds.has(r.id)).length;
        // Server already returns most-recent-first; replace wholesale so acks/new arrivals both reflect.
        setAlerts(rows);
        if (added > 0) {
          setLiveMessage(
            added === 1 ? "1 new alert" : `${added} new alerts`,
          );
        }
      } catch {
        // a failed refetch leaves the current feed intact; the next frame retries.
      }
    };

    const onAlarm = () => {
      if (!disposed) void refetch();
    };

    // The hub emits named SSE events (`event: telemetry.alarm.created`). Listen for the named alarm
    // event AND the default `message` event so the prepend works whichever the transport delivers.
    es.addEventListener("telemetry.alarm.created", onAlarm);
    es.addEventListener("message", onAlarm);

    return () => {
      disposed = true;
      es.removeEventListener("telemetry.alarm.created", onAlarm);
      es.removeEventListener("message", onAlarm);
      es.close();
    };
  }, []);

  const onAck = (a: Alert) => {
    setPendingId(a.id);
    void (async () => {
      const res = await acknowledgeAlert(a.id);
      setPendingId(null);
      if (res.ok) {
        setAlerts((d) =>
          d.map((x) =>
            x.id === a.id
              ? { ...x, status: "acknowledged", acknowledged_at: new Date().toISOString() }
              : x,
          ),
        );
        toast.push({ message: "Alert acknowledged", variant: "ok" });
      } else {
        toast.push({ message: res.error, variant: "crit" });
      }
    })();
  };

  const onAckAll = () => {
    const ids = alertsRef.current.filter(isOpen).map((a) => a.id);
    if (ids.length === 0) return;
    startBulk(async () => {
      const res = await acknowledgeAll(ids);
      if (res.ok) {
        const acked = new Set(ids);
        setAlerts((d) =>
          d.map((x) =>
            acked.has(x.id)
              ? { ...x, status: "acknowledged", acknowledged_at: new Date().toISOString() }
              : x,
          ),
        );
        toast.push({ message: "All alerts acknowledged", variant: "ok" });
      } else {
        toast.push({ message: res.error, variant: "crit" });
      }
    });
  };

  return (
    <div style={{ maxWidth: 1280, margin: "0 auto", display: "flex", flexDirection: "column", gap: 16 }}>
      {/* aria-live region — announces newly-arrived alerts to assistive tech (status is text, not color). */}
      <div role="status" aria-live="polite" className="visually-hidden" style={SR_ONLY}>
        {liveMessage}
      </div>

      <div style={{ display: "flex", alignItems: "center", gap: 12 }}>
        <h1 className="h1" style={{ fontSize: 22 }}>
          Alerts
        </h1>
        {openCount > 0 ? (
          <Badge variant="crit">
            <Dot variant="crit" />
            {openCount} open
          </Badge>
        ) : (
          <Badge variant="ok">
            <Dot variant="ok" />
            All clear
          </Badge>
        )}
        <div style={{ marginLeft: "auto", display: "flex", gap: 9 }}>
          <Btn
            size="sm"
            onClick={onAckAll}
            disabled={openCount === 0 || bulkPending}
            aria-label="Acknowledge all open alerts"
          >
            <Ico name="check" size={14} /> Acknowledge all
          </Btn>
        </div>
      </div>

      <section className="card" style={{ padding: 0 }}>
        <div className="chead">
          <div>
            <h3>Alert feed</h3>
            <span className="sub">Live · last 24 hours</span>
          </div>
          <div
            role="tablist"
            aria-label="Filter alerts"
            style={{ marginLeft: "auto", display: "flex", gap: 6 }}
          >
            {TABS.map((t) => (
              <button
                key={t}
                role="tab"
                aria-selected={tab === t}
                onClick={() => setTab(t)}
                className={`btn sm${tab === t ? " pri" : " ghost"}`}
                style={{ fontSize: 12 }}
              >
                {t}
              </button>
            ))}
          </div>
        </div>
        <div className="cbody" style={{ padding: 0 }} role="list">
          {visible.length === 0 ? (
            <div className="t3" style={{ padding: 28, textAlign: "center", fontSize: 13 }}>
              No alerts to show.
            </div>
          ) : (
            visible.map((a, i) => {
              const tone = toneFor(a.severity);
              const open = isOpen(a);
              return (
                <div
                  key={a.id}
                  role="listitem"
                  style={{
                    display: "flex",
                    alignItems: "center",
                    gap: 12,
                    padding: "14px 17px",
                    borderBottom: i < visible.length - 1 ? "1px solid var(--border)" : "none",
                  }}
                >
                  <span
                    style={{
                      width: 34,
                      height: 34,
                      borderRadius: 9,
                      background: `var(--${tone}-soft)`,
                      color: `var(--${tone})`,
                      display: "flex",
                      alignItems: "center",
                      justifyContent: "center",
                      flex: "0 0 auto",
                    }}
                  >
                    <Ico name={iconFor(tone)} size={16} />
                  </span>
                  <div style={{ flex: 1, minWidth: 0 }}>
                    <div style={{ fontSize: 13, fontWeight: 700 }}>{titleFor(a)}</div>
                    <div className="t3" style={{ fontSize: 12 }}>
                      <span className="mono">{a.vehicle_id}</span>
                    </div>
                  </div>
                  <span className="t4 mono" style={{ fontSize: 11 }}>
                    {relativeTime(a.opened_at)}
                  </span>
                  {open ? (
                    <Btn
                      size="sm"
                      variant="soft"
                      onClick={() => onAck(a)}
                      disabled={pendingId === a.id}
                      aria-label={`Acknowledge ${titleFor(a)}`}
                    >
                      {pendingId === a.id ? "Acknowledging…" : "Acknowledge"}
                    </Btn>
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
  );
}

// Screen-reader-only style for the aria-live announcer (visually hidden, still announced).
const SR_ONLY: React.CSSProperties = {
  position: "absolute",
  width: 1,
  height: 1,
  padding: 0,
  margin: -1,
  overflow: "hidden",
  clip: "rect(0 0 0 0)",
  whiteSpace: "nowrap",
  border: 0,
};
