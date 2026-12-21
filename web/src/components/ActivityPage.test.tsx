import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ACTIVITY_START, type ActivityEvent, type ActivityKind, type ActivityRoute, type Period } from "../lib/activity";
import type { FactoryWire } from "../types";
import { ActivityPage } from "./ActivityPage";

type Factory = Pick<FactoryWire, "key" | "name" | "letter" | "color">;

afterEach(cleanup);

// Mon 23 Nov 2026, 14:40 in the browser's local time.
const NOW = new Date(2026, 10, 23, 14, 40).getTime();
const at = (day: number, hour: number, minute = 0) => new Date(2026, 10, day, hour, minute).getTime();

const FLOORS: Factory[] = [
  { key: "bugs", name: "bugs", letter: "B", color: "red" },
  { key: "core", name: "core", letter: "C", color: "blue" },
];

// The ref follows the issue number, so `#140`'s event is `C-140`, unless the patch names its own.
const event = (time: number, patch: Partial<ActivityEvent> = {}): ActivityEvent => ({
  at: time, kind: "moved", workItem: "t118", ref: `C-${patch.number ?? 118}`, repo: "o/r", number: 118, title: "Prorate seat changes", factory: "core", text: "moved from build to review", ...patch,
});

const mount = (events: ActivityEvent[], onOpen = vi.fn(), period: Period = "14d", onRoute = vi.fn()) => {
  render(<ActivityPage events={events} floors={FLOORS} route={{ ...ACTIVITY_START, period }} onRoute={onRoute} onOpen={onOpen} now={NOW} />);
  return onOpen;
};

function Routed({ events, start }: { events: ActivityEvent[]; start: Partial<ActivityRoute> }) {
  const [route, setRoute] = useState<ActivityRoute>({ ...ACTIVITY_START, ...start });
  return <ActivityPage events={events} floors={FLOORS} route={route} onRoute={setRoute} onOpen={vi.fn()} now={NOW} />;
}

const mountRouted = (events: ActivityEvent[], start: Partial<ActivityRoute> = {}) => render(<Routed events={events} start={start} />);

const bars = () => screen.getAllByTestId(/^activity-bar-\d+$/);
const nowBars = () => bars().flatMap((b, i) => (b.className.split(" ").includes("now") ? [i] : []));
const labels = () => bars().map((b) => b.querySelector(".ac-bl")!.textContent);
const hourly = (n: number) => Array.from({ length: n }, (_, i) => event(NOW - i * 3_600_000, { number: i + 1 }));
const bar = (index: number) => screen.getByTestId(`activity-bar-${index}`);
const barCount = (index: number) => bar(index).querySelector(".ac-bn")!.textContent;
const rows = () => screen.queryAllByTestId("activity-row");
const dayLabels = () => screen.queryAllByTestId("activity-day").map((d) => d.querySelector(".ac-dl")!.textContent);
// The rows that follow a day header up to the next one.
const rowsUnder = (label: string) => {
  const header = screen.getAllByTestId("activity-day").find((d) => d.querySelector(".ac-dl")!.textContent === label)!;
  const found: Element[] = [];
  const rowOf = (el: Element | null) => (el?.getAttribute("data-testid") === "activity-row" ? el : el?.querySelector(':scope > [data-testid="activity-row"]'));
  for (let next = header.nextElementSibling, row = rowOf(next); row; next = next!.nextElementSibling, row = rowOf(next)) found.push(row);
  return found;
};

