import { useCallback, useEffect, useRef, useState } from "react";
import type { Api } from "../api";
import type { WorkItemLink } from "../issueTypes";
import type { ActivityEvent as ActivityEventWire } from "../types";
import { issueUrl } from "./text";
import { type LoadState, loadUntilLoaded } from "./useAnswer";
import { searchKeys } from "./workItemLabel";

export type ActivityKind = "merged" | "moved" | "need" | "fail";

/** One event of `GET /api/activity`. */
export interface ActivityEvent {
  /** Epoch milliseconds. */
  at: number;
  kind: ActivityKind;
  /** The work item's id, as its floor's snapshot names it. */
  workItem: string;
  /** The work item's label on its floor, `<letter>-<n>` (`C-37`). */
  ref: string;
  repo: string;
  /** The issue number; absent for a work item without an issue. */
  number?: number | undefined;
  title: string;
  /** The key of the work item's floor. */
  factory: string;
  /** The sentence that tells what happened, such as "moved from build to review". */
  text: string;
  /** The work item's Jira or Linear ticket; absent, the GitHub issue from `repo` and `number`. */
  ticket?: WorkItemLink;
}

/** The event's ticket as a link, the way a work item's snapshot lists it: its Jira or Linear ticket, else its GitHub issue; none without either. */
export function eventLinks(event: ActivityEvent): WorkItemLink[] {
  if (event.ticket !== undefined) return [event.ticket];
  const url = issueUrl(event);
  return url === null ? [] : [{ tracker: "github", key: `${event.repo}#${event.number}`, url }];
}

export interface Activity {
  /** The factory's history, newest first; empty until it has loaded. */
  events: ActivityEvent[];
  /** Whether the history has loaded, or its first load is still waiting or failed. */
  state: LoadState;
  /** Loads the history again. */
  reload: () => void;
}

/** How far back the page looks: one bar per hour (24h), day (7d, 14d, 30d), week (90d) or month (max). */
export type Period = "24h" | "7d" | "14d" | "30d" | "90d" | "max";

export const PERIODS: { key: Period; button: string; words: string }[] = [
  { key: "24h", button: "24h", words: "Last 24 hours" },
  { key: "7d", button: "7d", words: "Last 7 days" },
  { key: "14d", button: "14d", words: "Last 2 weeks" },
  { key: "30d", button: "30d", words: "Last 30 days" },
  { key: "90d", button: "90d", words: "Last 90 days" },
  { key: "max", button: "Max", words: "Everything" },
];

const DEFAULT_PERIOD: Period = "14d";

/** The most rows the list shows; the bars still count every event of the period. */
const LIST_LIMIT = 150;

interface ActivityBar {
  /** The first moment of the bar's hour, day, week or month. */
  start: number;
  /** The first moment after the bar. */
  end: number;
  /** The text under the bar; empty where the period labels only some bars. */
  label: string;
  /** Whether the bar holds `now`: the current hour, today, this week or this month. */
  now: boolean;
  /** The events of the bar, newest first. */
  events: ActivityEvent[];
}

interface ActivityDay {
  /** "Today", "Yesterday", else a weekday and date such as "Sat 21 Nov". */
  label: string;
  /** Every event of the day in the period, including those past the list's limit. */
  count: number;
  /** The day's events that the list shows, newest first. */
  events: ActivityEvent[];
}

export interface ActivityBuckets {
  /** Every event of the period, newest first; the bars split exactly these. */
  events: ActivityEvent[];
  /** The period's bars, oldest first. */
  bars: ActivityBar[];
  /** The days of the first `LIST_LIMIT` events, newest first. */
  days: ActivityDay[];
  /** The events of the period left out of the list by its limit. */
  older: number;
}

const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const DAY_COUNTS: Record<"7d" | "14d" | "30d", number> = { "7d": 7, "14d": 14, "30d": 30 };
const WEEKS = 13;
const DAY_MS = 86_400_000;

// Built from the date parts rather than by adding 24h, so a daylight-saving change keeps days on local midnight.
function dayStart(ms: number, offset = 0): number {
  const day = new Date(ms);
  return new Date(day.getFullYear(), day.getMonth(), day.getDate() + offset).getTime();
}

