import { useCallback } from "react";
import type { Api } from "../api";
import type { ChatEvent } from "../issueTypes";
import type { RunEntryWire, RunWire } from "../types";
import { useAnswer } from "./useAnswer";

interface ChatFeed {
  events: ChatEvent[];
  // The agent's text of the turn in progress, streamed before its stored message arrives; "" when none.
  live: string;
  // The draft each failed turn left behind, by the seq of its failed event.
  partials: Record<number, string>;
}

/** An agent's thread as polled: `loading` until the first answer, `not-found` when the server knows no such agent. */
export interface PolledChat extends ChatFeed {
  status: "loading" | "ok" | "not-found";
  /** The server could not be reached on the latest ask. */
  offline: boolean;
  /** The run's latest question has no reply yet; entries such as the ask_person tool call may follow it. */
  asked: boolean;
}

const at = (time: string | undefined) => {
  const ms = time === undefined ? NaN : Date.parse(time);
  return Number.isNaN(ms) ? 0 : ms;
};

// Each tool takes two seqs, its call and its result, so a result arriving later shifts no other event's seq.
const SEQS_PER_TOOL = 2;

/**
 * Agent `number`'s run as the stored events of the old thread, in entry order: a `run` event at its start, then one or
 * more events per entry. A seq depends only on the entries before it, so the same entries keep their seqs as the run
 * grows. A `done` entry ends the turn as `waiting`; an `issue` entry has no old counterpart and is left out.
 */
export function chatEventsOf(run: RunWire, number: number): ChatEvent[] {
  const startedAt = at(run.startedAt);
  const model = run.model === undefined ? {} : { model: run.model };
  const events: ChatEvent[] = [{ seq: 1, type: "run", payload: { number, startedAt, provider: run.provider, ...model }, at: startedAt }];
  let seq = 1;
  let last = startedAt;
  const push = (type: string, payload: Record<string, unknown>, time = 0) => {
    last = time || last;
    events.push({ seq: ++seq, type, payload, at: last });
  };
  // The ask_person call is stored after its question, so the turn ends as waiting after the tools that follow it.
  let asking = false;
  const endAsking = () => {
    if (asking) push("waiting", {});
    asking = false;
  };
  const pushEntry = (entry: RunEntryWire, index: number) => {
    const previous = run.entries[index - 1];
    if (entry.kind !== "tools") endAsking();
    switch (entry.kind) {
      case "issue":
        return;
      case "handoff":
        push("handoff", { fromStation: entry.from, at: at(entry.at), summary: entry.text, outcome: entry.outcome ?? null, earlier: entry.earlier }, at(entry.at));
        return;
      case "message":
        push("text", { markdown: entry.text });
        return;
      case "tools":
        for (const tool of entry.tools) {
          const id = `tool-${seq + 1}`;
          push("tool", { verb: tool.name, target: tool.arg, id });
          if (tool.state === "running") seq += SEQS_PER_TOOL - 1;
          else push("tool_result", { id, failed: tool.state === "failed", ...(tool.state === "unanswered" && { unanswered: true }) });
        }
        return;
      case "report":
        push("tool", { verb: "Report", target: entry.text });
        return;
      case "question":
        push("text", { markdown: entry.text }, at(entry.at));
        asking = true;
        return;
      case "reply":
        push("user", { text: entry.text }, at(entry.at));
        return;
      case "done":
        // A run's finish summary often repeats its last message; that one is shown once.
        if (entry.text !== "" && !(previous?.kind === "message" && previous.text === entry.text)) push("text", { markdown: entry.text }, at(entry.at));
        push("waiting", {}, at(entry.at));
        return;
      case "failed":
        push("failed", { reason: entry.text }, at(entry.at));
        return;
      case "event":
        push("event", { kind: entry.event, ...(entry.pr !== undefined && { pr: entry.pr }), ...(entry.station !== undefined && { station: entry.station }), ...(entry.unreported === true && { unreported: true }) }, at(entry.at));
        return;
      case "subissue":
        push("subissue", { number: entry.number, state: entry.action, title: entry.title, ...(entry.key !== undefined && { key: entry.key }) }, at(entry.at));
        return;
      case "comment":
        push("tool", { verb: `Commented on PR #${entry.pr}`, target: "" }, at(entry.at));
        push("text", { markdown: entry.text }, at(entry.at));
        return;
    }
  };
  run.entries.forEach(pushEntry);
  endAsking();
  return events;
}

const NO_PARTIALS: Record<number, string> = {};

// Asks GET /api/work-items/{id}/agents/{station}/{number} every POLL_INTERVAL_MS; the last answer stays while offline.
export function useChatEvents(api: Api, workItem: string, station: string, agent: number): PolledChat {
  const { answer, offline } = useAnswer(
    useCallback(() => api.getAgent(workItem, station, agent), [api, workItem, station, agent]),
    { poll: true },
  );
  if (answer === undefined) return { status: "loading", offline, asked: false, events: [], live: "", partials: NO_PARTIALS };
  if (answer.kind === "not-found") return { status: "not-found", offline, asked: false, events: [], live: "", partials: NO_PARTIALS };
  return { status: "ok", offline, asked: askedOf(answer.run), events: chatEventsOf(answer.run, agent), live: "", partials: NO_PARTIALS };
}

/** The run's latest question has had no reply yet. */
export function askedOf(run: RunWire): boolean {
  return run.entries.findLast((entry) => entry.kind === "question" || entry.kind === "reply")?.kind === "question";
}

export type SendResult = { ok: true } | { ok: false; message: string };

/** Replies to agent `number` at `station` of the work item; resolves to why it was not sent when it was not. */
export async function sendReply(api: Api, workItem: string, station: string, number: number, text: string): Promise<SendResult> {
  const result = await api.replyToAgent(workItem, station, number, text).catch(() => ({ kind: "error" }) as const);
  switch (result.kind) {
    case "ok":
      return { ok: true };
    case "not-waiting":
      return { ok: false, message: "Not sent: the agent is not waiting for a reply." };
    case "offline":
      return { ok: false, message: "Not sent: the server could not be reached. Try again." };
    case "error":
      return { ok: false, message: "Not sent: the server could not take the reply. Try again." };
  }
}
