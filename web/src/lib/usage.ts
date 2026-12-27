import { useEffect, useRef, useState } from "react";
import type { Api } from "../api";
import { type LoadState, POLL_INTERVAL_MS } from "./useAnswer";
import type { MergedPullRequestWire, UsageFactoryWire } from "../types";

/** A station as the page names it: its name in `tokens` and its title. */
export interface StationInfo {
  name: string;
  title: string;
}

/** A factory as the page shows it. */
export interface Factory {
  key: string;
  name: string;
  letter: string;
  color: string;
}

/** One merged pull request of `GET /api/usage`. */
export interface MergedPullRequest {
  repo: string;
  number: number;
  /** The work item's floor number, as `C-37`; null when the work item is gone. */
  ref: string | null;
  /** The squash commit's subject: untrusted text. */
  title: string;
  /** The key of the work item's floor; null when the work item is gone. */
  floor: string | null;
  /** Epoch milliseconds. */
  mergedAt: number;
  /** Lines added or deleted, moved code, whitespace and generated files left out. */
  changedLines: number;
  /** Weighted tokens the work item spent, by station name. */
  tokens: Record<string, number>;
}

/** A PR under this many changed lines is drawn but left out of the median, the change and the trend line. */
export const MIN_LINES = 20;

/** The days the trend line looks back: each point is drawn from the counted PRs merged in that many days up to it. */
export type MetricsWindow = 1 | 3 | 7;

const DEFAULT_WINDOW: MetricsWindow = 3;

export type PresetPeriod = "7d" | "14d" | "30d";

export const PRESETS: { key: PresetPeriod; days: number; words: string }[] = [
  { key: "7d", days: 7, words: "Last 7 days" },
  { key: "14d", days: 14, words: "Last 2 weeks" },
  { key: "30d", days: 30, words: "Last 30 days" },
];

const DEFAULT_PERIOD: PresetPeriod = "14d";

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const LONG_MONTHS = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
const DAY_MS = 86_400_000;

// Built from the date parts rather than by adding 24h, so a daylight-saving change keeps days on local midnight.
export function dayStart(ms: number, offset = 0): number {
  const day = new Date(ms);
  return new Date(day.getFullYear(), day.getMonth(), day.getDate() + offset).getTime();
}

/** Whole days from the local day of `from` to the local day of `to`. */
export function daysBetween(from: number, to: number): number {
  return Math.round((dayStart(to) - dayStart(from)) / DAY_MS);
}

/** A day as "12 Nov". */
export function shortDay(ms: number): string {
  const day = new Date(ms);
  return `${day.getDate()} ${MONTHS[day.getMonth()]}`;
}

const isoDay = (ms: number) => {
  const day = new Date(ms);
  return `${day.getFullYear()}-${String(day.getMonth() + 1).padStart(2, "0")}-${String(day.getDate()).padStart(2, "0")}`;
};

/** The local midnight of a `YYYY-MM-DD` day; null when the text is no such day. */
export function dayOfIso(text: string): number | null {
  const m = /^(\d{4})-(\d\d)-(\d\d)$/.exec(text);
  if (!m) return null;
  const day = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]));
  return isoDay(day.getTime()) === text ? day.getTime() : null;
}

/**
 * The tokens of a PR per 100 changed lines, counting only `station` when one is picked; null when the PR spent
 * nothing there (or changed no line), so it has no place on the chart.
 */
export function prValue(pr: MergedPullRequest, station: string | null): number | null {
  const tokens = station === null ? Object.values(pr.tokens).reduce((sum, n) => sum + n, 0) : (pr.tokens[station] ?? 0);
  return tokens > 0 && pr.changedLines > 0 ? (tokens * 100) / pr.changedLines : null;
}

/**
 * The median of the values with each weighed by its weight: walking up the values from the lowest and adding their
 * weights, the value at which the sum first reaches half the total weight. Null for no weight.
 */
export function weightedMedian(points: { value: number; weight: number }[]): number | null {
  const sorted = points.filter((p) => p.weight > 0).sort((a, b) => a.value - b.value);
  const total = sorted.reduce((sum, p) => sum + p.weight, 0);
  if (total === 0) return null;
  let below = 0;
  for (const point of sorted) {
    below += point.weight;
    if (below >= total / 2) return point.value;
  }
  return sorted[sorted.length - 1]!.value;
}

