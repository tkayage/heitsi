// lib/useLiveLocations.ts — the SSE-01 connection/freshness state machine.
//
// Owns the live-location lifecycle for the map screen: open an EventSource against the same-origin
// /api/stream proxy (which forwards the user's Bearer server-side — the token never reaches the
// browser), apply position frames into a per-vehicle map with a `lastUpdateAt`, and surface one of
// four states for the staleness pill:
//   Live          — connected and an event arrived within the staleness threshold
//   Stale         — connected but no event past the threshold
//   Reconnecting  — the stream errored and is retrying (within the retry cap)
//   Polling       — SSE gave up (past the cap) or is unavailable → interval-poll /vehicles/locations
//
// EVERY network/timer dependency is injectable (EventSource ctor, locations fetcher, thresholds) so
// the whole state machine is unit-testable in vitest with fake timers and no real network.
"use client";

import { useEffect, useRef, useState, useCallback } from "react";

/** The client projection of a vehicle's latest position (subset of GET /vehicles/locations). */
export interface VehicleLocation {
  vehicle_id: string;
  latitude: number | null;
  longitude: number | null;
  speed?: number | null;
  heading?: number | null;
  status?: string;
  /** epoch ms of the last update we applied for this vehicle (client-tracked). */
  lastUpdateAt?: number;
}

/** The four pill states (UI-SPEC §1). */
export type LiveStatus = "Live" | "Stale" | "Reconnecting" | "Polling";

/** Minimal EventSource surface the hook uses (so a mock can stand in). */
export interface EventSourceLike {
  onmessage: ((ev: { data: string }) => void) | null;
  onerror: ((ev: unknown) => void) | null;
  onopen: ((ev: unknown) => void) | null;
  addEventListener(type: string, cb: (ev: { data: string }) => void): void;
  close(): void;
}

export interface LiveLocationsOptions {
  /** Initial fleet from the RSC GET /vehicles/locations render (seeds the map). */
  initial: VehicleLocation[];
  /** Factory for the EventSource. `undefined` → EventSource unavailable → go straight to Polling. */
  eventSourceFactory?: (url: string) => EventSourceLike;
  /** Fetches the full fleet for the polling fallback (same-origin BFF read). */
  fetchLocations: () => Promise<VehicleLocation[]>;
  /** No event past this many ms (while connected) → Stale. */
  stalenessMs?: number;
  /** Polling interval (ms) once in fallback. */
  pollMs?: number;
  /** EventSource onerror count before giving up on SSE and falling to polling. */
  maxRetries?: number;
}

const STREAM_URL = "/api/stream";

/** The SSE frame the hub emits: `data: {"event_type","vehicle_id","payload":{...}}`. */
interface SseFrame {
  event_type: string;
  vehicle_id?: string;
  payload?: {
    latitude?: number;
    longitude?: number;
    speed?: number;
    heading?: number;
  } | null;
}

export interface UseLiveLocationsResult {
  vehicles: VehicleLocation[];
  status: LiveStatus;
  /** epoch ms of the most recent applied event/poll (drives "updated {n}s ago"). */
  lastEventAt: number | null;
}

