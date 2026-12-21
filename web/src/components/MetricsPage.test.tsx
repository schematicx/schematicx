import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { METRICS_START, metricsHash, type MergedPullRequest, type MetricsRoute, type StationInfo } from "../lib/usage";
import { MetricsPage } from "./MetricsPage";

afterEach(cleanup);

// Mon 23 Nov 2026, 14:40 in the browser's local time.
const NOW = new Date(2026, 10, 23, 14, 40).getTime();
const at = (day: number, hour = 12, month = 10) => new Date(2026, month, day, hour).getTime();

const station = (name: string, title: string): StationInfo => ({ name, title });
const FLOORS = [
  { key: "bugs", name: "bugs", letter: "B", color: "red", stations: [station("triage", "Triage"), station("build", "Build")] },
  { key: "core", name: "core", letter: "C", color: "blue", stations: [station("triage", "Triage"), station("spec", "Spec"), station("build", "Build")] },
];

let next = 400;
const pr = (mergedAt: number, tokens: Record<string, number>, patch: Partial<MergedPullRequest> = {}): MergedPullRequest => ({
  repo: "o/r", number: ++next, ref: `C-${next - 400}`, title: "A change", floor: "core", mergedAt, changedLines: 100, tokens, ...patch,
});

function Routed({ prs, start, onWrite }: { prs: MergedPullRequest[]; start: Partial<MetricsRoute>; onWrite: (route: MetricsRoute) => void }) {
  const [route, setRoute] = useState<MetricsRoute>({ ...METRICS_START, ...start });
  const write = (next: MetricsRoute) => {
    onWrite(next);
    setRoute(next);
  };
  return <MetricsPage prs={prs} floors={FLOORS} route={route} onRoute={write} now={NOW} />;
}

// `route` gives the route the page last wrote, or the one it was mounted with.
const mount = (prs: MergedPullRequest[], start: Partial<MetricsRoute> = {}) => {
  let written: MetricsRoute = { ...METRICS_START, ...start };
  const rendered = render(<Routed prs={prs} start={start} onWrite={(next) => (written = next)} />);
  return { ...rendered, route: () => written };
};
const svgGroup = (id: string) => {
  const element = screen.getByTestId(id);
  if (!(element instanceof SVGGElement)) throw new Error(`${id} is not an SVG group`);
  return element;
};
const text = (id: string) => screen.getByTestId(id).textContent;
const dot = (n: number) => screen.getByTestId(`metrics-pr-${n}`).querySelector(".us-dot, .us-ring")!;
// Mounts PRs 401 and 402 and records every route the page writes.
function spyRoutes(start: Partial<MetricsRoute>) {
  const prs = [pr(at(20, 11), { build: 60_000 }, { number: 401 }), pr(at(23, 11), { build: 90_000 }, { number: 402 })];
  const routes: MetricsRoute[] = [];
  function Spied() {
    const [current, setCurrent] = useState<MetricsRoute>({ ...METRICS_START, ...start });
    const write = (next: MetricsRoute) => {
      routes.push(next);
      setCurrent(next);
    };
    return <MetricsPage prs={prs} floors={FLOORS} route={current} onRoute={write} now={NOW} />;
  }
  render(<Spied />);
  return routes;
}
const cardLines =() => [...screen.getByTestId("metrics-card").children].map((line) => line.textContent);