/** A PR on the chart: its value, and its day as a fraction (the day it merged plus its place among that day's merges). */
export interface UsagePoint {
  pr: MergedPullRequest;
  value: number;
  /** Days since the period's first day: 0.5 is the middle of the first day. */
  x: number;
}

/** The median with each value counted once: the middle value, or the mean of the middle two; null for no values. */
export function median(values: number[]): number | null {
  if (values.length === 0) return null;
  const sorted = [...values].sort((a, b) => a - b);
  const mid = sorted.length >> 1;
  return sorted.length % 2 === 1 ? sorted[mid]! : (sorted[mid - 1]! + sorted[mid]!) / 2;
}

/**
 * The tokens of PRs per 100 lines taken together: their tokens (for the filter's station) × 100 ÷ their changed lines,
 * PRs under `MIN_LINES` left out. Null when no line is left.
 */
export function usageRatio(points: UsagePoint[]): number | null {
  const counted = points.filter((p) => p.pr.changedLines >= MIN_LINES);
  const lines = counted.reduce((sum, p) => sum + p.pr.changedLines, 0);
  if (lines === 0) return null;
  const tokens = counted.reduce((sum, p) => sum + (p.value * p.pr.changedLines) / 100, 0);
  return (tokens * 100) / lines;
}

function trendValue(points: UsagePoint[], line: MetricsLine): number | null {
  if (line === "ratio") return usageRatio(points);
  if (line === "weighted-median") return usageMedian(points);
  return median(points.filter((p) => p.pr.changedLines >= MIN_LINES).map((p) => p.value));
}

/** The headline median of PRs: tokens per 100 lines, each PR weighed by its lines, PRs under `MIN_LINES` left out. */
function usageMedian(points: UsagePoint[]): number | null {
  return weightedMedian(points.filter((p) => p.pr.changedLines >= MIN_LINES).map((p) => ({ value: p.value, weight: p.pr.changedLines })));
}

/** The period as its first and last day (local midnights) and its length in days. */
export interface UsageRange {
  /** The period actually drawn: the route's period, or the last 2 weeks when that period could not be used. */
  period: string;
  first: number;
  last: number;
  days: number;
}

/** Whether a day lies inside the history: from the day of the oldest merge to today. Without merges no day does. */
export function inHistory(day: number, now: number, history: MergedPullRequest[]): boolean {
  const oldest = history.reduce((min, pr) => Math.min(min, pr.mergedAt), Infinity);
  return Number.isFinite(oldest) && day >= dayStart(oldest) && day <= dayStart(now);
}

/**
 * The range a period names: a preset ends today; `YYYY-MM-DD..YYYY-MM-DD` is taken when it runs forward inside the
 * history. Anything else is the last 2 weeks.
 */
export function usageRange(period: string, now: number, history: MergedPullRequest[]): UsageRange {
  const today = dayStart(now);
  const preset = PRESETS.find((p) => p.key === period) ?? PRESETS.find((p) => p.key === DEFAULT_PERIOD)!;
  const fallback = { period: preset.key, first: dayStart(today, 1 - preset.days), last: today, days: preset.days };
  const m = /^(\d{4}-\d\d-\d\d)\.\.(\d{4}-\d\d-\d\d)$/.exec(period);
  if (!m) return fallback;
  const first = dayOfIso(m[1]!);
  const last = dayOfIso(m[2]!);
  if (first === null || last === null || first > last || !inHistory(first, now, history) || !inHistory(last, now, history)) return fallback;
  return { period, first, last, days: daysBetween(first, last) + 1 };
}

/** The period as a route value: a preset's key, else the range as `YYYY-MM-DD..YYYY-MM-DD`. */
export function rangeKey(first: number, last: number): string {
  return `${isoDay(first)}..${isoDay(last)}`;
}

/** "10 Nov – 23 Nov". */
export function rangeLabel(range: UsageRange): string {
  return `${shortDay(range.first)} – ${shortDay(range.last)}`;
}

/** A day as `YYYY-MM-DD`, as day test ids and range keys write it. */
export const dayKey = isoDay;

