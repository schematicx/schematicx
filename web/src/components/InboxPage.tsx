import { ago } from "../lib/age";
import type { InboxItem } from "../lib/inbox";
import { cleanText } from "../lib/text";
import { testKey } from "../lib/workItemLabel";
import type { FactoryWire } from "../types";
import { FilterRow } from "./FilterRow";
import { FACTORY_NAME } from "./Sidebar";
import { TopBar } from "./TopBar";
import { RowLinks } from "./RowLinks";
import { WorkItemNumber } from "./WorkItemNumber";

type Factory = Pick<FactoryWire, "key" | "letter" | "color">;

interface Props {
  items: InboxItem[];
  /** The served factories, to draw each row's icon. */
  factories: Factory[];
  onOpen: (factory: string, workItemId: string) => void;
  query: string;
  onQuery: (query: string) => void;
  now?: number;
}

export function InboxPage({ items, factories, onOpen, query, onQuery, now = Date.now() }: Props) {
  return (
    <div className="page" data-testid="page-inbox">
      <TopBar title="Inbox" />
      <div className="list-page ib-page">
        <FilterRow searchId="inbox-search" query={query} onQuery={onQuery} placeholder="Search the inbox" pickers={[]} />
        <div data-testid="inbox-list" id="inbox-list">
          {items.length === 0 && (
            <div className="empty" data-testid="inbox-empty">
              {query.trim() === "" ? "Nothing waiting for you." : `No work items match “${query.trim()}”`}
            </div>
          )}
          {items.map(({ factory, workItem, line }) => {
            const owner = factories.find((f) => f.key === factory);
            return (
              <RowLinks key={`${factory}/${workItem.id}`} links={workItem.links}>
                <button type="button" className="list-row" data-testid={`inbox-row-${testKey(workItem)}`} onClick={() => onOpen(factory, workItem.id)}>
                  <span className="ficon" aria-hidden="true" style={owner ? { background: owner.color } : undefined}>{owner ? owner.letter : FACTORY_NAME.charAt(0)}</span>
                  <span className="list-text">
                    <span className="list-title">
                      <WorkItemNumber workItemRef={workItem.ref} className="id" />
                      {cleanText(workItem.title)}
                    </span>
                    <span className="list-sub">{line}</span>
                  </span>
                  <span className="list-age">{ago(workItem.since, now)}</span>
                  <span className="list-chev" aria-hidden="true">›</span>
                </button>
              </RowLinks>
            );
          })}
        </div>
      </div>
    </div>
  );
}
