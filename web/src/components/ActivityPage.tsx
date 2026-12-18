import { groupByDay, KIND_NAMES, timeOfDay } from '../lib/activity';
import type { ActivityEvent } from '../types';

/** A factory as the rows name it. */
export interface ActivityFactory {
  key: string;
  name: string;
}

export interface ActivityPageProps {
  /** In any order; the page lists them newest first. */
  events: ActivityEvent[];
  /** Whether the server cut older events. */
  more: boolean;
  factories: ActivityFactory[];
  /** Epoch ms the days count back from. */
  now: number;
}

const eventCount = (n: number) => `${n} ${n === 1 ? 'event' : 'events'}`;

function ActivityRow({ event, factoryName }: { event: ActivityEvent; factoryName: string }) {
  return (
    <button
      type="button"
      className="ac-row"
      data-testid="activity-row"
      onClick={() => {
        window.location.hash = `#work-item/${event.workItem}`;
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

/** The Activity page: what happened to work items across factories, by day, newest first; a row opens its work item. */
export function ActivityPage({ events, more, factories, now }: ActivityPageProps) {
  const days = groupByDay(events, now);
  const factoryName = (key: string) => factories.find((f) => f.key === key)?.name ?? key;
  return (
    <div className="ac-page" data-testid="page-activity">
      <div className="bar" data-testid="page-bar">
        <h1 className="bar-title">Activity</h1>
      </div>
      <div className="ac-scroll">
        <div className="ac-col">
          {days.map((day) => (
            <section key={day.label} className="ac-group">
              <div className="ac-day" data-testid="activity-day">
                <span className="ac-day-label">{day.label}</span>
                <span className="ac-day-count">{eventCount(day.events.length)}</span>
              </div>
              {day.events.map((event, i) => (
                <ActivityRow key={`${event.workItem}-${event.at}-${i}`} event={event} factoryName={factoryName(event.factory)} />
              ))}
            </section>
          ))}
          {days.length === 0 && (
            <div className="empty ac-empty" data-testid="activity-empty">
              <span className="empty-title">Nothing has happened yet.</span>
              <span className="empty-text">Moves between stations and failures show here as work items run.</span>
            </div>
          )}
          {more && (
            <div className="ac-more" data-testid="activity-more">
              Older events are not shown.
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
