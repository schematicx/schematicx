import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, expect, test } from "vitest";
import { ACTIVITY_START, type ActivityRoute } from "../lib/activityRoute";
import type { ActivityEvent } from "../types";
import { ActivityPage, type ActivityFactory } from "./ActivityPage";

afterEach(() => {
  cleanup();
  window.location.hash = "";
});

const NOW = new Date(2026, 10, 23, 12, 0).getTime();
const FACTORIES: ActivityFactory[] = [
  { key: "full", name: "Full", color: "blue" },
  { key: "minimal", name: "Minimal", color: "green" },
];

const MOVED: ActivityEvent = {
  at: new Date(2026, 10, 23, 9, 30).toISOString(), kind: "moved", workItem: "w-13", factory: "full",
  repo: "acme/layout-studio", issueNumber: 142, title: "Snap guides between frames", text: "moved from build to review",
};
const FAILED: ActivityEvent = {
  at: new Date(2026, 10, 22, 16, 5).toISOString(), kind: "fail", workItem: "w-11", factory: "gone",
  repo: "acme/billing", issueNumber: 57, title: "Prorate seat changes mid-cycle", text: "failed at build: claude exited 1",
};

const MERGED: ActivityEvent = {
  at: new Date(2026, 10, 23, 8, 0).toISOString(), kind: "merged", workItem: "w-12", factory: "minimal",
  repo: "acme/layout-studio", issueNumber: 138, title: "Document the new grid settings", text: "was merged (PR #212)",
};

function renderPage(events: ActivityEvent[], more = false) {
  render(<ActivityPage events={events} more={more} factories={FACTORIES} route={ACTIVITY_START} onRoute={() => {}} now={NOW} />);
}

// Holds the route as the address would, so picks and typing show on the page.
function Routed({ events, start }: { events: ActivityEvent[]; start: Partial<ActivityRoute> }) {
  const [route, setRoute] = useState<ActivityRoute>({ ...ACTIVITY_START, ...start });
  return <ActivityPage events={events} more={false} factories={FACTORIES} route={route} onRoute={setRoute} now={NOW} />;
}

const listed = () => screen.queryAllByTestId("activity-row").map((row) => row.querySelector(".ac-id")!.textContent);
const count = (id: string) => screen.getByTestId(id).textContent;

test("Given a move today and a failure yesterday When the page renders Then each row shows its time, kind, work item, text and factory under its day", () => {
  // Given
  const events = [FAILED, MOVED];

  // When
  renderPage(events);

  // Then
  expect(screen.getAllByTestId("activity-day").map((d) => d.textContent)).toEqual(["Today1 event", "Yesterday1 event"]);
  const rows = screen.getAllByTestId("activity-row");
  expect(rows.map((r) => r.textContent)).toEqual([
    "09:30w-13Snap guides between framesmoved from build to reviewFull",
    "16:05w-11Prorate seat changes mid-cyclefailed at build: claude exited 1gone",
  ]);
  expect(within(rows[0]!).getByLabelText("Moved on")).toBeTruthy();
  expect(within(rows[1]!).getByLabelText("Failed")).toBeTruthy();
});

test("Given a row When it is clicked Then the work item's page opens with its way back to Activity", () => {
  // Given
  renderPage([MOVED]);

  // When
  fireEvent.click(screen.getByTestId("activity-row"));

  // Then
  expect(window.location.hash).toBe("#work-item/w-13/back=activity");
});

test("Given no events When the page renders Then it shows the empty state and no rows", () => {
  // Given
  const events: ActivityEvent[] = [];

  // When
  renderPage(events);

  // Then
  expect(screen.getByTestId("activity-empty").textContent).toContain("Nothing has happened yet.");
  expect(screen.queryAllByTestId("activity-row")).toEqual([]);
});

test("Given the server cut older events When the page renders Then it says older events are not shown", () => {
  // Given
  const more = true;

  // When
  renderPage([MOVED], more);

  // Then
  expect(screen.getByTestId("activity-more").textContent).toBe("Older events in this period are not shown.");
});

test("Given three events When the Failed kind is picked Then only the failure is listed", () => {
  // Given
  render(<Routed events={[MOVED, FAILED, MERGED]} start={{ menu: "event" }} />);

  // When
  fireEvent.click(screen.getByTestId("activity-event-fail"));

  // Then
  expect(listed()).toEqual(["w-11"]);
  expect(screen.getByTestId("activity-event").textContent).toBe("EventFailed▾");
});

test("Given three events When the Minimal factory is picked Then only Minimal's event is listed", () => {
  // Given
  render(<Routed events={[MOVED, FAILED, MERGED]} start={{ menu: "factory" }} />);

  // When
  fireEvent.click(screen.getByTestId("activity-factory-minimal"));

  // Then
  expect(listed()).toEqual(["w-12"]);
});

test("Given three events When a search is typed Then only the events whose title, text, ref or issue match are listed", () => {
  // Given
  render(<Routed events={[MOVED, FAILED, MERGED]} start={{}} />);

  // When
  fireEvent.change(screen.getByTestId("activity-search"), { target: { value: "#57" } });

  // Then
  expect(listed()).toEqual(["w-11"]);
});

test("Given the Event and Factory menus open When a search is typed Then their counts stay put", () => {
  // Given
  render(<Routed events={[MOVED, FAILED, MERGED]} start={{ menu: "event" }} />);
  const before = [count("activity-event-count-moved"), count("activity-event-count-merged"), count("activity-event-count-fail")];

  // When
  fireEvent.change(screen.getByTestId("activity-search"), { target: { value: "snap" } });

  // Then
  expect([count("activity-event-count-moved"), count("activity-event-count-merged"), count("activity-event-count-fail")]).toEqual(before);
  expect(before).toEqual(["1", "1", "1"]);
});

test("Given events When a search matches none of them Then the no-match line names the search and no empty page shows", () => {
  // Given
  render(<Routed events={[MOVED, FAILED]} start={{}} />);

  // When
  fireEvent.change(screen.getByTestId("activity-search"), { target: { value: "zzz" } });

  // Then
  expect(screen.getByTestId("activity-none").textContent).toBe("No events match “zzz”.");
  expect(screen.queryByTestId("activity-empty")).toBeNull();
});

test("Given events today and yesterday When the 7d period shows Then seven day bars count them, today's last and current", () => {
  // Given
  const route = { ...ACTIVITY_START, period: "7d" as const };

  // When
  render(<ActivityPage events={[MOVED, FAILED, MERGED]} more={false} factories={FACTORIES} route={route} onRoute={() => {}} now={NOW} />);

  // Then
  const bars = screen.getAllByTestId(/^activity-bar-\d+$/);
  expect(bars.map((bar) => bar.querySelector(".ac-bn")!.textContent)).toEqual(["", "", "", "", "", "1", "2"]);
  expect(bars[6]!.className).toContain("now");
});
