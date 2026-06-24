// app/(portal)/plan/loading.tsx — per-segment loading UI while the RSC read of /entitlements
// resolves (Phase-8 loading pattern). Reduced-motion users get a static skeleton.
export default function PlanLoading() {
  return (
    <div style={{ maxWidth: 1280, margin: "0 auto" }}>
      <div style={{ display: "flex", alignItems: "center", gap: 10, marginBottom: 16 }}>
        <span className="hs-spin" aria-hidden="true" />
        <span className="t3" role="status">
          Loading plan &amp; usage…
        </span>
      </div>
      <div
        style={{
          display: "grid",
          gridTemplateColumns: "repeat(auto-fit, minmax(220px, 1fr))",
          gap: 16,
          marginBottom: 16,
        }}
        aria-hidden="true"
      >
        {Array.from({ length: 4 }).map((_, i) => (
          <div key={i} className="card" style={{ minHeight: 96 }}>
            <span className="skel" style={{ width: "40%", height: 12, marginBottom: 12 }} />
            <span className="skel" style={{ width: "60%", height: 22 }} />
          </div>
        ))}
      </div>
      <div className="card" aria-hidden="true" style={{ minHeight: 120 }}>
        <span className="skel" style={{ width: "30%", height: 14, marginBottom: 16 }} />
        <span className="skel" style={{ width: "80%", height: 24 }} />
      </div>
    </div>
  );
}
