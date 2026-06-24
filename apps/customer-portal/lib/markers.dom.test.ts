// lib/markers.dom.test.ts — PORTAL-07 no-churn contract (RED→GREEN).
//
// The single hard guarantee under test: on a repeat update for a known vehicleId, the EXISTING
// marker's setLngLat is called and NO new marker is constructed. Marker churn (remove + recreate
// each tick) is the anti-pattern this asserts against.
import { describe, it, expect, vi } from "vitest";
import { upsertMarker, type MarkerLike, type MarkerFactory } from "./markers";

// A mock map — markers.ts only calls marker.addTo(map), so the map can be opaque.
const fakeMap = {} as unknown;

/** A spyable MarkerLike whose setLngLat/addTo/remove are vi.fn()s. */
function makeMarker(): MarkerLike & {
  setLngLat: ReturnType<typeof vi.fn>;
  addTo: ReturnType<typeof vi.fn>;
  remove: ReturnType<typeof vi.fn>;
} {
  const m = {
    setLngLat: vi.fn((): typeof m => m),
    addTo: vi.fn((): typeof m => m),
    remove: vi.fn((): typeof m => m),
    getElement: vi.fn(() => document.createElement("div")),
  };
  return m;
}

describe("upsertMarker (no churn)", () => {
  it("constructs a marker once for an unknown vehicleId and adds it to the map", () => {
    const registry = new Map<string, MarkerLike>();
    const marker = makeMarker();
    const factory: MarkerFactory = vi.fn(() => marker);

    upsertMarker(fakeMap, registry, { vehicleId: "v1", lng: 1, lat: 2, status: "moving" }, factory);

    expect(factory).toHaveBeenCalledTimes(1);
    expect(marker.setLngLat).toHaveBeenCalledWith([1, 2]);
    expect(marker.addTo).toHaveBeenCalledWith(fakeMap);
    expect(registry.get("v1")).toBe(marker);
  });

  it("MUTATES the existing marker in place on a repeat upsert — never reconstructs (no churn)", () => {
    const registry = new Map<string, MarkerLike>();
    const marker = makeMarker();
    const factory: MarkerFactory = vi.fn(() => marker);

    upsertMarker(fakeMap, registry, { vehicleId: "v1", lng: 1, lat: 2, status: "moving" }, factory);
    upsertMarker(fakeMap, registry, { vehicleId: "v1", lng: 9, lat: 8, status: "idle" }, factory);

    // The factory ran exactly ONCE across two updates — the marker was reused.
    expect(factory).toHaveBeenCalledTimes(1);
    // The second update mutated position via setLngLat.
    expect(marker.setLngLat).toHaveBeenCalledTimes(2);
    expect(marker.setLngLat).toHaveBeenLastCalledWith([9, 8]);
    // The marker was never removed/recreated.
    expect(marker.remove).not.toHaveBeenCalled();
    expect(marker.addTo).toHaveBeenCalledTimes(1);
  });

  it("constructs distinct markers for distinct vehicleIds", () => {
    const registry = new Map<string, MarkerLike>();
    const m1 = makeMarker();
    const m2 = makeMarker();
    const factory: MarkerFactory = vi
      .fn()
      .mockReturnValueOnce(m1)
      .mockReturnValueOnce(m2);

    upsertMarker(fakeMap, registry, { vehicleId: "v1", lng: 1, lat: 2 }, factory);
    upsertMarker(fakeMap, registry, { vehicleId: "v2", lng: 3, lat: 4 }, factory);

    expect(factory).toHaveBeenCalledTimes(2);
    expect(registry.get("v1")).toBe(m1);
    expect(registry.get("v2")).toBe(m2);
  });
});
