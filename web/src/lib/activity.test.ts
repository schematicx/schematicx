import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createApi } from "../api";
import type { ActivityEvent as ActivityEventWire } from "../types";
import {
  ACTIVITY_START,
  activityEvent,
  activityBuckets,
  activityHash,
  activityRouteFromHash,
  eventLinks,
  filterEvents,
  menuCounts,
  PERIODS,
  pickedLabel,
  timeOfDay,
  useActivity,
  type ActivityEvent,
  type ActivityFilter,
  type ActivityRoute,
} from "./activity";
import { settle } from "../test/settle";
import { POLL_INTERVAL_MS } from "./useAnswer";

// Mon 23 Nov 2026, 14:40 in the browser's local time.
const NOW = new Date(2026, 10, 23, 14, 40).getTime();
const at = (day: number, hour: number, minute = 0) => new Date(2026, 10, day, hour, minute).getTime();

const event = (time: number, patch: Partial<ActivityEvent> = {}): ActivityEvent => ({
  at: time, kind: "moved", workItem: "t1", ref: "C-1", repo: "o/r", number: 1, title: "Ticket", factory: "core", text: "moved from build to review", ...patch,
});

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });

// The event as `GET /api/activity` sends it: `at` in RFC 3339, the work item named by its ref.
const wire = (event: ActivityEvent): ActivityEventWire => ({
  at: new Date(event.at).toISOString(),
  kind: event.kind,
  workItem: event.ref,
  factory: event.factory,
  repo: event.repo,
  ...(event.number === undefined ? {} : { issueNumber: event.number }),
  title: event.title,
  text: event.text,
});

const answer = (events: ActivityEvent[]) => json({ events: events.map(wire), more: false });

describe("timeOfDay", () => {
  it("Given a moment at 09:05 local time When formatted Then it reads 09:05", () => {
    // Given
    const moment = at(23, 9, 5);

    // When
    const text = timeOfDay(moment);

    // Then
    expect(text).toBe("09:05");
  });
});

describe("activityBuckets over 24h", () => {
  it("Given no events When bucketed by 24h Then there are 24 hour bars of today labelled 00 to 23 with only 14:00 marked now", () => {
    // Given
    const events: ActivityEvent[] = [];

    // When
    const { bars } = activityBuckets(events, "24h", NOW);

    // Then
    expect(bars).toHaveLength(24);
    expect(bars[0]!.start).toBe(at(23, 0));
    expect(bars[23]!.end).toBe(at(24, 0));
    expect(bars.map((b) => b.label)).toEqual(Array.from({ length: 24 }, (_, h) => String(h).padStart(2, "0")));
    expect(bars.map((b) => b.now)).toEqual(Array.from({ length: 24 }, (_, h) => h === 14));
  });

  it("Given events at 13:59, exactly 14:00 and 23:59 yesterday When bucketed by 24h Then 13:59 is in the 13:00 bar, 14:00 in the 14:00 bar and yesterday nowhere", () => {
    // Given
    const events = [event(at(23, 13, 59), { workItem: "before" }), event(at(23, 14, 0), { workItem: "on" }), event(at(22, 23, 59), { workItem: "yesterday" })];

    // When
    const result = activityBuckets(events, "24h", NOW);

    // Then
    expect(result.bars[13]!.events.map((e) => e.workItem)).toEqual(["before"]);
    expect(result.bars[14]!.events.map((e) => e.workItem)).toEqual(["on"]);
    expect(result.events.map((e) => e.workItem)).toEqual(["on", "before"]);
  });
});

