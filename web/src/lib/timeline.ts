import { workItemAgentLabel as agentLabel, workItemParentLabel as parentLabel, stationTitleIn as stationTitle } from "./agents";
import { cleanText } from "./text";
import { storedFlag } from "./storage";
import type { AgentState, AgentView, StationInfo, WorkItem } from "../issueTypes";

export interface TimelineRow {
  station: string;
  /** Which of the station's agents the row is, from 1. */
  agent: number;
  /**
   * The station's title, like `Review`, or `Review (2)` when the station ran more than once; a spawned agent's is its
   * station's title and its task, like `Reviewer · Round credits`.
   */
  label: string;
  /** What the row shows first: the own agent's label, or a spawned agent's station title. */
  name: string;
  /** A spawned agent's task, drawn grey after its name; absent on the work item's own agents. */
  task?: string | undefined;
  /** The row is an agent another agent spawned; it sits on a branch right after its spawner. */
  spawned: boolean;
  /** How far in the row sits: 0 for the work item's own agents, 1 for one they spawned, 2 for one that spawned, and so on. */
  depth: number;
  /** How many agents this one spawned, queued ones included; 0 when none. */
  spawnedCount: number;
  /** The label of the agent that spawned this one; absent on the work item's own agents. */
  from?: string | undefined;
  startedAt: number;
  state: AgentState;
  duration: string;
  /** A failed agent that is no longer the ticket's live failure. */
  pastFailure: boolean;
}

export interface Timeline {
  rows: TimelineRow[];
  /** The number of visits: the work item's own agents. Spawned agents and the Done row are not counted. */
  count: number;
  done: boolean;
  /** When the Merge visit started; set only for a finished ticket that has one. */
  finish?: number | undefined;
  /** First visit's start to the end of the Merge visit, like `1h 05m`; empty when unknown. */
  total: string;
  /** Number of the last merged non-spec pull request. */
  mergedPr?: number | undefined;
}

const SECOND = 1000;
const MINUTE = 60 * SECOND;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;
const MAX_ROWS = 8;
const HEAD = 3;
const TAIL = 4;

/** A run's length as the Timeline shows it: seconds rounded and never under 1s, then 12s, 4m, 1h 05m. */
export function durationText(ms: number): string {
  const total = Math.max(SECOND, Math.round(ms / SECOND) * SECOND);
  if (total < MINUTE) return `${total / SECOND}s`;
  if (total < HOUR) return `${Math.floor(total / MINUTE)}m`;
  return `${Math.floor(total / HOUR)}h ${String(Math.floor((total % HOUR) / MINUTE)).padStart(2, "0")}m`;
}

// Rows sort by start time, but a waiting row, then a running row, come last.
const RANK: Record<AgentState, number> = { done: 0, failed: 0, waiting: 1, queued: 1, running: 2 };

const refKey = (station: string, number: number) => `${station}/${number}`;
const parentKey = (agent: AgentView) => (agent.parent === undefined ? undefined : refKey(agent.parent.station, agent.parent.number));
const byStart = (a: AgentView, b: AgentView) => a.startedAt - b.startedAt || a.number - b.number;

// The work item's own agents in row order, each followed by the agents it spawned (and theirs), in start order.
function spawnerOrder(agents: AgentView[]): AgentView[] {
  const known = new Set(agents.map((a) => refKey(a.station, a.number)));
  const children = new Map<string, AgentView[]>();
  const roots: AgentView[] = [];
  for (const agent of agents) {
    const parent = agent.parent === undefined ? undefined : refKey(agent.parent.station, agent.parent.number);
    if (parent === undefined || !known.has(parent)) roots.push(agent);
    else children.set(parent, [...(children.get(parent) ?? []), agent]);
  }
  const ordered: AgentView[] = [];
  const visit = (agent: AgentView) => {
    ordered.push(agent);
    for (const child of (children.get(refKey(agent.station, agent.number)) ?? []).toSorted(byStart)) visit(child);
  };
  for (const root of roots.toSorted((a, b) => RANK[a.state] - RANK[b.state] || byStart(a, b))) visit(root);
  return ordered;
}

function durationOf(state: AgentState, startedAt: number, finishedAt: number | undefined, now: number): string {
  if (state === "queued") return "queued";
  if (state === "waiting") return "now";
  if (state === "running") return `${durationText(now - startedAt)} · now`;
  return finishedAt === undefined ? "" : durationText(finishedAt - startedAt);
}

/** The span of a finished ticket as `47m` or `1h 05m`; an end before the start counts as the next day. */
function totalText(start: number | undefined, end: number | undefined): string {
  if (start === undefined || end === undefined) return "";
  const span = end < start ? end + DAY - start : end - start;
  const minutes = Math.floor(Math.round(span / SECOND) / 60);
  if (minutes < 60) return `${minutes}m`;
  return `${Math.floor(minutes / 60)}h ${String(minutes % 60).padStart(2, "0")}m`;
}

