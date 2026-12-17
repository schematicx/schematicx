import type { MapEdgeWire, MapStationWire, StartsOnWire, StationFileWire } from "../types";
import { parseStation, serializeStation, withPrompt } from "./stationText";

/** A factory's station files, as loaded or as a draft of them. */
export interface StationFiles {
  stations: StationFileWire[];
}

const text = (value: unknown): string | undefined => (typeof value === "string" && value !== "" ? value : undefined);

const isMap = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);

/** A station file name made readable: `spec_review` and `sign-off` become "Spec review" and "Sign off". */
export function draftTitle(name: string): string {
  const spaced = name.replace(/[-_]/g, " ");
  return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}

function startsOnOf(value: unknown): StartsOnWire | undefined {
  if (!isMap(value)) return undefined;
  const startsOn: StartsOnWire = {};
  const label = text(value.label);
  const schedule = text(value.schedule);
  if (label !== undefined) startsOn.label = label;
  if (schedule !== undefined) startsOn.schedule = schedule;
  if (Array.isArray(value.repos)) startsOn.repos = value.repos.filter((r): r is string => typeof r === "string");
  if (value.manual === true) startsOn.manual = true;
  return Object.keys(startsOn).length === 0 ? undefined : startsOn;
}

// A wait station is front matter with waits_for and no prompt; no agent runs there.
const isWait = (file: StationFileWire) => text(file.frontMatter.waits_for) !== undefined && file.prompt.trim() === "";

/** The stations and lines a draft describes, in file order, in the shape `stationMap` takes. */
export function draftGraph(files: StationFiles): { stations: MapStationWire[]; edges: MapEdgeWire[] } {
  const stations = files.stations.map((file): MapStationWire => {
    const waitsFor = text(file.frontMatter.waits_for);
    const startsOn = startsOnOf(file.frontMatter.starts_on);
    return {
      name: file.name,
      title: draftTitle(file.name),
      kind: isWait(file) ? "wait" : "agent",
      ...(waitsFor ? { waitsFor } : {}),
      ...(startsOn ? { startsOn } : {}),
      spawned: 0,
    };
  });
  const edges = files.stations.flatMap((file): MapEdgeWire[] => {
    const { next, spawns } = file.frontMatter;
    const exits: MapEdgeWire[] =
      typeof next === "string"
        ? [{ from: file.name, to: next, kind: "next" }]
        : isMap(next)
          ? Object.entries(next).flatMap(([outcome, to]) => (typeof to === "string" ? [{ from: file.name, to, outcome, kind: "next" as const }] : []))
          : [];
    const spawned = Array.isArray(spawns) ? spawns.filter((to): to is string => typeof to === "string") : [];
    return [...exits, ...spawned.map((to): MapEdgeWire => ({ from: file.name, to, kind: "spawn" }))];
  });
  return { stations, edges };
}

/** The files with the prompt of station `name` replaced; its front matter text and every other file stay as they are. */
export function updatePrompt(files: StationFiles, name: string, prompt: string): StationFiles {
  return {
    ...files,
    stations: files.stations.map((file) => (file.name === name ? { ...file, prompt, raw: withPrompt(file.raw, file.frontMatter, prompt) } : file)),
  };
}

/**
 * The files with the whole text of station `name` replaced by `raw`. Its front matter and prompt follow the text when it
 * reads as a station file, and keep their last readable values when it does not.
 */
export function replaceStation(files: StationFiles, name: string, raw: string): StationFiles {
  const parsed = parseStation(raw);
  return {
    ...files,
    stations: files.stations.map((file) => {
      if (file.name !== name) return file;
      return "error" in parsed ? { ...file, raw } : { ...file, frontMatter: parsed.frontMatter, prompt: parsed.prompt, raw };
    }),
  };
}

/** The settings line of a station card in edit mode, read from the file's front matter. */
export function draftMeta(frontMatter: Record<string, unknown>): string {
  const waitsFor = text(frontMatter.waits_for);
  return waitsFor === undefined ? "" : `waits for ${waitsFor}`;
}

/** The names of the stations whose text differs between a draft and the files it was copied from, added and removed ones included. */
export function changedStations(draft: StationFiles, base: StationFiles): string[] {
  const before = new Map(base.stations.map((f) => [f.name, f.raw]));
  const after = new Map(draft.stations.map((f) => [f.name, f.raw]));
  const names = [...new Set([...after.keys(), ...before.keys()])];
  return names.filter((name) => before.get(name) !== after.get(name)).sort();
}

/** The files plus a new agent station, the first free of `new-station`, `new-station-2`, …, leading to end with no prompt. */
export function addStation(files: StationFiles, factoryKey: string): { files: StationFiles; name: string } {
  const used = new Set(files.stations.map((f) => f.name));
  let name = "new-station";
  for (let n = 2; used.has(name); n += 1) name = `new-station-${n}`;
  const frontMatter = { next: "end" };
  const file = { name, path: `factories/${factoryKey}/stations/${name}.md`, frontMatter, prompt: "", raw: serializeStation({ frontMatter, prompt: "" }) };
  const stations = [...files.stations, file].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  return { files: { ...files, stations }, name };
}

/** The files without station `name`; other stations' lines to it stay, for the check to name. */
export function deleteStation(files: StationFiles, name: string): StationFiles {
  return { ...files, stations: files.stations.filter((file) => file.name !== name) };
}
