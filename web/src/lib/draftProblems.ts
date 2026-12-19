import type { StationFiles, StationInfo, StationTrigger } from "../issueTypes";

export interface DraftProblem {
  /** The station file name; null for a problem of the whole factory. */
  station: string | null;
  /** The front matter key the problem sits under; absent for a problem of the whole station. */
  key?: string;
  /** The issue trigger label the problem is about, so the panel can flag that label's chip. */
  label?: string;
  rule: string;
  severity: "error" | "warning";
  message: string;
}

interface Exit {
  outcome: string;
  target: unknown;
  named: boolean;
}

function exitsOf(next: unknown): Exit[] | null {
  if (next === undefined || next === null) return null;
  if (typeof next === "string") return [{ outcome: "", target: next, named: true }];
  if (typeof next !== "object") return null;
  const entries = Object.entries(next);
  return entries.length === 0 ? null : entries.map(([outcome, target]) => ({ outcome, target, named: outcome.trim() !== "" }));
}

const WORKTREE_TOOLS = ["Edit", "Write", "Bash", "open_pr"];
const NAMED_OUTCOME = /outcomes?:?\s+`([^`\s]+)`/gi;

function toolsOf(frontMatter: Record<string, unknown>): string[] {
  const tools = frontMatter.tools;
  return Array.isArray(tools) ? tools.filter((t): t is string => typeof t === "string") : [];
}

/** One starts_on item as written in a draft; an item of no known kind is kept as `other` with its JSON text. */
export type DraftTrigger = StationTrigger | { kind: "other"; text: string };

const isMap = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);

function draftTriggerOf(item: unknown): DraftTrigger {
  if (item === "manual") return { kind: "manual" };
  if (isMap(item) && isMap(item.issue)) {
    const labels = item.issue.labels;
    return { kind: "issue", labels: Array.isArray(labels) ? labels.filter((l): l is string => typeof l === "string") : [] };
  }
  if (isMap(item) && typeof item.schedule === "string") return { kind: "schedule", schedule: item.schedule };
  return { kind: "other", text: JSON.stringify(item) };
}

/** The items of a station's starts_on value, in file order; anything but a list has none. */
export function parseStartsOn(startsOn: unknown): DraftTrigger[] {
  return Array.isArray(startsOn) ? startsOn.map(draftTriggerOf) : [];
}

/** The station's starts_on items as triggers, in file order; an item of no known kind is left out. */
export function startsOnTriggers(frontMatter: Record<string, unknown>): StationTrigger[] {
  return parseStartsOn(frontMatter.starts_on).filter((t): t is StationTrigger => t.kind !== "other");
}

/** True when the station lists at least one trigger of a known kind under starts_on. */
export function startsWork(frontMatter: Record<string, unknown>): boolean {
  return startsOnTriggers(frontMatter).length > 0;
}

/** True when the station has a manual trigger, so a person can start work there from the page. */
export function startsManually(station: Pick<StationInfo, "triggers">): boolean {
  return (station.triggers ?? []).some((t) => t.kind === "manual");
}

/** The labels of the station's issue triggers, each once; a blank label is left out. */
export function issueTriggerLabels(frontMatter: Record<string, unknown>): string[] {
  const labels = startsOnTriggers(frontMatter).flatMap((t) => (t.kind === "issue" ? t.labels : []));
  return [...new Set(labels.filter((l) => l.trim() !== ""))];
}

function reachableFrom(files: StationFiles): Set<string> {
  const byName = new Map(files.stations.map((f) => [f.name, f]));
  const seen = new Set<string>();
  const queue = files.stations.filter((f) => startsWork(f.frontMatter)).map((f) => f.name);
  while (queue.length > 0) {
    const name = queue.pop()!;
    if (seen.has(name)) continue;
    seen.add(name);
    for (const exit of exitsOf(byName.get(name)?.frontMatter.next) ?? []) {
      if (typeof exit.target === "string" && byName.has(exit.target)) queue.push(exit.target);
    }
  }
  return seen;
}

/** The problems of a draft that can be seen without the server: graph, workspace, tools, time limit and prompt rules. */
export function draftProblems(files: StationFiles): DraftProblem[] {
  const problems: DraftProblem[] = [];
  const names = new Set(files.stations.map((f) => f.name));
  if (!files.stations.some((f) => startsWork(f.frontMatter))) {
    problems.push({ station: null, key: "starts_on", rule: "no-entry", severity: "error", message: "No starting station: add starts_on to one" });
  }
  const claims = new Map<string, string[]>();
  for (const file of files.stations) {
    for (const label of issueTriggerLabels(file.frontMatter)) claims.set(label, [...(claims.get(label) ?? []), file.name]);
  }
  for (const [label, claimants] of claims) {
    if (claimants.length < 2) continue;
    for (const station of claimants) {
      problems.push({
        station,
        key: "starts_on",
        label,
        rule: "label-used-twice",
        severity: "error",
        message: `Label ${label} is used twice: ${claimants.join(" and ")} both start on it`,
      });
    }
  }
  for (const file of files.stations) {
    const exits = exitsOf(file.frontMatter.next);
    const station = file.name;
    if (file.frontMatter.terminal === true) {
      if (exits !== null) {
        problems.push({ station, rule: "terminal-next", severity: "error", message: "A terminal station has no next" });
      }
      continue;
    }
    if (exits === null) {
      problems.push({ station, key: "next", rule: "no-next", severity: "error", message: "Needs next: a station, or outcomes" });
      continue;
    }
    for (const exit of exits) {
      const label = exit.outcome === "" ? "next" : `next ${exit.outcome}`;
      if (!exit.named) {
        problems.push({ station, key: "next", rule: "outcome-name", severity: "error", message: "An outcome has no name" });
      }
      if (typeof exit.target !== "string" || exit.target === "") {
        problems.push({ station, key: "next", rule: "no-target", severity: "error", message: `${label} has no target` });
      } else if (!names.has(exit.target)) {
        problems.push({
          station,
          key: "next",
          rule: "unknown-target",
          severity: "error",
          message: `${label} points to ${exit.target}, which does not exist`,
        });
      }
    }
  }
  const hasEntry = files.stations.some((f) => startsWork(f.frontMatter));
  const reachable = reachableFrom(files);
  for (const file of files.stations) {
    const station = file.name;
    const { frontMatter } = file;
    const tools = toolsOf(frontMatter);
    if (hasEntry && !reachable.has(station)) {
      problems.push({ station, rule: "unreachable", severity: "error", message: "Not reachable from an entry station" });
    }
    if (frontMatter.workspace !== "worktree" && tools.some((t) => WORKTREE_TOOLS.includes(t))) {
      problems.push({
        station,
        key: "workspace",
        rule: "tools-need-worktree",
        severity: "error",
        message: "Edit, Write, Bash and open_pr need workspace worktree",
      });
    }
    if (frontMatter.role === "merge" && !tools.includes("merge_pr")) {
      problems.push({ station, key: "tools", rule: "merge-needs-merge-pr", severity: "error", message: "A merge station needs the merge_pr tool" });
    }
    const isAgent = frontMatter.terminal !== true && frontMatter.waits_for === undefined;
    if (isAgent && frontMatter.time_limit_minutes === undefined) {
      problems.push({
        station,
        key: "time_limit_minutes",
        rule: "no-time-limit",
        severity: "error",
        message: "An agent station needs time_limit_minutes",
      });
    }
    const next = frontMatter.next;
    if (typeof next === "object" && next !== null) {
      const outcomes = new Set(Object.keys(next));
      const missing = [...file.prompt.matchAll(NAMED_OUTCOME)].map((m) => m[1]!).filter((o) => !outcomes.has(o));
      for (const outcome of new Set(missing)) {
        problems.push({
          station,
          rule: "prompt-outcome",
          severity: "warning",
          message: `The prompt names outcome ${outcome}, which next does not have`,
        });
      }
    }
  }
  return problems;
}
