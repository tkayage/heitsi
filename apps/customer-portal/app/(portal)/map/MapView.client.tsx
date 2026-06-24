"use client";

// app/(portal)/map/MapView.client.tsx — the client-only MapLibre live map (PORTAL-02 / PORTAL-07 /
// SSE-01). Loaded via next/dynamic({ ssr:false }) from MapClient because maplibre-gl touches
// `window`.
//
// Contract:
//   - the map is created ONCE in useEffect([]) and never re-created on render (Pitfall 4)
//   - markers live in a useRef(Map<vehicleId, Marker>) and MUTATE in place via the markers util's
//     upsertMarker (setLngLat) — never remove+recreate on update (PORTAL-07)
//   - the live deltas + connection state come from useLiveLocations (the SSE proxy → polling
//     fallback state machine); the staleness pill renders Live / Stale / Reconnecting / Polling
//   - free/OSM raster tiles by default; swappable via NEXT_PUBLIC_MAP_STYLE_URL with no code change
import { useEffect, useMemo, useRef, useState } from "react";
import maplibregl from "maplibre-gl";
import "maplibre-gl/dist/maplibre-gl.css";
import { Badge, Btn, Dot, Ico, SearchInput } from "@heitsi/ui";
import {
  useLiveLocations,
  type VehicleLocation,
  type LiveStatus,
} from "@/lib/useLiveLocations";
import { upsertMarker, type MarkerLike } from "@/lib/markers";
import type { EventSourceLike } from "@/lib/useLiveLocations";

/** Adapt a native EventSource to the hook's EventSourceLike (narrower MessageEvent → {data}). */
function adaptEventSource(es: EventSource): EventSourceLike {
  const like: EventSourceLike = {
    onmessage: null,
    onerror: null,
    onopen: null,
    addEventListener: (type, cb) =>
      es.addEventListener(type, (ev) => cb({ data: (ev as MessageEvent).data })),
    close: () => es.close(),
  };
  es.onopen = (ev) => like.onopen?.(ev);
  es.onerror = (ev) => like.onerror?.(ev);
  es.onmessage = (ev) => like.onmessage?.({ data: ev.data });
  return like;
}

// Free OSM raster style (no API key, no billing) — the locked v1.1 default. Operators swap to a
// keyed vector provider later via NEXT_PUBLIC_MAP_STYLE_URL with zero code change.
const DEFAULT_STYLE: maplibregl.StyleSpecification = {
  version: 8,
  sources: {
    osm: {
      type: "raster",
      tiles: ["https://tile.openstreetmap.org/{z}/{x}/{y}.png"],
      tileSize: 256,
      attribution: "© OpenStreetMap contributors",
    },
  },
  layers: [{ id: "osm", type: "raster", source: "osm" }],
};

const POLL_SECONDS = 5;
const STALENESS_MS = 15_000;

// Dar es Salaam — a sensible default center until markers seed the view (matches the prototype).
const DEFAULT_CENTER: [number, number] = [39.2083, -6.7924];

type StatusKind = "moving" | "idle" | "stopped";

/** Derive a coarse status from speed (the read model has no explicit status column). */
function statusFromSpeed(speed?: number | null): StatusKind {
  if (speed == null) return "stopped";
  if (speed > 3) return "moving";
  if (speed > 0) return "idle";
  return "stopped";
}

const TONE_BY_STATUS: Record<StatusKind, "ok" | "warn" | "crit"> = {
  moving: "ok",
  idle: "warn",
  stopped: "crit",
};

/** A truck-pin marker element, themed by status via a data attribute (markers util sets it too). */
function makeMarkerElement(status: StatusKind, label: string): HTMLDivElement {
  const el = document.createElement("div");
  el.className = "hs-vehicle-marker";
  el.dataset.status = status;
  el.setAttribute("role", "img");
  el.setAttribute("aria-label", `Vehicle ${label}`);
  el.style.cssText =
    "width:30px;height:30px;border-radius:9px;display:flex;align-items:center;justify-content:center;cursor:pointer;box-shadow:var(--sh-md);border:2px solid var(--surface);background:var(--surface);";
  const tone = TONE_BY_STATUS[status];
  el.innerHTML = `<svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="var(--${tone})" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="1" y="3" width="15" height="13" rx="1"/><path d="M16 8h4l3 3v5h-7z"/><circle cx="5.5" cy="18.5" r="2.5"/><circle cx="18.5" cy="18.5" r="2.5"/></svg>`;
  return el;
}

