import { Fragment } from "react";
import {
  activityBuckets,
  eventCount,
  eventLinks,
  filterEvents,
  KIND_NAMES,
  menuCounts,
  PERIODS,
  pickedLabel,
  timeOfDay,
  type ActivityEvent,
  type ActivityFilter,
  type ActivityKind,
  type ActivityMenu,
  type ActivityRoute,
} from "../lib/activity";
import { cleanText } from "../lib/text";
import type { FactoryWire } from "../types";
import { FilterRow, type FilterPicker, type FilterSort } from "./FilterRow";
import { TopBar } from "./TopBar";
import { RowLinks } from "./RowLinks";
import { WorkItemNumber } from "./WorkItemNumber";

type Factory = Pick<FactoryWire, "key" | "name" | "letter" | "color">;

/** "replace" for a change that should add no history entry, such as each key typed into the search. */
export type RouteWrite = "push" | "replace";

interface Props {
  /** The factory's history, in any order; the page keeps the events of the period. */
  events: ActivityEvent[];
  /** Every floor, in floor order. */
  floors: Factory[];
  /** The search, period, filters and open menu the page shows. */
  route: ActivityRoute;
  onRoute: (route: ActivityRoute, write?: RouteWrite) => void;
  onOpen: (event: ActivityEvent) => void;
  now?: number;
}

const TALLEST = 86;
const SHORTEST = 4;
const STUB = 3;
// Past a month of bars there is no room for a count under each.
const MOST_COUNTED_BARS = 31;
// Past this many bars the design narrows the gaps between them.
const MOST_WIDE_GAPS = 20;

const barHeight = (count: number, most: number) => (count === 0 ? STUB : Math.max(SHORTEST, Math.round((count / most) * TALLEST)));

const olderLine = (n: number) => `${n} older ${n === 1 ? "event" : "events"} · narrow the period or the filters to see them`;

interface RowProps {
  event: ActivityEvent;
  floors: Factory[];
  onOpen: (event: ActivityEvent) => void;
}

function ActivityRow({ event, floors, onOpen }: RowProps) {
  const index = floors.findIndex((f) => f.key === event.factory);
  const floor = floors[index];
  return (
    <RowLinks links={eventLinks(event)}>
      <button type="button" className="ac-row" data-testid="activity-row" onClick={() => onOpen(event)}>
        <span className="ac-time">{timeOfDay(event.at)}</span>
        <span className={`dot dot-${event.kind}`} aria-hidden="true" />
        <span className="ac-text">
          <span className="ac-l1">
            <WorkItemNumber workItemRef={event.ref} className="ac-id" />
            <span className="ac-title">{cleanText(event.title)}</span>
          </span>
          <span className="ac-l2 ac-what">{cleanText(event.text)}</span>
        </span>
        <span className="ac-floor">
          {floor && <span className="bld-num">{index + 1}</span>}
          {floor ? floor.name : event.factory}
        </span>
      </button>
    </RowLinks>
  );
}

const KIND_DOTS: Record<ActivityKind, string> = {
  merged: "var(--merged-dot)",
  moved: "var(--run-map)",
  need: "var(--need-dot)",
  fail: "var(--fail-dot)",
};

const toggled = <T,>(list: T[], item: T): T[] => (list.includes(item) ? list.filter((x) => x !== item) : [...list, item]);

export function ActivityPage({ events, floors, route, onRoute, onOpen, now = Date.now() }: Props) {
  const { period } = route;
  const filter: ActivityFilter = { period, floors: route.floors, kinds: route.events, q: route.q };
  const buckets = activityBuckets(filterEvents(events, filter, now), period, now);
  const counts = menuCounts(events, filter, now);
  const most = Math.max(1, ...buckets.bars.map((bar) => bar.events.length));
  const counted = buckets.bars.length <= MOST_COUNTED_BARS;
  const floorName = (key: string) => floors.find((f) => f.key === key)?.name ?? key;
  const kindName = (key: string) => KIND_NAMES.find((k) => k.key === key)?.name ?? key;
  const menuOpener = (menu: ActivityMenu) => (open: boolean) => {
    const next = open ? menu : null;
    if (next !== route.menu) onRoute({ ...route, menu: next });
  };
  const floorPicker: FilterPicker = {
    id: "activity-floor",
    label: "Floor",
    value: pickedLabel(route.floors.map(floorName), "floors"),
    open: route.menu === "floor",
    onOpen: menuOpener("floor"),
    multi: true,
    options: floors.map((f) => ({
      key: f.key,
      label: f.name,
      checked: route.floors.includes(f.key),
      count: counts.floors[f.key] ?? 0,
      dot: f.color,
      onChoose: () => onRoute({ ...route, floors: toggled(route.floors, f.key) }),
    })),
  };
  const eventPicker: FilterPicker = {
    id: "activity-event",
    label: "Event",
    value: pickedLabel(route.events.map(kindName), "kinds"),
    open: route.menu === "event",
    onOpen: menuOpener("event"),
    multi: true,
    options: KIND_NAMES.map((k) => ({
      key: k.key,
      label: k.name,
      checked: route.events.includes(k.key),
      count: counts.kinds[k.key],
      dot: KIND_DOTS[k.key],
      onChoose: () => onRoute({ ...route, events: toggled(route.events, k.key) }),
    })),
  };
  const periodPicker: FilterSort = {
    id: "activity-period",
    label: "Period",
    text: PERIODS.find((p) => p.key === period)?.button ?? period,
    open: route.menu === "period",
    onOpen: menuOpener("period"),
    options: PERIODS.map((p) => ({
      key: p.key,
      label: p.words,
      checked: p.key === period,
      onChoose: () => onRoute({ ...route, period: p.key, menu: null }),
    })),
  };
  return (
    <div className="page" data-testid="page-activity">
      <TopBar title="Activity" />
      <div className="list-page ac-page">
        <FilterRow
          searchId="activity-search"
          query={route.q}
          onQuery={(q) => onRoute({ ...route, q }, "replace")}
          placeholder="Search events"
          pickers={[floorPicker, eventPicker]}
          sort={periodPicker}
        />
        <div className={`ac-bars n${buckets.bars.length}${buckets.bars.length > MOST_WIDE_GAPS ? " many" : ""}`} data-testid="activity-bars">
          {buckets.bars.map((bar, index) => {
            const count = bar.events.length;
            return (
              <div key={bar.start} className={`ac-bar${bar.now ? " now" : ""}${count === 0 ? " zero" : ""}`} data-testid={`activity-bar-${index}`}>
                <span className="ac-stick">
                  <i style={{ height: barHeight(count, most) }} />
                </span>
                <span className="ac-bl">{bar.label}</span>
                <span className="ac-bn">{counted && count > 0 ? count : ""}</span>
              </div>
            );
          })}
        </div>
        {buckets.events.length === 0 && (
          <div className="ac-none" data-testid="activity-empty">
            Nothing matches.
          </div>
        )}
        {buckets.days.map((day, dayIndex) => (
          <Fragment key={`${dayIndex}-${day.label}`}>
            <div className="ac-day" data-testid="activity-day">
              <span className="ac-dl">{day.label}</span>
              <span className="ac-dn">{eventCount(day.count)}</span>
            </div>
            {day.events.map((event, i) => (
              <ActivityRow key={`${event.factory}-${event.workItem}-${event.at}-${i}`} event={event} floors={floors} onOpen={onOpen} />
            ))}
          </Fragment>
        ))}
        {buckets.older > 0 && (
          <div className="ac-more" data-testid="activity-more">
            {olderLine(buckets.older)}
          </div>
        )}
      </div>
    </div>
  );
}