export function timelineOf(workItem: WorkItem, now: number, stations: StationInfo[] = []): Timeline {
  const done = workItem.status === "done";
  const roleNames = stations.filter((s) => s.role === "merge").map((s) => s.name);
  const mergeNames = roleNames.length > 0 ? roleNames : ["merge"];
  const mergeVisit = [...workItem.agents].reverse().find((e) => mergeNames.includes(e.station));
  const firstStart = workItem.agents.length > 0 ? Math.min(...workItem.agents.map((e) => e.startedAt)) : undefined;
  const mergedPr = [...workItem.pullRequests].reverse().find((p) => !p.spec && p.merged)?.number;
  const latestAgent = new Map<string, number>();
  for (const e of workItem.agents) latestAgent.set(e.station, Math.max(latestAgent.get(e.station) ?? 0, e.number));
  const startedAfter = (at: number) => workItem.agents.some((e) => e.startedAt > at);
  const titleOf = stationTitle(stations);
  const ordered = spawnerOrder(workItem.agents);
  // Depth follows the spawn chain; an agent whose spawner the snapshot does not list sits at depth 0, as a root.
  const depth = new Map<string, number>();
  for (const entry of ordered) {
    const parent = parentKey(entry);
    const parentDepth = parent === undefined ? undefined : depth.get(parent);
    depth.set(refKey(entry.station, entry.number), parentDepth === undefined ? 0 : parentDepth + 1);
  }
  const spawnedCount = (entry: AgentView) => workItem.agents.filter((a) => parentKey(a) === refKey(entry.station, entry.number)).length;
  const rows = ordered.map((entry) => ({
    station: entry.station,
    agent: entry.number,
    label: agentLabel(workItem, entry, titleOf),
    name: entry.parent === undefined ? agentLabel(workItem, entry, titleOf) : cleanText(titleOf(entry.station)),
    task: entry.parent === undefined || entry.title === undefined ? undefined : cleanText(entry.title),
    spawned: entry.parent !== undefined,
    depth: depth.get(refKey(entry.station, entry.number)) ?? 0,
    spawnedCount: spawnedCount(entry),
    from: parentLabel(workItem, entry, titleOf),
    startedAt: entry.startedAt,
    state: entry.state,
    duration: durationOf(entry.state, entry.startedAt, entry.finishedAt, now),
    pastFailure:
      entry.state === "failed" && (done || latestAgent.get(entry.station) !== entry.number || startedAfter(entry.startedAt)),
  }));
  const count = rows.filter((r) => r.depth === 0).length;
  if (!done) return { rows, count, done, total: "" };
  return {
    rows,
    count,
    done,
    finish: mergeVisit?.startedAt,
    total: totalText(firstStart, mergeVisit?.finishedAt),
    mergedPr,
  };
}

/**
 * How many leading and trailing items (Done row included) show, and what the gap hides: `hidden` visits (own agents)
 * and `hiddenSpawned` agents they spawned. The fold works on groups, an own agent with everything it spawned, so it
 * never parts a spawned agent from its spawner: the head takes whole groups until it has HEAD rows, the tail until it
 * has TAIL. When that leaves nothing to hide, everything shows.
 */
export function visibleRows(
  timeline: Timeline,
  expanded: boolean,
): { head: number; hidden: number; hiddenSpawned: number; tail: number } {
  const sizes: number[] = [];
  for (const row of timeline.rows) {
    const last = sizes.length - 1;
    if (row.depth === 0 || last < 0) sizes.push(1);
    else sizes[last] = sizes[last]! + 1;
  }
  if (timeline.done) sizes.push(1);
  const total = sizes.reduce((a, n) => a + n, 0);
  const all = { head: total, hidden: 0, hiddenSpawned: 0, tail: 0 };
  if (expanded || total <= MAX_ROWS) return all;
  let head = 0;
  let headGroups = 0;
  while (headGroups < sizes.length && head < HEAD) head += sizes[headGroups++]!;
  let tail = 0;
  let tailGroups = 0;
  while (tailGroups < sizes.length - headGroups && tail < TAIL) tail += sizes[sizes.length - 1 - tailGroups++]!;
  if (headGroups + tailGroups >= sizes.length) return all;
  const middle = timeline.rows.slice(head, total - tail);
  return { head, hidden: middle.filter((r) => r.depth === 0).length, hiddenSpawned: middle.filter((r) => r.depth > 0).length, tail };
}

/** The Timeline's open or collapsed flag, one for all tickets, kept in localStorage. */
export const collapsed = storedFlag("factoryTimelineCollapsed");
