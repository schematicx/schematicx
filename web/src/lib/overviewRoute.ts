import { clampZoom } from "./zoom";

export interface OverviewRoute {
  /** The `factory=<key>` segment; null when absent. */
  factory: string | null;
  /** The map's zoom of `zoom=<percent>`, an integer clamped to the zoom range; null when absent or not an integer. */
  zoom: number | null;
  /** The `station=<name>` segment, the station whose panel is open; null when absent. */
  station: string | null;
}

const decode = (value: string): string => {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
};

/** Reads `#overview[/factory=<key>][/zoom=<percent>][/station=<name>]`; null for any other hash. */
export function overviewRouteFromHash(hash: string): OverviewRoute | null {
  const parts = hash.split(/[/?]/);
  if (parts[0] !== "#overview") return null;
  const value = (name: string) => parts.find((p) => p.startsWith(`${name}=`))?.slice(name.length + 1) ?? "";
  const factory = value("factory");
  const zoom = value("zoom");
  const station = value("station");
  return {
    factory: factory === "" ? null : decode(factory),
    zoom: /^\d+$/.test(zoom) ? clampZoom(Number(zoom)) : null,
    station: station === "" ? null : decode(station),
  };
}

/**
 * The hash of the map of a factory, or of the first factory when `factory` is null, at `zoom` when it is set, with the
 * panel of `station` open when it is set.
 */
export function overviewHash(factory: string | null, zoom: number | null = null, station: string | null = null): string {
  const segments = ["#overview"];
  if (factory !== null) segments.push(`factory=${encodeURIComponent(factory)}`);
  if (zoom !== null) segments.push(`zoom=${zoom}`);
  if (station !== null) segments.push(`station=${encodeURIComponent(station)}`);
  return segments.join("/");
}

/** The hash of a work item opened from a factory's map, whose breadcrumb leads back to that map. */
export function workItemFromMapHash(id: string, factory: string): string {
  return `#work-item/${encodeURIComponent(id)}/back=overview/factory=${encodeURIComponent(factory)}`;
}
