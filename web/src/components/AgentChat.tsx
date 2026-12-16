import type { AgentSummary, ChatEntry, ToolCall, WorkItemDetail } from '../data/types';
import { agentName, agentParam, handedFrom } from '../lib/agents';
import { issueUrl } from './WorkItemPage';
import { OfflineBanner } from './OfflineBanner';
import { RetryFailed } from './RetryFailed';
import { useStickyScroll } from '../lib/useStickyScroll';

export interface AgentChatProps {
  item: WorkItemDetail;
  /** The agent shown, one of `item.agents`; the current agent, with `item.chat` and `item.status`, when absent. */
  agent?: AgentSummary;
  /** The shown agent's entries when it is not the current agent. */
  chat?: ChatEntry[];
  /** The live stream dropped and the page is polling. */
  offline?: boolean;
  /** Scroll the output to this many pixels on mount instead of following the bottom. */
  scrollTo?: number;
  onRetry?: () => void;
  /** The last Retry did not reach the server. */
  retryFailed?: boolean;
}

function ToolRow({ tool, testid }: { tool: ToolCall; testid: string }) {
  return (
    <div className={`ch-tool ch-tool-${tool.state}`} data-testid={testid}>
      <span className="ch-tool-icon" aria-hidden="true">
        {tool.state === 'ok' ? (
          <svg width="8" height="8" viewBox="0 0 8 8" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round"><path d="M1.5 4.2L3.3 6L6.5 2" /></svg>
        ) : (
          <span className="ch-tool-mark" />
        )}
      </span>
      <span className="ch-tool-name">{tool.name}</span>
      <span className="ch-tool-arg">{tool.arg}</span>
      <span className="ch-tool-detail">{tool.detail}</span>
    </div>
  );
}

type HandoffEntry = Extract<ChatEntry, { kind: 'handoff' }>;

/** Where the chat's agent started from: the previous agent's summary, its outcome and the agents before it. */
function HandoffBox({ entry, from, href }: { entry: HandoffEntry; from?: string; href?: string }) {
  return (
    <div className="ch-box" data-testid="work-item-handoff">
      <div className="ch-box-row">
        <div className="ch-box-main">
          <div className="ch-box-label" data-testid="handoff-label">{entry.label}</div>
          <div className="ch-box-text" data-testid="handoff-text">{entry.text}</div>
          {entry.outcome && <div className="ch-box-text" data-testid="handoff-outcome">Outcome: {entry.outcome}</div>}
          {entry.earlier.map((line, i) => (
            <div key={i} className="ch-box-text" data-testid="handoff-earlier">{line}</div>
          ))}
        </div>
        {from && href && <a className="wk-btn" href={href} data-testid="handoff-open">Open {from}</a>}
      </div>
    </div>
  );
}

interface EntryProps {
  entry: ChatEntry;
  station: string;
  n: number;
  onRetry?: () => void;
  handoff: { from?: string; href?: string };
}

function Entry({ entry, station, n, onRetry, handoff }: EntryProps) {
  switch (entry.kind) {
    case 'issue':
      return (
        <div className="ch-box" data-testid="work-item-issue">
          <div className="ch-box-label">{entry.label}</div>
          <div className="ch-issue-title">{entry.title}</div>
          <div className="ch-box-text">{entry.body}</div>
        </div>
      );
    case 'handoff':
      return <HandoffBox entry={entry} from={handoff.from} href={handoff.href} />;
    case 'message':
      return (
        <div className="ch-msg" data-testid={`work-item-entry-${n}`}>
          <div className="ch-who">{station}</div>
          <div className="ch-text">{entry.text}</div>
        </div>
      );
    case 'tools':
      return (
        <div className="ch-tools" data-testid={`work-item-entry-${n}`}>
          {entry.tools.map((t, i) => <ToolRow key={i} tool={t} testid={`work-item-tool-${n}-${i + 1}`} />)}
        </div>
      );
    case 'thinking':
      return <div className="ch-thinking" data-testid="work-item-thinking"><span className="mark-run" aria-hidden="true" />Thinking</div>;
    case 'done':
      return (
        <div className="ch-box" data-testid="work-item-done">
          <div className="ch-box-label">{entry.label}</div>
          <div className="ch-box-text">{entry.text}</div>
        </div>
      );
    case 'failed':
      return (
        <div className="ch-box ch-box-failed" data-testid="work-item-failed">
          <div className="ch-box-row">
            <div className="ch-box-main">
              <div className="ch-box-label">{entry.label}</div>
              <div className="ch-box-text">{entry.text}</div>
            </div>
            <button type="button" className="ch-retry" data-testid="work-item-retry" onClick={onRetry}>Retry</button>
          </div>
        </div>
      );
  }
}

const STATUS_WORD = { running: 'running', done: 'finished', failed: 'failed' } as const;

/** A work item's agent chat page: the issue, then the agent's output. No reply box. */
export function AgentChat({ item, agent, chat, offline = false, scrollTo, onRetry, retryFailed = false }: AgentChatProps) {
  const current = item.agents.at(-1);
  const shown = agent ?? current;
  const isCurrent = shown === current;
  const entries = isCurrent ? item.chat : (chat ?? []);
  const status = isCurrent || !shown ? item.status : shown.status;
  const name = shown ? agentName(item.agents, shown) : item.station;
  const previous = shown && handedFrom(item.agents, shown);
  const handoff = previous
    ? { from: agentName(item.agents, previous), href: `#work-item/${item.id}/agent=${agentParam(item.agents, previous)}` }
    : {};
  const { ref: scroller, onScroll, atBottom, jumpToLatest } = useStickyScroll<HTMLDivElement>(entries.length, scrollTo);

  return (
    <div className={`ch-page${offline ? ' ch-offline' : ''}`} data-testid="page-agent">
      <div className="bar" data-testid="breadcrumb">
        <a className="bar-crumb" href="#work-items" data-testid="crumb-work-items">Work items</a>
        <span className="bar-sep" aria-hidden="true">›</span>
        <a className="bar-crumb" href={`#work-item/${item.id}`} data-testid="crumb-work-item">#{item.issue} {item.title}</a>
        <span className="bar-sep" aria-hidden="true">›</span>
        <span className="bar-cur" data-testid="crumb-current">{name}</span>
      </div>
      {offline && <OfflineBanner />}
      <div className="ch-scroll" ref={scroller} onScroll={onScroll} data-testid="work-item-output-scroll">
        <div className="ch-col">
          <header className="ch-head">
            <h1 className="ch-title" data-testid="agent-title">{name}</h1>
            <div className="ch-sub" data-testid="agent-sub">
              <a href={issueUrl(item)} target="_blank" rel="noreferrer" data-testid="work-item-issue-link">{item.repo} #{item.issue}</a>
              <span className="ch-dot">·</span>{STATUS_WORD[status]}
            </div>
          </header>
          <div className="ch-output" data-testid="work-item-output">
            {entries.map((e, i) => (
              <Entry key={i} entry={e} station={name} n={i + 1} onRetry={onRetry} handoff={handoff} />
            ))}
            {retryFailed && <RetryFailed />}
          </div>
        </div>
      </div>
      {!atBottom && (
        <button type="button" className="ch-latest" data-testid="work-item-jump-latest" onClick={jumpToLatest}>
          Latest <span aria-hidden="true">↓</span>
        </button>
      )}
    </div>
  );
}
