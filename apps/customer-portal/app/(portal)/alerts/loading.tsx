// app/(portal)/alerts/loading.tsx — per-segment loading UI while the RSC read of /alerts resolves
// (Phase-8 loading pattern). Reduced-motion users get a static skeleton (globals.css disables the
// shimmer/spin keyframes).
const SKELETON_ROWS = 6;

export default function AlertsLoading() {
  return (
    <div style={{ maxWidth: 1280, margin: "0 auto" }}>
      <div style={{ display: "flex", alignItems: "center", gap: 10, marginBottom: 16 }}>
        <span className="hs-spin" aria-hidden="true" />
        <span className="t3" role="status">
          Loading alerts…
        </span>
      </div>
      <div className="card" style={{ padding: 0 }}>
        {Array.from({ length: SKELETON_ROWS }).map((_, i) => (
          <div
            key={i}
            style={{
              display: "flex",
              alignItems: "center",
              gap: 12,
              padding: "14px 17px",
              borderBottom: i < SKELETON_ROWS - 1 ? "1px solid var(--border)" : "none",
            }}
            aria-hidden="true"
          >
            <span className="skel" style={{ width: 34, height: 34, borderRadius: 9 }} />
            <span className="skel" style={{ flex: 1, height: 14 }} />
            <span className="skel" style={{ width: 60, height: 12 }} />
            <span className="skel" style={{ width: 96, height: 28, borderRadius: 8 }} />
          </div>
        ))}
      </div>
    </div>
  );
}