describe("Activity page", () => {
  it("Given an event of a work item C-70 without an issue When rendered Then its row's first line is its ref and title and no issue link shows", () => {
    // Given
    const events = [event(at(23, 14), { workItem: "70", ref: "C-70", number: undefined, title: "Tidy the copy" })];

    // When
    mount(events);

    // Then
    expect(rows()[0]!.querySelector(".ac-l1")!.textContent).toBe("C-70 Tidy the copy");
    expect(screen.queryByRole("link")).toBeNull();
  });

  it("Given an event of work item C-3 from issue o/r#57 When rendered Then its row reads C-3 and the #57 link beside it opens the issue", () => {
    // Given
    const events = [event(at(23, 14), { ref: "C-3", number: 57, title: "Crash on empty title" })];

    // When
    mount(events);

    // Then
    expect(rows()[0]!.querySelector(".ac-id")!.textContent).toBe("C-3");
    expect(screen.getByRole("link", { name: "#57" }).getAttribute("href")).toBe("https://github.com/o/r/issues/57");
  });

  it("Given events today, yesterday and four days ago When rendered Then 14 bars show, the last is today's and an empty day is a stub", () => {
    // Given
    const events = [event(at(23, 14)), event(at(23, 9)), event(at(22, 11)), event(at(19, 16))];

    // When
    mount(events);

    // Then
    expect(screen.getAllByTestId(/^activity-bar-\d+$/)).toHaveLength(14);
    expect(bar(13).className).toContain("now");
    expect(bar(13).querySelector(".ac-bl")!.textContent).toBe("Mon");
    expect(bar(12).className).not.toContain("now");
    expect(bar(11).className).toContain("zero");
    expect(bar(11).querySelector<HTMLElement>(".ac-stick i")!.style.height).toBe("3px");
    expect(barCount(11)).toBe("");
  });

  it("Given events on three days When rendered Then each bar's count equals the rows under its day", () => {
    // Given
    const events = [event(at(23, 14)), event(at(23, 9)), event(at(23, 8)), event(at(22, 11)), event(at(21, 16)), event(at(21, 10))];

    // When
    mount(events);

    // Then
    expect([barCount(13), barCount(12), barCount(11)]).toEqual(["3", "1", "2"]);
    expect([rowsUnder("Today").length, rowsUnder("Yesterday").length, rowsUnder("Sat 21 Nov").length]).toEqual([3, 1, 2]);
    expect(screen.getAllByTestId("activity-day").map((d) => d.querySelector(".ac-dn")!.textContent)).toEqual(["3 events", "1 event", "2 events"]);
  });

  it("Given an event 15 days old and two recent ones When rendered Then the list and the bars hold the two and the old event is nowhere", () => {
    // Given
    const events = [event(at(23, 14)), event(at(20, 9)), event(at(8, 12), { number: 7, title: "Old ticket" })];

    // When
    mount(events);

    // Then
    expect(rows()).toHaveLength(2);
    expect(screen.queryByText("Old ticket")).toBeNull();
    const counted = Array.from({ length: 14 }, (_, i) => Number(barCount(i) || 0)).reduce((a, b) => a + b, 0);
    expect(counted).toBe(2);
  });

  it("Given events today, yesterday and last Wednesday When rendered Then the day headers read Today, Yesterday, Wed 18 Nov", () => {
    // Given
    const events = [event(at(18, 10)), event(at(22, 11)), event(at(23, 14))];

    // When
    mount(events);

    // Then
    expect(dayLabels()).toEqual(["Today", "Yesterday", "Wed 18 Nov"]);
  });

  it("Given a merged event on core When rendered Then the row shows the time, a merged dot, number and title on line 1, the sentence on line 2 and the floor", () => {
    // Given
    const events = [event(at(23, 13, 48), { kind: "merged", number: 127, title: "Export invoices", text: "was merged (PR #129)" })];

    // When
    mount(events);

    // Then
    const row = rows()[0]!;
    const lineOne = row.querySelector(".ac-l1")!;
    const lineTwo = row.querySelector(".ac-l2")!;
    expect(row.querySelector(".ac-time")!.textContent).toBe("13:48");
    expect(row.querySelector(".dot")!.className).toContain("dot-merged");
    expect(lineOne.textContent).toBe("C-127 Export invoices");
    expect(lineTwo.textContent).toBe("was merged (PR #129)");
    expect(lineOne.contains(lineTwo) || lineTwo.contains(lineOne)).toBe(false);
    expect(row.querySelector(".ac-floor")!.textContent).toBe("2core");
  });

  it("Given a row When clicked Then its event is opened", () => {
    // Given
    const chosen = event(at(23, 9), { workItem: "t57", number: 57, factory: "bugs" });
    const onOpen = mount([event(at(23, 14)), chosen]);

    // When
    fireEvent.click(rows()[1]!);

    // Then
    expect(onOpen).toHaveBeenCalledWith(chosen);
  });

  it("Given a row When its what-happened line is clicked Then its event is opened", () => {
    // Given
    const chosen = event(at(23, 9), { workItem: "t57", number: 57, factory: "bugs", text: "failed at build" });
    const onOpen = mount([event(at(23, 14)), chosen]);

    // When
    fireEvent.click(rows()[1]!.querySelector(".ac-what")!);

    // Then
    expect(onOpen).toHaveBeenCalledWith(chosen);
  });

  it("Given the period 24h When rendered Then 24 hour bars show with only the current hour 14 white", () => {
    // Given
    const events = [event(at(23, 14, 5)), event(at(23, 9))];

    // When
    mount(events, vi.fn(), "24h");

    // Then
    expect(bars()).toHaveLength(24);
    expect(nowBars()).toEqual([14]);
    expect(labels()[14]).toBe("14");
  });

  it("Given the period 30d When rendered Then 30 day bars show with a date under every fifth", () => {
    // Given
    const events = [event(at(23, 9))];

    // When
    mount(events, vi.fn(), "30d");

    // Then
    expect(bars()).toHaveLength(30);
    expect(labels().filter((l) => l !== "")).toEqual(["29", "3", "8", "13", "18", "23"]);
    expect(nowBars()).toEqual([29]);
  });

  it("Given the period 90d When rendered Then 13 week bars show, every other one labelled with its week's first day as the design does", () => {
    // Given
    const events = [event(at(17, 0))];

    // When
    mount(events, vi.fn(), "90d");

    // Then
    expect(bars()).toHaveLength(13);
    expect(labels()).toEqual(["Aug 25", "", "Sep 8", "", "Sep 22", "", "Oct 6", "", "Oct 20", "", "Nov 3", "", "Nov 17"]);
    expect(nowBars()).toEqual([12]);
    expect(barCount(12)).toBe("1");
  });

  it("Given a first event in August and the period max When rendered Then one bar per month since August shows with this month white", () => {
    // Given
    const events = [event(new Date(2026, 7, 3, 10).getTime()), event(at(23, 9))];

    // When
    mount(events, vi.fn(), "max");

    // Then
    expect(labels()).toEqual(["Aug", "Sep", "Oct", "Nov"]);
    expect(nowBars()).toEqual([3]);
  });

  it("Given 200 matching events When rendered Then 150 rows show and the more line names the 50 older ones while the bars count all 200", () => {
    // Given
    const events = hourly(200);

    // When
    mount(events);

    // Then
    expect(rows()).toHaveLength(150);
    expect(screen.getByTestId("activity-more").textContent).toBe("50 older events · narrow the period or the filters to see them");
    const counted = Array.from({ length: 14 }, (_, i) => Number(barCount(i) || 0)).reduce((a, b) => a + b, 0);
    expect(counted).toBe(200);
  });

  it("Given 151 matching events When rendered Then the more line names the one older event in the singular", () => {
    // Given
    const events = hourly(151);

    // When
    mount(events);

    // Then
    expect(screen.getByTestId("activity-more").textContent).toBe("1 older event · narrow the period or the filters to see them");
  });

  it("Given an event from a floor the app does not list When rendered Then its row shows the raw factory key and no floor number", () => {
    // Given
    const events = [event(at(23, 9), { factory: "retired" })];

    // When
    mount(events);

    // Then
    const floor = rows()[0]!.querySelector(".ac-floor")!;
    expect(floor.textContent).toBe("retired");
    expect(floor.querySelector(".bld-num")).toBeNull();
  });

  it("Given 150 matching events When rendered Then every row shows and there is no more line", () => {
    // Given
    const events = hourly(150);

    // When
    mount(events);

    // Then
    expect(rows()).toHaveLength(150);
    expect(screen.queryByTestId("activity-more")).toBeNull();
  });

});

