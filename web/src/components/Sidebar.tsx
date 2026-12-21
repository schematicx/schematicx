import { useEffect, useRef, useState, type ReactNode } from "react";
import type { Factory } from "../issueTypes";
import type { FactoryWorkItem } from "../lib/inbox";
import { searchResults, type SearchResult } from "../lib/search";
import { cleanText } from "../lib/text";
import { clampWidth, MAX_WIDTH, MIN_WIDTH } from "../lib/sidebarLayout";
import { LayersIcon } from "./LayersIcon";

export const FACTORY_NAME = "Factory";

export type FactoryPageId = "overview" | "issues" | "prs" | "activity" | "metrics" | "inbox" | "new";

const KEY_STEP = 16;

function Mark() {
  return (
    <svg className="sidebar-mark" data-testid="sidebar-mark" width="21.7" height="26" viewBox="0 0 100 120" aria-hidden="true">
      <path fill="oklch(0.95 0.002 250)" d="M0,30 L51,0 L100,28 L100,48 L51,20 L17,40 Z" />
      <path fill="oklch(0.86 0.15 175)" d="M30,40 L51,30 L100,58 L100,84 Z" />
      <path fill="oklch(0.95 0.002 250)" d="M0,39 L69,78 L51,89 L0,59 Z" />
      <path fill="oklch(0.95 0.002 250)" d="M0,69 L51,99 L81,81 L100,91 L51,120 L0,91 Z" />
    </svg>
  );
}

interface Props {
  /** The work items of every floor. */
  workItems: FactoryWorkItem[];
  /** The GitHub owner shown under the factory name; absent until the session says it. */
  organisation?: string | undefined;
  width: number;
  collapsed: boolean;
  /** Shown as a drawer over the page, without the resize handle, so its width cannot change or be stored. */
  drawer?: boolean;
  /** Called on every pointer move of a drag with the new width. */
  onResize: (width: number) => void;
  /** Called once when a drag ends, with the final clamped width. */
  onResizeEnd: (width: number) => void;
  onResetWidth: () => void;
  /** The factory page selected in the sidebar, or null while a work item is. */
  page: FactoryPageId | null;
  onPage: (page: FactoryPageId) => void;
  account?: ReactNode;
  /** Waiting work items of every factory. */
  inboxCount: number;
  /** Every floor, in floor order. */
  floors: Factory[];
  onOpenFloor: (key: string) => void;
  /** Opens work item `id` of the floor `key`. */
  onOpenWorkItem: (key: string, id: string) => void;
  /** The search text the field starts with. */
  initialFind?: string;
  /** Called with the search text on every change, with "" when the field is cleared. */
  onFind?: (text: string) => void;
}

function NavIcon({ children }: { children: ReactNode }) {
  return (
    <span className="nav-icon">
      <svg width="18" height="18" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        {children}
      </svg>
    </span>
  );
}

function Magnifier() {
  return (
    <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" aria-hidden="true">
      <circle cx="7" cy="7" r="4.5" />
      <path d="m10.5 10.5 3 3" />
    </svg>
  );
}

interface SearchProps {
  floors: Factory[];
  workItems: FactoryWorkItem[];
  onOpenFloor: (key: string) => void;
  onOpenWorkItem: (key: string, id: string) => void;
  initialFind: string;
  onFind?: ((text: string) => void) | undefined;
  drawer: boolean;
}