describe("activityBuckets over days", () => {
  it("Given no events When bucketed by 14d Then there are 14 day bars from Tuesday 10 Nov to today, only the last marked now", () => {
    // Given
    const events: ActivityEvent[] = [];

    // When
    const { bars } = activityBuckets(events, "14d", NOW);

    // Then
    expect(bars).toHaveLength(14);
    expect(bars[0]!.start).toBe(at(10, 0));
    expect(bars[13]!.start).toBe(at(23, 0));
    expect(bars.map((b) => b.label)).toEqual(["Tue", "Wed", "Thu", "Fri", "Sat", "Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun", "Mon"]);
    expect(bars.map((b) => b.now)).toEqual([...Array<boolean>(13).fill(false), true]);
  });

  it("Given no events When bucketed by 7d Then there are 7 day bars from Tuesday 17 Nov to today", () => {
    // Given
    const events: ActivityEvent[] = [];

    // When
    const { bars } = activityBuckets(events, "7d", NOW);

    // Then
    expect(bars.map((b) => b.start)).toEqual([17, 18, 19, 20, 21, 22, 23].map((day) => at(day, 0)));
    expect(bars.map((b) => b.label)).toEqual(["Tue", "Wed", "Thu", "Fri", "Sat", "Sun", "Mon"]);
  });

  it("Given no events When bucketed by 30d Then there are 30 day bars from 25 Oct with a date under every fifth counted back from today", () => {
    // Given
    const events: ActivityEvent[] = [];

    // When
    const { bars } = activityBuckets(events, "30d", NOW);

    // Then
    expect(bars).toHaveLength(30);
    expect(bars[0]!.start).toBe(new Date(2026, 9, 25).getTime());
    const labelled = bars.flatMap((b, i) => (b.label === "" ? [] : [[i, b.label]]));
    expect(labelled).toEqual([[4, "29"], [9, "3"], [14, "8"], [19, "13"], [24, "18"], [29, "23"]]);
    expect(bars[29]!.now).toBe(true);
  });

  it("Given an event 15 days old and one at the start of the first day When bucketed by 14d Then only the second is in the list and the bars", () => {
    // Given
    const old = event(at(8, 12), { workItem: "old" });
    const first = event(at(10, 0), { workItem: "first" });

    // When
    const result = activityBuckets([old, first], "14d", NOW);

    // Then
    expect(result.events.map((e) => e.workItem)).toEqual(["first"]);
    expect(result.bars.flatMap((b) => b.events).map((e) => e.workItem)).toEqual(["first"]);
    expect(result.bars[0]!.events.map((e) => e.workItem)).toEqual(["first"]);
  });

  it("Given events today, yesterday and on Saturday When bucketed by 14d Then the days read Today, Yesterday, Sat 21 Nov newest first with their events", () => {
    // Given
    const events = [event(at(21, 10), { workItem: "sat" }), event(at(23, 9), { workItem: "today-early" }), event(at(22, 18), { workItem: "yesterday" }), event(at(23, 14), { workItem: "today-late" })];

    // When
    const { days } = activityBuckets(events, "14d", NOW);

    // Then
    expect(days.map((d) => d.label)).toEqual(["Today", "Yesterday", "Sat 21 Nov"]);
    expect(days.map((d) => d.events.map((e) => e.workItem))).toEqual([["today-late", "today-early"], ["yesterday"], ["sat"]]);
  });

  it("Given events spread over the period When bucketed by 14d Then each bar holds exactly the events of its day group", () => {
    // Given
    const events = [event(at(23, 8)), event(at(23, 13)), event(at(22, 0, 0)), event(at(22, 23, 59)), event(at(15, 12)), event(at(11, 7))];

    // When
    const { bars, days } = activityBuckets(events, "14d", NOW);

    // Then
    const nonEmpty = bars.filter((b) => b.events.length > 0).reverse();
    expect(nonEmpty.map((b) => b.events)).toEqual(days.map((d) => d.events));
    expect(bars.reduce((sum, b) => sum + b.events.length, 0)).toBe(6);
  });
});

describe("activityBuckets over weeks", () => {
  it("Given no events When bucketed by 90d Then there are 13 week bars each starting on a Tuesday, every other one labelled with that day counted back from this week, the last holding today", () => {
    // Given
    const events: ActivityEvent[] = [];

    // When
    const { bars } = activityBuckets(events, "90d", NOW);

    // Then
    expect(bars.map((b) => b.label)).toEqual(["Aug 25", "", "Sep 8", "", "Sep 22", "", "Oct 6", "", "Oct 20", "", "Nov 3", "", "Nov 17"]);
    expect(bars[0]!.start).toBe(new Date(2026, 7, 25).getTime());
    expect(bars[12]!.start).toBe(at(17, 0));
    expect(bars[12]!.end).toBe(at(24, 0));
    expect(bars.map((b) => b.now)).toEqual([...Array<boolean>(12).fill(false), true]);
  });

  it("Given events at Monday 16 Nov 23:59 and exactly Tuesday 17 Nov 00:00 When bucketed by 90d Then the first is in the second-last week and the second in the last", () => {
    // Given
    const events = [event(at(16, 23, 59), { workItem: "monday" }), event(at(17, 0, 0), { workItem: "tuesday" })];

    // When
    const { bars } = activityBuckets(events, "90d", NOW);

    // Then
    expect(bars[11]!.events.map((e) => e.workItem)).toEqual(["monday"]);
    expect(bars[12]!.events.map((e) => e.workItem)).toEqual(["tuesday"]);
  });
});