describe("Metrics page", () => {
  it("Given PRs in the last 2 weeks and the 2 weeks before When opened Then the headline reads the median, the change and the count", () => {
    // Given
    const prs = [pr(at(1), { build: 100_000 }), pr(at(20), { build: 60_000 }), pr(at(21), { build: 90_000 }), pr(at(22), { build: 120_000 })];

    // When
    mount(prs);

    // Then
    expect([text("metrics-median"), text("metrics-change"), text("metrics-count")]).toEqual(["90k", "↓ 10%", "3"]);
    expect(screen.getByTestId("metrics-period").textContent).toContain("10 Nov – 23 Nov");
  });

  it("Given PRs When opened Then each is a focusable dot under a 3-day line and the chart holds no title tooltip", () => {
    // Given
    const prs = [pr(at(22), { build: 60_000 }, { changedLines: 40 }), pr(at(23), { build: 90_000 }, { number: 402, ref: "C-37", title: "Add the thing" })];

    // When
    mount(prs);

    // Then
    expect(screen.getByTestId("metrics-pr-402").getAttribute("tabindex")).toBe("0");
    expect(screen.getByTestId("metrics-trend")).toBeTruthy();
    expect(screen.getByTestId("metrics-chart").querySelector("title")).toBeNull();
  });

  it("Given a PR When opened Then its focusable dot is named by its ref, title, value and lines", () => {
    // Given
    const prs = [pr(at(23, 11), { build: 90_000 }, { number: 402, ref: "C-37", title: "Add‮ the thing", changedLines: 100 })];

    // When
    mount(prs);

    // Then
    expect(screen.getByRole("img", { name: "C-37 · Add the thing · 90k per 100 lines · 100 lines" })).toBe(screen.getByTestId("metrics-pr-402"));
  });

  it("Given a PR When its dot is hovered Then the card opens at once with its ref, title, value and lines with merge time", () => {
    // Given
    mount([pr(at(20, 11), { build: 60_000 }), pr(at(23, 11), { build: 90_000 }, { number: 402, ref: "C-37", title: "Add‮ the thing", changedLines: 100 })]);

    // When
    fireEvent.pointerEnter(screen.getByTestId("metrics-pr-402"));

    // Then
    expect(cardLines()).toEqual(["C-37", "Add the thing", "90k per 100 lines", "100 lines · merged 23 Nov, 11:00"]);
    expect(dot(402).getAttribute("r")).toBe("4.5");
  });

  it("Given an open card When the pointer leaves the dot Then the card closes and the dot shrinks back", () => {
    // Given
    mount([pr(at(23), { build: 90_000 }, { number: 402 })]);
    fireEvent.pointerEnter(screen.getByTestId("metrics-pr-402"));

    // When
    fireEvent.pointerLeave(screen.getByTestId("metrics-pr-402"));

    // Then
    expect(screen.queryByTestId("metrics-card")).toBeNull();
    expect(dot(402).getAttribute("r")).toBe("3.2");
  });

  it("Given a PR When its dot gets keyboard focus Then the card opens", () => {
    // Given
    mount([pr(at(23), { build: 90_000 }, { number: 402, ref: "C-37" })]);

    // When
    act(() => svgGroup("metrics-pr-402").focus());

    // Then
    expect(cardLines()[0]).toBe("C-37");
  });

  it("Given a focused dot with its card open When it loses focus Then the card closes", () => {
    // Given
    mount([pr(at(23), { build: 90_000 }, { number: 402 })]);
    const g = svgGroup("metrics-pr-402");
    act(() => g.focus());

    // When
    act(() => g.blur());

    // Then
    expect(screen.queryByTestId("metrics-card")).toBeNull();
  });

  it("Given a merged PR whose work item is gone When its dot is hovered Then the card names it by its PR number", () => {
    // Given
    mount([pr(at(23), { build: 90_000 }, { number: 402, ref: null, floor: null, title: "Add the thing" })]);

    // When
    fireEvent.pointerEnter(screen.getByTestId("metrics-pr-402"));

    // Then
    expect(cardLines()[0]).toBe("#402");
  });

  it("Given a 19-line PR When its ring is hovered Then the card says it is left out of the median, the line and the scale", () => {
    // Given
    mount([pr(at(22), { build: 60_000 }), pr(at(23), { build: 9_000 }, { number: 402, changedLines: 19 })]);

    // When
    fireEvent.pointerEnter(screen.getByTestId("metrics-pr-402"));

    // Then
    expect(cardLines().at(-1)).toBe("Under 20 lines: not in the median, the line or the scale");
  });

  it("Given a 20-line PR When its dot is hovered Then the card has no under-20 note", () => {
    // Given
    mount([pr(at(23), { build: 9_000 }, { number: 402, changedLines: 20 })]);

    // When
    fireEvent.pointerEnter(screen.getByTestId("metrics-pr-402"));

    // Then
    expect(cardLines()).toHaveLength(4);
  });

  it("Given a 1-line PR When its ring is hovered Then the card reads 1 line", () => {
    // Given
    mount([pr(at(22), { build: 60_000 }), pr(at(23, 11), { build: 900 }, { number: 402, changedLines: 1 })]);

    // When
    fireEvent.pointerEnter(screen.getByTestId("metrics-pr-402"));

    // Then
    expect(cardLines()[3]).toBe("1 line · merged 23 Nov, 11:00");
  });

  it("Given a PR on the last day near the right edge When its dot is hovered Then the card opens on the dot's left", () => {
    // Given
    mount([pr(at(10), { build: 60_000 }), pr(at(23), { build: 90_000 }, { number: 402 })]);

    // When
    fireEvent.pointerEnter(screen.getByTestId("metrics-pr-402"));

    // Then
    const card = screen.getByTestId("metrics-card");
    expect([card.style.left, card.style.right !== ""]).toEqual(["", true]);
  });

  it("Given a PR on the first day When its dot is hovered Then the card opens on the dot's right", () => {
    // Given
    mount([pr(at(10), { build: 60_000 }, { number: 402 }), pr(at(23), { build: 90_000 })]);

    // When
    fireEvent.pointerEnter(screen.getByTestId("metrics-pr-402"));

    // Then
    const card = screen.getByTestId("metrics-card");
    expect([card.style.right, card.style.left !== ""]).toEqual(["", true]);
  });

  it("Given a 1-line PR above the top of the scale When its ▲ is hovered Then its card opens", () => {
    // Given
    mount([pr(at(20), { build: 30_000 }), pr(at(21), { build: 92_000 }), pr(at(22), { build: 707_000 }, { number: 402, ref: "C-9", changedLines: 1 })]);

    // When
    fireEvent.pointerEnter(screen.getByTestId("metrics-over-402"));

    // Then
    expect(cardLines()[0]).toBe("C-9");
  });

  it("Given a route with hover=402 When the page loads Then the card for PR 402 is open and its dot is the active one without any pointer event", () => {
    // Given
    const prs = [pr(at(20, 11), { build: 60_000 }), pr(at(23, 11), { build: 90_000 }, { number: 402, ref: "C-37", title: "Add the thing" })];

    // When
    mount(prs, { hover: 402 });

    // Then
    expect([cardLines()[0], dot(402).getAttribute("class")]).toEqual(["C-37", "us-dot on"]);
  });

  it("Given the plain route When a dot is hovered Then no route is written", () => {
    // Given
    const routes = spyRoutes({});

    // When
    fireEvent.pointerEnter(screen.getByTestId("metrics-pr-401"));

    // Then
    expect(routes).toEqual([]);
  });

  it("Given the plain route When a dot gets keyboard focus Then no route is written", () => {
    // Given
    const routes = spyRoutes({});

    // When
    act(() => svgGroup("metrics-pr-401").focus());

    // Then
    expect(routes).toEqual([]);
  });

  it("Given a route with hover=402 and the pointer moved over and off another dot When the scale is switched Then the written route has no hover", () => {
    // Given
    const routes = spyRoutes({ hover: 402 });
    fireEvent.pointerEnter(screen.getByTestId("metrics-pr-401"));
    fireEvent.pointerLeave(screen.getByTestId("metrics-pr-401"));

    // When
    fireEvent.click(screen.getByTestId("metrics-scale-log"));

    // Then
    expect(routes.map((r) => r.hover)).toEqual([null]);
  });

  it("Given a floor with no PR spending at the station When both are picked Then the page says so and shows no change", () => {
    // Given
    const prs = [pr(at(22), { build: 60_000 }, { floor: "bugs" })];

    // When
    mount(prs, { floor: "bugs", station: "build" });
    fireEvent.click(screen.getByTestId("metrics-floor"));
    fireEvent.click(screen.getByTestId("metrics-floor-core"));

    // Then
    expect(text("metrics-empty")).toBe("No merged PRs in this period.");
    expect([text("metrics-median"), text("metrics-count"), screen.queryByTestId("metrics-change")]).toEqual(["–", "0", null]);
  });

  it("Given the Station menu When opened Then it lists All stations and the stations that spent tokens, in route order", () => {
    // Given
    const prs = [pr(at(22), { build: 60_000, triage: 1_000 })];

    // When
    mount(prs, { menu: "station" });

    // Then
    const items = screen.getByTestId("metrics-station-menu").querySelectorAll(".fr-name");
    expect([...items].map((item) => item.textContent)).toEqual(["All stations", "Triage", "Build"]);
  });

  it("Given the metrics page When the period button is clicked Then a menu offers the presets and Custom as radio items, Last 2 weeks checked", () => {
    // Given
    mount([pr(at(1, 12, 8), { build: 1 })]);

    // When
    fireEvent.click(screen.getByTestId("metrics-period"));

    // Then
    const menu = screen.getByRole("menu");
    const choices = within(menu).getAllByRole("menuitemradio").map((item) => [item.textContent, item.getAttribute("aria-checked")]);
    expect(choices).toEqual([["Last 7 days", "false"], ["Last 2 weeks✓", "true"], ["Last 30 days", "false"], ["Custom", "false"]]);
  });

  it("Given the menu open on the last 2 weeks When drawn Then 10 and 23 Nov end the range, the line reads its 14 days and Custom is unchecked", () => {
    // When
    mount([pr(at(1, 12, 8), { build: 1 })], { menu: "period" });

    // Then
    const ends = ["metrics-day-2026-11-10", "metrics-day-2026-11-23"].map((id) => screen.getByTestId(id).classList.contains("end"));
    expect(ends).toEqual([true, true]);
    expect(screen.getByTestId("metrics-day-2026-11-09").classList.contains("end")).toBe(false);
    expect(text("metrics-calendar-range")).toBe("10 Nov – 23 Nov · 14 days");
    expect(screen.getByTestId("metrics-period-custom").getAttribute("aria-checked")).toBe("false");
  });

  it("Given the menu open on a range When drawn Then Custom is checked and no preset is", () => {
    // When
    mount([pr(at(1), { build: 1 })], { period: "2026-11-12..2026-11-16", menu: "period" });

    // Then
    const checked = ["7d", "14d", "30d", "custom"].map((key) => screen.getByTestId(`metrics-period-${key}`).getAttribute("aria-checked"));
    expect(checked).toEqual(["false", "false", "false", "true"]);
  });

  it("Given a backwards range, shown as the last 2 weeks When the menu is open Then Last 2 weeks is checked and Custom is not", () => {
    // When
    mount([pr(at(1), { build: 1 })], { period: "2026-11-16..2026-11-12", menu: "period" });

    // Then
    const checked = ["7d", "14d", "30d", "custom"].map((key) => screen.getByTestId(`metrics-period-${key}`).getAttribute("aria-checked"));
    expect(checked).toEqual(["false", "true", "false", "false"]);
  });

  it("Given a one-day range When the menu is open Then the line under the months says 1 day", () => {
    // When
    mount([pr(at(1), { build: 1 })], { period: "2026-11-12..2026-11-12", menu: "period" });

    // Then
    expect(text("metrics-calendar-range")).toBe("12 Nov – 12 Nov · 1 day");
  });

  it("Given the menu open on the default months When drawn Then › is disabled because November holds today", () => {
    // When
    mount([pr(at(25, 12, 8), { build: 1 })], { menu: "period" });

    // Then
    expect([screen.getByTestId("metrics-month-prev").hasAttribute("disabled"), screen.getByTestId("metrics-month-next").hasAttribute("disabled")]).toEqual([false, true]);
  });

  it("Given a history from 25 Sep and the menu on September and October When drawn Then ‹ is disabled and › is not", () => {
    // When
    mount([pr(at(25, 12, 8), { build: 1 })], { menu: "period", month: "2026-10" });

    // Then
    expect([screen.getByTestId("metrics-month-prev").hasAttribute("disabled"), screen.getByTestId("metrics-month-next").hasAttribute("disabled")]).toEqual([true, false]);
    expect(screen.getByTestId("metrics-day-2026-09-24").hasAttribute("disabled")).toBe(true);
  });

  it("Given the menu on October and November When ‹ is clicked Then the route's month is October", () => {
    // Given
    const { route } = mount([pr(at(25, 12, 8), { build: 1 })], { menu: "period" });

    // When
    fireEvent.click(screen.getByTestId("metrics-month-prev"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, menu: "period", month: "2026-10" });
  });

  it("Given the menu open When a greyed day after today is clicked Then the route does not change", () => {
    // Given
    const { route } = mount([pr(at(1), { build: 1 })], { menu: "period" });

    // When
    fireEvent.click(screen.getByTestId("metrics-day-2026-11-24"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, menu: "period" });
  });

  it("Given the period menu open When 16 Nov is clicked Then the route's start is 16 Nov, the menu stays open and the line asks for the last day", () => {
    // Given
    const { route } = mount([pr(at(1), { build: 1 })], { menu: "period" });

    // When
    fireEvent.click(screen.getByTestId("metrics-day-2026-11-16"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, menu: "period", start: "2026-11-16" });
    expect(text("metrics-calendar-range")).toBe("16 Nov – pick the last day");
  });

  it("Given a start of 16 Nov When the pointer is on 12 Nov Then the band covers 12 to 16 Nov and the line reads that range", () => {
    // Given
    mount([pr(at(1), { build: 1 })], { menu: "period", start: "2026-11-16" });

    // When
    fireEvent.mouseEnter(screen.getByTestId("metrics-day-2026-11-12"));

    // Then
    const band = (day: number) => {
      const classes = screen.getByTestId(`metrics-day-2026-11-${String(day).padStart(2, "0")}`).classList;
      return classes.contains("end") ? "end" : classes.contains("in") ? "in" : "";
    };
    expect([11, 12, 13, 14, 15, 16, 17].map(band)).toEqual(["", "end", "in", "in", "in", "end", ""]);
    expect(text("metrics-calendar-range")).toBe("12 Nov – 16 Nov · 5 days");
  });

  it("Given a start of 16 Nov When 12 Nov is clicked Then the period runs 12 to 16 Nov, the start is cleared and the menu stays open", () => {
    // Given
    const { route } = mount([pr(at(1), { build: 1 })], { menu: "period", start: "2026-11-16" });

    // When
    fireEvent.click(screen.getByTestId("metrics-day-2026-11-12"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, menu: "period", period: "2026-11-12..2026-11-16" });
  });

  it("Given the period menu open When 16 Nov and then 12 Nov are clicked Then the menu stays open with Custom checked and the line reads 12 to 16 Nov", () => {
    // Given
    const { route } = mount([pr(at(1), { build: 1 })], { menu: "period" });
    fireEvent.click(screen.getByTestId("metrics-day-2026-11-16"));

    // When
    fireEvent.click(screen.getByTestId("metrics-day-2026-11-12"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, menu: "period", period: "2026-11-12..2026-11-16", start: null });
    expect(screen.getByTestId("metrics-period-menu")).toBeTruthy();
    expect(screen.getByTestId("metrics-period-custom").getAttribute("aria-checked")).toBe("true");
    expect(text("metrics-calendar-range")).toBe("12 Nov – 16 Nov · 5 days");
  });

  it("Given the menu moved to September and October When 20 and then 25 Sep are clicked Then the months stay on September and October", () => {
    // Given
    const { route } = mount([pr(at(1, 12, 7), { build: 1 })], { menu: "period", month: "2026-10" });
    fireEvent.click(screen.getByTestId("metrics-day-2026-09-20"));

    // When
    fireEvent.click(screen.getByTestId("metrics-day-2026-09-25"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, menu: "period", month: "2026-10", period: "2026-09-20..2026-09-25" });
    expect([screen.queryByTestId("metrics-day-2026-10-15"), screen.queryByTestId("metrics-day-2026-08-15")].map((day) => day !== null)).toEqual([true, false]);
  });

  it("Given the period menu open When 12 Nov is clicked twice Then the period is that one day, the menu stays open and the button reads a 1-day range", () => {
    // Given
    const { route } = mount([pr(at(1), { build: 1 })], { menu: "period" });
    fireEvent.click(screen.getByTestId("metrics-day-2026-11-12"));

    // When
    fireEvent.click(screen.getByTestId("metrics-day-2026-11-12"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, menu: "period", period: "2026-11-12..2026-11-12" });
    expect(screen.getByTestId("metrics-period").textContent).toContain("12 Nov – 12 Nov");
  });

  it("Given a start of 16 Nov When a greyed day after today is clicked Then the route does not change", () => {
    // Given
    const { route } = mount([pr(at(1), { build: 1 })], { menu: "period", start: "2026-11-16" });

    // When
    fireEvent.click(screen.getByTestId("metrics-day-2026-11-24"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, menu: "period", start: "2026-11-16" });
  });

  it("Given a start of 16 Nov When a preset is chosen Then the start is cleared and the menu stays open", () => {
    // Given
    const { route } = mount([pr(at(1), { build: 1 })], { menu: "period", start: "2026-11-16" });

    // When
    fireEvent.click(screen.getByTestId("metrics-period-30d"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, menu: "period", period: "30d" });
  });

  it("Given a start of 16 Nov When Escape closes the menu Then the start is cleared", () => {
    // Given
    const { route } = mount([pr(at(1), { build: 1 })], { menu: "period", start: "2026-11-16" });

    // When
    fireEvent.keyDown(document, { key: "Escape" });

    // Then
    expect(route()).toEqual(METRICS_START);
  });

  it("Given the menu moved to October When Escape closes it Then the month is cleared", () => {
    // Given
    const { route } = mount([pr(at(25, 12, 8), { build: 1 })], { menu: "period", month: "2026-10" });

    // When
    fireEvent.keyDown(document, { key: "Escape" });

    // Then
    expect(route()).toEqual(METRICS_START);
  });

  it("Given the period menu When open Then it has no From or To field", () => {
    // When
    mount([pr(at(1), { build: 1 })], { menu: "period" });

    // Then
    expect([screen.queryByTestId("metrics-from"), screen.queryByTestId("metrics-to")]).toEqual([null, null]);
  });

  it("Given the period menu moved to October When a preset is chosen Then it is the period, the menu stays open and the month is cleared", () => {
    // Given
    const { route } = mount([], { menu: "period", month: "2026-10" });

    // When
    fireEvent.click(screen.getByTestId("metrics-period-7d"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, period: "7d", menu: "period" });
  });

  it("Given PRs and the period menu open on the last 2 weeks When Last 2 weeks is swapped for Last 7 days Then the menu stays open, checks it, and the button and median follow", () => {
    // Given
    mount([pr(at(12), { build: 30_000 }), pr(at(13), { build: 30_000 }), pr(at(20), { build: 60_000 }), pr(at(22), { build: 90_000 })], {
      menu: "period",
    });

    // When
    fireEvent.click(screen.getByTestId("metrics-period-7d"));

    // Then
    expect(screen.getByTestId("metrics-period-menu")).toBeTruthy();
    expect(screen.getByTestId("metrics-period-7d").getAttribute("aria-checked")).toBe("true");
    expect(screen.getByTestId("metrics-period").textContent).toContain("17 Nov – 23 Nov");
    expect(text("metrics-median")).toBe("60k");
  });

  it("Given the period menu open on the last 7 days When Last 2 weeks is chosen Then the route keeps the menu open on 14d, checks it, and the button and median follow", () => {
    // Given
    const { route } = mount([pr(at(12), { build: 30_000 }), pr(at(20), { build: 60_000 }), pr(at(22), { build: 90_000 })], { menu: "period", period: "7d" });

    // When
    fireEvent.click(screen.getByTestId("metrics-period-14d"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, menu: "period", period: "14d" });
    expect(screen.getByTestId("metrics-period-14d").getAttribute("aria-checked")).toBe("true");
    expect(screen.getByTestId("metrics-period").textContent).toContain("10 Nov – 23 Nov");
    expect(text("metrics-median")).toBe("60k");
  });

  it("Given a preset just picked with the menu open When Escape is pressed Then the menu closes", () => {
    // Given
    const { route } = mount([], { menu: "period" });
    fireEvent.click(screen.getByTestId("metrics-period-7d"));

    // When
    fireEvent.keyDown(document, { key: "Escape" });

    // Then
    expect(route()).toEqual({ ...METRICS_START, period: "7d", menu: null });
  });

  it("Given a range just picked with the menu open When the page outside the menu is pressed Then the menu closes", () => {
    // Given
    const { route } = mount([pr(at(1), { build: 1 })], { menu: "period", start: "2026-11-16" });
    fireEvent.click(screen.getByTestId("metrics-day-2026-11-12"));

    // When
    fireEvent.mouseDown(screen.getByTestId("metrics-head"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, period: "2026-11-12..2026-11-16", menu: null });
  });

  it("Given a preset just picked with the menu open When the period button is clicked Then the menu closes", () => {
    // Given
    const { route } = mount([], { menu: "period" });
    fireEvent.click(screen.getByTestId("metrics-period-30d"));

    // When
    fireEvent.click(screen.getByTestId("metrics-period"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, period: "30d", menu: null });
  });

  it("Given the Floor menu open When a floor is chosen Then the menu closes", () => {
    // Given
    const { route } = mount([pr(at(22), { build: 60_000 })], { menu: "floor" });

    // When
    fireEvent.click(screen.getByTestId("metrics-floor-core"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, floor: "core", menu: null });
  });

  it("Given PRs up to 92k When opened Then Linear is pressed and the chart has a gridline labelled 0k at the bottom of the plot", () => {
    // Given
    const prs = [pr(at(22), { build: 60_000 }), pr(at(23), { build: 92_000 })];

    // When
    mount(prs);

    // Then
    expect([screen.getByTestId("metrics-scale-linear").getAttribute("aria-pressed"), screen.getByTestId("metrics-scale-log").getAttribute("aria-pressed")]).toEqual(["true", "false"]);
    const labels = [...screen.getByTestId("metrics-chart").querySelectorAll("text.us-ax[text-anchor='end']")].map((label) => label.textContent);
    expect(labels).toEqual(["0k", "20k", "40k", "60k", "80k", "100k"]);
    expect(screen.getByTestId("metrics-chart").querySelector("line.us-grid")!.getAttribute("y1")).toBe("274");
  });

  it("Given the page on the linear scale When Log is clicked Then the route's scale is log and its hash gains scale=log", () => {
    // Given
    const { route } = mount([pr(at(22), { build: 60_000 })]);

    // When
    fireEvent.click(screen.getByTestId("metrics-scale-log"));

    // Then
    expect(route().scale).toBe("log");
    expect(metricsHash(route())).toBe("#metrics/scale=log");
  });

  it("Given the page on the log scale When Linear is clicked Then the hash is plain #metrics again", () => {
    // Given
    const { route } = mount([pr(at(22), { build: 60_000 })], { scale: "log" });

    // When
    fireEvent.click(screen.getByTestId("metrics-scale-linear"));

    // Then
    expect(metricsHash(route())).toBe("#metrics");
  });

  it("Given the page on the log scale When a floor is chosen Then the scale stays log", () => {
    // Given
    const { route } = mount([pr(at(22), { build: 60_000 })], { scale: "log", menu: "floor" });

    // When
    fireEvent.click(screen.getByTestId("metrics-floor-bugs"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, floor: "bugs", scale: "log" });
  });
  it("Given a 19-line PR and a 20-line PR When opened Then the 19-line one is an open ring and the 20-line one a filled dot", () => {
    // Given
    const prs = [pr(at(22), { build: 60_000 }, { number: 501, changedLines: 19 }), pr(at(23), { build: 90_000 }, { number: 502, changedLines: 20 })];

    // When
    mount(prs);

    // Then
    expect(dot(501).getAttribute("class")).toBe("us-ring");
    expect(dot(502).getAttribute("class")).toBe("us-dot");
  });

  it("Given ordinary PRs and a 1-line PR at 70.7M per 100 lines When opened on the log scale Then the axis tops out at 200k and the ring sits on the top edge under ▲", () => {
    // Given
    const prs = [
      pr(at(20), { build: 35_000 }, { number: 701 }),
      pr(at(21), { build: 280_000 }, { number: 702 }),
      pr(at(22), { build: 707_000 }, { number: 703, changedLines: 1 }),
    ];

    // When
    mount(prs, { scale: "log" });

    // Then
    const labels = [...screen.getByTestId("metrics-chart").querySelectorAll("g > text.us-ax")].map((t) => t.textContent);
    expect(labels).toEqual(["25k", "50k", "100k", "200k"]);
    expect(dot(703).getAttribute("cy")).toBe("10.0");
    expect(screen.getByTestId("metrics-over-703")).toBeTruthy();
  });

  it("Given ordinary PRs and a 1-line PR at 70.7M per 100 lines When opened on the linear scale Then the top tick comes from the counted PRs and the ring is marked ▲", () => {
    // Given
    const prs = [
      pr(at(20), { build: 30_000 }, { number: 711 }),
      pr(at(21), { build: 92_000 }, { number: 712 }),
      pr(at(22), { build: 707_000 }, { number: 713, changedLines: 1 }),
    ];

    // When
    mount(prs);

    // Then
    const labels = [...screen.getByTestId("metrics-chart").querySelectorAll("g > text.us-ax")].map((t) => t.textContent);
    expect(labels.at(-1)).toBe("100k");
    expect(dot(713).getAttribute("cy")).toBe("10.0");
    expect(screen.getByTestId("metrics-over-713")).toBeTruthy();
  });

  it("Given counted PRs and a ring below them When opened on the log scale Then no PR is marked above the top", () => {
    // Given
    const prs = [pr(at(20), { build: 35_000 }), pr(at(21), { build: 280_000 }), pr(at(22), { build: 900 }, { changedLines: 1 })];

    // When
    mount(prs, { scale: "log" });

    // Then
    expect(screen.getByTestId("metrics-chart").querySelector("[data-testid^='metrics-over-']")).toBeNull();
  });

  it("Given PRs in the period When opened Then the legend names the dot, the ring and the ratio line", () => {
    // Given
    const prs = [pr(at(22), { build: 60_000 })];

    // When
    mount(prs);

    // Then
    const legend = text("metrics-legend");
    expect(legend).toContain("a merged PR");
    expect(legend).toContain("under 20 lines, not in the median");
    expect(legend).toContain("3-day ratio: tokens per 100 lines");
  });

  it("Given the weighted median line When opened Then the legend names the weighted median", () => {
    // When
    mount([pr(at(22), { build: 60_000 })], { line: "weighted-median" });

    // Then
    expect(text("metrics-legend")).toContain("3-day median, weighted by lines");
  });

  it("Given the median line When opened Then the legend names the plain median", () => {
    // When
    mount([pr(at(22), { build: 60_000 })], { line: "median" });

    // Then
    expect(text("metrics-legend")).toMatch(/3-day median$/);
  });

  it("Given the line off When opened Then the chart has no trend and the legend no line entry", () => {
    // When
    const { container } = mount([pr(at(21), { build: 60_000 }), pr(at(22), { build: 90_000 })], { line: "off" });

    // Then
    expect(screen.queryByTestId("metrics-trend")).toBeNull();
    expect(container.querySelector("[data-testid='metrics-legend'] .us-lline")).toBeNull();
  });

  it("Given the page When opened Then the Line button sits in the options row and reads Ratio", () => {
    // When
    mount([pr(at(22), { build: 60_000 })]);

    // Then
    expect(screen.getByTestId("metrics-options").contains(screen.getByTestId("metrics-line"))).toBe(true);
    expect(screen.getByTestId("metrics-line").getAttribute("aria-label")).toBe("Line Ratio");
  });

  it("Given the page When the Line button is clicked Then the menu opens with Ratio checked among the four lines", () => {
    // Given
    const { route } = mount([pr(at(22), { build: 60_000 })]);

    // When
    fireEvent.click(screen.getByTestId("metrics-line"));

    // Then
    expect(route().menu).toBe("line");
    const items = [...screen.getByTestId("metrics-line-menu").querySelectorAll("[role='menuitemradio']")];
    expect(items.map((item) => [item.textContent.replace("✓", ""), item.getAttribute("aria-checked")])).toEqual([
      ["Ratio", "true"],
      ["Weighted median", "false"],
      ["Median", "false"],
      ["Off", "false"],
    ]);
  });

  it("Given the Line menu open When Median is chosen Then the route takes the median line and the menu closes", () => {
    // Given
    const { route } = mount([pr(at(22), { build: 60_000 })], { menu: "line" });

    // When
    fireEvent.click(screen.getByTestId("metrics-line-median"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, line: "median" });
    expect(screen.queryByTestId("metrics-line-menu")).toBeNull();
  });

  it("Given the page When the Window button is clicked Then the menu opens with 3 days checked among the three windows", () => {
    // Given
    const { route } = mount([pr(at(22), { build: 60_000 })]);

    // When
    fireEvent.click(screen.getByTestId("metrics-window"));

    // Then
    expect(route().menu).toBe("window");
    const items = [...screen.getByTestId("metrics-window-menu").querySelectorAll("[role='menuitemradio']")];
    expect(items.map((item) => [item.textContent.replace("✓", ""), item.getAttribute("aria-checked")])).toEqual([
      ["1 day", "false"],
      ["3 days", "true"],
      ["7 days", "false"],
    ]);
  });

  it("Given the Window menu open When 7 days is chosen Then the route takes the 7-day window and the menu closes", () => {
    // Given
    const { route } = mount([pr(at(22), { build: 60_000 })], { menu: "window" });

    // When
    fireEvent.click(screen.getByTestId("metrics-window-7"));

    // Then
    expect(route()).toEqual({ ...METRICS_START, window: 7 });
    expect(screen.queryByTestId("metrics-window-menu")).toBeNull();
  });

  it("Given a counted PR on each of three days When switching through every line Then the headline median stays the same", () => {
    // Given
    const prs = [pr(at(21), { build: 40_000 }), pr(at(22), { build: 90_000 }, { changedLines: 300 }), pr(at(23), { build: 60_000 })];
    mount(prs);
    const medians = [text("metrics-median")];

    // When
    for (const line of ["weighted-median", "median", "off"]) {
      fireEvent.click(screen.getByTestId("metrics-line"));
      fireEvent.click(screen.getByTestId(`metrics-line-${line}`));
      medians.push(text("metrics-median"));
    }

    // Then
    expect(medians).toEqual(["30k", "30k", "30k", "30k"]);
  });

  it("Given the page When opened Then Linear / Log and Small PRs sit in the options row, not the filter row", () => {
    // When
    const { container } = mount([pr(at(22), { build: 60_000 })]);

    // Then
    const options = screen.getByTestId("metrics-options");
    expect([options.contains(screen.getByTestId("metrics-scale")), options.contains(screen.getByTestId("metrics-small"))]).toEqual([true, true]);
    expect(container.querySelector(".filter-row [data-testid='metrics-scale']")).toBeNull();
  });

  it("Given a ring above the top and a dot When Hide is clicked for small PRs Then no ring, ▲ or ring legend is left and the count stays", () => {
    // Given
    const prs = [
      pr(at(20), { build: 30_000 }, { number: 801 }),
      pr(at(21), { build: 9_000 }, { number: 802, changedLines: 19 }),
      pr(at(22), { build: 707_000 }, { number: 803, changedLines: 1 }),
    ];
    const { route } = mount(prs);

    // When
    fireEvent.click(screen.getByTestId("metrics-small-hide"));

    // Then
    const chart = screen.getByTestId("metrics-chart");
    expect([chart.querySelector(".us-ring"), chart.querySelector("[data-testid^='metrics-over-']")]).toEqual([null, null]);
    expect(screen.getByTestId("metrics-pr-801")).toBeTruthy();
    expect(text("metrics-legend")).not.toContain("under 20 lines");
    expect(text("metrics-count")).toBe("3");
    expect(metricsHash(route())).toBe("#metrics/small=hide");
  });

  it("Given only PRs under 20 lines in the period and a counted PR the day before When hidden on the log scale Then the axis keeps its ticks and the trend line has real coordinates", () => {
    // Given
    const prs = [pr(at(9), { build: 50_000 }), pr(at(20), { build: 60_000 }, { changedLines: 5 }), pr(at(22), { build: 90_000 }, { changedLines: 5 })];

    // When
    mount(prs, { scale: "log", small: "hide" });

    // Then
    const chart = screen.getByTestId("metrics-chart");
    expect(chart.querySelectorAll("g > text.us-ax").length).toBeGreaterThan(0);
    expect(screen.getByTestId("metrics-trend").getAttribute("points")).not.toContain("NaN");
  });

  it("Given small PRs hidden When Show is clicked Then the rings come back and the hash is plain #metrics", () => {
    // Given
    const { route } = mount([pr(at(22), { build: 60_000 }, { number: 811, changedLines: 5 })], { small: "hide" });

    // When
    fireEvent.click(screen.getByTestId("metrics-small-show"));

    // Then
    expect(dot(811).getAttribute("class")).toBe("us-ring");
    expect(screen.getByTestId("metrics-small-show").getAttribute("aria-pressed")).toBe("true");
    expect(metricsHash(route())).toBe("#metrics");
  });

  it("Given PRs in the last 2 weeks When opened Then the small line under the median reads median by lines and the range", () => {
    // Given
    const prs = [pr(at(22), { build: 60_000 })];

    // When
    mount(prs);

    // Then
    expect(screen.getByTestId("metrics-median").parentElement!.querySelector(".us-s")!.textContent).toBe("median by lines, 10 Nov – 23 Nov");
  });

  it("Given only PRs under 20 lines in the period When opened Then the median is a dash, there is no change and each PR is a ring", () => {
    // Given
    const prs = [
      pr(at(1), { build: 50_000 }),
      pr(at(20), { build: 60_000 }, { number: 601, changedLines: 5 }),
      pr(at(22), { build: 90_000 }, { number: 602, changedLines: 19 }),
    ];

    // When
    mount(prs);

    // Then
    expect([text("metrics-median"), text("metrics-count")]).toEqual(["–", "2"]);
    expect(screen.queryByTestId("metrics-change")).toBeNull();
    expect(screen.queryByTestId("metrics-empty")).toBeNull();
    expect([601, 602].map((n) => dot(n).getAttribute("class"))).toEqual(["us-ring", "us-ring"]);
    expect(screen.getByTestId("metrics-chart").querySelector("[data-testid^='metrics-over-']")).toBeNull();
  });
});