/** The month of a day as `YYYY-MM`. */
function monthOf(ms: number): string {
  return isoDay(ms).slice(0, 7);
}

const monthStart = (month: string) => new Date(Number(month.slice(0, 4)), Number(month.slice(5, 7)) - 1, 1);

/** The month `by` months after `month` (before, when negative). */
export function shiftMonth(month: string, by: number): string {
  const start = monthStart(month);
  return monthOf(new Date(start.getFullYear(), start.getMonth() + by, 1).getTime());
}

/** "November 2026". */
export function monthTitle(month: string): string {
  const start = monthStart(month);
  return `${LONG_MONTHS[start.getMonth()]} ${start.getFullYear()}`;
}

/** The weeks of a month, Monday first, as local midnights; the first week holds a null for each weekday before the 1st. */
export function monthWeeks(month: string): (number | null)[][] {
  const start = monthStart(month);
  const cells: (number | null)[] = Array.from({ length: (start.getDay() + 6) % 7 }, () => null);
  for (let date = 1; new Date(start.getFullYear(), start.getMonth(), date).getMonth() === start.getMonth(); date++) {
    cells.push(new Date(start.getFullYear(), start.getMonth(), date).getTime());
  }
  const weeks: (number | null)[][] = [];
  for (let i = 0; i < cells.length; i += 7) weeks.push(cells.slice(i, i + 7));
  return weeks;
}

/** The two months the period menu's calendar shows, and whether ‹ and › may move them. */
export interface CalendarMonths {
  left: string;
  right: string;
  canPrev: boolean;
  canNext: boolean;
}

/**
 * The calendar's months: `month` (else the month of the period's last day) on the right and the one before on the
 * left, kept so the right is not past today's month and the left not before the oldest merge's when it can be helped.
 */
export function calendarMonths(range: UsageRange, month: string | null, now: number, history: MergedPullRequest[]): CalendarMonths {
  const latest = monthOf(now);
  const oldest = history.length === 0 ? null : monthOf(history.reduce((min, pr) => Math.min(min, pr.mergedAt), Infinity));
  let right = month ?? monthOf(range.last);
  if (oldest !== null && right <= oldest) right = shiftMonth(oldest, 1);
  if (right > latest) right = latest;
  const left = shiftMonth(right, -1);
  return { left, right, canPrev: oldest !== null && left > oldest, canNext: right < latest };
}

/** What the page narrows the PRs to: a floor key and a station name, null for all. */
export interface UsageFilter {
  floor: string | null;
  station: string | null;
}

/**
 * The PRs merged from `from` up to the end of `last`, on the filter's floor and with a value for its station, placed
 * across their day in merge order. The place counts every PR merged that day, so a filter never moves a dot.
 */
export function usagePoints(prs: MergedPullRequest[], filter: UsageFilter, first: number, last: number, origin = first): UsagePoint[] {
  const end = dayStart(last, 1);
  const byDay = new Map<number, MergedPullRequest[]>();
  for (const pr of [...prs].sort((a, b) => a.mergedAt - b.mergedAt || a.number - b.number)) {
    const day = dayStart(pr.mergedAt);
    byDay.set(day, [...(byDay.get(day) ?? []), pr]);
  }
  const points: UsagePoint[] = [];
  for (const [day, merged] of byDay) {
    if (day < first || day >= end) continue;
    merged.forEach((pr, i) => {
      if (filter.floor !== null && pr.floor !== filter.floor) return;
      const value = prValue(pr, filter.station);
      if (value !== null) points.push({ pr, value, x: daysBetween(origin, day) + (i + 0.5) / merged.length });
    });
  }
  return points;
}

export interface UsageSummary {
  range: UsageRange;
  /** The period's PRs, dots on the chart. */
  points: UsagePoint[];
  median: number | null;
  /** The median of the same number of days just before the period; null when there is nothing to compare with. */
  before: number | null;
  /** The change from `before` in whole percent; null without both medians. */
  change: number | null;
  /** The trend line from the period's left edge to its right edge, as [x in days, value]; empty when the line is off. */
  trend: [number, number][];
}

