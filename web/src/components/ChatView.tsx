import { Fragment, useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import type { AgentState, ChatEvent, StationInfo, StationView, WorkItem } from "../issueTypes";
import { transcriptOf, type Action, type Entry } from "../lib/chat";
import type { Api } from "../api";
import { sendReply, useChatEvents } from "../lib/chatFeed";
import { ReplyBlocks, WHOLE } from "../lib/markdown";
import { parseReply } from "../lib/replyTokens";
import { clockTime, cleanText, elapsed, pullUrl } from "../lib/text";
import { useChatScroll } from "../lib/useChatScroll";
import { AgentMessage } from "./AgentMessage";
import { Presence } from "./Presence";
import { ToolGroup } from "./ToolGroup";
import { WorkItemNotFound } from "./WorkItemNotFound";

const MAX_ROWS = 8;
// The longest later events wait for a reply to finish fading in, whatever else happens.
const MAX_HOLD_MS = 6000;
const BUSY_PLACEHOLDER = "Write anytime · the agent reads it after this reply";

type Turn = "thinking" | "working" | "replying";

interface Props {
  workItem: WorkItem;
  station: StationInfo;
  /** The agent's number at the station; its thread is the one shown. */
  agent: number;
  view: (Omit<StationView, "state"> & { state: AgentState }) | undefined;
  stationTitle: (name: string) => string;
  draft: string;
  onDraft: (text: string) => void;
  /** Asked for the agent's run every POLL_INTERVAL_MS, and to retry the work item. */
  api: Api;
  /** Escape was pressed while the draft is empty. */
  onEscape?: () => void;
  /** The reply box takes focus when the chat opens, wherever focus was. */
  focusReply?: boolean;
}

interface Status {
  /** The state in words, for screen readers; the page draws none. */
  label: string;
  meta: string;
  failed: boolean;
}

function UserBubble({ text, enter }: { text: string; enter: boolean }) {
  const [entering] = useState(enter);
  return (
    <div className={`chat-user${entering ? " enter" : ""}`}>
      <div className="chat-user-text">{text}</div>
    </div>
  );
}

function HandoffBox({ entry }: { entry: Extract<Entry, { kind: "handoff" }> }) {
  const time = clockTime(entry.at);
  return (
    <div className="handoff-box" data-testid="handoff-box">
      <div className="handoff-label">{`Handoff from ${entry.from}${time ? ` · ${time}` : ""}`}</div>
      {entry.summary !== "" && (
        <div className="handoff-text md">
          <ReplyBlocks parsed={parseReply(entry.summary, true)} view={WHOLE} />
        </div>
      )}
      {entry.outcome !== undefined && <div className="handoff-outcome">{`Outcome: ${entry.outcome}`}</div>}
      {entry.earlier.length > 0 && (
        <ul className="handoff-earlier">
          {entry.earlier.map((line) => (
            <li key={line}>{line}</li>
          ))}
        </ul>
      )}
    </div>
  );
}

function ActionButtons({ actions }: { actions: Action[] }) {
  if (actions.length === 0) return null;
  return (
    <div className="msg-actions">
      {actions.map((action) => (
        <a key={action.url} className="msg-action need" href={action.url} target="_blank" rel="noopener noreferrer">
          {action.label}
        </a>
      ))}
    </div>
  );
}

// The button for the pull request the work item waits on, under the agent's last message, unless that message has it already.
function withWaitingPr(entries: Entry[], label: string, url: string | null): Entry[] {
  if (url === null) return entries;
  const index = entries.findLastIndex((entry) => entry.kind === "agent" && entry.partial !== true);
  const last = entries[index];
  if (last?.kind !== "agent" || last.actions.some((action) => action.label === label)) return entries;
  return entries.map((entry, i) => (i === index ? { ...last, actions: [...last.actions, { label, url }] } : entry));
}

interface Queued {
  id: number;
  text: string;
}

// Messages stored as queued that no delivered event has taken yet, in send order.
function queuedOf(events: ChatEvent[]): Queued[] {
  const delivered = new Set<number>();
  for (const event of events) {
    if (event.type !== "delivered" || !Array.isArray(event.payload.ids)) continue;
    for (const id of event.payload.ids) if (typeof id === "number") delivered.add(id);
  }
  const waiting: Queued[] = [];
  for (const event of events) {
    const { id, text } = event.payload;
    if (event.type === "queued" && typeof id === "number" && typeof text === "string" && !delivered.has(id)) waiting.push({ id, text });
  }
  return waiting;
}

function maxQueuedId(events: ChatEvent[]): number {
  let newest = 0;
  for (const event of events) if (event.type === "queued" && typeof event.payload.id === "number") newest = Math.max(newest, event.payload.id);
  return newest;
}

// The delivered event stands before the user events it releases: the last of each batch, by entry seq, gets the delivery time.
function readTimes(events: ChatEvent[], entries: Entry[]): Map<number, number> {
  const times = new Map<number, number>();
  for (const event of events) {
    if (event.type !== "delivered" || !Array.isArray(event.payload.ids)) continue;
    const size = event.payload.ids.filter((id) => typeof id === "number").length;
    const batch = entries.filter((entry) => entry.kind === "mine" && entry.seq > event.seq).slice(0, size);
    const closing = batch[size - 1];
    if (size > 0 && closing !== undefined) times.set(closing.seq, typeof event.payload.deliveredAt === "number" ? event.payload.deliveredAt : event.at);
  }
  return times;
}

export function ChatView({ workItem, station, agent, view, stationTitle, draft, onDraft, api, onEscape, focusReply = false }: Props) {
  const feed = useChatEvents(api, workItem.id, station.name, agent);

  // The stored message ends the draft but its last words may still be fading in: later events wait until it has settled.
  const [seen, setSeen] = useState({ live: "", events: 0 });
  const [holdSeq, setHoldSeq] = useState<number | null>(null);
  if (seen.live !== feed.live || seen.events !== feed.events.length) {
    setSeen({ live: feed.live, events: feed.events.length });
    const arrived = feed.events[seen.events];
    if (seen.live !== "" && feed.live === "" && arrived?.type === "text" && typeof arrived.payload.markdown === "string") setHoldSeq(arrived.seq);
  }
  const events = holdSeq === null ? feed.events : feed.events.filter((event) => event.seq <= holdSeq);
  const holding = holdSeq !== null;
  const release = useCallback(() => setHoldSeq(null), []);
  useEffect(() => {
    if (holdSeq === null) return;
    const timer = setTimeout(release, MAX_HOLD_MS);
    return () => clearTimeout(timer);
  }, [holdSeq, release]);

  const stored = queuedOf(events);
  const transcript = transcriptOf(events, feed.partials, stationTitle);
  const { phase } = transcript;
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const [error, setError] = useState("");
  const [pending, setPending] = useState<{ text: string; after: number; at: number } | null>(null);
  const [unconfirmed, setUnconfirmed] = useState<{ text: string; afterId: number } | null>(null);
  const section = useRef<HTMLElement>(null);
  const hintId = useId();
  const newestQueuedId = maxQueuedId(events);
  const showUnconfirmed = unconfirmed !== null && !events.some((e) => e.type === "queued" && e.payload.text === unconfirmed.text && typeof e.payload.id === "number" && e.payload.id > unconfirmed.afterId);
  const queued: Queued[] = showUnconfirmed ? [...stored, { id: -1, text: unconfirmed.text }] : stored;
  const scroll = useChatScroll();

  const waitingPr = workItem.waitingOn === "github" && view?.state === "waiting" ? workItem.waitingPr : undefined;
  const entries = waitingPr === undefined ? transcript.entries : withWaitingPr(transcript.entries, `Open PR #${waitingPr}`, pullUrl(workItem.repo, waitingPr));
  const last = entries[entries.length - 1];
  const hasLive = feed.live !== "";
  const liveGroup = last?.kind === "tools" && last.state === "running";
  const title = station.title;

  const sent = pending !== null && transcript.lastSeq <= pending.after;
  const turnOpen = phase === "working";
  const stationState = view?.state;
  const failedNow = !turnOpen && !sent && (stationState === "failed" || (phase === "failed" && stationState !== "done"));
  const waitingNow = !turnOpen && !sent && !failedNow && stationState === "waiting";
  const runningNow = !turnOpen && !sent && !failedNow && stationState === "running";
  const active = turnOpen || sent || runningNow;

  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [active]);

  const turn: Turn = hasLive || holding ? "replying" : liveGroup ? "working" : "thinking";
  const began = sent ? pending.at : turnOpen && transcript.turnStartedAt > 0 ? transcript.turnStartedAt : (view?.startedAt ?? now);
  const status = statusOf({ workItem, station: station.name, failedNow, waitingNow, runningNow, turnOpen, sent, turn, seconds: Math.max(0, (now - began) / 1000), failure: transcript.failure });

  const scrollKey = `${entries.length}:${last?.kind === "tools" ? last.steps.length : 0}:${last?.kind === "tools" ? last.state : ""}:${phase}:${feed.live.length}:${expanded.size}:${pending ? 1 : 0}:${queued.length}:${status.label}`;
  useLayoutEffect(() => {
    scroll.follow();
  }, [scrollKey]);
  const reply = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    scroll.pin();
    // The control that opened the chat may have unmounted with the Overview; keep focus where it was otherwise.
    if (focusReply || document.activeElement === null || document.activeElement === document.body) reply.current?.focus();
  }, []);

  const canSend = draft.trim() !== "";
  const busy = turnOpen || runningNow;
  const latest = useRef({ draft, lastSeq: transcript.lastSeq, onDraft, busy, newestQueuedId });
  latest.current = { draft, lastSeq: transcript.lastSeq, onDraft, busy, newestQueuedId };

  const post = async (text: string) => {
    setError("");
    const queuing = latest.current.busy;
    if (queuing) setUnconfirmed({ text, afterId: latest.current.newestQueuedId });
    else setPending({ text, after: latest.current.lastSeq, at: Date.now() });
    scroll.pin();
    const result = await sendReply(view?.session ?? "", text);
    if (result.ok) return;
    setPending(null);
    setUnconfirmed(null);
    setError(result.message);
    if (latest.current.draft === "") latest.current.onDraft(text);
  };

  const send = () => {
    if (!canSend) return;
    const text = draft.trim();
    onDraft("");
    void post(text);
  };

  const retry = async () => {
    setError("");
    const result = await api.retryItem(workItem.id);
    if (!result.ok) setError(result.message);
  };

  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key !== "Enter" || event.shiftKey || event.nativeEvent.isComposing || event.keyCode === 229) return;
    event.preventDefault();
    send();
  };

  const onSectionKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    if (event.key === "Escape" && draft === "" && !event.nativeEvent.isComposing) onEscape?.();
  };

  const toggle = (key: string) =>
    setExpanded((all) => {
      const next = new Set(all);
      if (!next.delete(key)) next.add(key);
      return next;
    });

  const showTail = (turnOpen || runningNow) && !hasLive && !liveGroup && !holding && last?.kind !== "agent";
  const rows = Math.min(MAX_ROWS, Math.max(2, draft.split("\n").length));
  const placeholder = active ? BUSY_PLACEHOLDER : `Message ${cleanText(title)}`;

  const reads = readTimes(events, entries);
  let agents = 0;
  let users = 0;
  const body: ReactNode[] = [];
  for (const entry of entries) {
    // Each agent has a page of its own, so the runs inside one thread need no divider; a codex run is named where it starts.
    if (entry.kind === "run") {
      if (entry.provider === "codex") {
        body.push(
          <div key={entry.key} className="chat-run-provider" data-testid="chat-run-provider">
            {["Codex", ...(entry.model ? [cleanText(entry.model)] : [])].join(" · ")}
          </div>,
        );
      }
      continue;
    }
    if (entry.kind === "handoff") {
      body.push(<HandoffBox key={entry.key} entry={entry} />);
    } else if (entry.kind === "agent") {
      body.push(
        <div key={`agent-${agents++}`}>
          <AgentMessage source={entry.markdown} finished streamed={false} halted={entry.partial === true} onHandoff={entry.seq === holdSeq ? release : undefined} />
          {entry.seq !== holdSeq && <ActionButtons actions={entry.actions} />}
        </div>,
      );
    } else if (entry.kind === "mine") {
      const key = `user-${users++}`;
      const readAt = reads.get(entry.seq);
      const time = readAt === undefined ? "" : clockTime(readAt);
      body.push(
        <Fragment key={key}>
          {entry.from === "service" && (
            <div className="chat-service-label" data-testid="chat-service-label">
              Agent
            </div>
          )}
          <UserBubble text={entry.text} enter={false} />
          {time !== "" && (
            <div className="chat-read-caption">
              <svg width="11" height="11" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M2.5 6.3l2.3 2.3 4.7-5" />
              </svg>
              <span>{`Read ${time}`}</span>
            </div>
          )}
        </Fragment>,
      );
    } else if (entry.kind === "event") {
      body.push(
        <div key={entry.key} className="event-line">
          {entry.text}
        </div>,
      );
    } else {
      body.push(<ToolGroup key={entry.key} group={entry} open={expanded.has(entry.key)} onToggle={() => toggle(entry.key)} />);
    }
  }
  if (hasLive) {
    // The same wrapper and key as the stored message that replaces it, so the revealing words carry over without a remount.
    body.push(
      <div key={`agent-${agents}`}>
        <AgentMessage source={feed.live} finished={false} streamed />
      </div>,
    );
  }
  if (pending && sent) body.push(<UserBubble key={`user-${users}`} text={pending.text} enter />);
  if (showTail) {
    body.push(
      <div key="tail" className={`chat-tail${last?.kind === "mine" ? " pickup" : ""}`}>
        <Presence label="Thinking" mode="breathe" />
      </div>,
    );
  }
  if (queued.length > 0) {
    body.push(
      <div key="queued">
        {queued.map((message) => (
          <div key={message.id} className="chat-queued">
            <div className="chat-queued-text">{message.text}</div>
          </div>
        ))}
        <div className="chat-queued-caption">
          <svg width="11" height="11" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="1.4" aria-hidden="true">
            <circle cx="6" cy="6" r="4.5" />
            <path d="M6 3.6V6l1.6 1" />
          </svg>
          <span>{queued.length > 1 ? `${queued.length} queued · after this reply` : "Queued · after this reply"}</span>
        </div>
      </div>,
    );
  }

  if (feed.status === "not-found") return <WorkItemNotFound />;
  return (
    <section className="chat" aria-label={`${cleanText(title)} agent`} ref={section} tabIndex={-1} onKeyDown={onSectionKeyDown}>
      <div className="chat-wrap">
        <div className="chat-scroll" ref={scroll.box} {...scroll.handlers} role="log" aria-label="Conversation" tabIndex={0}>
          <div className="chat-col">{body}</div>
        </div>
        <button type="button" className={`jump-pill${scroll.showJump ? " show" : ""}`} tabIndex={scroll.showJump ? 0 : -1} onClick={scroll.jumpToLatest}>
          Jump to latest ↓
        </button>
      </div>

      <div className="chat-foot">
        <div className="status-row">
          <span className="chip sr-only">{status.label}</span>
          <div className="spacer" />
          <span className="status-meta">{status.meta}</span>
          {status.failed && (
            <button type="button" className="retry-pill" onClick={() => void retry()}>
              Retry
            </button>
          )}
        </div>
        <div className={`composer${status.failed ? " failed" : ""}`}>
          <textarea
            className="composer-input"
            ref={reply}
            rows={rows}
            value={draft}
            placeholder={placeholder}
            aria-label="Reply"
            aria-describedby={hintId}
            onChange={(event) => onDraft(event.target.value)}
            onKeyDown={onKeyDown}
          />
          <button type="button" className={`composer-send${canSend ? " ready" : ""}`} disabled={!canSend} title="Send" aria-label="Send" onClick={send}>
            →
          </button>
        </div>
        <span id={hintId} className="sr-only">
          Enter sends, Shift+Enter adds a line
        </span>
        {error && (
          <div className="chat-error" role="alert">
            {error}
          </div>
        )}
      </div>
    </section>
  );
}

interface StatusInput {
  workItem: WorkItem;
  station: string;
  failedNow: boolean;
  waitingNow: boolean;
  runningNow: boolean;
  turnOpen: boolean;
  sent: boolean;
  turn: Turn;
  seconds: number;
  failure: string;
}

function statusOf(i: StatusInput): Status {
  const clock = elapsed(i.seconds);
  if (i.sent) return { label: "Sent", meta: clock, failed: false };
  if (i.turnOpen) return { label: `Agent is ${i.turn}`, meta: clock, failed: false };
  if (i.failedNow) {
    const reason = cleanText(i.workItem.currentStation === i.station && i.workItem.failReason ? i.workItem.failReason : i.failure);
    return { label: "The run stopped", meta: reason, failed: true };
  }
  if (i.waitingNow) {
    const label = i.workItem.waitingOn === "github" ? "Waiting for you on GitHub" : "Your turn";
    return { label, meta: "", failed: false };
  }
  if (i.runningNow) return { label: "Agent is working", meta: clock, failed: false };
  const done = i.workItem.status === "done" && i.workItem.open === i.station;
  return { label: done ? "Work item done" : "Finished", meta: "", failed: false };
}
