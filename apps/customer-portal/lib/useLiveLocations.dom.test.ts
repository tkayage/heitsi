// lib/useLiveLocations.dom.test.ts — SSE-01 connection/freshness state machine (RED→GREEN).
//
// Drives the hook with a mock EventSource + mock locations fetcher + fake timers, asserting the
// four staleness states (Live / Stale / Reconnecting / Polling) and the polling fallback, all
// WITHOUT a real network. The hook keeps every network/timer dependency injectable for exactly this.
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderHook, act } from "@testing-library/react";
import {
  useLiveLocations,
  type LiveLocationsOptions,
  type EventSourceLike,
  type VehicleLocation,
} from "./useLiveLocations";

// A controllable mock EventSource: tests fire .emitMessage / .emitError manually.
class MockEventSource implements EventSourceLike {
  static instances: MockEventSource[] = [];
  url: string;
  onmessage: ((ev: { data: string }) => void) | null = null;
  onerror: ((ev: unknown) => void) | null = null;
  onopen: ((ev: unknown) => void) | null = null;
  closed = false;

  constructor(url: string) {
    this.url = url;
    MockEventSource.instances.push(this);
  }
  addEventListener(type: string, cb: (ev: { data: string }) => void): void {
    if (type === "message") this.onmessage = cb;
  }
  close(): void {
    this.closed = true;
  }
  emitOpen(): void {
    this.onopen?.({});
  }
  emitMessage(data: unknown): void {
    this.onmessage?.({ data: JSON.stringify(data) });
  }
  emitError(): void {
    this.onerror?.({});
  }
}

const positionFrame = (vehicleId: string, lat: number, lng: number) => ({
  event_type: "telemetry.position.created",
  vehicle_id: vehicleId,
  payload: { latitude: lat, longitude: lng },
});

function setup(overrides: Partial<LiveLocationsOptions> = {}) {
  MockEventSource.instances = [];
  const fetchLocations = vi.fn<() => Promise<VehicleLocation[]>>(async () => []);
  const opts: LiveLocationsOptions = {
    initial: [],
    eventSourceFactory: (url) => new MockEventSource(url),
    fetchLocations,
    stalenessMs: 10_000,
    pollMs: 5_000,
    maxRetries: 2,
    ...overrides,
  };
  const rendered = renderHook(() => useLiveLocations(opts));
  // Return the fetcher actually wired into the hook (the override wins via the spread above).
  return { rendered, fetchLocations: opts.fetchLocations, opts };
}

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("useLiveLocations", () => {
  it("opens an EventSource against /api/stream", () => {
    setup();
    expect(MockEventSource.instances).toHaveLength(1);
    expect(MockEventSource.instances[0].url).toBe("/api/stream");
  });

  it("reports Live and updates a vehicle position on a message", () => {
    const { rendered } = setup();
    act(() => {
      MockEventSource.instances[0].emitOpen();
      MockEventSource.instances[0].emitMessage(positionFrame("v1", 1.5, 2.5));
    });
    expect(rendered.result.current.status).toBe("Live");
    const v = rendered.result.current.vehicles.find((x) => x.vehicle_id === "v1");
    expect(v).toBeTruthy();
    expect(v?.latitude).toBe(1.5);
    expect(v?.longitude).toBe(2.5);
  });

  it("flips to Stale when no event arrives past the staleness threshold while connected", () => {
    const { rendered } = setup({ stalenessMs: 10_000 });
    act(() => {
      MockEventSource.instances[0].emitOpen();
      MockEventSource.instances[0].emitMessage(positionFrame("v1", 1, 2));
    });
    expect(rendered.result.current.status).toBe("Live");
    act(() => {
      vi.advanceTimersByTime(10_001);
    });
    expect(rendered.result.current.status).toBe("Stale");
  });

  it("reports Reconnecting on a transient error (within the retry cap)", () => {
    const { rendered } = setup({ maxRetries: 3 });
    act(() => {
      MockEventSource.instances[0].emitOpen();
      MockEventSource.instances[0].emitError();
    });
    expect(rendered.result.current.status).toBe("Reconnecting");
  });

  it("falls back to Polling after the retry cap and calls the locations fetcher", async () => {
    const polled: VehicleLocation[] = [
      { vehicle_id: "v9", latitude: 7, longitude: 8 },
    ];
    const { rendered, fetchLocations } = setup({
      maxRetries: 2,
      pollMs: 5_000,
      fetchLocations: vi.fn(async () => polled),
    });
    // Exhaust the retry cap (each onerror = one retry).
    act(() => {
      MockEventSource.instances[0].emitError();
      MockEventSource.instances[0].emitError();
      MockEventSource.instances[0].emitError();
    });
    expect(rendered.result.current.status).toBe("Polling");
    // The original EventSource was closed so it stops auto-reconnecting.
    expect(MockEventSource.instances[0].closed).toBe(true);
    // Polling immediately fetches once, then on the interval.
    await act(async () => {
      await Promise.resolve();
    });
    expect(fetchLocations).toHaveBeenCalled();
    await act(async () => {
      vi.advanceTimersByTime(5_000);
      await Promise.resolve();
    });
    expect((fetchLocations as ReturnType<typeof vi.fn>).mock.calls.length).toBeGreaterThanOrEqual(2);
  });

  it("falls straight to Polling when EventSource is unavailable", async () => {
    const { rendered, fetchLocations } = setup({
      eventSourceFactory: undefined,
    });
    expect(rendered.result.current.status).toBe("Polling");
    await act(async () => {
      await Promise.resolve();
    });
    expect(fetchLocations).toHaveBeenCalled();
  });

  it("seeds vehicles from the initial prop", () => {
    const { rendered } = setup({
      initial: [{ vehicle_id: "seed", latitude: 0, longitude: 0 }],
    });
    expect(rendered.result.current.vehicles.find((v) => v.vehicle_id === "seed")).toBeTruthy();
  });
});
