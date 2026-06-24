// app/(portal)/map/loading.tsx — per-segment loading UI while the RSC read of /vehicles/locations
// resolves (Phase-8 loading pattern). Delegates to the shared MapSkeleton so the segment skeleton
// and the client dynamic-import skeleton are identical.
import { MapSkeleton } from "./MapSkeleton";

export default function MapLoading() {
  return <MapSkeleton />;
}
