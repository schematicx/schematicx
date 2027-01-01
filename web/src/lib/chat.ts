import type { ChatEvent, Provider } from "../issueTypes";
import { branchUpdatedText, cleanText, clockTime, NO_ANSWER_TEXT, safePullUrl, skippedText, unreportedText } from "./text";

export interface ToolStep {
  id?: string;
  verb: string;
  target: string;
  /** What the tool returned, short; absent until it has returned. */
  result?: string;
  failed?: boolean;
}

/** A button under an agent message that opens a page in a new tab. */
export interface Action {
  label: string;
  url: string;
}

// `seq` is the first stored event the entry was made from.
export type Entry =
  | { kind: "run"; key: string; seq: number; number: number; at: number; provider?: Provider; model?: string }
  | { kind: "handoff"; key: string; seq: number; from: string; at: number; summary: string; outcome?: string; earlier: string[] }
  | { kind: "agent"; key: string; seq: number; markdown: string; actions: Action[]; partial?: boolean }
  | { kind: "mine"; key: string; seq: number; text: string; from?: "service" }
  | { kind: "event"; key: string; seq: number; text: string }
  | { kind: "tools"; key: string; seq: number; steps: ToolStep[]; state: "running" | "done" | "stopped"; startedAt: number; endedAt: number; reason?: string };

// working: a turn is open. waiting: the last turn ended. failed: the last turn broke.
type Phase = "working" | "waiting" | "failed";

export interface Transcript {
  entries: Entry[];
  phase: Phase;
  lastSeq: number;
  /** When the open turn began (server time), 0 if unknown. */
  turnStartedAt: number;
  /** Why the last turn failed, "" when it did not. */
  failure: string;
}

const str = (value: unknown): string | null => (typeof value === "string" ? value : null);
const pull = (value: unknown): number | undefined => (typeof value === "number" && Number.isInteger(value) && value > 0 ? value : undefined);

// The result a step shows, from the stream parser's summary of what the tool returned.
function resultOf(payload: Record<string, unknown>): { result: string; failed: boolean } {
  if (payload['unanswered'] === true) return { result: NO_ANSWER_TEXT, failed: false };
  if (payload['failed'] === true) return { result: "failed", failed: true };
  const lines = typeof payload['lines'] === "number" ? payload['lines'] : 0;
  return { result: lines === 0 ? "ok" : lines === 1 ? "1 line" : `${lines} lines`, failed: false };
}

function subissueLine(payload: Record<string, unknown>): string | null {
  const number = pull(payload['number']);
  const state = str(payload['state']);
  if (number === undefined || state === null) return null;
  const title = cleanText(str(payload['title']) ?? "");
  const reason = cleanText(str(payload['reason']) ?? "");
  const name = cleanText(str(payload['key']) ?? "") || `#${number}`;
  const named = title ? `${name} · ${title}` : name;
  switch (state) {
    case "planned":
      return `Planned ${named}`;
    case "started":
      return `Started ${named}`;
    case "merged":
      return `Merged ${named}`;
    case "failed":
      return reason ? `${name} failed: ${reason}` : `${name} failed`;
    case "skipped":
      return reason ? `Skipped ${name}: ${reason}` : `Skipped ${name}`;
    case "unlinked":
      return `Created ${named} without a parent link`;
    default:
      return null;
  }
}

function eventLine(payload: Record<string, unknown>, stationTitle: (name: string) => string): string | null {
  const pr = pull(payload['pr']);
  switch (str(payload['kind'])) {
    case "retried":
      return `${payload['by'] === "service" ? "Agent" : "You"} retried ${cleanText(stationTitle(str(payload['station']) ?? ""))}`;
    case "merged":
      return pr === undefined ? "You merged the PR" : `You merged PR #${pr}`;
    case "approved":
      return pr === undefined ? "You approved the PR" : `You approved PR #${pr}`;
    case "replied":
      return pr === undefined ? "You replied on the PR" : `You replied on PR #${pr}`;
    case "changes_requested":
      return pr === undefined ? "Changes requested on the PR" : `Changes requested on PR #${pr}`;
    case "threads_open":
      return pr === undefined ? "Review threads to answer on the PR" : `Review threads to answer on PR #${pr}`;
    case "conflict":
      return pr === undefined ? "The PR has conflicts with its base" : `PR #${pr} has conflicts with its base`;
    case "settled":
      if (payload['unreported'] === true) return unreportedText(pr);
      return pr === undefined ? "GitHub finished the checks on the PR" : `GitHub finished the checks on PR #${pr}`;
    case "branch_updated":
      return branchUpdatedText(pr);
    case "closed":
      return pr === undefined ? "The PR was closed" : `PR #${pr} was closed`;
    case "issue_updated":
      return "Issue text updated from GitHub";
    case "session_not_resumed":
      return "Could not resume the last session; attempting a fresh start";
    case "no_sub_tasks":
      return "The tracker cannot create sub-tasks";
    case "skipped":
      return skippedText(cleanText(stationTitle(str(payload['station']) ?? "")));
    case null:
    default:
      return null;
  }
}

