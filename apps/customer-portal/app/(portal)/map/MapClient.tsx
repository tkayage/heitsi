"use client";

// app/(portal)/map/MapClient.tsx — the client boundary that lazy-loads the MapLibre view.
//
// next/dynamic({ ssr:false }) cannot be called from a Server Component (Next 15), so this thin
// "use client" wrapper owns the dynamic import. maplibre-gl touches `window`, so MapView MUST be
// client-only — ssr:false guarantees it never runs during SSR/prerender.
import dynamic from "next/dynamic";
import type { VehicleLocation } from "@/lib/useLiveLocations";
import { MapSkeleton } from "./MapSkeleton";

const MapView = dynamic(() => import("./MapView.client"), {
  ssr: false,
  loading: () => <MapSkeleton />,
});

export function MapClient({ initial }: { initial: VehicleLocation[] }) {
  return <MapView initial={initial} />;
}
