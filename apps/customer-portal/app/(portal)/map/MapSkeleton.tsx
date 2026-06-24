// app/(portal)/map/MapSkeleton.tsx — the map loading skeleton, shared by next/dynamic's `loading`
// and the route-segment loading.tsx so the two never drift. Reduced-motion users get a static
// skeleton (globals.css disables the shimmer/spin keyframes).
export function MapSkeleton() {
  return (
    <div style={{ display: "flex", width: "100%", height: "100%" }}>
      {/* vehicle rail skeleton */}
      <aside
        style={{
          width: 320,
          flex: "0 0 320px",
          background: "var(--surface)",
          borderRight: "1px solid var(--border)",
          padding: 16,
        }}
        aria-hidden="true"
      >
        <span className="skel" style={{ width: "60%", height: 18, display: "block", marginBottom: 14 }} />
        <span className="skel" style={{ width: "100%", height: 38, display: "block", marginBottom: 12 }} />
        {Array.from({ length: 6 }).map((_, i) => (
          <span
            key={i}
            className="skel"
            style={{ width: "100%", height: 52, display: "block", marginBottom: 8, borderRadius: 9 }}
          />
        ))}
      </aside>
      {/* map pane skeleton */}
      <div style={{ flex: 1, position: "relative" }}>
        <div
          className="map"
          style={{ display: "flex", alignItems: "center", justifyContent: "center" }}
        >
          <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
            <span className="hs-spin" aria-hidden="true" />
            <span className="t3" role="status">
              Loading live map…
            </span>
          </div>
        </div>
      </div>
    </div>
  );
}
