"use client";

// app/(admin)/customers/error.tsx — Customers per-segment error boundary (Interaction & State Contract).
// Page-level copy lifted verbatim from the UI-SPEC error table; "Try again" re-runs the segment
// (re-fetches /admin/customers) via reset(). Must be a Client Component.
import { useEffect } from "react";
import { Btn } from "@heitsi/ui";

export default function CustomersError({
  error,
  reset,
}: {
  error: Error & { digest?: string };
  reset: () => void;
}) {
  useEffect(() => {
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
