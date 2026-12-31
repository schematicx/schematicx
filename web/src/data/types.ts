import type { Provider } from '../types';

/** "waiting" while the current agent waits for the person's reply. */
export type WorkItemStatus = 'running' | 'waiting' | 'done' | 'failed';

/** One row of the Work items list. */
/** What a work item held on GitHub waits for: its station's `waits_for` value. */
export type GithubWait = "pr_merged" | "person_approval" | "person_reply" | "pr_settled" | "github_approvals";

export interface WorkItemSummary {
  id: string;
  /** 0 for a scheduled work item. */
  issue: number;
  /** The station whose schedule made the work item, which then has no issue. */
  scheduledBy?: string;
  /** The key of the factory the work item belongs to. */
  factory: string;
  title: string;
  repo: string;
  station: string;
  status: WorkItemStatus;
  /** Fixed string, e.g. "4m 12s"; only for running items. */
  elapsed?: string;
  /** Fixed string, e.g. "3 Dec 14:20". */
  started: string;
  /** When the work item started, as the wire's UTC RFC 3339 text; what the Issues page sorts by. */
  startedAt: string;
  /** What a work item held on GitHub waits for; absent when it waits for a reply in its chat. */
  waitingFor?: GithubWait;
  /** The number of the PR a work item held on GitHub waits on. */
  waitingPr?: number;
}

export interface ToolCall {
  name: string;
  arg: string;
  detail: string;
  state: 'ok' | 'running' | 'failed' | 'unanswered';
}

export type ChatEntry =
  | { kind: 'issue'; label: string; title: string; body: string }
  /** `label` is "Handoff from Review · 14:30"; `earlier` holds one line per earlier agent, oldest first. */
  | { kind: 'handoff'; label: string; from: string; text: string; outcome?: string; earlier: string[] }
  /** What the agent said, or asked the person. */
  | { kind: 'message'; text: string }
  /** What the person replied to the agent. */
  | { kind: 'reply'; text: string }
  /** `seq` names the run's entry, which comes again with the same seq once one of its calls is answered. */
  | { kind: 'tools'; tools: ToolCall[]; seq?: number }
  /** A codex agent's progress sentence from its report call. */
  | { kind: 'report'; text: string }
  | { kind: 'thinking' }
  /** The run's provider and model, "Codex · gpt-5"; only a codex run's chat opens with one. */
  | { kind: 'provider'; text: string }
  /** `outcome` only at a station with more than one exit; `next` is the station it leads to, or "end". */
  | { kind: 'done'; label: string; text: string; outcome?: string; next?: string }
  | { kind: 'failed'; label: string; text: string }
  /**
   * What a held work item waited for happened, `text` "Merged PR #12", or a retried run's issue text changed on GitHub;
   * `label` is the clock time it was seen.
   */
  | { kind: 'event'; event: 'merged' | 'approved' | 'replied' | 'changes_requested' | 'threads_open' | 'conflict' | 'settled' | 'closed' | 'issue_updated' | 'session_not_resumed' | 'no_sub_tasks' | 'skipped' | 'branch_updated' | 'sign_in_needed' | 'signed_in'; pr?: number; station?: string; head?: string; server?: string; unreported?: boolean; text: string; label: string }
  /** What happened to a sub-issue: `text` is "Planned #12 Add the label", `label` the clock time it happened. */
  | {
      kind: 'subissue';
      action: 'planned' | 'started' | 'merged' | 'failed' | 'skipped' | 'unlinked';
      number: number;
      title: string;
      text: string;
      label: string;
    };

/** One agent of a work item, one per visit to a station, at the state of its latest run. */
/** "queued" for a spawned agent that has not started yet, and for a run held for a sign-in. */
export type AgentStatus = WorkItemStatus | 'queued';

export interface AgentSummary {
  station: string;
  number: number;
  status: AgentStatus;
  /** Clock time the agent started, e.g. "14:20". */
  startTime: string;
  /** Clock time the agent ended, e.g. "14:24"; only for done and failed agents. */
  endTime?: string;
  /** Timeline duration text, e.g. "4m 12s", or "4m 12s · now" while running. */
  duration: string;
  /** Only for a done agent at a station with more than one exit. */
  outcome?: string;
  /** Only for a done agent. */
  short?: string;
  /** Only for a spawned agent: the agent that spawned it. */
  parent?: { station: string; number: number };
  /** Only for a spawned agent: the part of the work it was given. */
  title?: string;
  /** The agent CLI it runs on; claude when absent. */
  provider?: Provider;
}

/** A work item with what its page and its agent's chat page show. */
export interface WorkItemDetail extends Omit<WorkItemSummary, "status"> {
  status: AgentStatus;
  /** Clock time the agent started, e.g. "14:20". */
  startTime: string;
  /** `link` is where the person acts, such as the PR a GitHub wait is for. */
  banner: { title: string; body: string; link?: { text: string; url: string } };
  /** The label that started the work, e.g. "ready". */
  issueLabel: string;
  /** Timeline duration text, e.g. "4m 12s · now". */
  duration: string;
  chat: ChatEntry[];
  /** Oldest first. */
  agents: AgentSummary[];
  /** The work item's pull request, absent until one is opened. */
  pr?: { number: number; url: string };
  /** Hides the reply box: true in a hold on GitHub; a live chat sets it at any wait whose last entry is no `message`. */
  waitingOnGitHub?: boolean;
}
