"use client";

// app/(portal)/trips/trips-client.tsx — Trips: history list + GPS route replay (PORTAL-03), ported
// from the Hi-Fi CustPlayback transport/timeline LOOK (design/heitsi-hifi/hifi-customer3.jsx).
//
// CustPlayback in the prototype drives a VIDEO frame; here the SAME transport (play/pause/scrub,
// 1x/2x/4x speed, timeline) drives a GPS ROUTE replay animated along the /vehicles/{id}/route
// polyline on a MapLibre map. There is NO camera/video path (the deferred JT1078 milestone).
//
// Data flow: the RSC seeds the first vehicle's trip history; selecting another vehicle re-reads
// /api/vehicles/{id}/trips and selecting a trip reads /api/vehicles/{id}/route — both same-origin
// proxies that forward the user's Bearer server-side (the browser holds no token — T-09-15).
//
// Composes @heitsi/ui primitives (Btn / Badge / Dot / Ico) — no one-off re-implementations.
import dynamic from "next/dynamic";
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { Badge, Btn, Dot, Ico } from "@heitsi/ui";
import type { RoutePoint } from "./RouteReplayMap.client";

const RouteReplayMap = dynamic(() => import("./RouteReplayMap.client"), {
  ssr: false,
  loading: () => (
    <div
      className="map"
      style={{
        width: "100%",
        height: "100%",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
      }}
    >
      <span className="hs-spin" aria-hidden="true" />
    </div>
  ),
});

/** A trip row as customer-bff serializes read_model.trip (snake_case; UUIDs + RFC3339 strings). */
export interface Trip {
  id: string;
  vehicle_id: string;
  device_id: string;
  started_at: string | null;
  ended_at: string | null;
  distance_m: number;
  status: string;
  start_lat: number | null;
  start_lon: number | null;
  end_lat: number | null;
  end_lon: number | null;
}

export interface VehicleRef {
  vehicle_id: string;
}

const SPEEDS = [1, 2, 4] as const;
type Speed = (typeof SPEEDS)[number];

function fmtDate(iso: string | null): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "—";
  return d.toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

function fmtDuration(start: string | null, end: string | null): string {
  if (!start || !end) return "—";
  const ms = Date.parse(end) - Date.parse(start);
  if (Number.isNaN(ms) || ms < 0) return "—";
  const mins = Math.round(ms / 60000);
  if (mins < 60) return `${mins}m`;
  const h = Math.floor(mins / 60);
  return `${h}h ${mins % 60}m`;
}

function fmtDistance(m: number): string {
  if (!Number.isFinite(m)) return "—";
  return m >= 1000 ? `${(m / 1000).toFixed(1)} km` : `${Math.round(m)} m`;
}

function fmtClock(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  const mm = Math.floor(s / 60);
  const ss = s % 60;
  return `${mm}:${ss.toString().padStart(2, "0")}`;
}

/** Does the runtime prefer reduced motion? (drives whether the replay animates or steps statically). */
function prefersReducedMotion(): boolean {
  return (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  );
}

// Wall-clock seconds a full replay takes at 1x (so the marker visibly travels regardless of point count).
const REPLAY_BASE_SECONDS = 30;

