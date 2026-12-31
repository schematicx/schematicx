// The server's wire types, written by hand to match internal/httpapi.

/** POST /api/session's request body. */
export interface SignInRequest {
  token: string;
}

/** POST /api/session's body with status 429. */
export interface SignInLocked {
  retryAfterMinutes: number;
}

/** One work item in GET /api/work-items. */
/** A work item's pull request in the work items list; `spec` marks a spec PR, `additions` and `deletions` are absent until known. */
export interface PullRequestWire {
  number: number;
  url: string;
  title: string;
  merged: boolean;
  spec: boolean;
  additions?: number;
  deletions?: number;
  /** Each reviewer's latest review state as GitHub reports it, requested reviewers included; absent when unknown. */
  reviews?: PullRequestReview[];
}

/** A reviewer of a pull request and where GitHub says their review stands. */
export interface PullRequestReview {
  /** GitHub login, e.g. `coderabbitai[bot]`. */
  login: string;
  /** Short name to show: the station name for the factory's agents, the app's name, or the login. */
  name: string;
  kind: "agent" | "app" | "person";
  state: "requested" | "commented" | "changes_requested" | "approved" | "dismissed";
  /** The reviewer's GitHub avatar URL; absent when unknown. */
  avatar?: string;
  /** When the review was submitted, or the request made, ms since the epoch; absent when unknown. */
  at?: number;
}

export interface WorkItemWire {
  id: string;
  /** 0 for a work item a station's schedule made. */
  issue: number;
  /** The station whose schedule made the work item; absent for one made from an issue. */
  scheduledBy?: string;
  /** The login of who opened the work item's issue; absent for a work item without an issue. */
  openedBy?: string;
  /** When the work item's issue was opened, UTC RFC 3339; absent for a work item without an issue. */
  openedAt?: string;
  /** The ticket it started from in a tracker other than GitHub, such as `jira`; absent for any other work item. */
  ticket?: { tracker: string; key: string; url: string };
  title: string;
  repo: string;
  /** The key of the factory the work item runs in. */
  factory: string;
  station: string;
  /** "needs-input" while the current agent waits for the person's reply. */
  status: "running" | "needs-input" | "done" | "failed";
  /** When the current station started, UTC RFC 3339. */
  startedAt: string;
  /** Seconds the current station has run; only for running items. */
  elapsedSeconds?: number;
  /** Who a work item held at its station waits on: GitHub, or a sign-in to an MCP server; absent unless it is held. */
  waitingOn?: "github" | "sign_in";
  /** The held station's `waits_for` value, or `mcp_sign_in` for a hold until a sign-in. */
  waitingFor?: "pr_merged" | "person_approval" | "person_reply" | "pr_settled" | "github_approvals" | "mcp_sign_in";
  /** The MCP server a work item held for a sign-in waits on. */
  waitingServer?: string;
  /** The number of the PR a held work item waits on. */
  waitingPr?: number;
  /**
   * The reviewer's login while the work item waits for a person because the factory asked the reviewer all its tries
   * without a verdict on the PR's head; absent otherwise.
   */
  reviewerSilent?: string;
  /** The station of a spawned agent waiting for the person's reply while the work item runs on; absent otherwise. */
  askingStation?: string;
  /** True while the latest run waits with the person's reply, not yet resumed on it; absent otherwise. */
  replied?: boolean;
  /** The work item's pull request, absent until one is opened; `merged` is true once Go has recorded its merge. */
  pr?: { number: number; url: string; merged?: boolean };
  /** The work item's pull requests with their titles and changed lines; absent when it has none. */
  pullRequests?: PullRequestWire[];
  /** Why the latest run failed; absent unless the work item failed. */
  failReason?: string;
  /** The current station's agent, counted from 1 at that station; absent while no agent has run there. */
  agentNumber?: number;
  /** The station of each spawn of the current agent that has not ended, in start order; absent when none. */
  spawnStations?: string[];
  /** The issue numbers of the open blockers holding the work item at its station, whatever its status; else absent. */
  blockers?: number[];
}

/** GET /api/work-items's body with status 200. */
export interface WorkItemsResponse {
  /** Newest first. */
  items: WorkItemWire[];
  repos: string[];
  factoryLabel: string;
  triggerLabel: string;
  /** Whether GitHub could be read; when not, the tool that is not signed in and the command that fixes it. */
  github: { ok: boolean; error?: { tool: string; fix: string } };
  /** Whether Jira could be read, in the shape of `github`: the variable or tool at fault and what fixes it. */
  jira?: { ok: boolean; error?: { tool: string; fix: string } };
  /** Repositories (`owner/repo`) GitHub answers 404 for, so their new issues are not picked up; `[]` when none. */
  unreadableRepos?: string[];
}

