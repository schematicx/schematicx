import type { ActivityEvent, ActivityKind } from "../types";

/** The words the page shows for each kind. */
export const KIND_NAMES: Record<ActivityKind, string> = {
  merged: "Merged",
  moved: "Moved on",
  need: "Needs you",
  fail: "Failed",
};

export interface ActivityDay {
  /** "Today", "Yesterday", else a weekday and date such as "Sat 21 Nov". */
  label: string;
  /** Newest first. */
  events: ActivityEvent[];
}

const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const DAY_MS = 86_400_000;

// Built from the date parts rather than by subtracting hours, so a daylight-saving change keeps days on local midnight.
function dayStart(ms: number): number {
  const day = new Date(ms);
  return new Date(day.getFullYear(), day.getMonth(), day.getDate()).getTime();
}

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

/** The events by local day, the newest day and the newest event of each day first. */
export function groupByDay(events: ActivityEvent[], now: number): ActivityDay[] {
  const sorted = [...events].sort((a, b) => Date.parse(b.at) - Date.parse(a.at));
  const days: { start: number; events: ActivityEvent[] }[] = [];
  for (const event of sorted) {
    const start = dayStart(Date.parse(event.at));
    const last = days[days.length - 1];
    if (last?.start === start) last.events.push(event);
    else days.push({ start, events: [event] });
  }
  return days.map((day) => ({ label: dayLabel(day.start, now), events: day.events }));
}
