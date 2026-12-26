import { ago } from "../lib/age";
import { workItemDot } from "../lib/building";
import type { InboxItem } from "../lib/inbox";
import { openLine } from "../lib/issues";
import { cleanText } from "../lib/text";
import { testKey } from "../lib/workItemLabel";
import type { Factory } from "../types";
import { FilterRow } from "./FilterRow";
import { TopBar } from "./TopBar";
import { RowLinks } from "./RowLinks";
import { WorkItemNumber } from "./WorkItemNumber";

// The Inbox drawn like the other sidebar pages (Work items, Activity): rows on the search box's edges with a status dot,
// ref and title, and "station · reason" under them; the wait's age at the right.

interface Props {
  items: InboxItem[];
  /** The served factories, for the Floor picker. */
  factories: Factory[];
  onOpen: (factory: string, workItemId: string) => void;
  query: string;
  onQuery: (query: string) => void;
  now?: number;
}

export function InboxPage({ items, onOpen, query, onQuery, now = Date.now() }: Props) {
  const row = ({ factory, workItem, stations }: InboxItem) => (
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
        </button>
      </RowLinks>
  );
  return (
    <div className="page" data-testid="page-inbox">
      <TopBar title="Inbox" />
      <div className="list-page is-page">
        <FilterRow searchId="inbox-search" query={query} onQuery={onQuery} placeholder="Search the inbox" pickers={[]} />
        <div data-testid="inbox-list" id="inbox-list" className="ib-list">
          {items.length === 0 && (
            <div className="is-empty" data-testid="inbox-empty">
              <span className="is-empty-title">{query.trim() === "" ? "Nothing waiting for you" : `No work items match “${query.trim()}”`}</span>
            </div>
          )}
          {items.map(row)}
        </div>
      </div>
    </div>
  );
}