/** One tool call in a run's entries. */
interface ToolCallWire {
  name: string;
  arg: string;
  detail: string;
  /** "running" only while the call's run is; a call without an answer in any other run is "unanswered". */
  state: "ok" | "running" | "failed" | "unanswered";
}

/** One entry of a run, oldest first: the issue it started from, the agent's messages and tool calls, the outcome. */
export type RunEntryWire =
  | { kind: "issue"; title: string; body: string; label: string; at: string }
  /**
   * What the latest done agent before this run handed in: its station, when it finished, its summary, its outcome when
   * it chose one, and a line "<Station> (<number>): <short>" per earlier agent in start order.
   */
  | { kind: "handoff"; from: string; at: string; text: string; outcome?: string; earlier: string[] }
  | { kind: "message"; text: string }
  /** `seq` names the entry: once one of its calls is answered, the stream sends it again with the same seq. */
  | { kind: "tools"; tools: ToolCallWire[]; seq?: number }
  /** A codex agent's progress sentence from its report call. */
  | { kind: "report"; text: string }
  /** What the agent asked the person, and when; its run waits for the reply. */
  | { kind: "question"; text: string; at: string }
  /** The person's reply to the agent's question, and when it came; the run resumes with it. */
  | { kind: "reply"; text: string; at: string }
  /** `outcome` is the one the agent chose, absent at a station with one exit; `next` is the station it leads to, or "end". */
  | { kind: "done"; at: string; text: string; outcome?: string; next: string }
  | { kind: "failed"; at: string; text: string }
  /** What a held work item waited for happened, and when the engine saw it; `pr` is the PR's number for a PR event, `station` the station a skipped event passed over, `head` the head a branch_updated event updated from, `server` the MCP server a sign_in_needed or signed_in event names, `unreported` set when a settled wait ran out of time. */
  | { kind: "event"; event: "merged" | "approved" | "replied" | "changes_requested" | "threads_open" | "conflict" | "settled" | "closed" | "issue_updated" | "session_not_resumed" | "no_sub_tasks" | "skipped" | "branch_updated" | "sign_in_needed" | "signed_in"; pr?: number; station?: string; head?: string; server?: string; unreported?: boolean; at: string }
  /** What happened to sub-issue `number` of the work item's issue, and when. */
  /**
   * `key` and `url` name a Jira or Linear sub-task (`LS-413`); absent for a GitHub sub-issue. Design only: the engine
   * doesn't send them yet.
   */
  | { kind: "subissue"; action: SubissueActionWire; number: number; title: string; at: string; key?: string; url?: string }
  /** The full text the agent posted as a comment on the work item's PR `pr`, and when. */
  | { kind: "comment"; pr: number; text: string; at: string };

type SubissueActionWire = "planned" | "started" | "merged" | "failed" | "skipped" | "unlinked";

/** The run of a work item's current station; times are UTC RFC 3339. */
export interface RunWire {
  startedAt: string;
  /** Only for finished and failed runs. */
  endedAt?: string;
  elapsedSeconds: number;
  /** Why a failed run stopped, one sentence. */
  failureReason?: string;
  provider: Provider;
  /** The model the run uses, absent when the provider's default is used. */
  model?: string;
  entries: RunEntryWire[];
}

/** The agent CLI a run is on. */
export type Provider = "claude" | "codex";

/** Where an agent's latest run stands; "waiting" while it waits for the person's reply. */
export type AgentStatusWire = "running" | "waiting" | "done" | "failed";

/** One agent of a work item, one per visit to a station, at the state of its latest run; times are UTC RFC 3339. */
export interface AgentWire {
  station: string;
  /** 1 for the first visit to the station, 2 for the next, and so on. */
  number: number;
  /** "queued" only for a spawned agent not started yet; `startedAt` is then when it was spawned. */
  status: AgentStatusWire | "queued";
  startedAt: string;
  /** Only for done and failed agents. */
  endedAt?: string;
  /** Only for a done agent: the outcome it chose, absent at a station with one exit. */
  outcome?: string;
  /** Only for a done agent: its result in a few words. */
  short?: string;
  /** Only for a spawned agent: the agent that spawned it. */
  parent?: { station: string; number: number };
  /** Only for a spawned agent: the part of the work it was given. */
  title?: string;
  /** The agent CLI the agent runs on. */
  provider: Provider;
}