/** Everything the Metrics page draws for the filter and period. */
export function usageSummary(
  prs: MergedPullRequest[],
  filter: UsageFilter,
  period: string,
  now: number,
  line: MetricsLine,
  window: MetricsWindow = DEFAULT_WINDOW,
): UsageSummary {
  const range = usageRange(period, now, prs);
  const points = usagePoints(prs, filter, range.first, range.last);
  const median = usageMedian(points);
  const before = usageMedian(usagePoints(prs, filter, dayStart(range.first, -range.days), dayStart(range.first, -1)));
  const change = median !== null && before !== null ? Math.round((median / before - 1) * 100) : null;
  const around = usagePoints(prs, filter, dayStart(range.first, -window), range.last, range.first);
  const trend: [number, number][] = [];
  // Sampled every quarter day; each sample is drawn from the window's days up to it, PRs before the period included.
  for (let x = 0; line !== "off" && x <= range.days + 0.001; x += 0.25) {
    const m = trendValue(around.filter((p) => p.x > x - window && p.x <= x), line);
    if (m !== null) trend.push([Math.min(x, range.days - 0.001), m]);
  }
  return { range, points, median, before, change, trend };
}

/** Per floor key, and `""` for all floors, the period's PRs that have a value for the station. */
export function floorCounts(prs: MergedPullRequest[], station: string | null, range: UsageRange, floors: string[]): Record<string, number> {
  const counts: Record<string, number> = { "": usagePoints(prs, { floor: null, station }, range.first, range.last).length };
  for (const key of floors) counts[key] = usagePoints(prs, { floor: key, station }, range.first, range.last).length;
  return counts;
}

/**
 * The stations that spent tokens on any PR, in route order: the stations of the floor with the longest route first,
 * then those only other floors have, in theirs.
 */
export function spendingStations(prs: MergedPullRequest[], floors: { stations: StationInfo[] }[]): StationInfo[] {
  const spent = new Set(prs.flatMap((pr) => Object.keys(pr.tokens).filter((name) => (pr.tokens[name] ?? 0) > 0)));
  const ordered = [...floors].sort((a, b) => b.stations.length - a.stations.length);
  const menu: StationInfo[] = [];
  for (const floor of ordered) {
    for (const station of floor.stations) {
      if (spent.has(station.name) && !menu.some((s) => s.name === station.name)) menu.push(station);
    }
  }
  return menu;
}

/** Tokens as the page writes them: "86k", "4.5k", "1.2M". */
export function tokensLabel(tokens: number): string {
  const k = tokens / 1000;
  if (k >= 1000) return `${(k / 1000).toFixed(1).replace(/\.0$/, "")}M`;
  if (k < 10) return `${k.toFixed(1).replace(/\.0$/, "")}k`;
  return `${Math.round(k)}k`;
}

const TICK_STEPS_K = [1, 2.5, 5, 10, 25, 50, 100, 200, 400, 800, 1600, 3200, 6400, 12800, 25600, 51200];

export interface ChartScale {
  min: number;
  max: number;
  ticks: number[];
}

/** The values the y axis is scaled to: the PRs of `MIN_LINES` lines or more, else every PR so the rings still fit. */
export function scaleValues(points: UsagePoint[]): number[] {
  const counted = points.filter((p) => p.pr.changedLines >= MIN_LINES);
  return (counted.length > 0 ? counted : points).map((p) => p.value);
}

/** The log scale's bounds around the values, and its gridlines (every other one past six). */
export function logScale(values: number[]): ChartScale {
  const min = Math.min(...values) / 1.4;
  const max = Math.max(...values) * 1.4;
  let ticks = TICK_STEPS_K.map((k) => k * 1000).filter((t) => t >= min && t <= max);
  if (ticks.length > 6) ticks = ticks.filter((_, i) => i % 2 === ticks.length % 2);
  return { min, max, ticks };
}

const LINEAR_STEPS_K = [1, 2, 2.5, 5, 10, 20, 25, 50, 100, 200, 250, 500, 1000];

/**
 * The linear scale from 0 to the first multiple of its step at or above the highest value, with a gridline every step.
 * The step is the smallest round one that needs at most six steps, else 1000k.
 */
export function linearScale(values: number[]): ChartScale {
  const top = Math.max(...values);
  const step = (LINEAR_STEPS_K.find((k) => top / (k * 1000) <= 6) ?? LINEAR_STEPS_K[LINEAR_STEPS_K.length - 1]!) * 1000;
  const steps = Math.max(1, Math.ceil(top / step));
  return { min: 0, max: steps * step, ticks: Array.from({ length: steps + 1 }, (_, i) => i * step) };
}