describe("Activity period picker", () => {
  // The 1 Nov event is outside the 14 days from 10 Nov and inside the 30 days from 25 Oct.
  const SPREAD = [event(at(23, 14), { number: 1 }), event(at(20, 9), { number: 2 }), event(at(1, 10), { number: 3 })];
  const periodButton = () => screen.getByTestId("activity-period");

  it("Given the clean route When rendered Then the filter row's sort slot holds the period button reading 14d and no segmented switch is drawn", () => {
    // Given
    const start: Partial<ActivityRoute> = {};

    // When
    mountRouted(SPREAD, start);

    // Then
    expect(screen.getByTestId("filter-row").contains(periodButton())).toBe(true);
    expect([periodButton().getAttribute("aria-label"), periodButton().querySelector(".fr-v")!.textContent]).toEqual(["Period: 14d", "14d"]);
    expect(document.querySelector(".ac-periods")).toBeNull();
  });

  it("Given the period max When rendered Then the period button reads Max", () => {
    // Given
    const period: Period = "max";

    // When
    mount([], vi.fn(), period);

    // Then
    expect(periodButton().getAttribute("aria-label")).toBe("Period: Max");
  });

  it("Given the period menu open When rendered Then it lists the six periods in words with Last 2 weeks checked", () => {
    // Given
    const start: Partial<ActivityRoute> = { menu: "period" };

    // When
    mountRouted(SPREAD, start);

    // Then
    const keys = ["24h", "7d", "14d", "30d", "90d", "max"];
    expect(keys.map((k) => screen.getByTestId(`activity-period-label-${k}`).textContent)).toEqual([
      "Last 24 hours",
      "Last 7 days",
      "Last 2 weeks",
      "Last 30 days",
      "Last 90 days",
      "Everything",
    ]);
    expect(keys.map((k) => screen.getByTestId(`activity-period-${k}`).getAttribute("aria-checked"))).toEqual(["false", "false", "true", "false", "false", "false"]);
  });

  it("Given the period menu closed When the period button is clicked Then the page asks for the period menu", () => {
    // Given
    const onRoute = vi.fn();
    mount([], vi.fn(), "14d", onRoute);

    // When
    fireEvent.click(periodButton());

    // Then
    expect(onRoute).toHaveBeenLastCalledWith({ ...ACTIVITY_START, menu: "period" });
  });

  it("Given the period menu open on 14d When 30d is chosen Then the page asks for the period 30d with the menu closed", () => {
    // Given
    const onRoute = vi.fn();
    render(<ActivityPage events={[]} floors={FLOORS} route={{ ...ACTIVITY_START, menu: "period" }} onRoute={onRoute} onOpen={vi.fn()} now={NOW} />);

    // When
    fireEvent.click(screen.getByTestId("activity-period-30d"));

    // Then
    expect(onRoute).toHaveBeenLastCalledWith({ ...ACTIVITY_START, period: "30d" });
  });

  it("Given the period menu open on 14d When 30d is chosen Then the menu closes, the button reads 30d, 30 day bars show and the 1 Nov event lists", () => {
    // Given
    mountRouted(SPREAD, { menu: "period" });

    // When
    fireEvent.click(screen.getByTestId("activity-period-30d"));

    // Then
    expect(screen.queryByTestId("activity-period-menu")).toBeNull();
    expect(periodButton().getAttribute("aria-label")).toBe("Period: 30d");
    expect(bars()).toHaveLength(30);
    expect(rows().map((r) => r.querySelector(".ac-id")!.textContent)).toEqual(["C-1", "C-2", "C-3"]);
  });

  it("Given the period menu open When the Floor button is clicked Then the floor menu opens and the period menu closes", () => {
    // Given
    mountRouted(SPREAD, { menu: "period" });

    // When
    fireEvent.click(screen.getByTestId("activity-floor"));

    // Then
    expect([screen.queryByTestId("activity-floor-menu") !== null, screen.queryByTestId("activity-period-menu") !== null]).toEqual([true, false]);
  });
});