describe("activityBuckets over months", () => {
  it("Given a first event on 15 June When bucketed by max Then there is one bar per month from June to November with only November marked now", () => {
    // Given
    const events = [event(new Date(2026, 5, 15, 9).getTime()), event(at(23, 9))];

    // When
    const { bars } = activityBuckets(events, "max", NOW);

    // Then
    expect(bars.map((b) => b.label)).toEqual(["Jun", "Jul", "Aug", "Sep", "Oct", "Nov"]);
    expect(bars[0]!.start).toBe(new Date(2026, 5, 1).getTime());
    expect(bars.map((b) => b.now)).toEqual([false, false, false, false, false, true]);
  });

  it("Given events at 30 Sep 23:59 and exactly 1 Oct 00:00 When bucketed by max Then the first is in September's bar and the second in October's", () => {
    // Given
    const events = [event(new Date(2026, 8, 30, 23, 59).getTime(), { workItem: "sep" }), event(new Date(2026, 9, 1).getTime(), { workItem: "oct" })];

    // When
    const { bars } = activityBuckets(events, "max", NOW);

    // Then
    expect(bars.map((b) => b.label)).toEqual(["Sep", "Oct", "Nov"]);
    expect(bars[0]!.events.map((e) => e.workItem)).toEqual(["sep"]);
    expect(bars[1]!.events.map((e) => e.workItem)).toEqual(["oct"]);
  });

  it("Given no events When bucketed by max Then there is one bar for this month marked now", () => {
    // Given
    const events: ActivityEvent[] = [];

    // When
    const { bars } = activityBuckets(events, "max", NOW);

    // Then
    expect(bars.map((b) => [b.label, b.now])).toEqual([["Nov", true]]);
  });
});

describe("activityBuckets for every period", () => {
  // One event every 7 hours for 300 days before NOW, so each period has events on its edges and beyond.
  const spread = Array.from({ length: Math.floor((300 * 24) / 7) }, (_, i) => event(NOW - i * 7 * 3_600_000, { workItem: `e${i}` }));

  it.each(PERIODS.map((p) => p.key))("Given events over 300 days When bucketed by %s Then each bar counts exactly the source events in its range", (period) => {
    // Given
    const source = spread;

    // When
    const { bars, events } = activityBuckets(source, period, NOW);

    // Then
    for (const bar of bars) {
      expect(bar.events.length).toBe(source.filter((e) => e.at >= bar.start && e.at < bar.end).length);
    }
    expect(bars.slice(1).map((b) => b.start)).toEqual(bars.slice(0, -1).map((b) => b.end));
    expect(events.length).toBe(source.filter((e) => e.at >= bars[0]!.start && e.at < bars[bars.length - 1]!.end).length);
  });
});

describe("activityBuckets list limit", () => {
  const hourly = (n: number) => Array.from({ length: n }, (_, i) => event(NOW - i * 3_600_000, { workItem: `e${i}` }));

  it("Given 200 events in the period When bucketed Then the days hold the newest 150 and 50 are older", () => {
    // Given
    const events = hourly(200);

    // When
    const result = activityBuckets(events, "14d", NOW);

    // Then
    const listed = result.days.flatMap((d) => d.events);
    expect(listed).toHaveLength(150);
    expect(listed.map((e) => e.workItem)).toEqual(events.slice(0, 150).map((e) => e.workItem));
    expect(result.older).toBe(50);
    expect(result.bars.reduce((sum, b) => sum + b.events.length, 0)).toBe(200);
  });

  it("Given 150 events in the period When bucketed Then every one is listed and none is older", () => {
    // Given
    const events = hourly(150);

    // When
    const result = activityBuckets(events, "14d", NOW);

    // Then
    expect(result.days.flatMap((d) => d.events)).toHaveLength(150);
    expect(result.older).toBe(0);
  });
});

const filter = (patch: Partial<ActivityFilter> = {}): ActivityFilter => ({ period: "14d", floors: [], kinds: [], q: "", ...patch });