interface Handoff {
  from: string;
  at: number | undefined;
  summary: string;
  outcome?: string;
  earlier: string[];
}

// What the agent before handed this one: the station it came from, its summary and outcome, and one line per earlier agent.
function handoffOf(payload: Record<string, unknown>, stationTitle: (name: string) => string): Handoff | null {
  const from = str(payload['fromStation']);
  if (from === null) return null;
  const outcome = cleanText(str(payload['outcome']) ?? "");
  const earlier = Array.isArray(payload['earlier']) ? payload['earlier'].filter((line): line is string => typeof line === "string").map(cleanText) : [];
  return {
    from: cleanText(stationTitle(from)),
    at: typeof payload['at'] === "number" && payload['at'] > 0 ? payload['at'] : undefined,
    summary: str(payload['summary']) ?? "",
    ...(outcome === "" ? {} : { outcome }),
    earlier: earlier.filter((line) => line !== ""),
  };
}

// The events come from the server in order; the agent's words and the reasons are untrusted, so only strings are taken from them.
// `partials` maps the seq of a failed event to the reply that was streaming when the turn failed; it stays before that failure.
export function transcriptOf(events: ChatEvent[], partials: Record<number, string> = {}, stationTitle: (name: string) => string = (name) => name): Transcript {
  const entries: Entry[] = [];
  const steps = new Map<string, ToolStep>();
  let pending: Action[] = [];
  let phase = "waiting" as Phase;
  let lastSeq = 0;
  let turnStartedAt = 0;
  let failure = "";

  const work = (at: number) => {
    if (phase !== "working") turnStartedAt = at;
    phase = "working";
    failure = "";
  };

  for (const event of events) {
    if (event.seq <= lastSeq) continue;
    const key = String(event.seq);
    const { payload } = event;
    switch (event.type) {
      case "run": {
        const number = pull(payload['number']);
        if (number === undefined) continue;
        const at = typeof payload['startedAt'] === "number" ? payload['startedAt'] : event.at;
        const provider = payload['provider'] === "codex" || payload['provider'] === "claude" ? payload['provider'] : undefined;
        const model = typeof payload['model'] === "string" ? payload['model'] : undefined;
        entries.push({ kind: "run", key, seq: event.seq, number, at, ...(provider && { provider }), ...(model !== undefined && { model }) });
        work(event.at);
        break;
      }
      case "handoff": {
        const entry = handoffOf(payload, stationTitle);
        if (entry === null) continue;
        entries.push({ kind: "handoff", key, seq: event.seq, ...entry, at: entry.at ?? event.at });
        break;
      }
      case "text": {
        const markdown = str(payload['markdown']);
        if (markdown === null) continue;
        entries.push({ kind: "agent", key, seq: event.seq, markdown, actions: pending });
        pending = [];
        work(event.at);
        break;
      }
      case "tool": {
        const verb = str(payload['verb']);
        const target = str(payload['target']);
        if (verb === null || target === null) continue;
        const id = str(payload['id']) ?? undefined;
        const step: ToolStep = { verb: cleanText(verb), target: cleanText(target), ...(id === undefined ? {} : { id }) };
        if (id !== undefined) steps.set(id, step);
        const last = entries[entries.length - 1];
        if (last?.kind === "tools") {
          last.steps.push(step);
          last.endedAt = event.at;
        } else entries.push({ kind: "tools", key, seq: event.seq, steps: [step], state: "done", startedAt: event.at, endedAt: event.at });
        work(event.at);
        break;
      }
      case "tool_result": {
        const step = steps.get(str(payload['id']) ?? "");
        if (step) {
          const { result, failed } = resultOf(payload);
          step.result = result;
          if (failed) step.failed = true;
          for (let i = entries.length - 1; i >= 0; i--) {
            const entry = entries[i];
            if (entry?.kind === "tools" && entry.steps.includes(step)) {
              entry.endedAt = Math.max(entry.endedAt, event.at);
              break;
            }
          }
        }
        break;
      }
      case "user": {
        const text = str(payload['text']);
        if (text === null) continue;
        entries.push({ kind: "mine", key, seq: event.seq, text, ...(payload['from'] === "service" ? { from: "service" as const } : {}) });
        work(event.at);
        break;
      }
      case "event": {
        if (str(payload['kind']) === "pr_opened") {
          const pr = pull(payload['pr']);
          const url = safePullUrl(payload['url']);
          if (pr !== undefined && url !== null) pending.push({ label: `Open PR #${pr}`, url });
          break;
        }
        const text = eventLine(payload, stationTitle);
        if (text === null) continue;
        const time = clockTime(event.at);
        entries.push({ kind: "event", key, seq: event.seq, text: time ? `${text} · ${time}` : text });
        break;
      }
      case "subissue": {
        const text = subissueLine(payload);
        if (text === null) continue;
        entries.push({ kind: "event", key, seq: event.seq, text });
        break;
      }
      case "waiting":
        phase = "waiting";
        break;
      case "failed": {
        const reason = cleanText(str(payload['reason']) ?? "") || "the run failed";
        const partial = partials[event.seq] ?? "";
        if (partial !== "") entries.push({ kind: "agent", key: `${key}p`, seq: event.seq, markdown: partial, actions: [], partial: true });
        stopLastGroup(entries, reason);
        failure = reason;
        phase = "failed";
        break;
      }
      default:
        continue;
    }
    lastSeq = event.seq;
  }

  const last = entries[entries.length - 1];
  if (last?.kind === "tools" && phase === "working") last.state = "running";
  return { entries, phase, lastSeq, turnStartedAt, failure };
}

