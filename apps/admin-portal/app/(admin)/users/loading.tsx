// app/(admin)/users/loading.tsx — Users per-segment loading UI (Interaction & State Contract).
// Skeleton table while the RSC read of /admin/users resolves.
const SKELETON_ROWS = 6;

export default function UsersLoading() {
  return (
    <div>
      <div style={{ display: "flex", alignItems: "center", gap: 10, marginBottom: 16 }}>
        <span className="hs-spin" aria-hidden="true" />
        <span className="t3" role="status">
          Loading users…
        </span>
      </div>
      <div className="card" style={{ padding: 0 }}>
        <table className="table" aria-hidden="true">
          <tbody>
            {Array.from({ length: SKELETON_ROWS }).map((_, i) => (
              <tr key={i}>
                <td>
                  <span className="skel" style={{ width: "60%" }} />
                </td>
                <td>
                  <span className="skel" style={{ width: "25%" }} />
                </td>
                <td>
                  <span className="skel" style={{ width: "35%" }} />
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