/** GET /api/work-items/{id}'s body with status 200. */
export interface WorkItemDetailResponse extends WorkItemWire {
  /** The work item's change count: it grows by one with each new entry or status change and never goes back. */
  seq: number;
  /** The run of the current agent. */
  run: RunWire;
  /** Oldest first; a work item without a run yet has one running agent at its station, number 1. */
  agents: AgentWire[];
  /** How many of its spawns the latest run waits on and has not collected the results of, else 0. */
  waitingOnSpawns: number;
  /** The number of the spawned agent at `askingStation` waiting for the person's reply; absent when none is. */
  askingAgent?: number;
}

/** POST /api/work-items/{id}/agents/{station}/{number}/reply's request body. */
export interface ReplyRequest {
  text: string;
}

/** GET /api/work-items/{id}/agents/{station}/{number}'s body with status 200: that agent's latest run. */
export type AgentResponse = RunWire;

/** Names one agent of a work item: its station and its number there. */
export interface AgentRefWire {
  station: string;
  number: number;
}

/**
 * The JSON `data` of one unnamed event on GET /api/work-items/{id}/events. `seq` is the work item's change count after
 * the event, so the client can tell which events a GET's answer already holds. An entry or status of a spawned agent
 * has `agent`, naming it; one of the main line has none.
 */
export type WorkItemEventWire =
  | { type: "entry"; seq: number; entry: RunEntryWire; agent?: AgentRefWire }
  /** A main-line "waiting" leaves the stream open; its "done" and "failed" end it. A spawned agent's end none. */
  | { type: "status"; seq: number; status: AgentStatusWire | "queued"; agent?: AgentRefWire }
  /**
   * The work item moved on to `station`, where its agent `number` is queued; the stream goes on with that run. `number`
   * is 0 at a wait station, where no agent runs.
   */
  | { type: "moved"; seq: number; station: string; number: number };

/** One factory in GET /api/usage: its station names in route order. */
export interface UsageFactoryWire {
  key: string;
  name: string;
  letter: string;
  stations: string[];
}

/** One measured merged PR in GET /api/usage. */
export interface MergedPullRequestWire {
  repo: string;
  number: number;
  /** The matching work item's ref, as `C-37`; null when none matches. */
  ref: string | null;
  title: string;
  /** The matching work item's factory key; null when none matches. */
  factory: string | null;
  /** UTC RFC 3339. */
  mergedAt: string;
  changedLines: number;
  /** Weighted tokens by station name; a station at 0 is left out. */
  tokens: Record<string, number>;
}

/** GET /api/usage's body. */
export interface UsageResponse {
  factories: UsageFactoryWire[];
  pullRequests: MergedPullRequestWire[];
}

type ActivityKind = "merged" | "moved" | "need" | "fail";

/** One event of GET /api/activity. */
export interface ActivityEvent {
  /** RFC 3339, UTC. */
  at: string;
  kind: ActivityKind;
  /** The work item's ref, as `#work-item/<ref>` opens it. */
  workItem: string;
  /** The factory's key. */
  factory: string;
  repo: string;
  /** Left out for a scheduled work item, which has no issue. */
  issueNumber?: number;
  /** The Jira or Linear ticket the work item started from, as on a work item. Design only: the engine doesn't send it yet. */
  ticket?: { tracker: string; key: string; url: string };
  title: string;
  /** The sentence that tells what happened, such as "moved from build to review". */
  text: string;
}

/** GET /api/activity's body: the newest events, newest first; `more` when older ones were cut. */
export interface ActivityResponse {
  events: ActivityEvent[];
  more: boolean;
}

/** One factory in GET /api/factories, which lists them ordered by key. */
/** A station of GET /api/factories: its name as a work item's `station` names it, its kind as the map gives it. */
export interface FactoryStationWire {
  name: string;
  kind: MapStationWire["kind"];
}

export interface FactoryWire {
  key: string;
  name: string;
  letter: string;
  color: string;
  description?: string;
  /** The factory's stations in the definition's order. */
  stations: FactoryStationWire[];
  /** The factory's open edit pull requests; always empty when edits are saved to the folder. */
  pendingEdits: PendingEditWire[];
}

/** An open pull request that edits a factory's definition. */
interface PendingEditWire {
  pullRequest: number;
  url: string;
}

