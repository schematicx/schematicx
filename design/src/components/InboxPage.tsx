import { useState } from "react";
import { ago } from "../lib/age";
import { workItemDot } from "../lib/building";
import type { InboxItem } from "../lib/inbox";
import { openLine } from "../lib/issues";
import { cleanText } from "../lib/text";
import { testKey } from "../lib/workItemLabel";
import type { Factory, WorkItem } from "../types";
import { FilterRow, type FilterPicker } from "./FilterRow";
import { TopBar } from "./TopBar";
import { RowLinks } from "./RowLinks";
import { WorkItemNumber } from "./WorkItemNumber";

// The Inbox drawn like the other sidebar pages (Work items, Activity): rows on the search box's edges with a status dot,
// ref and title, and "station · reason" under them; the Asks and Floor pickers after the search; the wait's age at the right.

interface Props {
  items: InboxItem[];
  /** The served factories, for the Floor picker. */
  factories: Factory[];
  onOpen: (factory: string, workItemId: string) => void;
  query: string;
  onQuery: (query: string) => void;
  now?: number;
}

/** What the person is asked to do: the Asks picker. */
type Ask = "question" | "merge" | "failed" | "blocked";
const ASK_LABEL: Record<Ask, string> = { question: "Answer", merge: "Merge", failed: "Failed", blocked: "Blocked" };
function askOf(w: WorkItem): Ask {
  if (w.status === "failed") return "failed";
  if (w.status === "held") return "blocked";
  return w.waitingPr !== undefined || w.currentStation === "merge" ? "merge" : "question";
}

export function InboxPage({ items, factories, onOpen, query, onQuery, now = Date.now() }: Props) {
  const [menu, setMenu] = useState<string | null>(null);
  const [floor, setFloor] = useState<string>("all");
  const [ask, setAsk] = useState<Ask | "all">("all");
  const shown = items.filter((i) => (floor === "all" || i.factory === floor) && (ask === "all" || askOf(i.workItem) === ask));
  const asks = (["question", "merge", "failed", "blocked"] as Ask[]).filter((a) => items.some((i) => askOf(i.workItem) === a));
  const pickers: FilterPicker[] = [
    {
      id: "inbox-ask", label: "Asks", value: ask === "all" ? "All" : ASK_LABEL[ask], valueCount: shown.length, open: menu === "ask", onOpen: (o) => setMenu(o ? "ask" : null),
      options: [{ key: "all", label: "All", count: items.length, checked: ask === "all", onChoose: () => { setAsk("all"); setMenu(null); } }, ...asks.map((a) => ({ key: a, label: ASK_LABEL[a], count: items.filter((i) => askOf(i.workItem) === a).length, checked: ask === a, onChoose: () => { setAsk(a); setMenu(null); } }))],
    },
    {
      id: "inbox-floor", label: "Floor", value: floor === "all" ? "All" : factories.find((f) => f.key === floor)?.name ?? floor, open: menu === "floor", onOpen: (o) => setMenu(o ? "floor" : null),
      options: [{ key: "all", label: "All", checked: floor === "all", onChoose: () => { setFloor("all"); setMenu(null); } }, ...factories.filter((f) => items.some((i) => i.factory === f.key)).map((f) => ({ key: f.key, label: f.name, checked: floor === f.key, onChoose: () => { setFloor(f.key); setMenu(null); } }))],
    },
  ];
  const row = ({ factory, workItem, stations }: InboxItem) => {
    return (
      <RowLinks key={`${factory}/${workItem.id}`} links={workItem.links}>
        <button type="button" className="is-row" data-testid={`inbox-row-${testKey(workItem)}`} onClick={() => onOpen(factory, workItem.id)}>
          <span className={`dot dot-${workItemDot(workItem)}`} aria-hidden="true" />
          <span className="is-text">
            <span className="is-title">
              <WorkItemNumber workItemRef={workItem.ref} className="id" />
              {cleanText(workItem.title)}
            </span>
            <span className="is-sub">{openLine(workItem, stations)}</span>
          </span>
          <span className="ib-age">{ago(workItem.since, now)}</span>
          <span className="list-chev" aria-hidden="true">›</span>
        </button>
      </RowLinks>
    );
  };
  return (
    <div className="page" data-testid="page-inbox">
      <TopBar title="Inbox" />
      <div className="list-page is-page">
        <FilterRow searchId="inbox-search" query={query} onQuery={onQuery} placeholder="Search the inbox" pickers={pickers} />
        <div data-testid="inbox-list" id="inbox-list" className="ib-list">
          {shown.length === 0 && (
            <div className="is-empty" data-testid="inbox-empty">
              <span className="is-empty-title">{items.length === 0 && query.trim() === "" ? "Nothing waiting for you" : `No work items match${query.trim() === "" ? " these filters" : ` “${query.trim()}”`}`}</span>
            </div>
          )}
          {shown.map(row)}
        </div>
      </div>
    </div>
  );
}
