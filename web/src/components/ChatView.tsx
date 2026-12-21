import { Fragment, useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import type { AgentState, StationInfo, StationView, WorkItem } from "../issueTypes";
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
// Go takes a reply only once the agent asks, so a busy agent's box says so instead of the old queueing hint.
const WORKING_PLACEHOLDER = "Reply here once the agent asks you something";
// The longest later events wait for a reply to finish fading in, whatever else happens.
const MAX_HOLD_MS = 6000;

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
  /** Whether a failed run offers Retry: only the work item's newest main-line agent can be retried. */
  retryable: boolean;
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

export function ChatView({ workItem, station, agent, view, stationTitle, draft, onDraft, api, retryable, onEscape, focusReply = false }: Props) {
  const feed = useChatEvents(api, workItem.id, station.name, agent);

  // The stored message ends the draft but its last words may still be fading in: later events wait until it has settled.
  const [seen, setSeen] = useState({ live: "", events: 0 });
  const [holdSeq, setHoldSeq] = useState<number | null>(null);
  if (seen.live !== feed.live || seen.events !== feed.events.length) {
    setSeen({ live: feed.live, events: feed.events.length });
    const arrived = feed.events[seen.events];
    if (seen.live !== "" && feed.live === "" && arrived?.type === "text" && typeof arrived.payload['markdown'] === "string") setHoldSeq(arrived.seq);
  }
  const events = holdSeq === null ? feed.events : feed.events.filter((event) => event.seq <= holdSeq);
  const holding = holdSeq !== null;
  const release = useCallback(() => setHoldSeq(null), []);
  useEffect(() => {
    if (holdSeq === null) return;
    const timer = setTimeout(release, MAX_HOLD_MS);
    return () => clearTimeout(timer);
  }, [holdSeq, release]);

  const transcript = transcriptOf(events, feed.partials, stationTitle);
  const { phase } = transcript;
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const [error, setError] = useState("");
  const [pending, setPending] = useState<{ text: string; after: number; at: number } | null>(null);
  const section = useRef<HTMLElement>(null);
  const hintId = useId();
  const scroll = useChatScroll();
  const { follow: followScroll, pin: pinScroll } = scroll;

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

  const scrollKey = `${entries.length}:${last?.kind === "tools" ? last.steps.length : 0}:${last?.kind === "tools" ? last.state : ""}:${phase}:${feed.live.length}:${expanded.size}:${pending ? 1 : 0}:${status.label}`;
  useLayoutEffect(() => {
    followScroll();
  }, [scrollKey, followScroll]);
  useLayoutEffect(() => {
    pinScroll();
  }, [pinScroll]);

  // Go takes a reply only from a person the agent asked, so the box is read-only otherwise.
  const canReply = stationState === "waiting" && feed.asked;
  const reply = useRef<HTMLTextAreaElement>(null);
  const focused = useRef(false);
  useLayoutEffect(() => {
    if (!canReply || focused.current) return;
    focused.current = true;
    // Once, when the first poll shows the box; the control that opened the chat may have unmounted with the Overview.
    if (focusReply || document.activeElement === null || document.activeElement === document.body) reply.current?.focus();
  }, [canReply, focusReply]);
  const canSend = canReply && draft.trim() !== "";
  const latest = useRef({ draft, lastSeq: transcript.lastSeq, onDraft });
  latest.current = { draft, lastSeq: transcript.lastSeq, onDraft };

  const post = async (text: string) => {
    setError("");
    setPending({ text, after: latest.current.lastSeq, at: Date.now() });
    scroll.pin();
    const result = await sendReply(api, workItem.id, station.name, agent, text);
    if (result.ok) return;
    setPending(null);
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
    // oxlint-disable-next-line typescript/no-deprecated -- Safari ends IME input with keyCode 229, not isComposing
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
      body.push(
        <Fragment key={key}>
          {entry.from === "service" && (
            <div className="chat-service-label" data-testid="chat-service-label">
              Agent
            </div>
          )}
          <UserBubble text={entry.text} enter={false} />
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
          {status.failed && retryable && (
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
            placeholder={canReply || !active ? `Message ${cleanText(title)}` : WORKING_PLACEHOLDER}
            readOnly={!canReply}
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
    const onGithub = i.workItem.waitingFor === "pr_settled" ? "Waiting for GitHub" : "Waiting for you on GitHub";
    const label = i.workItem.waitingOn === "github" ? onGithub : "Your turn";
    return { label, meta: "", failed: false };
  }
  if (i.runningNow) return { label: "Agent is working", meta: clock, failed: false };
  const done = i.workItem.status === "done" && i.workItem.open === i.station;
  return { label: done ? "Work item done" : "Finished", meta: "", failed: false };
}
