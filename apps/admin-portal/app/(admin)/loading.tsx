// (admin)/loading.tsx — native Next.js per-segment loading UI (Interaction & State Contract).
// Renders inside the AdminShell's .content: a spinner header + skeleton rows in a .table card.
// Reduced-motion users get a static skeleton (globals.css disables the shimmer/spin keyframes).
const SKELETON_ROWS = 6;

export default function AdminLoading() {
  return (
    <div>
      <div style={{ display: "flex", alignItems: "center", gap: 10, marginBottom: 16 }}>
        <span className="hs-spin" aria-hidden="true" />
        <span className="t3" role="status">
          Loading…
        </span>
      </div>
      <div className="card">
        <table className="table" aria-hidden="true">
          <tbody>
            {Array.from({ length: SKELETON_ROWS }).map((_, i) => (
              <tr key={i}>
                <td>
                  <span className="skel" style={{ width: "40%" }} />
                </td>
                <td>
                  <span className="skel" style={{ width: "70%" }} />
                </td>
                <td>
                  <span className="skel" style={{ width: "55%" }} />
                </td>
                <td>
                  <span className="skel" style={{ width: "30%" }} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
