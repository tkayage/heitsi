// app/(portal)/trips/loading.tsx — per-segment loading UI while the RSC read of /vehicles/locations
// + /vehicles/{id}/trips resolves (Phase-8 loading pattern). Reduced-motion users get a static
// skeleton (globals.css disables the shimmer/spin keyframes).
export default function TripsLoading() {
  return (
    <div style={{ maxWidth: 1280, margin: "0 auto" }}>
      <div style={{ display: "flex", alignItems: "center", gap: 10, marginBottom: 16 }}>
        <span className="hs-spin" aria-hidden="true" />
        <span className="t3" role="status">
          Loading trips…
        </span>
      </div>
      <div
        style={{
          display: "grid",
          gridTemplateColumns: "minmax(280px, 360px) 1fr",
          gap: 16,
        }}
      >
        <div className="card" style={{ padding: 0 }} aria-hidden="true">
          {Array.from({ length: 5 }).map((_, i) => (
            <div
              key={i}
              style={{
                display: "flex",
                flexDirection: "column",
                gap: 6,
                padding: "13px 16px",
                borderBottom: i < 4 ? "1px solid var(--border)" : "none",
              }}
            >
              <span className="skel" style={{ width: "55%", height: 13 }} />
              <span className="skel" style={{ width: "35%", height: 11 }} />
            </div>
          ))}
        </div>
        <div className="card" aria-hidden="true" style={{ minHeight: 480 }}>
          <span className="skel" style={{ width: "100%", height: 420, borderRadius: 12 }} />
        </div>
      </div>
    </div>
  );
}
