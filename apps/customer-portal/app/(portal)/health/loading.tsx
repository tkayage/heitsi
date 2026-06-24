// app/(portal)/health/loading.tsx — per-segment loading UI while the RSC read of the fleet +
// /devices/{id}/health resolves (Phase-8 loading pattern). Reduced-motion users get a static
// skeleton (globals.css disables the shimmer/spin keyframes).
export default function HealthLoading() {
  return (
    <div style={{ maxWidth: 1280, margin: "0 auto" }}>
      <div style={{ display: "flex", alignItems: "center", gap: 10, marginBottom: 16 }}>
        <span className="hs-spin" aria-hidden="true" />
        <span className="t3" role="status">
          Loading device health…
        </span>
      </div>
      <div
        style={{
          display: "grid",
          gridTemplateColumns: "repeat(auto-fit, minmax(220px, 1fr))",
          gap: 16,
        }}
        aria-hidden="true"
      >
        {Array.from({ length: 6 }).map((_, i) => (
          <div key={i} className="card" style={{ minHeight: 96 }}>
            <span className="skel" style={{ width: "40%", height: 12, marginBottom: 12 }} />
            <span className="skel" style={{ width: "70%", height: 22 }} />
          </div>
        ))}
      </div>
    </div>
  );
}