describe("Activity search", () => {
  const SEARCHED = [
    event(at(23, 14), { workItem: "t140", number: 140, title: "Export invoices as CSV", text: "moved from build to review" }),
    event(at(23, 9), { workItem: "t118", number: 118, title: "Prorate seat changes" }),
    event(at(22, 11), { workItem: "t140", number: 140, title: "Export invoices as CSV", kind: "fail", text: "failed at build" }),
    event(at(21, 10), { workItem: "t39", number: 39, title: "Snap guides", factory: "bugs" }),
  ];
  const search = () => screen.getByTestId<HTMLInputElement>("activity-search");

  it("Given the page When invoices is typed one key at a time Then the same input keeps focus after each key and the rows narrow to #140's", () => {
    // Given
    mountRouted(SEARCHED);
    const input = search();
    input.focus();
    const seen: { focused: boolean; same: boolean; rows: number }[] = [];

    // When
    for (let typed = 1; typed <= "invoices".length; typed++) {
      fireEvent.change(search(), { target: { value: "invoices".slice(0, typed) } });
      seen.push({ focused: document.activeElement === input, same: search() === input, rows: rows().length });
    }

    // Then
    expect(seen.every((s) => s.focused && s.same)).toBe(true);
    expect(seen.map((s) => s.rows).every((n, i, all) => i === 0 || n <= all[i - 1]!)).toBe(true);
    expect(rows().map((r) => r.querySelector(".ac-id")!.textContent)).toEqual(["C-140", "C-140"]);
  });

  it("Given the route with the search seat When rendered Then the input holds seat and only #118's row shows", () => {
    // Given
    const start: Partial<ActivityRoute> = { q: "seat" };

    // When
    mountRouted(SEARCHED, start);

    // Then
    expect(search().value).toBe("seat");
    expect(rows().map((r) => r.querySelector(".ac-id")!.textContent)).toEqual(["C-118"]);
  });

  it("Given the page When zzz is typed Then Nothing matches shows with no rows and every bar a stub", () => {
    // Given
    mountRouted(SEARCHED);

    // When
    fireEvent.change(search(), { target: { value: "zzz" } });

    // Then
    expect(screen.getByTestId("activity-empty").textContent).toBe("Nothing matches.");
    expect(rows()).toHaveLength(0);
    expect(bars().every((b) => b.className.split(" ").includes("zero") && b.querySelector<HTMLElement>(".ac-stick i")!.style.height === "3px")).toBe(true);
  });

  const ONE = [event(at(23, 9), { workItem: "t140", number: 140, title: "Export invoices as CSV", kind: "fail", text: "failed at build" })];

  it.each([
    { q: "failed at", matches: "only the what-happened text" },
    { q: "csv", matches: "only the title" },
    { q: "#140", matches: "only the number" },
  ])("Given #140's event When $q is searched, matching $matches, Then its row stays", ({ q }) => {
    // Given
    mountRouted(ONE);

    // When
    fireEvent.change(search(), { target: { value: q } });

    // Then
    expect(rows().map((r) => r.querySelector(".ac-id")!.textContent)).toEqual(["C-140"]);
  });

  it("Given #140's event When a query matching neither its number, title nor what happened is searched Then its row goes", () => {
    // Given
    mountRouted(ONE);

    // When
    fireEvent.change(search(), { target: { value: "merged" } });

    // Then
    expect(rows()).toHaveLength(0);
  });

  it("Given events that match When rendered Then there is no Nothing matches line", () => {
    // Given
    const events = SEARCHED;

    // When
    mountRouted(events);

    // Then
    expect(screen.queryByTestId("activity-empty")).toBeNull();
  });
});

