import { ago } from "../lib/age";
import { workItemDot } from "../lib/building";
import { INBOX_ASKS, inboxView, type InboxItem, type InboxMenu, type InboxRoute } from "../lib/inbox";
import { cleanText } from "../lib/text";
import { testKey } from "../lib/workItemLabel";
import type { FactoryWire } from "../types";
import { FilterRow, type FilterPicker } from "./FilterRow";
import { TopBar } from "./TopBar";
import { RowLinks } from "./RowLinks";
import { WorkItemNumber } from "./WorkItemNumber";

interface Props {
  /** The work items waiting for the person that match the route's search. */
  items: InboxItem[];
  floors: Pick<FactoryWire, "key" | "name">[];
  route: InboxRoute;
  onRoute: (route: InboxRoute) => void;
  onOpen: (factory: string, workItemId: string) => void;
  now?: number;
}

function emptyMessage(items: InboxItem[], query: string): string {
  if (query === "") return items.length === 0 ? "Nothing waiting for you" : "No work items match these filters";
  return `No work items match “${query}”`;
}

export function InboxPage({ items, floors, route, onRoute, onOpen, now = Date.now() }: Props) {
  const view = inboxView(items, route, floors.map((f) => f.key));
  const query = route.q.trim();
  const opener = (menu: InboxMenu) => (open: boolean) => {
    const next = open ? menu : route.menu === menu ? null : route.menu;
    if (next !== route.menu) onRoute({ ...route, menu: next });
  };
  const floorName = (key: string) => floors.find((f) => f.key === key)?.name ?? key;
  const pickers: FilterPicker[] = [
    {
      id: "inbox-ask",
      label: "Asks",
      value: INBOX_ASKS.find((a) => a.key === route.ask)?.label ?? "All",
      valueCount: view.shown.length,
      open: route.menu === "ask",
      onOpen: opener("ask"),
      options: [
        { key: "all", label: "All", count: view.onFloor, checked: route.ask === null, onChoose: () => onRoute({ ...route, ask: null, menu: null }) },
        ...view.asks.map((a) => ({ key: a.key, label: a.label, count: a.count, checked: route.ask === a.key, onChoose: () => onRoute({ ...route, ask: a.key, menu: null }) })),
      ],
    },
    {
      id: "inbox-floor",
      label: "Floor",
      value: view.floor === null ? "All" : floorName(view.floor),
      open: route.menu === "floor",
      onOpen: opener("floor"),
      options: [
        { key: "all", label: "All", checked: view.floor === null, onChoose: () => onRoute({ ...route, floor: null, menu: null }) },
        ...view.floors.map((key) => ({ key, label: floorName(key), checked: view.floor === key, onChoose: () => onRoute({ ...route, floor: key, menu: null }) })),
      ],
    },
  ];
  return (
    <div className="page" data-testid="page-inbox">
      <TopBar title="Inbox" />
      <div className="list-page is-page">
        <FilterRow searchId="inbox-search" query={route.q} onQuery={(q) => onRoute({ ...route, q })} placeholder="Search the inbox" pickers={pickers} />
        <div data-testid="inbox-list" id="inbox-list" className="ib-list">
          {view.shown.length === 0 && (
            <div className="is-empty" data-testid="inbox-empty">
              <span className="is-empty-title">{emptyMessage(items, query)}</span>
            </div>
          )}
          {view.shown.map(({ factory, workItem, line }) => (
            <RowLinks key={`${factory}/${workItem.id}`} links={workItem.links}>
              <button type="button" className="is-row" data-testid={`inbox-row-${testKey(workItem)}`} onClick={() => onOpen(factory, workItem.id)}>
                <span className={`dot dot-${workItemDot(workItem)}`} aria-hidden="true" />
                <span className="is-text">
                  <span className="is-title">
                    <WorkItemNumber workItemRef={workItem.ref} className="id" />
                    {cleanText(workItem.title)}
                  </span>
                  <span className="is-sub">{line}</span>
                </span>
                <span className="ib-age">{ago(workItem.since, now)}</span>
                <span className="list-chev" aria-hidden="true">›</span>
              </button>
            </RowLinks>
          ))}
        </div>
      </div>
    </div>
  );
}
