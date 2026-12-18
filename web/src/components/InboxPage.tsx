import type { InboxRow } from '../lib/inbox';
import { agoText } from '../lib/time';
import type { FactoryWire } from '../types';
import { FilterRow } from './FilterRow';

export interface InboxPageProps {
  /** In the order to list them, already narrowed to `query`. */
  rows: InboxRow[];
  /** Every factory known, to draw each row's factory icon; a row of a factory not among them gets a neutral icon. */
  factories: FactoryWire[];
  /** The search text, as typed. */
  query: string;
  onQuery: (query: string) => void;
  /** Epoch ms the rows' ages count to. */
  now: number;
}

function InboxRowView({ row: { workItem, line, since }, owner, now }: { row: InboxRow; owner?: FactoryWire; now: number }) {
  const { id, issue, title, status, factory } = workItem;
  return (
    <a className={`ib-row ib-${status}`} data-testid={`inbox-row-${id}`} href={`#work-item/${id}`}>
      <span className="ib-mark" aria-hidden="true" />
      <span
        className="ib-ficon"
        data-testid={`inbox-factory-${id}`}
        aria-hidden="true"
        style={owner ? { background: owner.color } : undefined}
      >
        {owner ? owner.letter : factory.charAt(0).toUpperCase()}
      </span>
      <span className="ib-text">
        <span className="ib-title">{issue !== 0 && <><span className="ib-num">#{issue}</span> </>}{title}</span>
        <span className="ib-line" data-testid={`inbox-line-${id}`}>{line}</span>
      </span>
      <span className="ib-age" data-testid={`inbox-age-${id}`}>{agoText((now - since) / 1000)}</span>
    </a>
  );
}

/** The Inbox page: the work items of every factory waiting for the person, one row each, linking to the work item. */
export function InboxPage({ rows, factories, query, onQuery, now }: InboxPageProps) {
  const byKey = new Map(factories.map((f) => [f.key, f]));
  return (
    <div className="ib-page" data-testid="page-inbox">
      <div className="bar" data-testid="page-bar">
        <h1 className="bar-title">Inbox</h1>
      </div>
      <div className="ib-scroll">
        <div className="ib-col">
          <FilterRow search={{ id: "inbox-search", query, onQuery, placeholder: "Search the inbox" }} pickers={[]} />
          <div data-testid="inbox-list">
            {rows.map((row) => <InboxRowView key={row.workItem.id} row={row} owner={byKey.get(row.workItem.factory)} now={now} />)}
          </div>
          {rows.length === 0 && (
            <div className="empty ib-empty" data-testid="inbox-empty">
              <span className="empty-title">{query.trim() === "" ? "Nothing waiting for you." : `No work items match “${query.trim()}”`}</span>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