function hourOfToday(now: number, hour: number): number {
  const day = new Date(now);
  return new Date(day.getFullYear(), day.getMonth(), day.getDate(), hour).getTime();
}

function monthStart(ms: number, offset = 0): number {
  const day = new Date(ms);
  return new Date(day.getFullYear(), day.getMonth() + offset, 1).getTime();
}

const monthIndex = (ms: number) => {
  const day = new Date(ms);
  return day.getFullYear() * 12 + day.getMonth();
};

const within = (event: ActivityEvent, from: number, to: number) => event.at >= from && event.at < to;

export const eventCount = (n: number) => `${n} ${n === 1 ? "event" : "events"}`;

/** The local time of day as HH:MM on a 24-hour clock. */
export function timeOfDay(at: number): string {
  const moment = new Date(at);
  return `${String(moment.getHours()).padStart(2, "0")}:${String(moment.getMinutes()).padStart(2, "0")}`;
}

// The bars' edges, oldest first: n bars have n + 1 edges, the last being the end of the period.
function edges(period: Period, events: ActivityEvent[], now: number): number[] {
  switch (period) {
    case "24h":
      return Array.from({ length: 25 }, (_, hour) => hourOfToday(now, hour));
    case "90d":
      return Array.from({ length: WEEKS + 1 }, (_, i) => dayStart(now, 1 - 7 * (WEEKS - i)));
    case "max": {
      const first = events.reduce((oldest, event) => Math.min(oldest, event.at), now);
      const months = monthIndex(now) - monthIndex(first) + 1;
      return Array.from({ length: months + 1 }, (_, i) => monthStart(first, i));
    }
    case "7d":
    case "14d":
    case "30d": {
      const days = DAY_COUNTS[period];
      return Array.from({ length: days + 1 }, (_, i) => dayStart(now, i - days + 1));
    }
  }
}

function barLabel(period: Period, start: number, index: number, count: number): string {
  const day = new Date(start);
  switch (period) {
    case "24h":
      return String(index).padStart(2, "0");
    case "30d":
      return (count - 1 - index) % 5 === 0 ? String(day.getDate()) : "";
    case "90d":
      return (count - 1 - index) % 2 === 0 ? `${MONTHS[day.getMonth()]} ${day.getDate()}` : "";
    case "max":
      return MONTHS[day.getMonth()]!;
    case "7d":
    case "14d":
      return WEEKDAYS[day.getDay()]!;
  }
}

function dayLabel(start: number, now: number): string {
  const daysAgo = Math.round((dayStart(now) - start) / DAY_MS);
  if (daysAgo === 0) return "Today";
  if (daysAgo === 1) return "Yesterday";
  const day = new Date(start);
  return `${WEEKDAYS[day.getDay()]} ${day.getDate()} ${MONTHS[day.getMonth()]}`;
}

function groupByDay(events: ActivityEvent[], now: number): ActivityDay[] {
  const keyed = events.map((event) => ({ event, day: dayStart(event.at) }));
  const shown = keyed.slice(0, LIST_LIMIT);
  const starts = [...new Set(shown.map((entry) => entry.day))];
  return starts.map((start) => ({
    label: dayLabel(start, now),
    count: keyed.filter((entry) => entry.day === start).length,
    events: shown.filter((entry) => entry.day === start).map((entry) => entry.event),
  }));
}

/** The period's events, its bars oldest first and the list's days newest first, cut at `LIST_LIMIT` events. */
export function activityBuckets(events: ActivityEvent[], period: Period, now: number): ActivityBuckets {
  const bounds = edges(period, events, now);
  const from = bounds[0]!;
  const to = bounds[bounds.length - 1]!;
  const shown = events.filter((event) => within(event, from, to)).sort((a, b) => b.at - a.at);
  const count = bounds.length - 1;
  const bars = bounds.slice(0, count).map((start, i) => {
    const end = bounds[i + 1]!;
    return {
      start,
      end,
      label: barLabel(period, start, i, count),
      now: now >= start && now < end,
      events: shown.filter((event) => within(event, start, end)),
    };
  });
  return { events: shown, bars, days: groupByDay(shown, now), older: Math.max(0, shown.length - LIST_LIMIT) };
}

export type ActivityMenu = "floor" | "event" | "period";

