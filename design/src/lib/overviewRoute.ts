import type { StationFiles } from "../types";
import { clampZoom } from "./zoom";

export interface OverviewRoute {
  /** The `factory=<key>` segment; null when absent. */
  factory: string | null;
  edit: boolean;
  /** The station file name of `station=<name>`, read only in edit mode. */
  station: string | null;
  raw: boolean;
  allTools: boolean;
  connect: boolean;
  promptEdit: boolean;
  problems: boolean;
  draft: "add" | "change" | null;
  /** The building's zoom of `zoom=<percent>`, an integer clamped to the zoom range; null when absent or not an integer. */
  zoom: number | null;
  /** Out of edit mode, the `saved` segment: the map shows that the factory's edits were saved. */
  saved: boolean;
}

const decode = (value: string): string => {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
};

/**
 * Reads `#overview[/factory=<key>][/edit[/station=<name>][/raw][/all-tools][/connect][/prompt-edit][/problems]
 * [/draft=add|change]][/zoom=<percent>][/saved]`; null for any other hash.
 */
export function overviewRouteFromHash(hash: string): OverviewRoute | null {
  const parts = hash.split(/[/?]/);
  if (parts[0] !== "#overview") return null;
  const value = (name: string) => parts.find((p) => p.startsWith(`${name}=`))?.slice(name.length + 1) ?? "";
  const edit = parts.includes("edit");
  const factory = value("factory");
  const station = value("station");
  const draft = value("draft");
  const zoom = value("zoom");
  return {
    factory: factory === "" ? null : decode(factory),
    edit,
    station: edit && station !== "" ? decode(station) : null,
    raw: parts.includes("raw"),
    allTools: parts.includes("all-tools"),
    connect: parts.includes("connect"),
    promptEdit: parts.includes("prompt-edit"),
    problems: parts.includes("problems"),
    draft: draft === "add" || draft === "change" ? draft : null,
    zoom: /^\d+$/.test(zoom) ? clampZoom(Number(zoom)) : null,
    saved: !edit && parts.includes("saved"),
  };
}

/** The hash of the building: `#overview` when fitted (`zoom` null), else `#overview/zoom=<percent>`, also at 100. */
export function buildingHash(zoom: number | null): string {
  return zoom === null ? "#overview" : `#overview/zoom=${zoom}`;
}

/** The hash of the Overview of a factory, in edit mode with an optional selected station when `edit` is set. */
export function overviewHash(
  factory: string,
  edit: {
    station: string | null;
    raw?: boolean;
    allTools?: boolean;
    connect?: boolean;
    promptEdit?: boolean;
    draft?: "add" | "change" | null;
  } | null,
): string {
  const base = `#overview/factory=${encodeURIComponent(factory)}`;
  if (edit === null) return base;
  const segments = edit.station === null ? [] : [`station=${encodeURIComponent(edit.station)}`];
  if (edit.station !== null) {
    if (edit.raw) segments.push("raw");
    if (edit.allTools) segments.push("all-tools");
    if (edit.connect) segments.push("connect");
    if (edit.promptEdit) segments.push("prompt-edit");
  }
  if (edit.draft) segments.push(`draft=${edit.draft}`);
  return segments.length === 0 ? `${base}/edit` : `${base}/edit/${segments.join("/")}`;
}

/** How many stations differ between a draft and the files as loaded: changed, added or removed ones. */
export function changedStationCount(draft: StationFiles | undefined, loaded: StationFiles | undefined): number {
  if (!draft || !loaded) return 0;
  const names = new Set([...draft.stations.map((s) => s.name), ...loaded.stations.map((s) => s.name)]);
  let changed = 0;
  for (const name of names) {
    const a = draft.stations.find((s) => s.name === name);
    const b = loaded.stations.find((s) => s.name === name);
    if (JSON.stringify(a) !== JSON.stringify(b)) changed += 1;
  }
  return changed;
}
