// lib/markers.ts — in-place marker upsert (PORTAL-07 no-churn contract).
//
// The single hard rule: a known vehicleId MUTATES its existing marker via setLngLat — it is NEVER
// removed and recreated. Marker churn (remove + new Marker each tick) causes flicker, CPU spikes,
// and loses any per-marker state; this util is the chokepoint that prevents it.
//
// The maplibre Marker type is injected (MarkerFactory) so the no-churn behaviour is unit-testable
// with a mock Marker — the util never imports maplibre-gl directly (keeping it out of the node/jsdom
// test's module graph and the server bundle).

/** The minimal surface of a maplibre-gl Marker this util touches. */
export interface MarkerLike {
  setLngLat(lngLat: [number, number]): MarkerLike;
  addTo(map: unknown): MarkerLike;
  remove(): MarkerLike;
  getElement(): HTMLElement;
}

/** Vehicle status drives the marker tone (port of the prototype's tone-by-status). */
export type VehicleStatus = "moving" | "idle" | "stopped" | string;

export interface MarkerUpdate {
  vehicleId: string;
  lng: number;
  lat: number;
  status?: VehicleStatus;
}

/**
 * Constructs a NEW marker for a vehicle. In production this wraps `new maplibregl.Marker(el)`;
 * in tests a mock factory returns a spyable MarkerLike. Receives the resolved update so the
 * factory can theme the element by status.
 */
export type MarkerFactory = (update: MarkerUpdate) => MarkerLike;

/**
 * Upsert a vehicle marker on the map, mutating in place when it already exists.
 *
 * - known vehicleId → `existing.setLngLat([lng, lat])` ONLY (no construct, no remove/recreate).
 * - unknown vehicleId → construct once via `factory`, `setLngLat`, `addTo(map)`, store in registry.
 *
 * Returns the marker so callers can update its element (e.g. status class) without re-querying.
 */
export function upsertMarker(
  map: unknown,
  registry: Map<string, MarkerLike>,
  update: MarkerUpdate,
  factory: MarkerFactory,
): MarkerLike {
  const existing = registry.get(update.vehicleId);
  if (existing) {
    // MUTATE — the PORTAL-07 contract. Never remove+recreate.
    existing.setLngLat([update.lng, update.lat]);
    applyStatus(existing, update.status);
    return existing;
  }
  const marker = factory(update);
  marker.setLngLat([update.lng, update.lat]).addTo(map);
  applyStatus(marker, update.status);
  registry.set(update.vehicleId, marker);
  return marker;
}

/** Reflect status on the marker element via a data attribute (CSS tones it). Safe if no element. */
function applyStatus(marker: MarkerLike, status?: VehicleStatus): void {
  if (!status) return;
  try {
    const el = marker.getElement();
    el.dataset.status = status;
  } catch {
    // A mock marker may not back a real element — status reflection is best-effort.
  }
}

/**
 * Remove markers for vehicles that are no longer present (e.g. after a polling refresh returns a
 * smaller fleet). This is the ONE sanctioned remove path — it never fires on a position update,
 * only on a reconciliation pass against the authoritative id set.
 */
export function reconcileMarkers(
  registry: Map<string, MarkerLike>,
  presentVehicleIds: Set<string>,
): void {
  for (const [vehicleId, marker] of registry) {
    if (!presentVehicleIds.has(vehicleId)) {
      marker.remove();
      registry.delete(vehicleId);
    }
  }
}