/** What the page narrows the history to; an empty `floors` or `kinds` keeps every floor or kind. */
export interface ActivityFilter {
  period: Period;
  /** Floor keys. */
  floors: string[];
  kinds: ActivityKind[];
  q: string;
}

/** The kinds in menu order with the words the page shows for them. */
export const KIND_NAMES: { key: ActivityKind; name: string }[] = [
  { key: "merged", name: "Merged" },
  { key: "moved", name: "Moved on" },
  { key: "need", name: "Needs you" },
  { key: "fail", name: "Failed" },
];

function inPeriod(events: ActivityEvent[], period: Period, now: number): ActivityEvent[] {
  const bounds = edges(period, events, now);
  const from = bounds[0]!;
  const to = bounds[bounds.length - 1]!;
  return events.filter((event) => within(event, from, to));
}

// Like the design, "#14" also finds #140: the ref and `#number` are matched as text, as the ticket searches do.
function searched(event: ActivityEvent, q: string): boolean {
  const needle = q.trim().toLowerCase();
  if (needle === "") return true;
  return [event.title, event.text, ...searchKeys(event)].some((field) => field.toLowerCase().includes(needle));
}

function matches(event: ActivityEvent, filter: ActivityFilter, ignore: ActivityMenu | null): boolean {
  if (ignore !== "floor" && filter.floors.length > 0 && !filter.floors.includes(event.factory)) return false;
  if (ignore !== "event" && filter.kinds.length > 0 && !filter.kinds.includes(event.kind)) return false;
  return searched(event, filter.q);
}

/** The events of the period that pass the floors, kinds and search, newest first. */
export function filterEvents(events: ActivityEvent[], filter: ActivityFilter, now: number): ActivityEvent[] {
  return inPeriod(events, filter.period, now)
    .filter((event) => matches(event, filter, null))
    .sort((a, b) => b.at - a.at);
}

export interface MenuCounts {
  /** Per floor key, the events of the period that pass the kinds. */
  floors: Record<string, number>;
  /** Per kind, the events of the period that pass the floors. */
  kinds: Record<ActivityKind, number>;
}

/**
 * The counts of the Floor and Event menus. Each ignores the search and its own menu's picks, so they never shrink as
 * that menu is used or the search is typed.
 */
export function menuCounts(events: ActivityEvent[], filter: ActivityFilter, now: number): MenuCounts {
  const counted: MenuCounts = { floors: {}, kinds: { merged: 0, moved: 0, need: 0, fail: 0 } };
  const unsearched: ActivityFilter = { ...filter, q: "" };
  for (const event of inPeriod(events, filter.period, now)) {
    if (matches(event, unsearched, "floor")) counted.floors[event.factory] = (counted.floors[event.factory] ?? 0) + 1;
    if (matches(event, unsearched, "event") && event.kind in counted.kinds) counted.kinds[event.kind] += 1;
  }
  return counted;
}

/** A menu button's words: "All" with nothing picked, the one name, else the count such as "2 floors". */
export function pickedLabel(names: string[], word: string): string {
  if (names.length === 0) return "All";
  if (names.length === 1) return names[0]!;
  return `${names.length} ${word}`;
}

/** The state of `#activity[/q=text][/floor=a,b][/event=merged,fail][/period=14d][/floor-menu|/event-menu|/period-menu]`. */
export interface ActivityRoute {
  q: string;
  floors: string[];
  events: ActivityKind[];
  period: Period;
  menu: ActivityMenu | null;
}

const ACTIVITY_KINDS: ActivityKind[] = ["merged", "moved", "need", "fail"];

const isKind = (value: string): value is ActivityKind => ACTIVITY_KINDS.some((kind) => kind === value);

/** The Activity page with no search, no filters and the default period, as `#activity` names it. */
export const ACTIVITY_START: ActivityRoute = { q: "", floors: [], events: [], period: DEFAULT_PERIOD, menu: null };