// 1 Nov is outside the 14 days from 10 Nov and inside the 30 days from 25 Oct.
const MIXED = [
  event(at(23, 10), { workItem: "bugs-fail", factory: "bugs", kind: "fail" }),
  event(at(22, 10), { workItem: "bugs-need", factory: "bugs", kind: "need" }),
  event(at(21, 10), { workItem: "bugs-merged", factory: "bugs", kind: "merged" }),
  event(at(20, 10), { workItem: "core-fail", factory: "core", kind: "fail" }),
  event(at(19, 10), { workItem: "core-moved", factory: "core", kind: "moved" }),
  event(at(1, 10), { workItem: "bugs-fail-old", factory: "bugs", kind: "fail" }),
];

describe("filterEvents", () => {
  it("Given events on two floors of every kind When filtered to bugs, failed or needs you over 14d Then only bugs' failed and needs-you events of the period remain, newest first", () => {
    // Given
    const chosen = filter({ floors: ["bugs"], kinds: ["fail", "need"] });

    // When
    const kept = filterEvents(MIXED, chosen, NOW);

    // Then
    expect(kept.map((e) => e.workItem)).toEqual(["bugs-fail", "bugs-need"]);
  });

  it("Given events with different titles When filtered by a search in another case Then only the matching title remains", () => {
    // Given
    const events = [event(at(23, 9), { workItem: "a", title: "Export invoices" }), event(at(23, 8), { workItem: "b", title: "Prorate seats" })];

    // When
    const kept = filterEvents(events, filter({ q: "INVOICE" }), NOW);

    // Then
    expect(kept.map((e) => e.workItem)).toEqual(["a"]);
  });

  it("Given events with different sentences When filtered by failed at build in capitals Then only the event whose sentence matches remains", () => {
    // Given
    const events = [event(at(23, 9), { workItem: "a", kind: "fail", text: "failed at build" }), event(at(23, 8), { workItem: "b", text: "moved from build to review" })];

    // When
    const kept = filterEvents(events, filter({ q: "FAILED AT BUILD" }), NOW);

    // Then
    expect(kept.map((e) => e.workItem)).toEqual(["a"]);
  });

  it("Given events of tickets 140, 14 and 40 When filtered by #140 Then every event of ticket 140 and only those remain", () => {
    // Given
    const events = [
      event(at(23, 9), { workItem: "140-a", number: 140, text: "moved from build to review" }),
      event(at(23, 8), { workItem: "14", number: 14 }),
      event(at(23, 7), { workItem: "140-b", number: 140, kind: "fail", text: "failed at build" }),
      event(at(23, 6), { workItem: "40", number: 40 }),
    ];

    // When
    const kept = filterEvents(events, filter({ q: "#140" }), NOW);

    // Then
    expect(kept.map((e) => e.workItem)).toEqual(["140-a", "140-b"]);
  });

  it("Given events of tickets 140 and 40 When filtered by #40 Then ticket 140, whose number only contains the digits, is left out", () => {
    // Given
    const events = [event(at(23, 9), { workItem: "140", number: 140 }), event(at(23, 8), { workItem: "40", number: 40 })];

    // When
    const kept = filterEvents(events, filter({ q: "#40" }), NOW);

    // Then
    expect(kept.map((e) => e.workItem)).toEqual(["40"]);
  });

  it("Given events of tickets 140, 14 and 41 When filtered by #14 Then 14 and 140 remain, as the design matches the reference as text", () => {
    // Given
    const events = [event(at(23, 9), { workItem: "140", number: 140 }), event(at(23, 8), { workItem: "14", number: 14 }), event(at(23, 7), { workItem: "41", number: 41 })];

    // When
    const kept = filterEvents(events, filter({ q: "#14" }), NOW);

    // Then
    expect(kept.map((e) => e.workItem)).toEqual(["140", "14"]);
  });

  it("Given floor, kind and period combined When the filtered events are bucketed Then each bar counts exactly the filtered events in its range and the bars sum to all of them", () => {
    // Given
    const chosen = filter({ period: "30d", floors: ["bugs"], kinds: ["fail", "merged"] });
    const kept = filterEvents(MIXED, chosen, NOW);

    // When
    const { bars, events } = activityBuckets(kept, chosen.period, NOW);

    // Then
    for (const bar of bars) {
      expect(bar.events.map((e) => e.workItem)).toEqual(kept.filter((e) => e.at >= bar.start && e.at < bar.end).map((e) => e.workItem));
    }
    expect(bars.reduce((sum, b) => sum + b.events.length, 0)).toBe(3);
    expect(events).toHaveLength(3);
  });
});

