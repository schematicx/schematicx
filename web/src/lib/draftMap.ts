import type { FinalStation, StationEdge, StationFiles, StationInfo } from "../issueTypes";
import { startsOnTriggers, startsWork } from "./draftProblems";
import { serializeStation } from "./stationText";

const WORKSPACE_WORDS: Record<string, string> = { "clone-readonly": "read-only", worktree: "worktree" };
const ROLES = ["spec", "review", "merge"] as const;

const text = (value: unknown): string | undefined => (typeof value === "string" && value !== "" ? value : undefined);

/** A station file name made readable: `spec_review` is "Spec review". */
export function draftTitle(name: string): string {
  const spaced = name.replace(/_/g, " ");
  return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}

/** The stations, edges and final station a draft describes, in the shape `stationMap` takes. */
export function draftGraph(files: StationFiles): { stations: StationInfo[]; edges: StationEdge[]; final: FinalStation } {
  const terminal = files.stations.find((f) => f.frontMatter.terminal === true);
  const finalName = terminal?.name ?? "done";
  const stations: StationInfo[] = [];
  const edges: StationEdge[] = [];
  for (const file of files.stations) {
    if (file.frontMatter.terminal === true) continue;
    const { role: rawRole, waits_for: rawWaits, next } = file.frontMatter;
    const role = ROLES.find((r) => r === rawRole);
    const waitsFor = text(rawWaits);
    const triggers = startsOnTriggers(file.frontMatter);
    stations.push({
      name: file.name,
      title: draftTitle(file.name),
      agent: waitsFor === undefined,
      ...(role ? { role } : {}),
      ...(waitsFor ? { waitsFor } : {}),
      ...(triggers.length > 0 ? { entry: true, triggers } : {}),
    });
    if (typeof next === "string") {
      edges.push({ from: file.name, to: next });
    } else if (next !== null && typeof next === "object") {
      for (const [outcome, to] of Object.entries(next)) {
        if (typeof to === "string") edges.push({ from: file.name, to, outcome });
      }
    }
  }
  return { stations, edges, final: { name: finalName, title: draftTitle(finalName) } };
}

/** The files plus a new agent station named after the first free `station-N`, with an empty prompt. */
export function addStation(files: StationFiles, factoryKey: string): StationFiles {
  const used = new Set(files.stations.map((f) => f.name));
  let n = 1;
  while (used.has(`station-${n}`)) n += 1;
  const name = `station-${n}`;
  const directory = `factories/${factoryKey}/stations/`;
  const frontMatter = { label: `factory:${name}`, tools: ["Read", "Grep", "Glob"] };
  const prompt = "";
  const file = { name, path: `${directory}${name}.md`, frontMatter, prompt, raw: serializeStation({ frontMatter, prompt }) };
  return { ...files, stations: [...files.stations, file] };
}

/** The files without station `name`; other stations' `next` values keep pointing at it. */
export function deleteStation(files: StationFiles, name: string): StationFiles {
  return { ...files, stations: files.stations.filter((file) => file.name !== name) };
}

/** The files with `patch` applied to the front matter of station `name`; a key patched to undefined is removed. */
export function updateStation(files: StationFiles, name: string, patch: Record<string, unknown>): StationFiles {
  return {
    ...files,
    stations: files.stations.map((file) => {
      if (file.name !== name) return file;
      const frontMatter = { ...file.frontMatter };
      for (const [key, value] of Object.entries(patch)) {
        if (value === undefined) delete frontMatter[key];
        else frontMatter[key] = value;
      }
      return { ...file, frontMatter };
    }),
  };
}

/** The files with the prompt of station `name` replaced; the front matter and every other file stay as they are. */
export function updatePrompt(files: StationFiles, name: string, prompt: string): StationFiles {
  return { ...files, stations: files.stations.map((file) => (file.name === name ? { ...file, prompt } : file)) };
}

/** The files with the front matter and prompt of station `name` replaced; every other file stays as it is. */
export function replaceStation(files: StationFiles, name: string, frontMatter: Record<string, unknown>, prompt: string): StationFiles {
  return { ...files, stations: files.stations.map((file) => (file.name === name ? { ...file, frontMatter, prompt } : file)) };
}

export interface Outcome {
  /** The outcome name; empty for the single-exit string form. */
  outcome: string;
  target: string;
}

/** The exits of a station's `next`: one unnamed exit for the string form, else one per outcome. */
export function outcomesOf(next: unknown): Outcome[] {
  if (typeof next === "string" && next !== "") return [{ outcome: "", target: next }];
  if (next === null || typeof next !== "object") return [];
  return Object.entries(next).flatMap(([outcome, target]) => (typeof target === "string" ? [{ outcome, target }] : []));
}

const asMap = (next: unknown): Record<string, string> =>
  Object.fromEntries(outcomesOf(next).map((o) => [o.outcome === "" ? "next" : o.outcome, o.target]));

/** `next` after connecting to `target`: the single next when there is none, else a new outcome named `outcome`. */
export function connectNext(next: unknown, target: string): string | Record<string, string> {
  if (outcomesOf(next).length === 0) return target;
  const map = asMap(next);
  let name = "outcome";
  for (let i = 2; name in map; i += 1) name = `outcome-${i}`;
  return { ...map, [name]: target };
}

/** `next` with outcome `from` renamed to `to`; unchanged when `to` is invalid or already an outcome. */
export function renameOutcome(next: unknown, from: string, to: string): unknown {
  const name = to.trim();
  if (next === null || typeof next !== "object" || !/^[\w-]+$/.test(name) || name === from || name in next) return next;
  return Object.fromEntries(Object.entries(next).map(([k, v]) => [k === from ? name : k, v]));
}

/** `next` with the exit `outcome` (empty for the string form) leading to `target`. */
export function retargetOutcome(next: unknown, outcome: string, target: string): unknown {
  if (typeof next === "string") return outcome === "" ? target : next;
  if (next === null || typeof next !== "object" || !(outcome in next)) return next;
  return { ...next, [outcome]: target };
}

/** `next` without the exit `outcome`; undefined when no exit is left. */
export function removeOutcome(next: unknown, outcome: string): unknown {
  if (typeof next === "string") return outcome === "" ? undefined : next;
  if (next === null || typeof next !== "object") return next;
  const left = Object.entries(next).filter(([k]) => k !== outcome);
  return left.length === 0 ? undefined : Object.fromEntries(left);
}

/** The settings line of a station card in edit mode, read from the file's front matter. */
export function draftMeta(frontMatter: Record<string, unknown>): string {
  if (frontMatter.terminal === true) return "terminal";
  const workspace = text(frontMatter.workspace);
  const minutes = frontMatter.time_limit_minutes;
  const waitsFor = text(frontMatter.waits_for);
  const parts = [
    startsWork(frontMatter) ? "entry" : undefined,
    text(frontMatter.role),
    workspace === undefined ? undefined : (WORKSPACE_WORDS[workspace] ?? workspace),
    typeof minutes === "number" ? `${minutes}m` : undefined,
    waitsFor === undefined ? undefined : `waits for ${waitsFor}`,
  ];
  return parts.filter(Boolean).join(" · ");
}
