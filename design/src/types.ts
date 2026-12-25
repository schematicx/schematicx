export type StationState = "running" | "waiting" | "failed" | "done";
export type WorkItemStatus = "needs-input" | "failed" | "running" | "idle" | "held" | "done" | "closed";

/** A station of the factory definition; `agent` is false for a wait station, which has no chat. */
export interface StationInfo {
  name: string;
  title: string;
  agent: boolean;
  /** The part the station plays, when it plays one. */
  role?: "spec" | "review" | "merge";
  /** What a wait station waits for, for example `spec_pr_approved` or `spec_pr_merged`. */
  waitsFor?: string;
  /** True where a work item can start: the station lists any trigger under starts_on. */
  entry?: boolean;
  /** The station's starts_on, in file order. */
  triggers?: StationTrigger[];
}

/** One starts_on item: an issue trigger with its labels, a schedule with its cron, or manual. */
export type StationTrigger = { kind: "issue"; labels: string[] } | { kind: "schedule"; schedule: string } | { kind: "manual" };

/** One station of one ticket; a station that never ran has no entry. */
export interface StationView {
  state: StationState;
  runs?: number;
  /** The agent's chat session, the target of replies. */
  session?: string;
  startedAt?: number;
}

/** An agent's state; `queued` is a spawn waiting for a working slot. */
export type AgentState = StationState | "queued";

/** One visit of a work item to a station, with its own chat session; `number` counts the station's agents from 1. */
export interface AgentView {
  station: string;
  number: number;
  session: string;
  state: AgentState;
  startedAt: number;
  /** When its newest run ended; absent while it runs or waits. */
  finishedAt?: number;
  /** The phrase its newest run gave. */
  short?: string;
  /** The agent that spawned this one; absent on the work item's own agents. */
  parent?: { station: string; number: number };
  /** The task a spawned agent was given; untrusted, drawn through `cleanText`. */
  title?: string;
  /** The agent CLI of its newest run; the engine sends it always, older fixtures leave it out for claude. */
  provider?: Provider;
}

export type Provider = "claude" | "codex";

/** A pull request the ticket created; `spec` marks the spec PR. */
export interface PullRequestLink {
  number: number;
  title: string;
  url: string;
  merged: boolean;
  spec: boolean;
  additions?: number | null;
  deletions?: number | null;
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
  /** GitHub's state: an open request, or the reviewer's latest submitted review (see BRIEF.md for the rule). */
  state: "requested" | "commented" | "changes_requested" | "approved" | "dismissed";
  /** The reviewer's GitHub avatar URL (`avatar_url`); absent when unknown, and the face shows the name's first letter. */
  avatar?: string;
  /** When the review was submitted, or the request made, ms since the epoch; absent when unknown. */
  at?: number;
}

/** A task of the ticket's plan; `done` once merged into the ticket's branch or skipped. */
export interface SubIssueLink {
  number: number;
  title: string;
  url: string;
  done: boolean;
}

/** An external ticket a work item stands for: its tracker (`github`), its key there (`o/r#937`) and its URL, if known. */
export interface WorkItemLink {
  tracker: string;
  key: string;
  url: string | null;
}

export interface WorkItem {
  id: string;
  /** The work item's label on its floor, `<letter>-<n>` (`F-37`); every work item has one, with or without an issue. */
  ref: string;
  /** The external tickets the work item stands for, such as its GitHub issue; empty for one started without an issue. */
  links: WorkItemLink[];
  /** The issue number; absent for a work item started on the page without an issue. */
  number?: number;
  title: string;
  repo: string;
  /** Station names in route order, from the factory definition. */
  route: string[];
  currentStation: string;
  currentTitle: string;
  /** The station whose agent opens first: the current one if it has run, else the last that ran. */
  open?: string;
  status: WorkItemStatus;
  since: number;
  stations: Record<string, StationView>;
  waitingOn?: "person" | "github";
  question?: string;
  waitingPr?: number;
  pr?: number;
  failReason?: string;
  /** When the failed run ended, ms since the epoch; absent unless the current station failed. */
  failedAt?: number;
  /** Every agent of every station, in start order; each is one row of the Timeline. */
  agents: AgentView[];
  /** Code PR first, then the spec PR. */
  pullRequests: PullRequestLink[];
  subIssues: SubIssueLink[];
  /** Title of the station whose issue the ticket started from; absent for a person's issue. */
  startedBy?: string;
  /** Why a held ticket needs the person: a blocker closed as not planned, for example. */
  heldReason?: string;
  /** Numbers of the open issues a held ticket waits for; empty or absent otherwise. */
  blockers?: number[];
  /** Why the issue was closed on GitHub outside the factory; absent when GitHub gave no reason or it is not closed. */
  closedReason?: "completed" | "not_planned";
  /** When the factory saw the issue closed, ms since the epoch; absent unless the status is closed. */
  closedAt?: number;
  /** The login that opened the issue, or started a work item without one; untrusted, absent when unknown. */
  openedBy?: string;
  /** When the issue was opened or the work item started, ms since the epoch; absent when unknown. */
  openedAt?: number;
  /** The station of each spawn of the current agent that has not ended, in start order; absent or empty when none. */
  waitingOnSpawns?: string[];
}

/** A move from one station to another; `outcome` names the result that takes it, when it is not the only way. */
export interface StationEdge {
  from: string;
  to: string;
  outcome?: string;
}

/** The end of every route; not one of the stations. */
export interface FinalStation {
  name: string;
  title: string;
}

/** One entry of `GET /api/factories`. */
export interface Factory {
  key: string;
  name: string;
  letter: string;
  color: string;
  description?: string | null;
}

/** One entry of `GET /api/factories/{key}/stations`: a station's file of the loaded definition. */
export interface StationFile {
  name: string;
  /** `factories/<key>/stations/<name>.md` */
  path: string;
  frontMatter: Record<string, unknown>;
  prompt: string;
  /** The file as written: the front matter block followed by the prompt. */
  raw: string;
}

/** The answer of `GET /api/factories/{key}/stations`: the station files in route order. */
export interface StationFiles {
  stations: StationFile[];
}

export type LayoutSide = "l" | "r" | "t" | "b";

/** Where a line meets a station: a side and a position 0..1 along it. */
export interface LayoutEnd {
  side: LayoutSide;
  t: number;
}

/** A saved line: the corners between its two ends, and the ends when they were chosen. */
export interface LineShape {
  c: [number, number][];
  a0?: LayoutEnd;
  a1?: LayoutEnd;
}

/** The answer of `GET /api/factories/{key}/layout`; line keys are `<from>><to>`. */
export interface FactoryLayout {
  pos: Record<string, [number, number]>;
  lines: Record<string, LineShape>;
}

export interface Snapshot {
  stations: StationInfo[];
  edges: StationEdge[];
  final: FinalStation;
  workItems: WorkItem[];
}

export interface ChatEvent {
  seq: number;
  type: string;
  payload: Record<string, unknown>;
  at: number;
}
