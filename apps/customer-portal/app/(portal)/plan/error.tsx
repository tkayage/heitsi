"use client";

// app/(portal)/plan/error.tsx — per-segment error boundary for Plan & Usage (Interaction & State
// Contract). "Try again" re-runs the segment via reset(). The copy matches the Phase-8 error voice.
import { useEffect } from "react";
import { Btn } from "@heitsi/ui";

export default function PlanError({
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
        We couldn&rsquo;t load your plan &amp; usage. Try again, and if it persists, contact your operator.
      </p>
      <Btn variant="pri" onClick={() => reset()}>
        Try again
      </Btn>
    </div>
  );
}