/** The days the x axis names, counted back from the last: every day (up to 7), every second (16), fifth (31) or tenth. */
export function axisDays(days: number): number[] {
  const step = days <= 7 ? 1 : days <= 16 ? 2 : days <= 31 ? 5 : 10;
  const out: number[] = [];
  for (let d = days - 1; d >= 0; d -= step) out.push(d);
  return out;
}

export type MetricsMenu = "floor" | "station" | "period" | "line" | "window";

export type MetricsScale = "linear" | "log";

export type MetricsSmall = "show" | "hide";

/** The trend line: tokens per 100 lines of the window's PRs together, their median weighted by lines, or plain. */
export type MetricsLine = "ratio" | "weighted-median" | "median" | "off";

/**
 * The state of `#metrics[/floor=key][/station=name][/period=7d|14d|30d|YYYY-MM-DD..YYYY-MM-DD][/scale=log][/small=hide]`
 * `[/line=weighted-median|median|off][/window=1|7][/<menu>-menu][/month=YYYY-MM][/start=YYYY-MM-DD][/hover=<n>]`.
 */
export interface MetricsRoute {
  floor: string | null;
  station: string | null;
  /** A preset's key or a range; `usageRange` decides what it shows. */
  period: string;
  menu: MetricsMenu | null;
  scale: MetricsScale;
  /** Whether the chart draws the PRs under `MIN_LINES` lines. */
  small: MetricsSmall;
  line: MetricsLine;
  window: MetricsWindow;
  /** The period menu calendar's right-hand month as `YYYY-MM`; null for the month of the period's last day. */
  month: string | null;
  /** The calendar's first clicked day as `YYYY-MM-DD` while it waits for the last; null when none is clicked. */
  start: string | null;
  /** The PR whose card is open when the page loads; the page reads it but never writes a hovered PR here itself. */
  hover: number | null;
}

export const METRICS_START: MetricsRoute = { floor: null, station: null, period: DEFAULT_PERIOD, menu: null, scale: "linear", small: "show", line: "ratio", window: DEFAULT_WINDOW, month: null, start: null, hover: null };

