// app/(portal)/loading.tsx — per-segment loading UI for the dashboard landing while its RSC reads
// (/vehicles/locations + /alerts) resolve (Phase-8 loading pattern). Reduced-motion users get a
// static skeleton (globals.css disables the shimmer/spin keyframes).
export default function DashboardLoading() {
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 24 }}>
      <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
        <span className="hs-spin" aria-hidden="true" />
        <span className="t3" role="status">
          Loading dashboard…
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
        {Array.from({ length: 4 }).map((_, i) => (
          <div key={i} className="card" style={{ minHeight: 96 }}>
            <span className="skel" style={{ width: "40%", height: 12, marginBottom: 12 }} />
            <span className="skel" style={{ width: "55%", height: 22 }} />
          </div>
        ))}
      </div>
      <div
        style={{ display: "grid", gridTemplateColumns: "1fr minmax(280px, 380px)", gap: 24 }}
        aria-hidden="true"
      >
        <div className="card" style={{ minHeight: 420 }}>
          <span className="skel" style={{ width: "100%", height: 380, borderRadius: 12 }} />
        </div>
        <div className="card" style={{ minHeight: 420 }}>
          <span className="skel" style={{ width: "60%", height: 16, marginBottom: 16 }} />
          {Array.from({ length: 4 }).map((_, i) => (
            <span key={i} className="skel" style={{ width: "100%", height: 14, marginBottom: 10 }} />
          ))}
        </div>
      </div>
    </div>
  );
}
