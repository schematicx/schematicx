import type { ActivityEvent, ActivityKind } from "../types";
import { ACTIVITY_KINDS, type Period } from "./activityRoute";

/** The words the page shows for each kind. */
export const KIND_NAMES: Record<ActivityKind, string> = {
  merged: "Merged",
  moved: "Moved on",
  need: "Needs you",
  fail: "Failed",
};

/** The most rows the list shows; the bars still count every event of the period. */
export const LIST_LIMIT = 150;

export interface ActivityDay {
  /** "Today", "Yesterday", else a weekday and date such as "Sat 21 Nov". */
  label: string;
  /** Every event of the day, including those past the list's limit. */
  count: number;
  /** The day's events the list shows, newest first. */
  events: ActivityEvent[];
}

export interface ActivityBar {
  /** The first moment of the bar's hour, day, week or month. */
  start: number;
  /** The text under the bar; empty where the period labels only some bars. */
  label: string;
  /** Whether the bar holds `now`. */
  now: boolean;
  count: number;
}

export interface ActivityBuckets {
  /** The period's bars, oldest first. */
  bars: ActivityBar[];
  /** The days of the first `LIST_LIMIT` events, newest first. */
  days: ActivityDay[];
  /** The events left out of the list by its limit. */
  older: number;
}

/** What the page narrows the events to; an empty `factories` or `kinds` keeps every factory or kind. */
export interface ActivityFilter {
  period: Period;
  factories: string[];
  kinds: ActivityKind[];
  q: string;
}

export interface MenuCounts {
  /** Per factory key, the events of the period that pass the kinds. */
  factories: Record<string, number>;
  /** Per kind, the events of the period that pass the factories. */
  kinds: Record<ActivityKind, number>;
}

const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const DAY_COUNTS: Record<"7d" | "14d" | "30d", number> = { "7d": 7, "14d": 14, "30d": 30 };
const WEEKS = 13;
const DAY_MS = 86_400_000;

// Built from the date parts rather than by adding hours, so a daylight-saving change keeps days on local midnight.
function dayStart(ms: number, offset = 0): number {
  const day = new Date(ms);
  return new Date(day.getFullYear(), day.getMonth(), day.getDate() + offset).getTime();
}

function hourStart(ms: number, offset = 0): number {
  const day = new Date(ms);
  return new Date(day.getFullYear(), day.getMonth(), day.getDate(), day.getHours() + offset).getTime();
}

function monthStart(ms: number, offset = 0): number {
  const day = new Date(ms);
  return new Date(day.getFullYear(), day.getMonth() + offset, 1).getTime();
}

const monthIndex = (ms: number) => {
  const day = new Date(ms);
  return day.getFullYear() * 12 + day.getMonth();
};

const atMs = (event: ActivityEvent) => Date.parse(event.at);
const newestFirst = (events: ActivityEvent[]) => [...events].sort((a, b) => atMs(b) - atMs(a));

/** The local time of day as HH:MM on a 24-hour clock. */
export function timeOfDay(at: string): string {
  const moment = new Date(at);
  return `${String(moment.getHours()).padStart(2, "0")}:${String(moment.getMinutes()).padStart(2, "0")}`;
}

/** The local day of `start` as the list heads it, counted from the day of `now`. */
export function dayLabel(start: number, now: number): string {
  const daysAgo = Math.round((dayStart(now) - dayStart(start)) / DAY_MS);
  if (daysAgo === 0) return "Today";
  if (daysAgo === 1) return "Yesterday";
  const day = new Date(start);
  return `${WEEKDAYS[day.getDay()]} ${day.getDate()} ${MONTHS[day.getMonth()]}`;
}

/** The events by local day, the newest day and the newest event of each day first; the days hold the first `limit`. */
export function groupByDay(events: ActivityEvent[], now: number, limit = events.length): ActivityDay[] {
  const days: { start: number; count: number; events: ActivityEvent[] }[] = [];
  newestFirst(events).forEach((event, index) => {
    const start = dayStart(atMs(event));
    let last = days[days.length - 1];
    if (last?.start !== start) {
      if (index >= limit) return;
      last = { start, count: 0, events: [] };
      days.push(last);
    }
    last.count += 1;
    if (index < limit) last.events.push(event);
  });
  return days.map((day) => ({ label: dayLabel(day.start, now), count: day.count, events: day.events }));
}

/** The first moment of the period that ends at `now`; null for `max`, which has no start. */
export function periodStart(period: Period, now: number): number | null {
  switch (period) {
    case "24h":
      return hourStart(now, -23);
    case "90d":
      return dayStart(now, 1 - 7 * WEEKS);
    case "max":
      return null;
    default:
      return dayStart(now, 1 - DAY_COUNTS[period]);
  }
}