/** What starts work at a station; absent on the station when nothing does. */
export interface StartsOnWire {
  label?: string;
  schedule?: string;
  repos?: string[];
  manual?: boolean;
}

/** One station of GET /api/factories/{key}/map, in definition order. */
export interface MapStationWire {
  name: string;
  title: string;
  /** An agent runs at an agent station; a wait station only waits. */
  kind: "agent" | "wait";
  /** What a wait station waits for. */
  waitsFor?: string;
  startsOn?: StartsOnWire;
  /** The running and queued agents spawned at the station for the factory's open work items. */
  spawned: number;
}

/** One line of the map: `next` follows a station's next (to a station or "end"), `spawn` goes to a station it spawns. */
export interface MapEdgeWire {
  from: string;
  to: string;
  /** The outcome that takes this line, absent at a station with one exit. */
  outcome?: string;
  kind: "next" | "spawn";
}

/** GET /api/factories/{key}/map's body with status 200. */
export interface FactoryMapResponse {
  key: string;
  name: string;
  letter: string;
  color: string;
  stations: MapStationWire[];
  edges: MapEdgeWire[];
  /** The factory's work items that are not done, newest first. */
  workItems: WorkItemWire[];
}

export type LayoutSide = "l" | "r" | "t" | "b";

/** Where a line meets a station: a side and a position 0..1 along it. */
export interface LayoutEnd {
  side: LayoutSide;
  t: number;
}

/** A stored line: the corners between its two ends, and the ends when they were chosen. */
export interface LineShape {
  c: [number, number][];
  a0?: LayoutEnd;
  a1?: LayoutEnd;
}

/** The body of GET and PUT /api/factories/{key}/layout: card positions by station, line shapes by `<from>><to>`. */
export interface FactoryLayout {
  pos: Record<string, [number, number]>;
  lines: Record<string, LineShape>;
}

/** One station file of GET /api/factories/{key}/stations, as it is on disk. */
export interface StationFileWire {
  /** The file name without `.md`. */
  name: string;
  /** Relative to the definition folder, such as `factories/full/stations/build.md`. */
  path: string;
  /** The YAML front matter as JSON, in the file's key order. */
  frontMatter: Record<string, unknown>;
  /** The text after the closing `---` line. */
  prompt: string;
  /** The whole file. */
  raw: string;
}

/** How a save reaches the definition: written into the folder, or opened as a pull request on its GitHub repo. */
export type SaveBy = "folder" | "pull_request";

/** A station file whose front matter has no closing `---` line or is not a YAML map, as it is on disk. */
export interface BrokenStationFile {
  /** The file name without `.md`. */
  name: string;
  /** Relative to the definition folder, such as `factories/full/stations/build.md`. */
  path: string;
  /** The whole file. */
  raw: string;
  /** What is wrong with the file's front matter. */
  problem: string;
}

/** GET /api/factories/{key}/stations's body with status 200: the station files in file-name order. */
export interface FactoryStationsResponse {
  stations: StationFileWire[];
  /** The station files whose front matter cannot be read, in file-name order; empty when there are none. */
  broken: BrokenStationFile[];
  saveBy: SaveBy;
  /** The factory's model, the one a station that sets none runs on; absent when the factory sets none. */
  model?: string;
}

/** POST /api/factories/{key}/edits's request body; each change writes a whole file, each delete removes one. */
export interface EditRequest {
  changes: { path: string; content: string }[];
  deletes: string[];
  dryRun: boolean;
}

/** One fault the loader finds in an edit; `station` and `key` are set when the fault sits in a station's front matter. */
export interface EditProblemWire {
  file: string;
  station?: string;
  key?: string;
  message: string;
}

/** POST /api/factories/{key}/edits's body with status 200, 201 or 422; a pull request only with 201. */
export interface EditResponse {
  key: string;
  problems: EditProblemWire[];
  pullRequest?: number;
  url?: string;
}

/** GET /api/oauth/requests/{id}: a pending authorization request for the Allow page. */
export interface OAuthRequestResponse {
  appName: string;
  redirectUri: string;
  /** False once the request has expired or was answered. */
  valid: boolean;
  defaultDays: number;
  maxDays: number;
  tools: { name: string; description: string; writes: boolean; available: boolean }[];
}

/** POST /api/oauth/requests/{id}. */
export type OAuthAnswerRequest = { allow: false } | { allow: true; name: string; tools: string[]; days: number };