describe("menuCounts", () => {
  it("Given no floor picked and both floors picked When the floor counts are read Then they are the same, bugs 3 and core 2", () => {
    // Given
    const none = filter();
    const both = filter({ floors: ["bugs", "core"] });

    // When
    const counts = [menuCounts(MIXED, none, NOW).floors, menuCounts(MIXED, both, NOW).floors];

    // Then
    expect(counts).toEqual([{ bugs: 3, core: 2 }, { bugs: 3, core: 2 }]);
  });

  it("Given the kind Failed picked When the floor counts are read Then each floor counts only its failed events", () => {
    // Given
    const chosen = filter({ kinds: ["fail"] });

    // When
    const counts = menuCounts(MIXED, chosen, NOW);

    // Then
    expect(counts.floors).toEqual({ bugs: 1, core: 1 });
  });

  it("Given the period 30d When the floor counts are read Then bugs also counts its event of 1 Nov", () => {
    // Given
    const chosen = filter({ period: "30d" });

    // When
    const counts = menuCounts(MIXED, chosen, NOW);

    // Then
    expect(counts.floors).toEqual({ bugs: 4, core: 2 });
  });

  it("Given no kind picked and Failed picked When the kind counts are read Then they are the same", () => {
    // Given
    const none = filter();
    const failed = filter({ kinds: ["fail"] });

    // When
    const counts = [menuCounts(MIXED, none, NOW).kinds, menuCounts(MIXED, failed, NOW).kinds];

    // Then
    expect(counts).toEqual([
      { merged: 1, moved: 1, need: 1, fail: 2 },
      { merged: 1, moved: 1, need: 1, fail: 2 },
    ]);
  });

  it("Given a search matching one bugs title When the counts are read Then each menu still counts every event of the period", () => {
    // Given
    const events = [...MIXED.slice(0, 4), event(at(23, 11), { workItem: "bugs-invoices", factory: "bugs", kind: "need", title: "Export invoices" })];
    const chosen = filter({ q: "Invoices" });

    // When
    const counts = menuCounts(events, chosen, NOW);

    // Then
    expect(counts).toEqual({ floors: { bugs: 4, core: 1 }, kinds: { merged: 1, moved: 0, need: 2, fail: 2 } });
  });

  it("Given the floor bugs picked When the kind counts are read Then they count only bugs' events", () => {
    // Given
    const chosen = filter({ floors: ["bugs"] });

    // When
    const counts = menuCounts(MIXED, chosen, NOW);

    // Then
    expect(counts.kinds).toEqual({ merged: 1, moved: 0, need: 1, fail: 1 });
  });
});

describe("pickedLabel", () => {
  const cases: [string[], string][] = [
    [[], "All"],
    [["bugs"], "bugs"],
    [["bugs", "core"], "2 floors"],
  ];

  it.each(cases)("Given the picks %j When labelled Then the button reads %s", (names, expected) => {
    // When
    const label = pickedLabel(names, "floors");

    // Then
    expect(label).toBe(expected);
  });
});

describe("activityRouteFromHash", () => {
  it("Given every segment When parsed Then the search, floors, kinds in the hash's order, period and open menu are read", () => {
    // Given
    const hash = "#activity/q=seat%20changes/floor=core,bugs/event=fail,merged/period=30d/event-menu";

    // When
    const route = activityRouteFromHash(hash);

    // Then
    expect(route).toEqual({ q: "seat changes", floors: ["core", "bugs"], events: ["fail", "merged"], period: "30d", menu: "event" });
  });

  it("Given the menu segment before the floor When parsed Then the floor menu is open with core picked", () => {
    // Given
    const hash = "#activity/floor-menu/floor=core";

    // When
    const route = activityRouteFromHash(hash);

    // Then
    expect([route!.menu, route!.floors]).toEqual(["floor", ["core"]]);
  });

  it("Given the period-menu segment When parsed Then the period menu is open on the default period", () => {
    // Given
    const hash = "#activity/period-menu";

    // When
    const route = activityRouteFromHash(hash);

    // Then
    expect(route).toEqual({ ...ACTIVITY_START, menu: "period" });
  });

  it("Given a kind named twice When parsed Then it is picked once", () => {
    // Given
    const hash = "#activity/event=need,need,fail";

    // When
    const route = activityRouteFromHash(hash);

    // Then
    expect(route!.events).toEqual(["need", "fail"]);
  });

  it("Given a bare #activity When parsed Then the route is the clean start with 14d", () => {
    // Given
    const hash = "#activity";

    // When
    const route = activityRouteFromHash(hash);

    // Then
    expect(route).toEqual(ACTIVITY_START);
    expect(route!.period).toBe("14d");
  });

  it("Given an unknown period and kind When parsed Then the period is 14d and the kind is dropped", () => {
    // Given
    const hash = "#activity/period=1y/event=moved,party";

    // When
    const route = activityRouteFromHash(hash);

    // Then
    expect(route!.period).toBe("14d");
    expect(route!.events).toEqual(["moved"]);
  });

  it("Given another page's hash When parsed Then there is no activity route", () => {
    // Given
    const hash = "#issues/q=seat";

    // When
    const route = activityRouteFromHash(hash);

    // Then
    expect(route).toBeNull();
  });
});