// The bars' edges, oldest first: n bars have n + 1 edges, the last being the end of the period.
function edges(period: Period, events: ActivityEvent[], now: number): number[] {
  switch (period) {
    case "24h":
      return Array.from({ length: 25 }, (_, i) => hourStart(now, i - 23));
    case "90d":
      return Array.from({ length: WEEKS + 1 }, (_, i) => dayStart(now, 1 - 7 * (WEEKS - i)));
    case "max": {
      const first = events.reduce((oldest, event) => Math.min(oldest, atMs(event)), now);
      const months = monthIndex(now) - monthIndex(first) + 1;
      return Array.from({ length: months + 1 }, (_, i) => monthStart(first, i));
    }
    default: {
      const days = DAY_COUNTS[period];
      return Array.from({ length: days + 1 }, (_, i) => dayStart(now, i - days + 1));
    }
  }
}

function barLabel(period: Period, start: number, index: number, count: number): string {
  const day = new Date(start);
  switch (period) {
    case "24h":
      return String(day.getHours()).padStart(2, "0");
    case "30d":
      return (count - 1 - index) % 5 === 0 ? String(day.getDate()) : "";
    case "90d":
      return (count - 1 - index) % 2 === 0 ? `${MONTHS[day.getMonth()]} ${day.getDate()}` : "";
    case "max":
      return MONTHS[day.getMonth()]!;
    default:
      return WEEKDAYS[day.getDay()]!;
  }
}

/** The period's bars oldest first, and the list's days newest first, cut at `LIST_LIMIT` events. */
export function activityBuckets(events: ActivityEvent[], period: Period, now: number): ActivityBuckets {
  const bounds = edges(period, events, now);
  const count = bounds.length - 1;
  const bars = bounds.slice(0, count).map((start, i) => {
    const end = bounds[i + 1]!;
    return {
      start,
      label: barLabel(period, start, i, count),
      now: now >= start && now < end,
      count: events.filter((event) => atMs(event) >= start && atMs(event) < end).length,
    };
  });
  return { bars, days: groupByDay(events, now, LIST_LIMIT), older: Math.max(0, events.length - LIST_LIMIT) };
}

function inPeriod(event: ActivityEvent, period: Period, now: number): boolean {
  const start = periodStart(period, now);
  return start === null || atMs(event) >= start;
}

// As text, so "#14" also finds #140, the way the other pages' searches match.
function searched(event: ActivityEvent, q: string): boolean {
  const needle = q.trim().toLowerCase();
  if (needle === "") return true;
  const fields = [event.title, event.text, event.workItem];
  if (event.issueNumber !== undefined) fields.push(`#${event.issueNumber}`);
  return fields.some((field) => field.toLowerCase().includes(needle));
}

function passesFactory(event: ActivityEvent, filter: ActivityFilter): boolean {
  return filter.factories.length === 0 || filter.factories.includes(event.factory);
}

function passesKind(event: ActivityEvent, filter: ActivityFilter): boolean {
  return filter.kinds.length === 0 || filter.kinds.includes(event.kind);
}

/** The events of the period that pass the factories, kinds and search, newest first. */
export function filterEvents(events: ActivityEvent[], filter: ActivityFilter, now: number): ActivityEvent[] {
  return newestFirst(
    events.filter((e) => inPeriod(e, filter.period, now) && passesFactory(e, filter) && passesKind(e, filter) && searched(e, filter.q)),
  );
}

/** The Factory and Event menus' counts; each ignores the search and its own menu, so typing or picking keeps them. */
export function menuCounts(events: ActivityEvent[], filter: ActivityFilter, now: number): MenuCounts {
  const kinds = Object.fromEntries(ACTIVITY_KINDS.map((kind) => [kind, 0])) as Record<ActivityKind, number>;
  const counted: MenuCounts = { factories: {}, kinds };
  for (const event of events) {
    if (!inPeriod(event, filter.period, now)) continue;
    if (passesKind(event, filter)) counted.factories[event.factory] = (counted.factories[event.factory] ?? 0) + 1;
    if (passesFactory(event, filter)) counted.kinds[event.kind] += 1;
  }
  return counted;
}

/** A multi-picker's words: "All" with nothing picked, the one name, else the count such as "2 factories". */
export function pickedLabel(names: string[], word: string): string {
  if (names.length === 0) return "All";
  if (names.length === 1) return names[0]!;
  return `${names.length} ${word}`;
}