// The tool group of the run that just failed is the one that stopped; a step still waiting for its result is the one that broke.
function stopLastGroup(entries: Entry[], reason: string) {
  for (let i = entries.length - 1; i >= 0; i--) {
    const entry = entries[i];
    if (entry?.kind === "run") return;
    if (entry?.kind !== "tools") continue;
    entry.state = "stopped";
    entry.reason = reason;
    const open = [...entry.steps].reverse().find((step) => step.id !== undefined && step.result === undefined);
    if (open) {
      open.failed = true;
      open.result = "failed";
    }
    return;
  }
}

const VERBING: Record<string, string> = { Read: "Reading", Search: "Searching", Edit: "Editing", Create: "Creating", Run: "Running", Ran: "Running", Write: "Writing" };

// The step as the presence label says it: "Reading src/a.ts".
export function doingLabel(step: ToolStep): string {
  return `${VERBING[step.verb] ?? step.verb} ${step.target}`.trim();
}

export function formatDuration(ms: number): string {
  const seconds = Math.max(0, Math.round(ms / 1000));
  return seconds < 60 ? `${seconds}s` : `${Math.floor(seconds / 60)}m ${String(seconds % 60).padStart(2, "0")}s`;
}

const count = (steps: ToolStep[], ...verbs: string[]) => steps.filter((step) => verbs.includes(step.verb)).length;
const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

// "Read 2 files, searched the code, changed 1 file, ran 2 commands" for a finished group.
export function toolSummary(steps: ToolStep[]): string {
  const read = count(steps, "Read");
  const searched = count(steps, "Search");
  const changed = count(steps, "Edit", "Create", "Write");
  const ran = count(steps, "Run", "Ran");
  const updates = count(steps, "Report");
  const other = steps.length - read - searched - changed - ran - updates;
  const parts = [
    read && `read ${plural(read, "file", "files")}`,
    searched && "searched the code",
    changed && `changed ${plural(changed, "file", "files")}`,
    ran && `ran ${plural(ran, "command", "commands")}`,
    updates && `posted ${plural(updates, "update", "updates")}`,
    other && `used ${plural(other, "other tool", "other tools")}`,
  ].filter(Boolean);
  const text = parts.join(", ");
  return text.charAt(0).toUpperCase() + text.slice(1);
}
