// The rules of internal/definition's checkFactory, checkWaits, checkSpawns and checkProvider that a draft's front
// matter shows without the server, with the loader's messages, so the engine's answer for the same draft repeats them.
import type { StationFile, StationFiles, StationTrigger } from "../issueTypes";

export interface DraftProblem {
  /** The station file name; null for a problem of the whole factory. */
  station: string | null;
  /** The front matter key the problem sits under; absent for a problem of the whole station. */
  key?: string;
  /** The starts_on label the problem is about, so the panel can flag that label's chip. */
  label?: string;
  rule: string;
  /** Go's loader refuses every fault it finds, so each is an error; the page's own notes are warnings. */
  severity: "error" | "warning";
  message: string;
}

const isMap = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);

const trimmed = (value: unknown): string => (typeof value === "string" ? value.trim() : "");

const names = (value: unknown): string[] => (Array.isArray(value) ? value.filter((t): t is string => typeof t === "string") : []);

// The targets of a station's next: the one station of the string form, else each outcome's.
function targetsOf(next: unknown): string[] {
  if (typeof next === "string") return next === "" ? [] : [next];
  return isMap(next) ? Object.values(next).filter((t): t is string => typeof t === "string") : [];
}

/** A station's starts_on map as Go reads it: one label, a schedule with its repos, and the manual switch. */
export interface StartsOn {
  label: string;
  schedule: string;
  repos: string[];
  manual: boolean;
}

/** The starts_on of a station's front matter; anything but a map starts nothing. */
export function startsOnOf(frontMatter: Record<string, unknown>): StartsOn {
  const on = isMap(frontMatter['starts_on']) ? frontMatter['starts_on'] : {};
  return { label: trimmed(on['label']), schedule: trimmed(on['schedule']), repos: names(on['repos']), manual: on['manual'] === true };
}

/** The station's ways to start work as triggers: its label, its schedule, then manual. */
export function startsOnTriggers(frontMatter: Record<string, unknown>): StationTrigger[] {
  const on = startsOnOf(frontMatter);
  return [
    ...(on.label === "" ? [] : [{ kind: "issue" as const, labels: [on.label] }]),
    ...(on.schedule === "" ? [] : [{ kind: "schedule" as const, schedule: on.schedule }]),
    ...(on.manual ? [{ kind: "manual" as const }] : []),
  ];
}

/** True when a label, a schedule or the manual switch starts work at the station. */
export function startsWork(frontMatter: Record<string, unknown>): boolean {
  return startsOnTriggers(frontMatter).length > 0;
}

/** Whether the station only waits: it has waits_for and no prompt, so no agent runs there. */
export const isWaitStation = (file: Pick<StationFile, "frontMatter" | "prompt">): boolean =>
  trimmed(file.frontMatter['waits_for']) !== "" && file.prompt.trim() === "";

/** The problems of a draft of factory `factoryKey` that its front matter shows, station by station in file order. */
export function draftProblems(files: StationFiles, factoryKey: string): DraftProblem[] {
  const problems: DraftProblem[] = [];
  const stations = new Map(files.stations.map((f) => [f.name, f]));
  const labels = new Map<string, string>();
  let started = false;
  for (const file of files.stations) {
    const add = (rule: string, key: string, message: string, label?: string) =>
      problems.push({ station: file.name, key, rule, severity: "error", message, ...(label === undefined ? {} : { label }) });
    const { frontMatter } = file;
    const wait = isWaitStation(file);
    const tools = names(frontMatter['tools']);
    const targets = targetsOf(frontMatter['next']);
    if (targets.length === 0) add("no-next", "next", "required key is missing");
    for (const target of targets) {
      if (target !== "end" && !stations.has(target)) add("unknown-target", "next", `no station ${target} in factory ${factoryKey}`);
    }
    for (const tool of tools) {
      if (tool === "spawn" || tool === "wait") add("spawn", "tools", `${tool} comes with spawns: list the stations under spawns instead`);
    }
    const spawns = names(frontMatter['spawns']);
    if (spawns.length > 0 && wait) add("spawn", "spawns", "a wait station has no agent to spawn helpers");
    const seen = new Set<string>();
    for (const name of wait ? [] : spawns) {
      const target = stations.get(name);
      if (seen.has(name)) add("spawn", "spawns", `${name} is listed more than once`);
      else if (name === file.name) add("spawn", "spawns", `${name} spawns itself: list other stations`);
      else if (target === undefined) add("spawn", "spawns", `no station ${name} in factory ${factoryKey}`);
      else if (isWaitStation(target)) add("spawn", "spawns", `${name} is a wait station: it has no agent to spawn`);
      seen.add(name);
    }
    const on = startsOnOf(frontMatter);
    if (wait) {
      if (isMap(frontMatter['next'])) add("wait-station", "next", "a wait station has no agent to name an outcome: next is one station or end");
      if (tools.length > 0) add("wait-station", "tools", "a wait station has no agent to use tools");
      if (on.label !== "" || on.schedule !== "" || on.repos.length > 0 || on.manual) {
        add("wait-station", "starts_on", "a wait station has no agent to start: a work item only waits there");
      }
      if (trimmed(frontMatter['model']) !== "") add("wait-station", "model", "a wait station has no agent to run a model");
      if (frontMatter['provider'] !== undefined) add("wait-station", "provider", "a wait station runs no agent, so provider does nothing");
    } else if (frontMatter['provider'] === "codex") {
      for (const tool of ["Edit", "Write", "Bash"].filter((t) => tools.includes(t))) {
        add("codex-writes", "tools", `provider codex runs read-only, so tools cannot list ${tool}`);
      }
    }
    if (on.label !== "" || on.schedule !== "" || on.manual) started = true;
    if (on.label !== "") {
      const other = labels.get(on.label);
      if (other === undefined) labels.set(on.label, file.name);
      else add("label-used-twice", "starts_on", `label ${on.label} also starts station ${other}`, on.label);
    }
  }
  if (!started) {
    problems.push({ station: null, key: "starts_on", rule: "no-entry", severity: "error", message: "no station has starts_on, so nothing can start the factory" });
  }
  return problems;
}