export function useLiveLocations(
  opts: LiveLocationsOptions,
): UseLiveLocationsResult {
  const {
    initial,
    eventSourceFactory,
    fetchLocations,
    stalenessMs = 15_000,
    pollMs = 5_000,
    maxRetries = 3,
  } = opts;

  // The fleet, keyed by vehicle_id, held in a ref to avoid re-subscribing on every update; mirrored
  // into state only when it changes so React re-renders the rail/pill.
  const fleetRef = useRef<Map<string, VehicleLocation>>(
    new Map(initial.map((v) => [v.vehicle_id, v])),
  );
  const [vehicles, setVehicles] = useState<VehicleLocation[]>(initial);
  const [status, setStatus] = useState<LiveStatus>(
    eventSourceFactory ? "Live" : "Polling",
  );
  const [lastEventAt, setLastEventAt] = useState<number | null>(null);

  // Keep callbacks/options stable for the effect without re-running it on every render.
  const fetchRef = useRef(fetchLocations);
  fetchRef.current = fetchLocations;
  const factoryRef = useRef(eventSourceFactory);
  factoryRef.current = eventSourceFactory;

  const flush = useCallback(() => {
    setVehicles(Array.from(fleetRef.current.values()));
  }, []);

  useEffect(() => {
    let disposed = false;
    let es: EventSourceLike | null = null;
    let retries = 0;
    let stalenessTimer: ReturnType<typeof setTimeout> | null = null;
    let pollTimer: ReturnType<typeof setInterval> | null = null;

    const clearStaleness = () => {
      if (stalenessTimer) {
        clearTimeout(stalenessTimer);
        stalenessTimer = null;
      }
    };

    const armStaleness = () => {
      clearStaleness();
      stalenessTimer = setTimeout(() => {
        if (!disposed) setStatus("Stale");
      }, stalenessMs);
    };

    const markEvent = () => {
      const now = Date.now();
      setLastEventAt(now);
      setStatus("Live");
      armStaleness();
    };

    const applyFrame = (frame: SseFrame) => {
      if (frame.event_type !== "telemetry.position.created") return;
      if (!frame.vehicle_id || !frame.payload) return;
      const { latitude, longitude, speed, heading } = frame.payload;
      const prev = fleetRef.current.get(frame.vehicle_id);
      fleetRef.current.set(frame.vehicle_id, {
        ...prev,
        vehicle_id: frame.vehicle_id,
        latitude: latitude ?? prev?.latitude ?? null,
        longitude: longitude ?? prev?.longitude ?? null,
        speed: speed ?? prev?.speed ?? null,
        heading: heading ?? prev?.heading ?? null,
        status: prev?.status,
        lastUpdateAt: Date.now(),
      });
      flush();
    };

    const startPolling = () => {
      es?.close();
      es = null;
      clearStaleness();
      if (disposed) return;
      setStatus("Polling");
      const poll = async () => {
        try {
          const rows = await fetchRef.current();
          if (disposed) return;
          for (const row of rows) {
            const prev = fleetRef.current.get(row.vehicle_id);
            fleetRef.current.set(row.vehicle_id, {
              ...prev,
              ...row,
              lastUpdateAt: Date.now(),
            });
          }
          flush();
          setLastEventAt(Date.now());
        } catch {
          // a failed poll keeps the Polling status; the next interval retries.
        }
      };
      void poll(); // poll immediately, then on the interval
      pollTimer = setInterval(poll, pollMs);
    };

    const connect = () => {
      const factory = factoryRef.current;
      if (!factory) {
        startPolling();
        return;
      }
      try {
        es = factory(STREAM_URL);
      } catch {
        startPolling();
        return;
      }
      es.onopen = () => {
        if (disposed) return;
        retries = 0;
        markEvent();
      };
      es.addEventListener("message", (ev) => {
        if (disposed) return;
        retries = 0;
        try {
          applyFrame(JSON.parse(ev.data) as SseFrame);
        } catch {
          // ignore unparseable frames (heartbeats are comments and never reach onmessage)
        }
        markEvent();
      });
      es.onerror = () => {
        if (disposed) return;
        retries += 1;
        if (retries > maxRetries) {
          startPolling(); // give up on SSE; closes es + flips to Polling
        } else {
          // EventSource auto-reconnects; surface the retrying state.
          setStatus("Reconnecting");
        }
      };
    };

    connect();
    // Arm an initial staleness window only when we actually have an SSE connection.
    if (factoryRef.current) armStaleness();

    return () => {
      disposed = true;
      es?.close();
      clearStaleness();
      if (pollTimer) clearInterval(pollTimer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [stalenessMs, pollMs, maxRetries, flush]);

  return { vehicles, status, lastEventAt };
}