export function TripsClient({
  vehicles,
  initialVehicleId,
  initialTrips,
}: {
  vehicles: VehicleRef[];
  initialVehicleId: string | null;
  initialTrips: Trip[];
}) {
  const [vehicleId, setVehicleId] = useState<string | null>(initialVehicleId);
  const [trips, setTrips] = useState<Trip[]>(initialTrips);
  const [tripsError, setTripsError] = useState<string | null>(null);
  const [selectedTrip, setSelectedTrip] = useState<Trip | null>(null);
  const [points, setPoints] = useState<RoutePoint[]>([]);
  const [routeError, setRouteError] = useState<string | null>(null);
  const [routeLoading, setRouteLoading] = useState(false);

  // Transport state.
  const [playing, setPlaying] = useState(false);
  const [progress, setProgress] = useState(0); // 0..1
  const [speed, setSpeed] = useState<Speed>(1);
  const rafRef = useRef<number | null>(null);
  const lastTsRef = useRef<number | null>(null);

  // Re-read the history list when the vehicle changes (skip the RSC-seeded first vehicle).
  const loadTrips = useCallback(async (id: string) => {
    setTripsError(null);
    try {
      const res = await fetch(`/api/vehicles/${id}/trips`, { cache: "no-store" });
      if (!res.ok) throw new Error(`trips ${res.status}`);
      setTrips((await res.json()) as Trip[]);
    } catch {
      setTrips([]);
      setTripsError("Couldn’t load trip history. Try another vehicle.");
    }
  }, []);

  const onSelectVehicle = (id: string) => {
    if (id === vehicleId) return;
    setVehicleId(id);
    setSelectedTrip(null);
    setPoints([]);
    setProgress(0);
    setPlaying(false);
    void loadTrips(id);
  };

  // Load the route polyline for a selected trip's vehicle.
  const onSelectTrip = (trip: Trip) => {
    setSelectedTrip(trip);
    setProgress(0);
    setPlaying(false);
    setRouteError(null);
    setRouteLoading(true);
    void (async () => {
      try {
        const res = await fetch(`/api/vehicles/${trip.vehicle_id}/route`, {
          cache: "no-store",
        });
        if (!res.ok) throw new Error(`route ${res.status}`);
        const rows = (await res.json()) as RoutePoint[];
        setPoints(rows);
        if (rows.length === 0) setRouteError("No route points recorded for this trip.");
      } catch {
        setPoints([]);
        setRouteError("Couldn’t load the route. Try again.");
      } finally {
        setRouteLoading(false);
      }
    })();
  };

  // Animation loop — advance progress while playing. prefers-reduced-motion users get a static frame
  // (we never auto-advance); they can still scrub the timeline manually.
  useEffect(() => {
    if (!playing) {
      if (rafRef.current != null) cancelAnimationFrame(rafRef.current);
      rafRef.current = null;
      lastTsRef.current = null;
      return;
    }
    if (prefersReducedMotion()) {
      // Honor the OS setting: do not animate. Park at the current frame; scrubbing still works.
      setPlaying(false);
      return;
    }
    const tick = (ts: number) => {
      if (lastTsRef.current == null) lastTsRef.current = ts;
      const dt = (ts - lastTsRef.current) / 1000;
      lastTsRef.current = ts;
      setProgress((p) => {
        const next = p + (dt * speed) / REPLAY_BASE_SECONDS;
        if (next >= 1) {
          setPlaying(false);
          return 1;
        }
        return next;
      });
      rafRef.current = requestAnimationFrame(tick);
    };
    rafRef.current = requestAnimationFrame(tick);
    return () => {
      if (rafRef.current != null) cancelAnimationFrame(rafRef.current);
      rafRef.current = null;
      lastTsRef.current = null;
    };
  }, [playing, speed]);

  const togglePlay = () => {
    setProgress((p) => (p >= 1 ? 0 : p)); // restart from 0 if at the end
    setPlaying((v) => !v);
  };

  const replaySeconds = REPLAY_BASE_SECONDS / speed;
  const elapsed = progress * replaySeconds;

  const hasRoute = points.length > 0;

  const tripList = useMemo(() => trips, [trips]);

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
          Trips
        </h1>
        <Badge variant="accent">
          <Dot variant="accent" />
          Route replay
        </Badge>
        {vehicles.length > 0 && (
          <div style={{ marginLeft: "auto", display: "flex", alignItems: "center", gap: 8 }}>
            <label className="t3" htmlFor="trip-vehicle" style={{ fontSize: 12 }}>
              Vehicle
            </label>
            <select
              id="trip-vehicle"
              className="input"
              value={vehicleId ?? ""}
              onChange={(e) => onSelectVehicle(e.currentTarget.value)}
              style={{ fontSize: 13 }}
            >
              {vehicles.map((v) => (
                <option key={v.vehicle_id} value={v.vehicle_id}>
                  {v.vehicle_id}
                </option>
              ))}
            </select>
          </div>
        )}
      </div>

      <div
        style={{
          display: "grid",
          gridTemplateColumns: "minmax(280px, 360px) 1fr",
          gap: 16,
          alignItems: "stretch",
        }}
      >
        {/* History list */}
        <section className="card" style={{ padding: 0, display: "flex", flexDirection: "column" }}>
          <div className="chead">
            <div>
              <h3>Trip history</h3>
              <span className="sub">Most recent first</span>
            </div>
          </div>
          <div className="cbody" style={{ padding: 0, overflowY: "auto", maxHeight: 520 }} role="list">
            {tripsError ? (
              <div className="t3" style={{ padding: 24, textAlign: "center", fontSize: 13 }}>
                {tripsError}
              </div>
            ) : tripList.length === 0 ? (
              <div className="t3" style={{ padding: 28, textAlign: "center", fontSize: 13 }}>
                No trips recorded yet.
              </div>
            ) : (
              tripList.map((t, i) => {
                const isSel = selectedTrip?.id === t.id;
                return (
                  <button
                    key={t.id}
                    role="listitem"
                    onClick={() => onSelectTrip(t)}
                    aria-current={isSel}
                    style={{
                      width: "100%",
                      textAlign: "left",
                      display: "flex",
                      flexDirection: "column",
                      gap: 4,
                      padding: "13px 16px",
                      cursor: "pointer",
                      background: isSel ? "var(--accent-soft)" : "transparent",
                      borderLeft: `3px solid ${isSel ? "var(--accent)" : "transparent"}`,
                      borderBottom: i < tripList.length - 1 ? "1px solid var(--border)" : "none",
                    }}
                  >
                    <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                      <span style={{ fontSize: 13, fontWeight: 700 }}>{fmtDate(t.started_at)}</span>
                      <Badge variant={t.status === "active" ? "ok" : "accent"}>{t.status}</Badge>
                    </div>
                    <div className="t3" style={{ fontSize: 12, display: "flex", gap: 12 }}>
                      <span className="tnum">{fmtDistance(t.distance_m)}</span>
                      <span className="tnum">{fmtDuration(t.started_at, t.ended_at)}</span>
                    </div>
                  </button>
                );
              })
            )}
          </div>
        </section>

        {/* Replay map + transport */}
        <section className="card" style={{ padding: 0, display: "flex", flexDirection: "column" }}>
          <div className="chead">
            <div>
              <h3>{selectedTrip ? `Replay · ${fmtDate(selectedTrip.started_at)}` : "Route replay"}</h3>
              <span className="sub">GPS route · {selectedTrip ? fmtDistance(selectedTrip.distance_m) : "select a trip"}</span>
            </div>
          </div>

          <div style={{ position: "relative", height: 420, minHeight: 420 }}>
            {selectedTrip && hasRoute ? (
              <RouteReplayMap points={points} progress={progress} />
            ) : (
              <div
                className="t3"
                style={{
                  height: "100%",
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "center",
                  textAlign: "center",
                  fontSize: 13,
                  padding: 24,
                }}
                role="status"
              >
                {routeLoading
                  ? "Loading route…"
                  : routeError
                    ? routeError
                    : "Select a trip to replay its GPS route on the map."}
              </div>
            )}
          </div>

          {/* Transport — play/pause/scrub/speed. Disabled until a route is loaded. */}
          <div
            style={{
              display: "flex",
              alignItems: "center",
              gap: 12,
              padding: "12px 16px",
              borderTop: "1px solid var(--border)",
            }}
          >
            <Btn
              size="sm"
              variant="pri"
              onClick={togglePlay}
              disabled={!hasRoute}
              aria-label={playing ? "Pause replay" : "Play replay"}
            >
              <Ico name="activity" size={14} />
              {playing ? "Pause" : "Play"}
            </Btn>

            <input
              type="range"
              min={0}
              max={1000}
              value={Math.round(progress * 1000)}
              onChange={(e) => {
                setPlaying(false);
                setProgress(Number(e.currentTarget.value) / 1000);
              }}
              disabled={!hasRoute}
              aria-label="Scrub replay timeline"
              style={{ flex: 1 }}
            />

            <span className="mono t3" style={{ fontSize: 12, minWidth: 88, textAlign: "right" }}>
              {fmtClock(elapsed)} / {fmtClock(replaySeconds)}
            </span>

            <div role="group" aria-label="Playback speed" style={{ display: "flex", gap: 6 }}>
              {SPEEDS.map((s) => (
                <button
                  key={s}
                  onClick={() => setSpeed(s)}
                  aria-pressed={speed === s}
                  disabled={!hasRoute}
                  className={`btn sm${speed === s ? " pri" : " ghost"}`}
                  style={{ fontSize: 12 }}
                >
                  {s}x
                </button>
              ))}
            </div>
          </div>
        </section>
      </div>
    </div>
  );
}