describe("activityHash", () => {
  it("Given the clean start When written Then the hash is #activity", () => {
    // Given
    const route = ACTIVITY_START;

    // When
    const hash = activityHash(route);

    // Then
    expect(hash).toBe("#activity");
  });

  it("Given a route with every part When written and read back Then the same route returns", () => {
    // Given
    const route = { q: "a/b", floors: ["bugs"], events: ["need" as const, "fail" as const], period: "max" as const, menu: "floor" as const };

    // When
    const hash = activityHash(route);

    // Then
    expect(hash).toBe("#activity/q=a%2Fb/floor=bugs/event=need,fail/period=max/floor-menu");
    expect(activityRouteFromHash(hash)).toEqual(route);
  });

  it("Given the period menu open on 30d When written Then the hash ends in period=30d/period-menu", () => {
    // Given
    const route: ActivityRoute = { ...ACTIVITY_START, period: "30d", menu: "period" };

    // When
    const hash = activityHash(route);

    // Then
    expect(hash).toBe("#activity/period=30d/period-menu");
  });
});

describe("activityEvent", () => {
  it("Given a wire event of C-118 from issue 118 When translated Then it has the moment in ms, the ref C-118 and number 118", () => {
    // Given
    const event: ActivityEventWire = {
      at: "2026-11-23T14:32:00Z", kind: "moved", workItem: "C-118", factory: "core", repo: "o/r", issueNumber: 118, title: "Prorate seat changes", text: "moved from build to review",
    };

    // When
    const translated = activityEvent(event);

    // Then
    expect(translated).toEqual({
      at: Date.parse("2026-11-23T14:32:00Z"), kind: "moved", workItem: "C-118", ref: "C-118", repo: "o/r", number: 118, title: "Prorate seat changes", factory: "core", text: "moved from build to review",
    });
  });

  it("Given a wire event without an issue number When translated Then it has no number and no issue link", () => {
    // Given
    const event: ActivityEventWire = {
      at: "2026-11-23T14:32:00Z", kind: "merged", workItem: "C-70", factory: "core", repo: "o/r", title: "Tidy the copy", text: "merged",
    };

    // When
    const translated = activityEvent(event);

    // Then
    expect(translated.number).toBeUndefined();
    expect(eventLinks(translated)).toEqual([]);
  });

  it("Given a wire event of C-39 from Jira ticket LS-412 When translated Then its links are the ticket, not a GitHub issue", () => {
    // Given
    const ticket = { tracker: "jira", key: "LS-412", url: "https://example.atlassian.net/browse/LS-412" };
    const event: ActivityEventWire = {
      at: "2026-11-23T14:32:00Z", kind: "moved", workItem: "C-39", factory: "core", repo: "o/r", issueNumber: 39, ticket, title: "Snap guides", text: "moved from build to review",
    };

    // When
    const translated = activityEvent(event);

    // Then
    expect(eventLinks(translated)).toEqual([ticket]);
  });
});

