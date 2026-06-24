"use client";

// (admin)/error.tsx — native Next.js per-segment error boundary (Interaction & State Contract).
// Page-level copy lifted verbatim from the UI-SPEC error table; "Try again" re-runs the segment
// via reset(). Must be a Client Component (the "use client" directive + reset prop are required).
import { useEffect } from "react";
import { Btn } from "@heitsi/ui";

export default function AdminError({
  error,
  reset,
}: {
  error: Error & { digest?: string };
  reset: () => void;
}) {
  useEffect(() => {
    // Surface for observability; the message itself is intentionally generic to the user.
    console.error(error);
  }, [error]);

  return (
    <div
      style={{
        minHeight: "60%",
        display: "flex",
        flexDirection: "column",
        alignItems: "center",
        justifyContent: "center",
        textAlign: "center",
        gap: 14,
        padding: 48,
      }}
    >
      <h1 className="h1">Something went wrong</h1>
      <p className="t3" style={{ maxWidth: 420, margin: 0 }}>
        We couldn&rsquo;t load this page. Try again, and if it persists, contact your operator.
      </p>
      <Btn variant="pri" onClick={() => reset()}>
        Try again
      </Btn>
    </div>
  );
}
