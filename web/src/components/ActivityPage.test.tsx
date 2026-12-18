import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import type { ActivityEvent } from "../types";
import { ActivityPage, type ActivityFactory } from "./ActivityPage";

afterEach(() => {
  cleanup();
  window.location.hash = "";
});

const NOW = new Date(2026, 10, 23, 12, 0).getTime();
const FACTORIES: ActivityFactory[] = [{ key: "full", name: "Full" }];

const MOVED: ActivityEvent = {
  at: new Date(2026, 10, 23, 9, 30).toISOString(), kind: "moved", workItem: "w-13", factory: "full",
  repo: "acme/layout-studio", issueNumber: 142, title: "Snap guides between frames", text: "moved from build to review",
};
const FAILED: ActivityEvent = {
  at: new Date(2026, 10, 22, 16, 5).toISOString(), kind: "fail", workItem: "w-11", factory: "gone",
  repo: "acme/billing", issueNumber: 57, title: "Prorate seat changes mid-cycle", text: "failed at build: claude exited 1",
};

function renderPage(events: ActivityEvent[], more = false) {
  render(<ActivityPage events={events} more={more} factories={FACTORIES} now={NOW} />);
}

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

test("Given a row When it is clicked Then the work item's page opens", () => {
  // Given
  renderPage([MOVED]);

  // When
  fireEvent.click(screen.getByTestId("activity-row"));

  // Then
  expect(window.location.hash).toBe("#work-item/w-13");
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
  expect(screen.getByTestId("activity-more").textContent).toBe("Older events are not shown.");
});
