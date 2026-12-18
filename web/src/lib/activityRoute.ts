import type { ActivityKind } from "../types";

/** How far back the Activity page looks: one bar per hour (24h), day (7d, 14d, 30d), week (90d) or month (max). */
export type Period = "24h" | "7d" | "14d" | "30d" | "90d" | "max";

export const PERIODS: { key: Period; button: string; words: string }[] = [
  { key: "24h", button: "24h", words: "Last 24 hours" },
  { key: "7d", button: "7d", words: "Last 7 days" },
  { key: "14d", button: "14d", words: "Last 2 weeks" },
  { key: "30d", button: "30d", words: "Last 30 days" },
  { key: "90d", button: "90d", words: "Last 90 days" },
  { key: "max", button: "Max", words: "Everything" },
];

export const DEFAULT_PERIOD: Period = "14d";

/** The kinds in menu order. */
export const ACTIVITY_KINDS: ActivityKind[] = ["merged", "moved", "need", "fail"];

export type ActivityMenu = "factory" | "event" | "period";

/** The state of `#activity[/q=text][/factory=a,b][/event=merged,fail][/period=7d][/factory-menu|/event-menu|/period-menu]`. */
export interface ActivityRoute {
  q: string;
  /** Factory keys in the order they were picked; empty keeps every factory. */
  factories: string[];
  /** Kinds in the order they were picked; empty keeps every kind. */
  events: ActivityKind[];
  period: Period;
  menu: ActivityMenu | null;
}

/** The plain `#activity` page: no search, every factory and kind, the last 2 weeks, every menu closed. */
export const ACTIVITY_START: ActivityRoute = { q: "", factories: [], events: [], period: DEFAULT_PERIOD, menu: null };

const MENUS: ActivityMenu[] = ["factory", "event", "period"];

const isKind = (value: string): value is ActivityKind => ACTIVITY_KINDS.some((kind) => kind === value);

function decoded(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

/** The route of an `#activity` hash; null for a hash of another page. Unknown values fall back to the defaults. */
export function activityRouteFromHash(hash: string): ActivityRoute | null {
  const segments = hash.split(/[/?]/);
  if (segments[0] !== "#activity") return null;
  const value = (name: string) => segments.find((part) => part.startsWith(`${name}=`))?.slice(name.length + 1);
  const list = (name: string) => [...new Set((value(name) ?? "").split(",").filter((part) => part !== "").map(decoded))];
  return {
    q: decoded(value("q") ?? ""),
    factories: list("factory"),
    events: list("event").filter(isKind),
    period: PERIODS.find((p) => p.key === value("period"))?.key ?? DEFAULT_PERIOD,
    menu: MENUS.find((menu) => segments.includes(`${menu}-menu`)) ?? null,
  };
}

/** The hash of a route; the defaults are left out, so the clean page is `#activity`. */
export function activityHash(route: ActivityRoute): string {
  const segments = ["#activity"];
  if (route.q !== "") segments.push(`q=${encodeURIComponent(route.q)}`);
  if (route.factories.length > 0) segments.push(`factory=${route.factories.map(encodeURIComponent).join(",")}`);
  if (route.events.length > 0) segments.push(`event=${route.events.join(",")}`);
  if (route.period !== DEFAULT_PERIOD) segments.push(`period=${route.period}`);
  if (route.menu !== null) segments.push(`${route.menu}-menu`);
  return segments.join("/");
}
