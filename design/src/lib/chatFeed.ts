import { useEffect, useState } from "react";
import type { ChatEvent } from "../types";
import type { StreamFactory, StreamLike } from "./feed";

const SESSION_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
const EVENT_TYPES = ["text", "tool", "tool_result", "user", "waiting", "ended", "failed", "run", "event", "subissue", "queued", "delivered", "handoff"];
// A stored event of these types supersedes the draft text the agent was streaming.
const ENDS_LIVE = new Set(["text", "tool", "waiting", "ended", "failed", "run"]);
const CLOSED = 2;
const RETRY_MS = 3000;
// A runaway turn must not grow the draft without bound; the stored text replaces it anyway.
const MAX_LIVE = 200_000;

export function isSessionId(value: string | undefined): value is string {
  return value !== undefined && SESSION_ID.test(value);
}

function parseEvent(data: string | undefined): ChatEvent | null {
  try {
    const value = JSON.parse(data ?? "null") as Partial<ChatEvent> | null;
    if (!value || typeof value.seq !== "number" || typeof value.type !== "string" || typeof value.payload !== "object" || value.payload === null) return null;
    return { seq: value.seq, type: value.type, payload: value.payload as Record<string, unknown>, at: typeof value.at === "number" ? value.at : 0 };
  } catch {
    return null;
  }
}

function parseDelta(data: string | undefined): string {
  try {
    const value = JSON.parse(data ?? "null") as { text?: unknown } | null;
    return typeof value?.text === "string" ? value.text : "";
  } catch {
    return "";
  }
}

export interface ChatFeed {
  events: ChatEvent[];
  // The agent's text of the turn in progress, streamed before its stored message arrives; "" when none.
  live: string;
  // The draft each failed turn left behind, by the seq of its failed event.
  partials: Record<number, string>;
}

/** The thread of agent `agent` at the station, or of the station's newest agent when `agent` is absent. */
export function threadPath(workItem: string, station: string, agent?: number): string {
  const base = `/api/work-items/${encodeURIComponent(workItem)}/agents/${encodeURIComponent(station)}`;
  return agent === undefined ? base : `${base}/${agent}`;
}

// Follows <thread>/stream, which replays every stored event by seq and then sends live ones.
// The browser reconnects by itself with Last-Event-ID; a stream it gave up on is reopened from the last seq seen.
// "delta" events are not stored and have no seq: they only extend `live`; a stream joining mid-turn misses earlier ones.
export function useChatEvents(thread: string | undefined, open: StreamFactory): ChatFeed {
  // One state so a stored event and the clearing of its draft always land in the same render.
  const [feed, setFeed] = useState<ChatFeed>({ events: [], live: "", partials: {} });

  useEffect(() => {
    setFeed({ events: [], live: "", partials: {} });
    if (thread === undefined) return;
    const setLive = (next: (live: string) => string) => setFeed((all) => ({ ...all, live: next(all.live) }));
    let stream: StreamLike | null = null;
    let retry: ReturnType<typeof setTimeout> | undefined;
    let stopped = false;
    let lastSeq = 0;

    const connect = () => {
      if (stopped) return;
      const current = open(`${thread}/stream?after=${lastSeq}`);
      stream = current;
      setLive(() => "");
      const onEvent = (message: { data?: string }) => {
        const event = parseEvent(message.data);
        if (!event || event.seq <= lastSeq) return;
        lastSeq = event.seq;
        const ends = ENDS_LIVE.has(event.type);
        setFeed((all) => ({
          events: [...all.events, event],
          live: ends ? "" : all.live,
          partials: event.type === "failed" && all.live !== "" ? { ...all.partials, [event.seq]: all.live } : all.partials,
        }));
      };
      EVENT_TYPES.forEach((type) => current.addEventListener(type, onEvent));
      current.addEventListener("delta", (message: { data?: string }) => {
        const text = parseDelta(message.data);
        if (text) setLive((all) => (all.length >= MAX_LIVE ? all : all + text));
      });
      // The browser's own reconnect fires "open" again; deltas sent while it was down are lost, so drop the draft.
      current.addEventListener("open", () => setLive(() => ""));
      current.addEventListener("error", () => {
        if (current.readyState === CLOSED) {
          current.close();
          retry = setTimeout(connect, RETRY_MS);
        }
      });
    };

    connect();
    return () => {
      stopped = true;
      clearTimeout(retry);
      stream?.close();
    };
  }, [thread, open]);

  return feed;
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
