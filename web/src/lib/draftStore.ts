import type { BrokenDelete, StationFile, StationFiles } from "../issueTypes";
import { readStored, removeStored, writeStored } from "./storage";

/** A floor's unsaved station draft, kept with the files it was copied from and the positions of added stations. */
export interface KeptDraft {
  version: 1;
  base: StationFiles;
  draft: StationFiles;
  positions: Record<string, [number, number]>;
}

const keyOf = (factoryKey: string) => `factoryDraft.${factoryKey}`;

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null && !Array.isArray(value);

const isStationFile = (value: unknown): value is StationFile =>
  isObject(value) &&
  typeof value['name'] === "string" &&
  typeof value['path'] === "string" &&
  isObject(value['frontMatter']) &&
  typeof value['prompt'] === "string" &&
  typeof value['raw'] === "string";

// Fields beside stations are ignored, so a draft stored before a field was dropped (such as helpers) still loads.
const isStationFiles = (value: unknown): value is StationFiles =>
  isObject(value) && Array.isArray(value['stations']) && value['stations'].every(isStationFile);

const isBrokenDelete = (value: unknown): value is BrokenDelete =>
  isObject(value) && typeof value['path'] === "string" && typeof value['raw'] === "string";

const isPoint = (value: unknown): value is [number, number] =>
  Array.isArray(value) && value.length === 2 && value.every((n) => typeof n === "number" && Number.isFinite(n));

const isPositions = (value: unknown): value is Record<string, [number, number]> =>
  isObject(value) && Object.values(value).every(isPoint);

/** The floor's kept draft; null when there is none or the stored value is not a readable entry. */
export function readKeptDraft(factoryKey: string): KeptDraft | null {
  const text = readStored(keyOf(factoryKey));
  if (text === null) return null;
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return null;
  }
  if (!isObject(value) || value['version'] !== 1) return null;
  if (!isStationFiles(value['base']) || !isStationFiles(value['draft']) || !isPositions(value['positions'])) return null;
  const brokenDeletes = value['draft']['brokenDeletes'];
  const deletes = Array.isArray(brokenDeletes) && brokenDeletes.every(isBrokenDelete) ? { brokenDeletes } : {};
  return { version: 1, base: { stations: value['base'].stations }, draft: { stations: value['draft'].stations, ...deletes }, positions: value['positions'] };
}

export function writeKeptDraft(factoryKey: string, entry: KeptDraft): void {
  writeStored(keyOf(factoryKey), JSON.stringify(entry));
}

export function clearKeptDraft(factoryKey: string): void {
  removeStored(keyOf(factoryKey));
}

const stationKey = (s: StationFile) => JSON.stringify({ name: s.name, frontMatter: s.frontMatter, prompt: s.prompt });

/** True when both hold the same stations in the same order, by name, front matter and prompt. */
export function sameFiles(a: StationFiles, b: StationFiles): boolean {
  if (a.stations.length !== b.stations.length) return false;
  return a.stations.every((s, i) => stationKey(s) === stationKey(b.stations[i]!));
}
