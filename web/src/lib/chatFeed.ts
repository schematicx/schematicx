import { useCallback } from "react";
import type { Api } from "../api";
import type { ChatEvent } from "../issueTypes";
import type { RunEntryWire, RunWire } from "../types";
import { useAnswer } from "./useAnswer";

const SESSION_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

export function isSessionId(value: string | undefined): value is string {
  return value !== undefined && SESSION_ID.test(value);
}

export interface ChatFeed {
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
  const pushEntry = (entry: RunEntryWire) => {
    switch (entry.kind) {
      case "issue":
        return;
      case "handoff":
        return push("handoff", { fromStation: entry.from, at: at(entry.at), summary: entry.text, outcome: entry.outcome ?? null, earlier: entry.earlier }, at(entry.at));
      case "message":
        return push("text", { markdown: entry.text });
      case "tools":
        for (const tool of entry.tools) {
          const id = `tool-${seq + 1}`;
          push("tool", { verb: tool.name, target: tool.arg, id });
          if (tool.state === "running") seq += SEQS_PER_TOOL - 1;
          else push("tool_result", { id, failed: tool.state === "failed" });
        }
        return;
      case "report":
        return push("tool", { verb: "Report", target: entry.text });
      case "question":
        push("text", { markdown: entry.text }, at(entry.at));
        return push("waiting", {});
      case "reply":
        return push("user", { text: entry.text }, at(entry.at));
      case "done":
        return push("waiting", {}, at(entry.at));
      case "failed":
        return push("failed", { reason: entry.text }, at(entry.at));
      case "event":
        return push("event", { kind: entry.event, ...(entry.pr !== undefined && { pr: entry.pr }) }, at(entry.at));
      case "subissue":
        return push("subissue", { number: entry.number, state: entry.action, title: entry.title }, at(entry.at));
    }
  };
  run.entries.forEach(pushEntry);
  return events;
}

const NO_PARTIALS: Record<number, string> = {};

// Asks GET /api/work-items/{id}/agents/{station}/{number} every POLL_INTERVAL_MS; the last answer stays while offline.
export function useChatEvents(api: Api, workItem: string, station: string, agent: number): PolledChat {
  const { answer, offline } = useAnswer(
    useCallback(() => api.getAgent(workItem, station, agent), [api, workItem, station, agent]),
    { poll: true },
  );
  if (answer === undefined) return { status: "loading", offline, events: [], live: "", partials: NO_PARTIALS };
  if (answer.kind === "not-found") return { status: "not-found", offline, events: [], live: "", partials: NO_PARTIALS };
  return { status: "ok", offline, events: chatEventsOf(answer.run, agent), live: "", partials: NO_PARTIALS };
}

export type SendResult = { ok: true } | { ok: false; message: string };

const REFUSALS: Record<number, string> = {
  409: "The agent is busy or the session has ended.",
  429: "Too many sessions are running at once. Try again in a moment.",
};

export async function sendReply(session: string, text: string, fetcher: typeof fetch = fetch): Promise<SendResult> {
  if (!isSessionId(session)) return { ok: false, message: "This item has no session to reply to." };
  try {
    const response = await fetcher(`/api/chat/${session}/reply`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ text }),
    });
    return response.ok ? { ok: true } : { ok: false, message: REFUSALS[response.status] ?? "Couldn't send. Try again." };
  } catch {
    return { ok: false, message: "Couldn't send. Try again." };
  }
}