function decoded(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

/**
 * The route of an `#activity` hash; null for a hash of another page. Unknown values fall back to the defaults, and
 * floors and kinds keep the order they were picked in.
 */
export function activityRouteFromHash(hash: string): ActivityRoute | null {
  const segments = hash.split(/[/?]/);
  if (segments[0] !== "#activity") return null;
  const value = (name: string) => segments.find((part) => part.startsWith(`${name}=`))?.slice(name.length + 1);
  const list = (name: string) => [...new Set((value(name) ?? "").split(",").filter((part) => part !== "").map(decoded))];
  const period = PERIODS.find((p) => p.key === value("period"))?.key ?? DEFAULT_PERIOD;
  let menu: ActivityMenu | null = null;
  if (segments.includes("floor-menu")) menu = "floor";
  else if (segments.includes("event-menu")) menu = "event";
  else if (segments.includes("period-menu")) menu = "period";
  return {
    q: decoded(value("q") ?? ""),
    floors: list("floor"),
    events: list("event").filter(isKind),
    period,
    menu,
  };
}

/** The hash of a route; the default period and empty filters are left out, so the clean page is `#activity`. */
export function activityHash(route: ActivityRoute): string {
  const segments = ["#activity"];
  if (route.q !== "") segments.push(`q=${encodeURIComponent(route.q)}`);
  if (route.floors.length > 0) segments.push(`floor=${route.floors.map(encodeURIComponent).join(",")}`);
  if (route.events.length > 0) segments.push(`event=${route.events.join(",")}`);
  if (route.period !== DEFAULT_PERIOD) segments.push(`period=${route.period}`);
  if (route.menu !== null) segments.push(`${route.menu}-menu`);
  return segments.join("/");
}

const isString = (value: unknown): value is string => typeof value === "string";

function isTicketWire(value: unknown): boolean {
  if (typeof value !== "object" || value === null) return false;
  const wire: Record<string, unknown> = { ...value };
  return [wire['tracker'], wire['key'], wire['url']].every(isString);
}

function isActivityEventWire(value: unknown): value is ActivityEventWire {
  if (typeof value !== "object" || value === null) return false;
  const wire: Record<string, unknown> = { ...value };
  const texts = [wire['at'], wire['kind'], wire['workItem'], wire['factory'], wire['repo'], wire['title'], wire['text']];
  const number = wire['issueNumber'];
  return (
    texts.every(isString) &&
    !Number.isNaN(Date.parse(String(wire['at']))) &&
    (number === undefined || typeof number === "number") &&
    (wire['ticket'] === undefined || isTicketWire(wire['ticket']))
  );
}

/** A `GET /api/activity` event as the page reads it: `at` in epoch ms, the work item's ref as both its id and label. */
export function activityEvent(wire: ActivityEventWire): ActivityEvent {
  const event: ActivityEvent = {
    at: Date.parse(wire.at),
    kind: wire.kind,
    workItem: wire.workItem,
    ref: wire.workItem,
    repo: wire.repo,
    title: wire.title,
    factory: wire.factory,
    text: wire.text,
  };
  if (wire.issueNumber !== undefined) event.number = wire.issueNumber;
  if (wire.ticket !== undefined) event.ticket = wire.ticket;
  return event;
}

// Loads the history on mount and again on each reload; a refused or unreadable answer keeps what was there. While no
// history has loaded and `active` (the page is open), it asks again every POLL_INTERVAL_MS.
export function useActivity(active: boolean, api: Pick<Api, "getActivity">): Activity {
  const [events, setEvents] = useState<ActivityEvent[]>([]);
  const [state, setState] = useState<LoadState>("loading");
  const [round, setRound] = useState(0);
  const probe = useRef(api);
  const hasEvents = useRef(false);
  const retrying = useRef(active);
  useEffect(() => {
    retrying.current = active;
  }, [active]);

  useEffect(() => {
    if (!hasEvents.current) setState("loading");
    return loadUntilLoaded(
      async () => {
        const result = await probe.current.getActivity();
        const wire: unknown = result.kind === "ok" ? result.activity.events : null;
        return Array.isArray(wire) && wire.every(isActivityEventWire) ? wire.map(activityEvent) : null;
      },
      (loaded) => {
        hasEvents.current = true;
        setEvents(loaded);
        setState("loaded");
      },
      () => {
        if (!hasEvents.current) setState("failed");
      },
      () => !hasEvents.current && retrying.current,
    );
  }, [round]);

  const reload = useCallback(() => setRound((n) => n + 1), []);
  return { events, state, reload };
}
