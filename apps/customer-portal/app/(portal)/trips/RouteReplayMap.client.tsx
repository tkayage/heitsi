"use client";

// app/(portal)/trips/RouteReplayMap.client.tsx — the client-only MapLibre route-replay canvas
// (PORTAL-03). Loaded via next/dynamic({ ssr:false }) from trips-client because maplibre-gl touches
// `window`.
//
// This is a GPS ROUTE replay on the real map — NOT a video frame (the camera/JT1078 path is the
// deferred video milestone). Given a polyline of route points and a 0..1 progress cursor, it:
//   - draws the full route as a line layer (created once per route)
//   - mutates a single marker IN PLACE along the polyline (no churn — PORTAL-07 precedent)
//   - fits the map to the route bounds when a new route loads
// The transport (play/pause/scrub/speed) lives in the parent; this component is a pure projection of
// `points` + `progress`, so prefers-reduced-motion (which freezes the parent's animation loop) needs
// no special handling here — a frozen `progress` simply parks the marker.
import { useEffect, useRef } from "react";
import maplibregl from "maplibre-gl";
import "maplibre-gl/dist/maplibre-gl.css";

/** A single route point projected from read_model.route_point (nullable position tolerated). */
export interface RoutePoint {
  latitude: number | null;
  longitude: number | null;
}

// Free OSM raster style (no API key) — the locked v1.1 default, swappable via the env style URL with
// zero code change. Mirrors MapView.client.tsx exactly so both maps render identical tiles.
const DEFAULT_STYLE: maplibregl.StyleSpecification = {
  version: 8,
  sources: {
    osm: {
      type: "raster",
      tiles: ["https://tile.openstreetmap.org/{z}/{x}/{y}.png"],
      tileSize: 256,
      attribution: "© OpenStreetMap contributors",
    },
  },
  layers: [{ id: "osm", type: "raster", source: "osm" }],
};

const DEFAULT_CENTER: [number, number] = [39.2083, -6.7924]; // Dar es Salaam

const ROUTE_SOURCE = "trip-route";
const ROUTE_LAYER = "trip-route-line";

/** Filter to drawable [lng,lat] tuples in order. */
function toCoords(points: RoutePoint[]): [number, number][] {
  const out: [number, number][] = [];
  for (const p of points) {
    if (p.latitude != null && p.longitude != null) {
      out.push([p.longitude, p.latitude]);
    }
  }
  return out;
}

/** Linear-interpolate the marker position at progress 0..1 along the coordinate list. */
function positionAt(coords: [number, number][], progress: number): [number, number] | null {
  if (coords.length === 0) return null;
  if (coords.length === 1) return coords[0];
  const clamped = Math.min(1, Math.max(0, progress));
  const scaled = clamped * (coords.length - 1);
  const i = Math.floor(scaled);
  const frac = scaled - i;
  const a = coords[i];
  const b = coords[Math.min(coords.length - 1, i + 1)];
  return [a[0] + (b[0] - a[0]) * frac, a[1] + (b[1] - a[1]) * frac];
}

export default function RouteReplayMap({
  points,
  progress,
}: {
  points: RoutePoint[];
  progress: number;
}) {
  const container = useRef<HTMLDivElement | null>(null);
  const mapRef = useRef<maplibregl.Map | null>(null);
  const markerRef = useRef<maplibregl.Marker | null>(null);
  const readyRef = useRef(false);

  // Create the map exactly ONCE.
  useEffect(() => {
    if (!container.current || mapRef.current) return;
    const styleUrl = process.env.NEXT_PUBLIC_MAP_STYLE_URL;
    const map = new maplibregl.Map({
      container: container.current,
      style: styleUrl && styleUrl.length > 0 ? styleUrl : DEFAULT_STYLE,
      center: DEFAULT_CENTER,
      zoom: 11,
      attributionControl: { compact: true },
    });
    map.addControl(new maplibregl.NavigationControl({ showCompass: false }), "top-right");
    map.on("load", () => {
      readyRef.current = true;
      mapRef.current = map;
    });
    mapRef.current = map;
    return () => {
      map.remove();
      mapRef.current = null;
      markerRef.current = null;
      readyRef.current = false;
    };
  }, []);

  // Draw the route line + fit bounds whenever the polyline changes.
  useEffect(() => {
    const map = mapRef.current;
    if (!map) return;
    const coords = toCoords(points);

    const draw = () => {
      // Inline GeoJSON LineString feature (no @types/geojson dependency).
      const data = {
        type: "Feature" as const,
        properties: {},
        geometry: { type: "LineString" as const, coordinates: coords },
      };
      const existing = map.getSource(ROUTE_SOURCE) as maplibregl.GeoJSONSource | undefined;
      if (existing) {
        existing.setData(data);
      } else {
        map.addSource(ROUTE_SOURCE, { type: "geojson", data });
        map.addLayer({
          id: ROUTE_LAYER,
          type: "line",
          source: ROUTE_SOURCE,
          layout: { "line-join": "round", "line-cap": "round" },
          paint: { "line-color": "#3b82f6", "line-width": 4, "line-opacity": 0.85 },
        });
      }
      if (coords.length >= 2) {
        const bounds = coords.reduce(
          (b, c) => b.extend(c),
          new maplibregl.LngLatBounds(coords[0], coords[0]),
        );
        map.fitBounds(bounds, { padding: 60, duration: 400, maxZoom: 15 });
      } else if (coords.length === 1) {
        map.easeTo({ center: coords[0], zoom: 14, duration: 400 });
      }
    };

    if (readyRef.current) {
      draw();
    } else {
      map.once("load", draw);
    }
  }, [points]);

  // Move the replay marker along the polyline in place (no churn) as progress advances.
  useEffect(() => {
    const map = mapRef.current;
    if (!map) return;
    const coords = toCoords(points);
    const pos = positionAt(coords, progress);
    if (!pos) {
      markerRef.current?.remove();
      markerRef.current = null;
      return;
    }
    if (!markerRef.current) {
      const el = document.createElement("div");
      el.className = "hs-replay-marker";
      el.setAttribute("role", "img");
      el.setAttribute("aria-label", "Replay position");
      el.style.cssText =
        "width:18px;height:18px;border-radius:50%;background:var(--accent);border:3px solid var(--surface);box-shadow:var(--sh-md);";
      markerRef.current = new maplibregl.Marker({ element: el });
      markerRef.current.setLngLat(pos).addTo(map);
    } else {
      markerRef.current.setLngLat(pos);
    }
  }, [points, progress]);

  return <div className="map" ref={container} style={{ width: "100%", height: "100%" }} />;
}