function decoded(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

/** The route of a `#metrics` hash; null for a hash of another page. */
export function metricsRouteFromHash(hash: string): MetricsRoute | null {
  const segments = hash.split(/[/?]/);
  if (segments[0] !== "#metrics") return null;
  const value = (name: string) => segments.find((part) => part.startsWith(`${name}=`))?.slice(name.length + 1);
  const floor = value("floor");
  const station = value("station");
  const month = value("month");
  const start = value("start");
  const hover = value("hover");
  let menu: MetricsMenu | null = null;
  if (segments.includes("floor-menu")) menu = "floor";
  else if (segments.includes("station-menu")) menu = "station";
  else if (segments.includes("period-menu")) menu = "period";
  else if (segments.includes("line-menu")) menu = "line";
  else if (segments.includes("window-menu")) menu = "window";
  const line = value("line");
  const days = value("window");
  return {
    floor: floor ? decoded(floor) : null,
    station: station ? decoded(station) : null,
    period: value("period") ?? DEFAULT_PERIOD,
    menu,
    scale: value("scale") === "log" ? "log" : "linear",
    small: value("small") === "hide" ? "hide" : "show",
    line: line === "weighted-median" || line === "median" || line === "off" ? line : "ratio",
    window: days === "1" ? 1 : days === "7" ? 7 : DEFAULT_WINDOW,
    month: month !== undefined && /^\d{4}-(0[1-9]|1[0-2])$/.test(month) ? month : null,
    start: start !== undefined && dayOfIso(start) !== null ? start : null,
    hover: hover !== undefined && /^[1-9]\d*$/.test(hover) ? Number(hover) : null,
  };
}

/**
 * The hash of a route; the default period, the linear scale, shown small PRs, the ratio line, the 3-day window, empty
 * filters and an unset month, start and hover are left out, so the clean page is `#metrics`.
 */
export function metricsHash(route: MetricsRoute): string {
  const segments = ["#metrics"];
  if (route.floor !== null) segments.push(`floor=${encodeURIComponent(route.floor)}`);
  if (route.station !== null) segments.push(`station=${encodeURIComponent(route.station)}`);
  if (route.period !== DEFAULT_PERIOD) segments.push(`period=${route.period}`);
  if (route.scale === "log") segments.push("scale=log");
  if (route.small === "hide") segments.push("small=hide");
  if (route.line !== "ratio") segments.push(`line=${route.line}`);
  if (route.window !== DEFAULT_WINDOW) segments.push(`window=${route.window}`);
  if (route.menu !== null) segments.push(`${route.menu}-menu`);
  if (route.month !== null) segments.push(`month=${route.month}`);
  if (route.start !== null) segments.push(`start=${route.start}`);
  if (route.hover !== null) segments.push(`hover=${route.hover}`);
  return segments.join("/");
}

/** The factories with their station names in route order, and every merged PR, oldest first. */
export interface Usage {
  factories: UsageFactoryWire[];
  pullRequests: MergedPullRequest[];
}

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null;
const isString = (value: unknown): value is string => typeof value === "string";
const isNumber = (value: unknown): value is number => typeof value === "number" && Number.isFinite(value);
const isNullOr = (value: unknown, is: (v: unknown) => boolean) => value === null || is(value);

function isFactoryWire(value: unknown): value is UsageFactoryWire {
  return isObject(value) && isString(value['key']) && isString(value['name']) && isString(value['letter']) && Array.isArray(value['stations']) && value['stations'].every(isString);
}

function isPullRequestWire(value: unknown): value is MergedPullRequestWire {
  return (
    isObject(value) &&
    isString(value['repo']) &&
    isNumber(value['number']) &&
    isNullOr(value['ref'], isString) &&
    isString(value['title']) &&
    isNullOr(value['factory'], isString) &&
    isString(value['mergedAt']) &&
    isNumber(value['changedLines']) &&
    isObject(value['tokens']) &&
    !Array.isArray(value['tokens']) &&
    Object.values(value['tokens']).every(isNumber)
  );
}

/** The answer of `GET /api/usage` with each PR's `factory` as `floor` and `mergedAt` as epoch milliseconds; null when any part is not of that shape. */
export function toUsage(body: unknown): Usage | null {
  if (!isObject(body)) return null;
  const { factories, pullRequests: wirePullRequests } = body;
  if (!Array.isArray(factories) || !Array.isArray(wirePullRequests)) return null;
  if (!factories.every(isFactoryWire) || !wirePullRequests.every(isPullRequestWire)) return null;
  const pullRequests = wirePullRequests.map(({ factory, mergedAt, ...pr }) => ({ ...pr, floor: factory, mergedAt: Date.parse(mergedAt) }));
  if (pullRequests.some((pr) => Number.isNaN(pr.mergedAt))) return null;
  return { factories, pullRequests };
}

/** The usage once it has loaded, or whether its first load is still waiting or failed. */
export type LoadedUsage = { state: "loaded"; usage: Usage } | { state: Exclude<LoadState, "loaded"> };

// Loads the usage each time `active` turns true (the page is opened); a refused or unreadable answer keeps the usage
// there was. While the page is open and no usage has loaded, it asks again every POLL_INTERVAL_MS.
export function useUsage(active: boolean, api: Api): LoadedUsage {
  const [loaded, setLoaded] = useState<LoadedUsage>({ state: "loading" });
  const hasUsage = useRef(false);

  useEffect(() => {
    if (!active) return;
    let stopped = false;
    let retry: ReturnType<typeof setTimeout> | undefined;
    const failed = () => {
      if (stopped || hasUsage.current) return;
      setLoaded({ state: "failed" });
      retry = setTimeout(attempt, POLL_INTERVAL_MS);
    };
    const attempt = () =>
      void api.getUsage().then((result) => {
        if (stopped) return;
        if (result.kind !== "ok") {
          failed();
          return;
        }
        hasUsage.current = true;
        setLoaded({ state: "loaded", usage: result.usage });
      }, failed);
    attempt();
    return () => {
      stopped = true;
      clearTimeout(retry);
    };
  }, [active, api]);

  return loaded;
}
