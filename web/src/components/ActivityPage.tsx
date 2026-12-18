import {
  activityBuckets,
  filterEvents,
  KIND_NAMES,
  menuCounts,
  pickedLabel,
  timeOfDay,
  type ActivityBar,
  type ActivityFilter,
} from '../lib/activity';
import { ACTIVITY_KINDS, PERIODS, type ActivityMenu, type ActivityRoute } from '../lib/activityRoute';
import type { ActivityEvent, ActivityKind } from '../types';
import { FilterRow, type FilterPicker, type FilterSort } from './FilterRow';

/** `replace` writes the route over the current history entry instead of adding one. */
export type RouteWrite = 'push' | 'replace';

/** A factory as the rows and the Factory picker name it. */
export interface ActivityFactory {
  key: string;
  name: string;
  /** A CSS colour, drawn as a dot before the name in the Factory picker. */
  color: string;
}

export interface ActivityPageProps {
  /** In any order; the page lists those of the route's period newest first. */
  events: ActivityEvent[];
  /** Whether the server cut older events of the period. */
  more: boolean;
  /** Whether the last request for the feed was refused; the events are then the last ones read, if any. */
  unread?: boolean;
  factories: ActivityFactory[];
  /** The search, factories, kinds, period and open menu the page shows. */
  route: ActivityRoute;
  onRoute: (route: ActivityRoute, write?: RouteWrite) => void;
  /** Epoch ms the days and the period count back from. */
  now: number;
}

const KIND_DOTS: Record<ActivityKind, string> = {
  merged: 'var(--merged-dot)',
  moved: 'var(--run-map)',
  need: 'var(--need-dot)',
  fail: 'var(--fail-dot)',
};

const TALLEST = 86;
const SHORTEST = 4;
const STUB = 3;
// Past a month of bars there is no room for a count under each.
const MOST_COUNTED_BARS = 31;
const MOST_WIDE_GAPS = 20;

const barHeight = (count: number, most: number) => (count === 0 ? STUB : Math.max(SHORTEST, Math.round((count / most) * TALLEST)));
const eventCount = (n: number) => `${n} ${n === 1 ? 'event' : 'events'}`;
const olderLine = (n: number) => `${n} older ${n === 1 ? 'event' : 'events'} · narrow the period or the filters to see them`;
const toggled = <T,>(list: T[], item: T): T[] => (list.includes(item) ? list.filter((x) => x !== item) : [...list, item]);

function ActivityRow({ event, factoryName }: { event: ActivityEvent; factoryName: string }) {
  return (
    <button
      type="button"
      className="ac-row"
      data-testid="activity-row"
      onClick={() => {
        window.location.hash = `#work-item/${event.workItem}/back=activity`;
      }}
    >
      <span className="ac-time">{timeOfDay(event.at)}</span>
      <span className={`ac-dot ac-${event.kind}`} title={KIND_NAMES[event.kind]} aria-label={KIND_NAMES[event.kind]} />
      <span className="ac-text">
        <span className="ac-l1">
          <span className="ac-id">{event.workItem}</span>
          <span className="ac-title">{event.title}</span>
        </span>
        <span className="ac-what">{event.text}</span>
      </span>
      <span className="ac-factory">{factoryName}</span>
    </button>
  );
}

function Bars({ bars }: { bars: ActivityBar[] }) {
  const most = Math.max(1, ...bars.map((bar) => bar.count));
  const counted = bars.length <= MOST_COUNTED_BARS;
  return (
    <div className={`ac-bars n${bars.length}${bars.length > MOST_WIDE_GAPS ? ' many' : ''}`} data-testid="activity-bars">
      {bars.map((bar, index) => (
        <div key={bar.start} className={`ac-bar${bar.now ? ' now' : ''}${bar.count === 0 ? ' zero' : ''}`} data-testid={`activity-bar-${index}`}>
          <span className="ac-stick">
            <i style={{ height: barHeight(bar.count, most) }} />
          </span>
          <span className="ac-bl">{bar.label}</span>
          <span className="ac-bn">{counted && bar.count > 0 ? bar.count : ''}</span>
        </div>
      ))}
    </div>
  );
}

/**
 * The Activity page: what happened to work items across factories in the route's period, narrowed by factory, kind and
 * search, as bars over the period and a list by day, newest first; a row opens its work item.
 */
