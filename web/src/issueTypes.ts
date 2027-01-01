// The work item shapes of the old client's snapshot, which its pages read; lib/issueItems.ts builds them from Go's
// GET /api/work-items and GET /api/factories, lib/workItemPage.ts from GET /api/work-items/{id}.

import type { PullRequestReview, StationFileWire } from "./types";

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

/** One station of one work item; a station that never ran has no entry. */
export interface StationView {
  state: StationState;
  runs?: number;
  session?: string | undefined;
  startedAt?: number | undefined;
}

/** An agent's state; `queued` is a spawn waiting for a working slot. */
export type AgentState = StationState | "queued";

/** One visit of a work item to a station; `number` counts the station's agents from 1. */
export interface AgentView {
  station: string;
  number: number;
  session: string;
  state: AgentState;
  startedAt: number;
  finishedAt?: number;
  short?: string;
  /** The agent that spawned this one; absent on the work item's own agents. */
  parent?: { station: string; number: number };
  /** The task a spawned agent was given; untrusted, drawn through `cleanText`. */
  title?: string;
  /** The agent CLI of its newest run. */
  provider?: Provider;
}

export type Provider = "claude" | "codex";

/** A pull request of the work item; `spec` marks the spec PR. */
export interface PullRequestLink {
  number: number;
  title: string;
  url: string;
  merged: boolean;
  spec: boolean;
  additions?: number | null;
  deletions?: number | null;
  /** The pull request's reviewers in GitHub's order; absent when unknown. */
  reviews?: PullRequestReview[];
}

/** A task of the work item's plan; `done` once merged into the work item's branch or skipped. */
export interface SubIssueLink {
  number: number;
  title: string;
  url: string;
  done: boolean;
  /** A Jira or Linear sub-task's key (`LS-413`), shown in place of `#<number>`; absent for a GitHub sub-issue. */
  key?: string;
}

/** An external ticket a work item stands for: its tracker (`github`), its key there (`o/r#937`) and its URL, if known. */
export interface WorkItemLink {
  /** `github`, `jira` or `linear`; another tracker shows its key without a mark. */
  tracker: string;
  key: string;
  url: string | null;
}

export interface WorkItem {
  id: string;
  /** The work item's label as the list shows it before the title. */
  ref: string;
  /** The external tickets the work item stands for; empty for one started without an issue. */
  links: WorkItemLink[];
  /** The issue number; absent for a work item without an issue. */
  number?: number | undefined;
  title: string;
  repo: string;
  /** Station names in route order, from the factory definition. */
  route: string[];
  currentStation: string;
  currentTitle: string;
  /** The station whose agent opens first: the current one if it has run, else the last that ran. */
  open?: string;
  status: WorkItemStatus;
  /** When the work item entered its current station, ms since the epoch. */
  since: number;
  stations: Record<string, StationView>;
  waitingOn?: "person" | "github" | "sign_in";
  /** The MCP server a work item waiting on a sign-in waits on. */
  waitingServer?: string;
  /** What a work item held on GitHub waits for on `waitingPr`; absent when it is not held there. */
  waitingFor?: "pr_merged" | "person_approval" | "person_reply" | "pr_settled" | "github_approvals";
  waitingPr?: number;
  /** The reviewer asked its tries for a review of `waitingPr` without a verdict on the head; absent otherwise. */
  reviewerSilent?: string;
  /** The station of a spawned agent waiting for the person's reply; absent when none asks. */
  askingStation?: string;
  /** The number of the agent at `askingStation` that asks; absent when none asks. */
  askingAgent?: number;
  question?: string;
  /** The number of the work item's code pull request. */
  pr?: number;
  failReason?: string;
  /** When the failed run ended, ms since the epoch; absent unless the current station failed. */
  failedAt?: number;
  /** Every agent of every station, in start order. */
  agents: AgentView[];
  /** Code PR first, then the spec PR. */
  pullRequests: PullRequestLink[];
  subIssues: SubIssueLink[];
  /** Title of the station whose issue the work item started from; absent for a person's issue. */
  startedBy?: string;
  /** Why a held work item needs the person: a blocker closed as not planned, for example. */
  heldReason?: string;
  /** Numbers of the open issues a held work item waits for; empty or absent otherwise. */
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

/** A floor of the building: one factory of GET /api/factories. */
export interface Factory {
  key: string;
  name: string;
  letter: string;
  color: string;
  description?: string | null;
}

/** What the building draws of one floor: its stations in definition order and its work items. */
export interface Snapshot {
  stations: StationInfo[];
  workItems: WorkItem[];
}

/** What a floor's map draws: its stations in definition order, the moves between them, the end and its work items. */
export interface FloorSnapshot extends Snapshot {
  edges: StationEdge[];
  final: FinalStation;
}

/** A work item tagged with the key of the floor it belongs to, and that floor's stations when known. */
export interface FactoryWorkItem {
  factory: string;
  workItem: WorkItem;
  stations?: StationInfo[];
}

/** One stored event of an agent's thread, as lib/chat.ts's transcriptOf reads it; `at` is epoch ms. */
export interface ChatEvent {
  seq: number;
  type: string;
  payload: Record<string, unknown>;
  at: number;
}

/** A station's file as GET /api/factories/{key}/stations sends it, which the definition editor edits. */
export type StationFile = StationFileWire;

/** A factory's station files, as loaded or as a draft of them. */
export interface StationFiles {
  stations: StationFile[];
  /** In a draft, the broken station files, ones the server could not read, that the edit deletes. */
  brokenDeletes?: BrokenDelete[];
}

/** A broken station file an edit deletes, with the text it had when it was marked, so a replaced file is not deleted. */
export interface BrokenDelete {
  path: string;
  raw: string;
}
