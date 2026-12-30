import type { FinalStation, StationEdge, StationFile, StationFiles, StationInfo } from "../issueTypes";
import { isWaitStation, startsOnTriggers, startsWork } from "./draftProblems";
import { serializeStation } from "./stationText";

/** Where every route of a Go factory ends: `next: end`, drawn as the Done card. */
export const END: FinalStation = { name: "end", title: "Done" };

// internal/engine's writesCode: a station listing one of these works in a worktree, any other reads a clone.
const WRITE_TOOLS = ["Edit", "Write", "Bash"];

const text = (value: unknown): string | undefined => (typeof value === "string" && value !== "" ? value : undefined);

/** A station file name made readable: `spec_review` is "Spec review". */
export function draftTitle(name: string): string {
  const spaced = name.replace(/_/g, " ");
  return spaced.charAt(0).toUpperCase() + spaced.slice(1);
}

/** The stations, edges and final station a draft describes, in the shape `stationMap` takes. */
export function draftGraph(files: StationFiles): { stations: StationInfo[]; edges: StationEdge[]; final: FinalStation } {
  const stations: StationInfo[] = [];
  const edges: StationEdge[] = [];
  for (const file of files.stations) {
    const { waits_for: rawWaits, next } = file.frontMatter;
    const waitsFor = text(rawWaits);
    const triggers = startsOnTriggers(file.frontMatter);
    stations.push({
      name: file.name,
      title: draftTitle(file.name),
      agent: !isWaitStation(file),
      ...(waitsFor ? { waitsFor } : {}),
      ...(triggers.length > 0 ? { entry: true, triggers } : {}),
    });
    for (const { outcome, target } of outcomesOf(next)) edges.push({ from: file.name, to: target, ...(outcome === "" ? {} : { outcome }) });
  }
  return { stations, edges, final: END };
}

/** The files plus a new agent station named after the first `station-N` that neither a station nor `reserved` holds, with an empty prompt. */
export function addStation(files: StationFiles, factoryKey: string, reserved: Iterable<string> = []): StationFiles {
  const used = new Set([...files.stations.map((f) => f.name), ...reserved]);
  let n = 1;
  while (used.has(`station-${n}`)) n += 1;
  const name = `station-${n}`;
  const directory = `factories/${factoryKey}/stations/`;
  const frontMatter = { tools: ["Read", "Grep", "Glob"] };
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

/** The settings line of a station card in edit mode, read from its file; the end, which has none, is terminal. */
export function draftMeta(file: Pick<StationFile, "frontMatter" | "prompt"> | undefined): string {
  if (file === undefined) return "terminal";
  const { frontMatter } = file;
  const waitsFor = text(frontMatter['waits_for']);
  const timeLimit = frontMatter['time_limit'];
  const tools: unknown[] = Array.isArray(frontMatter['tools']) ? frontMatter['tools'] : [];
  const parts = [
    startsWork(frontMatter) ? "entry" : undefined,
    isWaitStation(file) ? undefined : tools.some((t) => typeof t === "string" && WRITE_TOOLS.includes(t)) ? "worktree" : "read-only",
    typeof timeLimit === "string" || typeof timeLimit === "number" ? String(timeLimit) : undefined,
    waitsFor === undefined ? undefined : `waits for ${waitsFor}`,
  ];
  return parts.filter(Boolean).join(" · ");
}