function Search({ floors, workItems, onOpenFloor, onOpenWorkItem, initialFind, onFind, drawer }: SearchProps) {
  const [text, setText] = useState(initialFind);
  const [focused, setFocused] = useState(false);
  const active = focused || text !== "";
  const shown = text.trim() !== "";
  const results = shown ? searchResults(text, floors, workItems) : [];
  const input = useRef<HTMLInputElement>(null);
  const change = (next: string) => {
    setText(next);
    onFind?.(next);
  };
  const open = (result: SearchResult) => {
    change("");
    if (result.kind === "floor") onOpenFloor(result.key);
    else onOpenWorkItem(result.floor, result.id);
  };

  useEffect(() => {
    if (drawer) input.current?.focus();
  }, [drawer]);

  useEffect(() => {
    const focusSearch = (event: KeyboardEvent) => {
      if (!(event.metaKey || event.ctrlKey) || event.key.toLowerCase() !== "k") return;
      event.preventDefault();
      input.current?.focus();
      input.current?.select();
    };
    document.addEventListener("keydown", focusSearch);
    return () => document.removeEventListener("keydown", focusSearch);
  }, []);

  const onKey = (event: React.KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Enter") {
      const first = results[0];
      if (!first) return;
      event.preventDefault();
      open(first);
    } else if (event.key === "Escape") {
      event.preventDefault();
      change("");
      event.currentTarget.blur();
    }
  };

  return (
    <div className={`sb-search${active ? " active" : ""}`} data-testid="search">
      <label className="sb-field">
        <span className="sb-mag" data-testid="search-magnifier">
          <Magnifier />
        </span>
        <input
          ref={input}
          data-testid="search-input"
          aria-label="Search"
          placeholder="Search"
          spellCheck={false}
          autoComplete="off"
          value={text}
          onChange={(event) => change(event.target.value)}
          onKeyDown={onKey}
          onFocus={() => setFocused(true)}
          onBlur={() => setFocused(false)}
        />
        <span className="sb-kbd" data-testid="search-hint">{active ? "esc" : "⌘K"}</span>
      </label>
      {shown && (
        <div className="sb-results" data-testid="search-results">
          {results.length === 0 && <div className="sb-none" data-testid="search-empty">Nothing matches</div>}
          {results.map((result, index) => (
            <button
              key={result.kind === "floor" ? `floor-${result.key}` : `${result.floor}/${result.id}`}
              type="button"
              className={`sb-result${index === 0 ? " first" : ""}`}
              data-testid={result.kind === "floor" ? `search-result-floor-${result.key}` : `search-result-${result.id}`}
              onClick={() => open(result)}
            >
              <span className="sb-rk">{result.shortKey}</span>
              <span className="sb-rt">{result.kind === "floor" ? result.name : cleanText(result.title)}</span>
              <span className="sb-rs">{result.kind === "floor" ? `${result.open} open` : result.floorName}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

interface Drag {
  startX: number;
  startWidth: number;
  width: number;
}

export function Sidebar({ workItems, organisation, width, collapsed, drawer = false, onResize, onResizeEnd, onResetWidth, page, onPage, account, inboxCount, floors, onOpenFloor, onOpenWorkItem, initialFind = "", onFind }: Props) {
  const drag = useRef<Drag | null>(null);
  const latest = useRef({ onResize, onResizeEnd });
  latest.current = { onResize, onResizeEnd };

  useEffect(() => {
    const move = (event: MouseEvent) => {
      const current = drag.current;
      if (!current) return;
      current.width = clampWidth(current.startWidth + event.clientX - current.startX);
      latest.current.onResize(current.width);
    };
    const end = () => {
      const current = drag.current;
      if (!current) return;
      drag.current = null;
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
      latest.current.onResizeEnd(current.width);
    };
    document.addEventListener("mousemove", move);
    document.addEventListener("mouseup", end);
    return () => {
      document.removeEventListener("mousemove", move);
      document.removeEventListener("mouseup", end);
      document.body.style.cursor = "";
      document.body.style.userSelect = "";
    };
  }, []);

  const begin = (event: React.MouseEvent) => {
    event.preventDefault();
    drag.current = { startX: event.clientX, startWidth: width, width };
    document.body.style.cursor = "col-resize";
    document.body.style.userSelect = "none";
  };

  const nudge = (event: React.KeyboardEvent) => {
    const step = event.key === "ArrowLeft" ? -KEY_STEP : event.key === "ArrowRight" ? KEY_STEP : 0;
    if (step === 0) return;
    event.preventDefault();
    onResizeEnd(clampWidth(width + step));
  };

  return (
    <nav className={`sidebar${drawer ? " drawer" : ""}`} aria-label="Work items" style={{ width }} hidden={collapsed}>
      <div className="sb-header" data-testid="sidebar-header">
        <div className="sb-brand">
          <Mark />
          <span className="sidebar-mark-divider" aria-hidden="true" />
          <span className="sb-label">
            <span className="sb-name" data-testid="sidebar-name">{FACTORY_NAME}</span>
            {organisation && <span className="sb-org" data-testid="sidebar-org">{organisation}</span>}
          </span>
        </div>
      </div>
      <Search floors={floors} workItems={workItems} onOpenFloor={onOpenFloor} onOpenWorkItem={onOpenWorkItem} initialFind={initialFind} onFind={onFind} drawer={drawer} />
      <div className="nav" data-testid="nav">
        <button type="button" className={`nav-row${page === "overview" ? " on" : ""}`} aria-current={page === "overview"} data-testid="nav-overview" onClick={() => onPage("overview")}>
          <span className="nav-icon">
            <LayersIcon size={18} />
          </span>
          <span className="nav-label">Factory Overview</span>
        </button>
        <button type="button" className={`nav-row${page === "issues" ? " on" : ""}`} aria-current={page === "issues"} data-testid="nav-issues" onClick={() => onPage("issues")}>
          <NavIcon>
            <circle cx="8" cy="8" r="5.5" />
            <circle cx="8" cy="8" r="0.9" fill="currentColor" />
          </NavIcon>
          <span className="nav-label">Work items</span>
        </button>
        <button type="button" className={`nav-row${page === "prs" ? " on" : ""}`} aria-current={page === "prs"} data-testid="nav-prs" onClick={() => onPage("prs")}>
          <NavIcon>
            <circle cx="4.5" cy="3.5" r="1.6" />
            <circle cx="4.5" cy="12.5" r="1.6" />
            <circle cx="11.5" cy="12.5" r="1.6" />
            <path d="M4.5 5.1v5.8M11.5 10.9V7a2 2 0 0 0-2-2H7" />
          </NavIcon>
          <span className="nav-label">Pull requests</span>
        </button>
        <button type="button" className={`nav-row${page === "activity" ? " on" : ""}`} aria-current={page === "activity"} data-testid="nav-activity" onClick={() => onPage("activity")}>
          <NavIcon>
            <path d="M1.5 8h3l2-5 3 10 2-5h3" />
          </NavIcon>
          <span className="nav-label">Activity</span>
        </button>
        <button type="button" className={`nav-row${page === "metrics" ? " on" : ""}`} aria-current={page === "metrics"} data-testid="nav-metrics" onClick={() => onPage("metrics")}>
          <NavIcon>
            <path d="M2.5 13.5V9M6.5 13.5V5M10.5 13.5V7.5M14 13.5V3" />
          </NavIcon>
          <span className="nav-label">Metrics</span>
        </button>
      </div>
      <button type="button" className="inbox-tile" aria-label="Inbox" aria-current={page === "inbox"} data-testid="inbox-tile" onClick={() => onPage("inbox")}>
        <span className="inbox-tile-icon">
          <svg width="40" height="40" viewBox="0 0 16 16" fill="none" stroke="var(--t2)" strokeWidth="1.1" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M2 9.5h3.2l1 1.6h3.6l1-1.6H14" />
            <path d="M2 9.5 3.6 3h8.8L14 9.5V13H2z" />
          </svg>
          {inboxCount > 0 && <span className="inbox-tile-count" data-testid="inbox-tile-count">{inboxCount}</span>}
        </span>
        <span className="inbox-tile-label">Inbox</span>
      </button>
      <div className="sidebar-foot">{account}</div>
      {!drawer && (
        <div
          className="sidebar-resize"
          role="separator"
          aria-orientation="vertical"
          aria-label="Resize sidebar"
          aria-valuenow={width}
          aria-valuemin={MIN_WIDTH}
          aria-valuemax={MAX_WIDTH}
          tabIndex={0}
          onMouseDown={begin}
          onDoubleClick={onResetWidth}
          onKeyDown={nudge}
        />
      )}
    </nav>
  );
}