describe("useActivity", () => {
  it("Given the engine answers two events When loaded Then the hook holds them", async () => {
    // Given
    const events = [event(at(23, 14), { workItem: "C-1" }), event(at(23, 9), { workItem: "C-1" })];
    const api = createApi(() => Promise.resolve(answer(events)));

    // When
    const { result } = renderHook(() => useActivity(true, api));

    // Then
    await waitFor(() => expect(result.current.events).toEqual(events));
  });

  it("Given an answer not yet come When the hook mounts Then it is loading with no events", () => {
    // Given
    const api = createApi(() => new Promise<Response>(() => {}));

    // When
    const { result } = renderHook(() => useActivity(true, api));

    // Then
    expect(result.current.state).toBe("loading");
    expect(result.current.events).toEqual([]);
  });

  it.each([
    { failure: "refused", fetcher: () => Promise.resolve(json({ message: "broken" }, 500)) },
    { failure: "unreadable", fetcher: () => Promise.resolve(json({ events: "none" })) },
    { failure: "offline", fetcher: () => Promise.reject(new TypeError("Failed to fetch")) },
  ])("Given the first answer is $failure When loaded Then the history has failed", async ({ fetcher }) => {
    // Given
    const api = createApi(fetcher);

    // When
    const { result } = renderHook(() => useActivity(true, api));

    // Then
    await waitFor(() => expect(result.current.state).toBe("failed"));
  });

  it("Given an answer with no events When loaded Then the history has loaded", async () => {
    // Given
    const api = createApi(() => Promise.resolve(answer([])));

    // When
    const { result } = renderHook(() => useActivity(true, api));

    // Then
    await waitFor(() => expect(result.current.state).toBe("loaded"));
  });

  describe("retrying", () => {
    afterEach(() => {
      vi.useRealTimers();
    });

    const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

    it("Given a refused first answer When the next try answers one event Then the hook holds it without a reload", async () => {
      // Given
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const shown = event(at(23, 14), { workItem: "C-1" });
      let calls = 0;
      const api = createApi(() => Promise.resolve(calls++ === 0 ? json({ message: "broken" }, 500) : answer([shown])));
      const { result } = renderHook(() => useActivity(true, api));
      await advance(0);
      expect(result.current.state).toBe("failed");

      // When
      await advance(POLL_INTERVAL_MS);

      // Then
      expect(result.current).toMatchObject({ state: "loaded", events: [shown] });
    });

    it.each([
      { malformed: "a null event", body: { events: [null], more: false } },
      { malformed: "a null body", body: null },
    ])("Given a first answer with $malformed When the next try answers one event Then the hook holds it", async ({ body }) => {
      // Given
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const shown = event(at(23, 14), { workItem: "C-1" });
      let calls = 0;
      const api = createApi(() => Promise.resolve(calls++ === 0 ? json(body) : answer([shown])));
      const { result } = renderHook(() => useActivity(true, api));
      await advance(0);
      expect(result.current.state).toBe("failed");

      // When
      await advance(POLL_INTERVAL_MS);

      // Then
      expect(result.current).toMatchObject({ state: "loaded", events: [shown] });
    });

    it("Given the page is not open and the first answer is refused When time passes Then it does not ask again", async () => {
      // Given
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      let calls = 0;
      const api = createApi(() => {
        calls++;
        return Promise.resolve(json({ message: "broken" }, 500));
      });
      const { result } = renderHook(() => useActivity(false, api));
      await advance(0);

      // When
      await advance(POLL_INTERVAL_MS * 3);

      // Then
      expect(result.current.state).toBe("failed");
      expect(calls).toBe(1);
    });

    it("Given the page open and a refused first answer When the page closes before the next try Then it does not ask again", async () => {
      // Given
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      let calls = 0;
      const api = createApi(() => {
        calls++;
        return Promise.resolve(json({ message: "broken" }, 500));
      });
      const { rerender } = renderHook(({ open }) => useActivity(open, api), { initialProps: { open: true } });
      await advance(0);

      // When
      rerender({ open: false });
      await advance(POLL_INTERVAL_MS * 3);

      // Then
      expect(calls).toBe(1);
    });

    it("Given a first answer with an event without its fields When the next try answers one event Then the hook holds it", async () => {
      // Given
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      const shown = event(at(23, 14), { workItem: "C-1" });
      let calls = 0;
      const api = createApi(() => Promise.resolve(calls++ === 0 ? json({ events: [{}], more: false }) : answer([shown])));
      const { result } = renderHook(() => useActivity(true, api));
      await advance(0);
      expect(result.current.state).toBe("failed");

      // When
      await advance(POLL_INTERVAL_MS);

      // Then
      expect(result.current).toMatchObject({ state: "loaded", events: [shown] });
    });

    it("Given a failed first answer When a reload starts Then the history is loading again", async () => {
      // Given
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      let calls = 0;
      const api = createApi(() => (calls++ === 0 ? Promise.resolve(json({ message: "broken" }, 500)) : new Promise<Response>(() => {})));
      const { result } = renderHook(() => useActivity(false, api));
      await advance(0);
      expect(result.current.state).toBe("failed");

      // When
      act(() => result.current.reload());

      // Then
      expect(result.current.state).toBe("loading");
    });

    it("Given events loaded and a refused reload When time passes Then it does not ask again", async () => {
      // Given
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      let calls = 0;
      const api = createApi(() => Promise.resolve(calls++ === 0 ? answer([]) : json({ message: "broken" }, 500)));
      const { result } = renderHook(() => useActivity(true, api));
      await advance(0);
      act(() => result.current.reload());
      await advance(0);

      // When
      await advance(POLL_INTERVAL_MS * 3);

      // Then
      expect(calls).toBe(2);
    });
  });

  it("Given the engine answers 500 When loaded Then the events stay empty", async () => {
    // Given
    const answered: Response[] = [];
    const api = createApi(() => {
      const response = json({ message: "broken" }, 500);
      answered.push(response);
      return Promise.resolve(response);
    });

    // When
    const { result } = renderHook(() => useActivity(true, api));
    await waitFor(() => expect(answered).toHaveLength(1));
    await settle();

    // Then
    expect(result.current.events).toEqual([]);
  });

  it("Given a first answer with no events and a second with one When reloaded Then the hook holds the new event", async () => {
    // Given
    const later = event(at(23, 14), { workItem: "C-1" });
    const answers = [[], [later]];
    let calls = 0;
    const api = createApi(() => Promise.resolve(answer(answers[Math.min(calls++, 1)]!)));
    const { result } = renderHook(() => useActivity(true, api));
    await waitFor(() => expect(calls).toBe(1));

    // When
    act(() => result.current.reload());

    // Then
    await waitFor(() => expect(result.current.events).toEqual([later]));
  });

  it("Given a first answer with one event and a refused reload When reloaded Then the hook keeps the event", async () => {
    // Given
    const shown = event(at(23, 14), { workItem: "C-1" });
    let calls = 0;
    const api = createApi(() => Promise.resolve(calls++ === 0 ? answer([shown]) : json({ message: "broken" }, 500)));
    const { result } = renderHook(() => useActivity(true, api));
    await waitFor(() => expect(result.current.events).toEqual([shown]));

    // When
    act(() => result.current.reload());
    await waitFor(() => expect(calls).toBe(2));
    await settle();

    // Then
    expect(result.current.events).toEqual([shown]);
  });

  it.each([
    { malformed: "null", ticket: null },
    { malformed: "a string", ticket: "LS-412" },
    { malformed: "without a tracker", ticket: { key: "LS-412", url: "https://example.atlassian.net/browse/LS-412" } },
    { malformed: "without a key", ticket: { tracker: "jira", url: "https://example.atlassian.net/browse/LS-412" } },
    { malformed: "without a url", ticket: { tracker: "jira", key: "LS-412" } },
  ])("Given a loaded history When a reload answers an event whose ticket is $malformed Then the hook keeps the history", async ({ ticket }) => {
    // Given
    const shown = event(at(23, 14), { workItem: "C-1" });
    const wire = { at: "2026-11-23T14:32:00Z", kind: "moved", workItem: "C-39", factory: "core", repo: "o/r", title: "Snap guides", text: "moved from build to review" };
    let calls = 0;
    const api = createApi(() => Promise.resolve(calls++ === 0 ? answer([shown]) : json({ events: [{ ...wire, ticket }], more: false })));
    const { result } = renderHook(() => useActivity(true, api));
    await waitFor(() => expect(result.current.events).toEqual([shown]));

    // When
    act(() => result.current.reload());
    await waitFor(() => expect(calls).toBe(2));
    await settle();

    // Then
    expect(result.current.events).toEqual([shown]);
  });

  it("Given a first answer with one event and an offline reload When reloaded Then the hook keeps the event", async () => {
    // Given
    const shown = event(at(23, 14), { workItem: "C-1" });
    let calls = 0;
    const api = createApi(() => (calls++ === 0 ? Promise.resolve(answer([shown])) : Promise.reject(new TypeError("Failed to fetch"))));
    const { result } = renderHook(() => useActivity(true, api));
    await waitFor(() => expect(result.current.events).toEqual([shown]));

    // When
    act(() => result.current.reload());
    await waitFor(() => expect(calls).toBe(2));
    await settle();

    // Then
    expect(result.current.events).toEqual([shown]);
  });
});