const PILL: Record<
  LiveStatus,
  { tone: "ok" | "warn" | "accent"; pulse: boolean; label: (n: number | null) => string }
> = {
  Live: {
    tone: "ok",
    pulse: true,
    label: (n) => (n == null ? "Live" : `Live · updated ${n}s ago`),
  },
  Stale: {
    tone: "warn",
    pulse: false,
    label: (n) => (n == null ? "Stale" : `Stale · last update ${n}s ago`),
  },
  Reconnecting: { tone: "warn", pulse: true, label: () => "Reconnecting…" },
  Polling: { tone: "accent", pulse: false, label: () => `Polling every ${POLL_SECONDS}s` },
};

const FILTERS = ["All", "Moving", "Idle", "Stopped"] as const;
type Filter = (typeof FILTERS)[number];

export default function MapView({ initial }: { initial: VehicleLocation[] }) {
  const mapContainer = useRef<HTMLDivElement | null>(null);
  const mapRef = useRef<maplibregl.Map | null>(null);
  const markers = useRef<Map<string, MarkerLike>>(new Map());
  const mapReady = useRef(false);

  const [selected, setSelected] = useState<string | null>(
    initial[0]?.vehicle_id ?? null,
  );
  const [filter, setFilter] = useState<Filter>("All");
  const [query, setQuery] = useState("");

  // Same-origin polling fetcher for the SSE fallback. The browser holds no token, so it calls the
  // same-origin /api/locations route, which forwards the user's Bearer to the BFF server-side.
  const fetchLocations = useMemo(
    () => async (): Promise<VehicleLocation[]> => {
      const res = await fetch("/api/locations", { cache: "no-store" });
      if (!res.ok) throw new Error(`locations ${res.status}`);
      return (await res.json()) as VehicleLocation[];
    },
    [],
  );

  const { vehicles, status, lastEventAt } = useLiveLocations({
    initial,
    // Adapt the native EventSource to EventSourceLike. The native MessageEvent has a wider type than
    // the hook's { data: string }, so wrap it (a plain cast would fail the stricter onmessage
    // setter). When unavailable, leave undefined → the hook starts in Polling.
    eventSourceFactory:
      typeof window !== "undefined" && "EventSource" in window
        ? (url) => adaptEventSource(new EventSource(url))
        : undefined,
    fetchLocations,
    stalenessMs: STALENESS_MS,
    pollMs: POLL_SECONDS * 1000,
    maxRetries: 3,
  });

  // Create the map exactly ONCE.
  useEffect(() => {
    if (!mapContainer.current || mapRef.current) return;
    const styleUrl = process.env.NEXT_PUBLIC_MAP_STYLE_URL;
    const seed = initial.find((v) => v.latitude != null && v.longitude != null);
    const map = new maplibregl.Map({
      container: mapContainer.current,
      style: styleUrl && styleUrl.length > 0 ? styleUrl : DEFAULT_STYLE,
      center:
        seed && seed.longitude != null && seed.latitude != null
          ? [seed.longitude, seed.latitude]
          : DEFAULT_CENTER,
      zoom: 11,
      attributionControl: { compact: true },
    });
    map.addControl(new maplibregl.NavigationControl({ showCompass: false }), "top-right");
    map.on("load", () => {
      mapReady.current = true;
      mapRef.current = map;
      // Force the first marker sync once the style is ready.
      setSelected((s) => s);
    });
    mapRef.current = map;
    return () => {
      map.remove();
      mapRef.current = null;
      markers.current.clear();
      mapReady.current = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Apply every vehicle delta to its marker IN PLACE (no churn). Runs on each `vehicles` change.
  useEffect(() => {
    const map = mapRef.current;
    if (!map) return;
    for (const v of vehicles) {
      if (v.latitude == null || v.longitude == null) continue;
      const kind = (v.status as StatusKind) ?? statusFromSpeed(v.speed);
      upsertMarker(
        map,
        markers.current,
        { vehicleId: v.vehicle_id, lng: v.longitude, lat: v.latitude, status: kind },
        (u) => {
          const el = makeMarkerElement(
            (u.status as StatusKind) ?? "stopped",
            u.vehicleId,
          );
          el.addEventListener("click", () => setSelected(u.vehicleId));
          return new maplibregl.Marker({ element: el }) as unknown as MarkerLike;
        },
      );
    }
  }, [vehicles]);

  const secondsAgo =
    lastEventAt == null ? null : Math.max(0, Math.round((Date.now() - lastEventAt) / 1000));
  const pill = PILL[status];

  const filtered = vehicles.filter((v) => {
    const kind = (v.status as StatusKind) ?? statusFromSpeed(v.speed);
    if (filter !== "All" && kind !== (filter.toLowerCase() as StatusKind)) return false;
    if (query && !v.vehicle_id.toLowerCase().includes(query.toLowerCase())) return false;
    return true;
  });

  const selectedVehicle = vehicles.find((v) => v.vehicle_id === selected) ?? null;
  const activeCount = vehicles.filter(
    (v) => statusFromSpeed(v.speed) === "moving",
  ).length;

  return (
    <div style={{ display: "flex", width: "100%", height: "100%" }}>
      {/* vehicle rail */}
      <aside
        style={{
          width: 320,
          flex: "0 0 320px",
          background: "var(--surface)",
          borderRight: "1px solid var(--border)",
          display: "flex",
          flexDirection: "column",
        }}
        aria-label="Live fleet"
      >
        <div style={{ padding: "16px 16px 12px", borderBottom: "1px solid var(--border)" }}>
          <div style={{ display: "flex", alignItems: "center", gap: 8, marginBottom: 12 }}>
            <h2 className="h2" style={{ fontSize: 16 }}>
              Live fleet
            </h2>
            <Badge variant="ok">{activeCount} active</Badge>
          </div>
          <SearchInput
            placeholder="Search vehicle…"
            value={query}
            onChange={(e) => setQuery(e.currentTarget.value)}
            aria-label="Search vehicles"
          />
          <div
            role="tablist"
            aria-label="Filter vehicles by status"
            style={{ display: "flex", gap: 6, marginTop: 10 }}
          >
            {FILTERS.map((f) => (
              <button
                key={f}
                role="tab"
                aria-selected={filter === f}
                onClick={() => setFilter(f)}
                className={`btn sm${filter === f ? " pri" : " ghost"}`}
                style={{ flex: 1, fontSize: 12 }}
              >
                {f}
              </button>
            ))}
          </div>
        </div>
        <div style={{ flex: 1, overflowY: "auto" }} role="list">
          {filtered.length === 0 ? (
            <div className="t3" style={{ padding: 24, textAlign: "center", fontSize: 12.5 }}>
              No vehicles match.
            </div>
          ) : (
            filtered.map((v) => {
              const kind = statusFromSpeed(v.speed);
              const isSel = v.vehicle_id === selected;
              return (
                <div
                  key={v.vehicle_id}
                  role="listitem"
                  tabIndex={0}
                  onClick={() => setSelected(v.vehicle_id)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" || e.key === " ") {
                      e.preventDefault();
                      setSelected(v.vehicle_id);
                    }
                  }}
                  aria-current={isSel}
                  style={{
                    display: "flex",
                    alignItems: "center",
                    gap: 11,
                    padding: "13px 16px",
                    cursor: "pointer",
                    borderBottom: "1px solid var(--border)",
                    borderLeft: `3px solid ${isSel ? "var(--accent)" : "transparent"}`,
                    background: isSel ? "var(--accent-soft)" : "transparent",
                  }}
                >
                  <div
                    style={{
                      width: 38,
                      height: 38,
                      borderRadius: 9,
                      background: isSel ? "var(--surface)" : "var(--surface-3)",
                      display: "flex",
                      alignItems: "center",
                      justifyContent: "center",
                      flex: "0 0 auto",
                    }}
                  >
                    <Ico name="truck" size={19} color={`var(--${TONE_BY_STATUS[kind]})`} />
                  </div>
                  <div style={{ flex: 1, minWidth: 0 }}>
                    <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
                      <span
                        className="mono"
                        style={{ fontSize: 13, fontWeight: 700, whiteSpace: "nowrap" }}
                      >
                        {v.vehicle_id}
                      </span>
                      <Dot variant={TONE_BY_STATUS[kind]} pulse={kind === "moving"} />
                    </div>
                    <div
                      className="t3"
                      style={{
                        fontSize: 11.5,
                        whiteSpace: "nowrap",
                        overflow: "hidden",
                        textOverflow: "ellipsis",
                      }}
                    >
                      {kind}
                    </div>
                  </div>
                  <div style={{ textAlign: "right" }}>
                    <div className="tnum" style={{ fontSize: 14, fontWeight: 800 }}>
                      {v.speed == null ? "—" : Math.round(v.speed)}
                    </div>
                    <div className="t4" style={{ fontSize: 9.5, fontWeight: 600 }}>
                      km/h
                    </div>
                  </div>
                </div>
              );
            })
          )}
        </div>
      </aside>

      {/* map pane */}
      <div style={{ flex: 1, position: "relative" }}>
        <div className="map" ref={mapContainer} style={{ width: "100%", height: "100%" }} />

        {/* staleness pill — the SSE connection/freshness surface (status is text, not color-only) */}
        <div
          style={{ position: "absolute", top: 16, right: 16, zIndex: 10, display: "flex", gap: 8 }}
        >
          <div
            role="status"
            aria-live="polite"
            style={{
              background: "var(--surface)",
              border: "1px solid var(--border)",
              borderRadius: "var(--r-sm)",
              padding: "7px 12px",
              boxShadow: "var(--sh-md)",
              display: "flex",
              alignItems: "center",
              gap: 8,
              fontSize: 12.5,
              fontWeight: 600,
            }}
          >
            <Dot variant={pill.tone} pulse={pill.pulse} />
            {pill.label(secondsAgo)}
          </div>
        </div>

        {/* selected vehicle floating card */}
        {selectedVehicle && (
          <div
            style={{
              position: "absolute",
              left: 16,
              bottom: 16,
              width: 360,
              zIndex: 10,
              background: "var(--surface)",
              border: "1px solid var(--border)",
              borderRadius: "var(--r-lg)",
              boxShadow: "var(--sh-lg)",
              overflow: "hidden",
            }}
          >
            <div
              style={{
                padding: "14px 16px",
                display: "flex",
                alignItems: "center",
                gap: 11,
                borderBottom: "1px solid var(--border)",
              }}
            >
              <div
                style={{
                  width: 40,
                  height: 40,
                  borderRadius: 10,
                  background: "var(--accent-soft)",
                  color: "var(--accent)",
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "center",
                }}
              >
                <Ico name="truck" size={20} />
              </div>
              <div style={{ flex: 1 }}>
                <div style={{ display: "flex", alignItems: "center", gap: 7 }}>
                  <span className="mono" style={{ fontSize: 15, fontWeight: 700 }}>
                    {selectedVehicle.vehicle_id}
                  </span>
                  {(() => {
                    const k = statusFromSpeed(selectedVehicle.speed);
                    return (
                      <Badge variant={TONE_BY_STATUS[k]}>
                        {k.charAt(0).toUpperCase() + k.slice(1)}
                      </Badge>
                    );
                  })()}
                </div>
              </div>
            </div>
            <div
              style={{
                display: "grid",
                gridTemplateColumns: "repeat(3,1fr)",
                borderBottom: "1px solid var(--border)",
              }}
            >
              {(
                [
                  ["Speed", selectedVehicle.speed == null ? "—" : Math.round(selectedVehicle.speed), "km/h"],
                  ["Heading", selectedVehicle.heading == null ? "—" : `${Math.round(selectedVehicle.heading)}°`, ""],
                  ["Position", selectedVehicle.latitude == null ? "—" : selectedVehicle.latitude.toFixed(3), ""],
                ] as const
              ).map(([label, val, unit], i) => (
                <div
                  key={label}
                  style={{ padding: "11px 14px", borderRight: i < 2 ? "1px solid var(--border)" : "none" }}
                >
                  <div
                    className="t4"
                    style={{
                      fontSize: 10.5,
                      fontWeight: 600,
                      textTransform: "uppercase",
                      letterSpacing: ".06em",
                    }}
                  >
                    {label}
                  </div>
                  <div style={{ fontSize: 17, fontWeight: 800 }} className="tnum">
                    {val}
                    {unit && (
                      <span className="t3" style={{ fontSize: 11, fontWeight: 600, marginLeft: 2 }}>
                        {unit}
                      </span>
                    )}
                  </div>
                </div>
              ))}
            </div>
            {/* Phase-9 actions: Replay (GPS route) + Alerts. NO "Live video" (deferred video). */}
            <div style={{ padding: "11px 14px", display: "flex", gap: 8 }}>
              <Btn size="sm" aria-label="Replay route">
                <Ico name="activity" size={14} /> Replay
              </Btn>
              <Btn size="sm" aria-label="View alerts">
                <Ico name="bell" size={14} /> Alerts
              </Btn>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
