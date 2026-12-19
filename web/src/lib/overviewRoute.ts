import { clampZoom } from "./zoom";

export interface OverviewRoute {
  /** The `factory=<key>` segment; null when absent. */
  factory: string | null;
  /** The map's zoom of `zoom=<percent>`, an integer clamped to the zoom range; null when absent or not an integer. */
  zoom: number | null;
  /** The `station=<name>` segment, the station whose panel is open; null when absent. */
  station: string | null;
  /** The `edit` segment: the map shows the factory's draft, which a person edits. */
  edit: boolean;
  /** In edit mode, the `prompt=edit` segment: the open station's prompt shows as text to edit. */
  promptEdit: boolean;
  /** In edit mode, the `tab=raw` segment: the open station's panel shows its file's whole text. */
  raw: boolean;
  /** In edit mode, the `tools=all` segment: the open station's panel lists every tool a station may list. */
  allTools: boolean;
  /** In edit mode, the `connect` segment: the open station's “connect to…” menu is open. */
  connect: boolean;
  /** In edit mode, the `line=<from>,<to>` segment: the selected line, as its layout key `<from>><to>`; null when none. */
  line: string | null;
}

/** What edit mode shows; null for the map itself. */
export interface EditView {
  promptEdit?: boolean;
  raw?: boolean;
  allTools?: boolean;
  connect?: boolean;
  /** The selected line as its layout key `<from>><to>`; null or absent selects none. */
  line?: string | null;
}

const decode = (value: string): string => {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
};

/**
 * Reads `#overview[/factory=<key>][/edit][/zoom=<percent>][/station=<name>][/prompt=edit][/tab=raw][/tools=all][/connect]`
 * `[/line=<from>,<to>]` (or `<from>:<to>`); null for any other hash.
 */
export function overviewRouteFromHash(hash: string): OverviewRoute | null {
  const parts = hash.split(/[/?]/);
  if (parts[0] !== "#overview") return null;
  const value = (name: string) => parts.find((p) => p.startsWith(`${name}=`))?.slice(name.length + 1) ?? "";
  const factory = value("factory");
  const zoom = value("zoom");
  const station = value("station");
  const edit = parts.includes("edit");
  // The design's hashes join the ends with a colon, ours with a comma; both select the line.
  const ends = value("line").split(/[,:]/);
  return {
    factory: factory === "" ? null : decode(factory),
    zoom: /^\d+$/.test(zoom) ? clampZoom(Number(zoom)) : null,
    station: station === "" ? null : decode(station),
    edit,
    promptEdit: edit && value("prompt") === "edit",
    raw: edit && value("tab") === "raw",
    allTools: edit && value("tools") === "all",
    connect: edit && parts.includes("connect"),
    line: edit && ends.length === 2 && ends.every((e) => e !== "") ? ends.map(decode).join(">") : null,
  };
}

/** The hash of the building: `#overview` when fitted (`zoom` null), else `#overview/zoom=<percent>`, also at 100. */
export function buildingHash(zoom: number | null): string {
  return zoom === null ? "#overview" : `#overview/zoom=${zoom}`;
}

/**
 * The hash of the map of a factory, or of the first factory when `factory` is null, at `zoom` when it is set, with the
 * panel of `station` open when it is set, and in edit mode when `edit` is set.
 */
export function overviewHash(factory: string | null, zoom: number | null = null, station: string | null = null, edit: EditView | null = null): string {
  const segments = ["#overview"];
  if (factory !== null) segments.push(`factory=${encodeURIComponent(factory)}`);
  if (edit !== null) segments.push("edit");
  if (zoom !== null) segments.push(`zoom=${zoom}`);
  if (station !== null) segments.push(`station=${encodeURIComponent(station)}`);
  if (station !== null && edit?.promptEdit) segments.push("prompt=edit");
  if (station !== null && edit?.raw) segments.push("tab=raw");
  if (station !== null && edit?.allTools) segments.push("tools=all");
  if (station !== null && edit?.connect) segments.push("connect");
  if (edit?.line) segments.push(`line=${edit.line.split(">").map(encodeURIComponent).join(",")}`);
  return segments.join("/");
}

/**
 * The hash of a work item opened from the building or a floor's map, whose breadcrumb leads back there; a floor is the
 * work item's own, so its key is not written.
 */
export function workItemFromOverviewHash(id: string, from: "building" | "floor"): string {
  return `#work-item/${encodeURIComponent(id)}/back=${from}`;
}