export function ActivityPage({ events, more, unread = false, factories, route, onRoute, now }: ActivityPageProps) {
  const filter: ActivityFilter = { period: route.period, factories: route.factories, kinds: route.events, q: route.q };
  const shown = filterEvents(events, filter, now);
  const { bars, days, older } = activityBuckets(shown, route.period, now);
  const counts = menuCounts(events, filter, now);
  const factoryName = (key: string) => factories.find((f) => f.key === key)?.name ?? key;
  const narrowed = route.q.trim() !== '' || route.factories.length > 0 || route.events.length > 0;

  const menuOpener = (menu: ActivityMenu) => (open: boolean) => {
    const next = open ? menu : null;
    if (next !== route.menu) onRoute({ ...route, menu: next });
  };

  const factoryPicker: FilterPicker = {
    id: 'activity-factory',
    label: 'Factory',
    value: pickedLabel(route.factories.map(factoryName), 'factories'),
    open: route.menu === 'factory',
    onOpen: menuOpener('factory'),
    multi: true,
    options: factories.map((f) => ({
      key: f.key,
      label: f.name,
      checked: route.factories.includes(f.key),
      count: counts.factories[f.key] ?? 0,
      dot: f.color,
      onChoose: () => onRoute({ ...route, factories: toggled(route.factories, f.key) }),
    })),
  };

  const eventPicker: FilterPicker = {
    id: 'activity-event',
    label: 'Event',
    value: pickedLabel(route.events.map((kind) => KIND_NAMES[kind]), 'kinds'),
    open: route.menu === 'event',
    onOpen: menuOpener('event'),
    multi: true,
    options: ACTIVITY_KINDS.map((kind) => ({
      key: kind,
      label: KIND_NAMES[kind],
      checked: route.events.includes(kind),
      count: counts.kinds[kind],
      dot: KIND_DOTS[kind],
      onChoose: () => onRoute({ ...route, events: toggled(route.events, kind) }),
    })),
  };

  const periodPicker: FilterSort = {
    id: 'activity-period',
    label: 'Period',
    text: PERIODS.find((p) => p.key === route.period)?.button ?? route.period,
    open: route.menu === 'period',
    onOpen: menuOpener('period'),
    options: PERIODS.map((p) => ({
      key: p.key,
      label: p.words,
      checked: p.key === route.period,
      onChoose: () => onRoute({ ...route, period: p.key, menu: null }),
    })),
  };

  return (
    <div className="ac-page" data-testid="page-activity">
      <div className="ac-scroll">
        <div className="ac-col">
          <FilterRow
            searchId="activity-search"
            query={route.q}
            onQuery={(q) => onRoute({ ...route, q }, 'replace')}
            placeholder="Search events"
            pickers={[factoryPicker, eventPicker]}
            sort={periodPicker}
          />
          <Bars bars={bars} />
          {days.map((day) => (
            <section key={day.label} className="ac-group">
              <div className="ac-day" data-testid="activity-day">
                <span className="ac-day-label">{day.label}</span>
                <span className="ac-day-count">{eventCount(day.count)}</span>
              </div>
              {day.events.map((event, i) => (
                <ActivityRow key={`${event.workItem}-${event.at}-${i}`} event={event} factoryName={factoryName(event.factory)} />
              ))}
            </section>
          ))}
          {unread && (
            <div className="ac-none" data-testid="activity-unread">
              The server refused the activity, so it may be out of date.
            </div>
          )}
          {shown.length === 0 && !narrowed && !unread && (
            <div className="empty ac-empty" data-testid="activity-empty">
              <span className="empty-title">Nothing has happened yet.</span>
              <span className="empty-text">Moves between stations and failures show here as work items run.</span>
            </div>
          )}
          {shown.length === 0 && narrowed && (
            <div className="ac-none" data-testid="activity-none">
              {route.q.trim() === '' ? 'No events match these filters.' : `No events match “${route.q.trim()}”.`}
            </div>
          )}
          {older > 0 && (
            <div className="ac-more" data-testid="activity-older">
              {olderLine(older)}
            </div>
          )}
          {more && (
            <div className="ac-more" data-testid="activity-more">
              Older events in this period are not shown.
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
