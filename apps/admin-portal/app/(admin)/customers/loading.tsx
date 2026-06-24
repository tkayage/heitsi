// app/(admin)/customers/loading.tsx — Customers per-segment loading UI (Interaction & State Contract).
// Skeleton table while the RSC read of /admin/customers resolves. Reduced-motion users get a
// static skeleton (globals.css disables the shimmer/spin keyframes).
const SKELETON_ROWS = 6;

export default function CustomersLoading() {
  return (
    <div>
      <div style={{ display: "flex", alignItems: "center", gap: 10, marginBottom: 16 }}>
        <span className="hs-spin" aria-hidden="true" />
        <span className="t3" role="status">
          Loading customers…
        </span>
      </div>
      <div className="card" style={{ padding: 0 }}>
        <table className="table" aria-hidden="true">
          <tbody>
            {Array.from({ length: SKELETON_ROWS }).map((_, i) => (
              <tr key={i}>
                <td>
                  <span className="skel" style={{ width: "55%" }} />
                </td>
                <td>
                  <span className="skel" style={{ width: "30%" }} />
                </td>
                <td>
                  <span className="skel" style={{ width: "40%" }} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