describe("Activity filter menus", () => {
  // The 1 Nov event is outside the 14 days from 10 Nov and inside the 30 days from 25 Oct.
  const MIXED = [
    event(at(23, 14), { factory: "bugs", kind: "fail", number: 1 }),
    event(at(23, 9), { factory: "bugs", kind: "need", number: 2 }),
    event(at(22, 11), { factory: "bugs", kind: "merged", number: 3 }),
    event(at(21, 10), { factory: "core", kind: "fail", number: 4 }),
    event(at(21, 8), { factory: "core", kind: "moved", number: 5 }),
    event(at(1, 10), { factory: "bugs", kind: "need", number: 6 }),
  ];
  const KINDS: ActivityKind[] = ["merged", "moved", "need", "fail"];
  const checked = (testId: string) => screen.getByTestId(testId).getAttribute("aria-checked");
  const count = (id: string, key: string) => screen.getByTestId(`${id}-count-${key}`).textContent;
  const floorCounts = () => FLOORS.map((f) => count("activity-floor", f.key));
  const buttonName = (testId: string) => screen.getByTestId(testId).getAttribute("aria-label");
  const rowKinds = () => rows().map((r) => KINDS.find((k) => r.querySelector(".dot")!.className.split(" ").includes(`dot-${k}`)));
  const barTotal = (n: number) => Array.from({ length: n }, (_, i) => Number(barCount(i) || 0)).reduce((a, b) => a + b, 0);

  it("Given the clean route When rendered Then the filter row holds the search, Floor: All and Event: All and there is no Clear button or summary line", () => {
    // Given
    const start: Partial<ActivityRoute> = {};

    // When
    mountRouted(MIXED, start);

    // Then
    const row = screen.getByTestId("filter-row");
    expect(row.contains(screen.getByTestId("activity-search"))).toBe(true);
    expect([buttonName("activity-floor"), buttonName("activity-event")]).toEqual(["Floor: All", "Event: All"]);
    expect([row.contains(screen.getByTestId("activity-floor")), row.contains(screen.getByTestId("activity-event"))]).toEqual([true, true]);
    expect([screen.queryByTestId("activity-clear"), screen.queryByTestId("activity-summary")]).toEqual([null, null]);
  });

  it("Given the route with the floor menu open and core picked When rendered Then the menu shows core checked and every floor with its colour dot, name and count", () => {
    // Given
    const start: Partial<ActivityRoute> = { menu: "floor", floors: ["core"] };

    // When
    mountRouted(MIXED, start);

    // Then
    expect(screen.getByTestId("activity-floor-menu")).toBeTruthy();
    expect([checked("activity-floor-bugs"), checked("activity-floor-core")]).toEqual(["false", "true"]);
    expect(FLOORS.map((f) => screen.getByTestId(`activity-floor-${f.key}`).querySelector<HTMLElement>(".fr-dot")!.style.backgroundColor)).toEqual(["red", "blue"]);
    expect(FLOORS.map((f) => screen.getByTestId(`activity-floor-label-${f.key}`).textContent)).toEqual(["bugs", "core"]);
    expect(floorCounts()).toEqual(["3", "2"]);
    expect(buttonName("activity-floor")).toBe("Floor: core");
  });

  it("Given the route with the event menu open and failed and needs you picked When rendered Then both are checked boxes and the button reads 2 kinds", () => {
    // Given
    const start: Partial<ActivityRoute> = { menu: "event", events: ["fail", "need"] };

    // When
    mountRouted(MIXED, start);

    // Then
    expect(screen.getByTestId("activity-event-menu")).toBeTruthy();
    expect(KINDS.map((k) => screen.getByTestId(`activity-event-${k}`).getAttribute("role"))).toEqual(Array(4).fill("menuitemcheckbox"));
    expect(KINDS.map((k) => checked(`activity-event-${k}`))).toEqual(["false", "false", "true", "true"]);
    expect(buttonName("activity-event")).toBe("Event: 2 kinds");
  });

  it("Given the floor menu open When two floors are clicked Then the menu stays open with both checked and the button reads 2 floors", () => {
    // Given
    mountRouted(MIXED, { menu: "floor" });

    // When
    fireEvent.click(screen.getByTestId("activity-floor-bugs"));
    fireEvent.click(screen.getByTestId("activity-floor-core"));

    // Then
    expect(screen.getByTestId("activity-floor-menu")).toBeTruthy();
    expect([checked("activity-floor-bugs"), checked("activity-floor-core")]).toEqual(["true", "true"]);
    expect(buttonName("activity-floor")).toBe("Floor: 2 floors");
  });

  it("Given the floor menu open When the Event button is clicked Then the event menu opens and the floor menu closes", () => {
    // Given
    mountRouted(MIXED, { menu: "floor" });

    // When
    fireEvent.click(screen.getByTestId("activity-event"));

    // Then
    expect(screen.getByTestId("activity-event-menu")).toBeTruthy();
    expect(screen.queryByTestId("activity-floor-menu")).toBeNull();
  });

  it("Given the floor menu open When Esc is pressed Then the menu closes", () => {
    // Given
    mountRouted(MIXED, { menu: "floor" });

    // When
    fireEvent.keyDown(document, { key: "Escape" });

    // Then
    expect(screen.queryByTestId("activity-floor-menu")).toBeNull();
  });

  it("Given the floor menu open When the pointer goes down outside it Then the menu closes", () => {
    // Given
    mountRouted(MIXED, { menu: "floor" });

    // When
    fireEvent.mouseDown(screen.getByTestId("activity-bars"));

    // Then
    expect(screen.queryByTestId("activity-floor-menu")).toBeNull();
  });

  it("Given the floor menu closed When the Floor button is clicked Then the menu opens", () => {
    // Given
    mountRouted(MIXED);

    // When
    fireEvent.click(screen.getByTestId("activity-floor"));

    // Then
    expect(screen.getByTestId("activity-floor-menu")).toBeTruthy();
  });

  it("Given the floor menu open When bugs is checked Then the floor counts stay the same", () => {
    // Given
    mountRouted(MIXED, { menu: "floor" });
    const before = floorCounts();

    // When
    fireEvent.click(screen.getByTestId("activity-floor-bugs"));

    // Then
    expect(floorCounts()).toEqual(before);
  });

  it("Given the event menu open When Failed is checked Then the list and the bars hold only the two failed events and the kind counts stay the same", () => {
    // Given
    mountRouted(MIXED, { menu: "event" });

    // When
    fireEvent.click(screen.getByTestId("activity-event-fail"));

    // Then
    expect(rowKinds()).toEqual(["fail", "fail"]);
    expect(barTotal(14)).toBe(2);
    expect(KINDS.map((k) => count("activity-event", k))).toEqual(["1", "1", "1", "2"]);
  });

  it("Given the floor menu open and Failed picked When a search matching only core's event is typed Then the floor counts stay the same", () => {
    // Given
    mountRouted(MIXED, { menu: "floor", events: ["fail"] });
    const before = floorCounts();

    // When
    fireEvent.change(screen.getByTestId("activity-search"), { target: { value: "#4" } });

    // Then
    expect(floorCounts()).toEqual(before);
  });

  it("Given two floors picked When rendered Then the list and the bars hold only the events of those floors", () => {
    // Given
    const events = [...MIXED, event(at(22, 9), { factory: "retired", number: 7 })];
    const start: Partial<ActivityRoute> = { floors: ["bugs", "core"] };

    // When
    mountRouted(events, start);

    // Then
    expect(rows().map((r) => r.querySelector(".ac-id")!.textContent)).toEqual(["C-1", "C-2", "C-3", "C-4", "C-5"]);
    expect(barTotal(14)).toBe(5);
  });

  it("Given floor, kind and period picked When rendered Then each bar counts the rows of its day and the bars count every listed row", () => {
    // Given
    const start: Partial<ActivityRoute> = { floors: ["bugs"], events: ["fail", "need"], period: "30d" };

    // When
    mountRouted(MIXED, start);

    // Then
    const nonZero = Array.from({ length: 30 }, (_, i) => barCount(i)).filter((n) => n !== "").reverse().map(Number);
    expect(nonZero).toEqual(dayLabels().map((label) => rowsUnder(label).length));
    expect(barTotal(30)).toBe(rows().length);
    expect(rows()).toHaveLength(3);
  });

  it("Given bugs picked with the floor menu open When bugs is clicked again Then the Floor button reads All and every event of the period lists", () => {
    // Given
    mountRouted(MIXED, { floors: ["bugs"], menu: "floor" });

    // When
    fireEvent.click(screen.getByTestId("activity-floor-bugs"));

    // Then
    expect(checked("activity-floor-bugs")).toBe("false");
    expect(buttonName("activity-floor")).toBe("Floor: All");
    expect(rows()).toHaveLength(5);
  });

  it("Given bugs and core picked with the floor menu open When bugs is chosen again Then the page asks for core alone", () => {
    // Given
    const route: ActivityRoute = { ...ACTIVITY_START, floors: ["bugs", "core"], menu: "floor" };
    const onRoute = vi.fn();
    render(<ActivityPage events={MIXED} floors={FLOORS} route={route} onRoute={onRoute} onOpen={vi.fn()} now={NOW} />);

    // When
    fireEvent.click(screen.getByTestId("activity-floor-bugs"));

    // Then
    expect(onRoute).toHaveBeenLastCalledWith({ ...route, floors: ["core"] });
  });

  it("Given failed and needs you picked with the event menu open When Failed is chosen again Then the page asks for needs you alone", () => {
    // Given
    const route: ActivityRoute = { ...ACTIVITY_START, events: ["fail", "need"], menu: "event" };
    const onRoute = vi.fn();
    render(<ActivityPage events={MIXED} floors={FLOORS} route={route} onRoute={onRoute} onOpen={vi.fn()} now={NOW} />);

    // When
    fireEvent.click(screen.getByTestId("activity-event-fail"));

    // Then
    expect(onRoute).toHaveBeenLastCalledWith({ ...route, events: ["need"] });
  });

  it.each([
    { menu: "floor" as const, inside: "activity-floor-bugs" },
    { menu: "event" as const, inside: "activity-event-fail" },
  ])("Given the $menu menu open When the pointer goes down on one of its items Then the menu stays open", ({ menu, inside }) => {
    // Given
    mountRouted(MIXED, { menu });

    // When
    fireEvent.mouseDown(screen.getByTestId(inside));

    // Then
    expect(screen.getByTestId(`activity-${menu}-menu`)).toBeTruthy();
  });

  it("Given the floor menu open When a key other than Escape is pressed Then the menu stays open", () => {
    // Given
    mountRouted(MIXED, { menu: "floor" });

    // When
    fireEvent.keyDown(document, { key: "Enter" });

    // Then
    expect(screen.getByTestId("activity-floor-menu")).toBeTruthy();
  });

  it("Given the route picks a floor the app does not list When rendered Then the Floor button names that floor by its key", () => {
    // Given
    const start: Partial<ActivityRoute> = { floors: ["retired"] };

    // When
    mountRouted(MIXED, start);

    // Then
    expect(buttonName("activity-floor")).toBe("Floor: retired");
  });

  it("Given the route picks an event kind the page has no name for When rendered Then the Event button names that kind by its key", () => {
    // Given
    // The hash parser drops unknown kinds, so only a route built in code can carry one.
    // oxlint-disable-next-line typescript/no-unsafe-type-assertion -- an event kind outside ActivityKind is the input under test
    const start: Partial<ActivityRoute> = { events: ["archived" as ActivityKind] };

    // When
    mountRouted(MIXED, start);

    // Then
    expect(buttonName("activity-event")).toBe("Event: archived");
  });
});
