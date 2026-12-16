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
export interface WorkItemWire {
  id: string;
  issue: number;
  title: string;
  repo: string;
  station: string;
  status: "running" | "done" | "failed";
  /** When the current station started, UTC RFC 3339. */
  startedAt: string;
  /** Seconds the current station has run; only for running items. */
  elapsedSeconds?: number;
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
}

/** One tool call in a run's entries. */
export interface ToolCallWire {
  name: string;
  arg: string;
  detail: string;
  state: "ok" | "running" | "failed";
}

/** One entry of a run, oldest first: the issue it started from, the agent's messages and tool calls, the outcome. */
export type RunEntryWire =
  | { kind: "issue"; title: string; body: string; label: string; at: string }
  | { kind: "message"; text: string }
  | { kind: "tools"; tools: ToolCallWire[] }
  /** `outcome` is the one the agent chose, absent at a station with one exit; `next` is the station it leads to, or "end". */
  | { kind: "done"; at: string; text: string; outcome?: string; next: string }
  | { kind: "failed"; at: string; text: string };

/** The run of a work item's current station; times are UTC RFC 3339. */
export interface RunWire {
  startedAt: string;
  /** Only for finished and failed runs. */
  endedAt?: string;
  elapsedSeconds: number;
  /** Why a failed run stopped, one sentence. */
  failureReason?: string;
  entries: RunEntryWire[];
}

/** GET /api/work-items/{id}'s body with status 200. */
export interface WorkItemDetailResponse extends WorkItemWire {
  /** The work item's change count: it grows by one with each new entry or status change and never goes back. */
  seq: number;
  run: RunWire;
}

/**
 * The JSON `data` of one unnamed event on GET /api/work-items/{id}/events. `seq` is the work item's change count after
 * the event, so the client can tell which events a GET's answer already holds.
 */
export type WorkItemEventWire =
  | { type: "entry"; seq: number; entry: RunEntryWire }
  | { type: "status"; seq: number; status: WorkItemWire["status"] }
  /** The work item moved on to `station`, where its agent `number` is queued; the stream goes on with that run. */
  | { type: "moved"; seq: number; station: string; number: number };
