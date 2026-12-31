// What a Claude Code connection may do in the factory, as the Allow page offers it.

export type AllowGroup = "read" | "write" | "override";

export interface AllowTool {
  name: string;
  group: AllowGroup;
  /** One plain line on what the tool does. */
  what: string;
  /** The case an override is limited to. Overrides can end a work item or push past a review. */
  only?: string;
}

export const ALLOW_TOOLS: AllowTool[] = [
  { name: "factory_status", group: "read", what: "Every floor and its stations: what is running, waiting, failed or stuck." },
  { name: "list_work_items", group: "read", what: "The work items on one floor or on all of them, with where each one is." },
  { name: "get_work_item", group: "read", what: "One work item in full: its stations, its agents and its history." },
  { name: "read_run", group: "read", what: "An agent's latest run: its status, how it ended or what it asks, and its steps. A connection that can read sees what agents wrote and ran." },
  { name: "activity", group: "read", what: "What happened in the factory lately, newest first." },
  { name: "retry", group: "write", what: "Starts a failed run again at the same station, as the Retry button does." },
  { name: "reply", group: "write", what: "Answers an agent that is waiting or stuck, as you would in its chat." },
  { name: "stop_run", group: "write", what: "Stops a run that is going. The work item waits at that station." },
  { name: "pause", group: "write", what: "Pauses the factory: running agents finish, but no queued run starts until resume." },
  { name: "resume", group: "write", what: "Resumes a paused factory, so the work it held starts." },
  { name: "refresh_issue", group: "write", what: "Reads the issue from GitHub again and updates the work item's title and text." },
  { name: "end_work_item", group: "override", what: "Moves the work item to End, as a run finishing toward End does.", only: "Only when its PR is merged or its issue is closed, and none of its runs is queued, running or waiting." },
  { name: "grant_review_round", group: "override", what: "Lets a review go one more round after it hit its limit.", only: "One more review round past the limit." },
  { name: "accept_head", group: "override", what: "Lets a review carry on after a new commit, without starting over.", only: "Only when the new commit's tree matches the reviewed one." },
];

export const toolsIn = (group: AllowGroup) => ALLOW_TOOLS.filter((t) => t.group === group).map((t) => t.name);
export const isOverride = (name: string) => ALLOW_TOOLS.find((t) => t.name === name)?.group === "override";

export type AllowLevel = "read" | "write" | "full";

export interface LevelInfo {
  key: AllowLevel;
  title: string;
  what: string;
  tools: string[];
}

export const LEVELS: LevelInfo[] = [
  { key: "read", title: "Read only", what: "See floors, work items, runs and activity. Changes nothing.", tools: toolsIn("read") },
  {
    key: "write",
    title: "Read and write",
    what: "Also retry and stop runs, reply to agents, refresh issues and pause or resume the whole factory, as you would yourself.",
    tools: [...toolsIn("read"), ...toolsIn("write")],
  },
  {
    key: "full",
    title: "Full access",
    what: "Read and write, including pause and resume of the whole factory, plus the overrides: end work items, grant a review round, accept a new head. Each only in the case it names.",
    tools: ALLOW_TOOLS.map((t) => t.name),
  },
];

/** Sorts permission names in the page's own order: read, write, overrides. */
export const inOrder = (names: Iterable<string>) => {
  const set = new Set(names);
  return ALLOW_TOOLS.map((t) => t.name).filter((n) => set.has(n));
};

export const sameSet = (a: string[], b: string[]) => a.length === b.length && a.every((n) => b.includes(n));

export const EXPIRY_DAYS = [1, 7, 30, 90] as const;
export const DEFAULT_EXPIRY_DAYS = 30;

const DAY_MS = 24 * 60 * 60 * 1000;

/** "2 Dec", the day a connection made at `now` ends after `days`. */
export function untilText(now: number, days: number): string {
  return new Date(now + days * DAY_MS).toLocaleDateString("en-GB", { day: "numeric", month: "short", timeZone: "UTC" });
}

export const dayText = (days: number) => (days === 1 ? "1 day" : `${days} days`);
