import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import type { AgentSummary, WorkItemDetail } from "../data/types";
import { WORK_ITEM_DETAILS } from "../fixtures/sample";
import { TIMELINE_FOLD_LIMIT } from "../lib/timeline";
import { Timeline } from "./Timeline";

afterEach(cleanup);

function agent(station: string, number: number, status: AgentSummary["status"] = "done"): AgentSummary {
  return { station, number, status, startTime: "14:00", endTime: "14:30", duration: "30m 00s" };
}

function workItem(agents: AgentSummary[], status: WorkItemDetail["status"] = "running"): WorkItemDetail {
  return { ...WORK_ITEM_DETAILS["w-13"]!, id: "w-13", status, agents };
}

const VISITS = [agent("Build", 1), agent("Review", 1), agent("Build", 2, "running")];

const rowNames = () => screen.getAllByTestId("tl-agent").map((row) => row.querySelector(".wk-tl-name")?.textContent);

test("Given agents build 1, review 1 and build 2 When the Timeline renders Then it shows three rows named by agent, oldest first", () => {
  // Given
  const item = workItem(VISITS);

  // When
  render(<Timeline item={item} />);

  // Then
  expect(rowNames()).toEqual(["Build (1)", "Review", "Build (2)"]);
  expect(screen.getByTestId("work-item-timeline").querySelector(".wk-section-count")?.textContent).toBe("3");
});

test("Given agents build 1, review 1 and build 2 When the Timeline renders Then the build 2 row links to build-2's chat", () => {
  // Given
  const item = workItem(VISITS);

  // When
  render(<Timeline item={item} />);

  // Then
  const row = screen.getAllByTestId("tl-agent")[2]!;
  expect(row.getAttribute("href")).toBe("#work-item/w-13/agent=build-2");
});

test("Given a done work item with several visits When the Timeline renders Then its last row is Done", () => {
  // Given
  const item = workItem([agent("Build", 1), agent("Review", 1)], "done");

  // When
  render(<Timeline item={item} />);

  // Then
  const rows = screen.getByTestId("work-item-timeline").querySelectorAll(".wk-tl");
  expect(rows[rows.length - 1]?.getAttribute("data-testid")).toBe("tl-done");
  expect(within(screen.getByTestId("tl-done")).getByText("Done")).toBeTruthy();
});

test("Given more visits than the fold limit When the Timeline renders Then it shows N more visits for the older ones", () => {
  // Given
  const item = workItem(Array.from({ length: TIMELINE_FOLD_LIMIT + 3 }, (_, i) => agent("Build", i + 1)));

  // When
  render(<Timeline item={item} />);

  // Then
  expect(screen.getByTestId("tl-more").textContent).toBe("3 more visits");
  expect(screen.getAllByTestId("tl-agent")).toHaveLength(TIMELINE_FOLD_LIMIT);
});

test("Given a folded Timeline When N more visits is clicked Then every visit shows", () => {
  // Given
  const item = workItem(Array.from({ length: TIMELINE_FOLD_LIMIT + 3 }, (_, i) => agent("Build", i + 1)));
  render(<Timeline item={item} />);

  // When
  fireEvent.click(screen.getByTestId("tl-more"));

  // Then
  expect(screen.getAllByTestId("tl-agent")).toHaveLength(TIMELINE_FOLD_LIMIT + 3);
  expect(screen.queryByTestId("tl-more")).toBeNull();
});

test("Given a spawner with a running and a queued spawn When the Timeline renders Then each spawn row points back and the queued one says so", () => {
  // Given
  const spawn = (number: number, status: AgentSummary["status"]): AgentSummary => ({
    ...agent("Implement", number, status),
    parent: { station: "Build", number: 1 },
    title: `Part ${number}`,
  });
  const item = workItem([agent("Build", 1, "waiting"), spawn(1, "running"), spawn(2, "queued")]);

  // When
  render(<Timeline item={item} />);

  // Then
  const spawns = screen.getByTestId("work-item-timeline").querySelectorAll(".tl-row.spawn");
  expect([...spawns].map((row) => row.querySelector(".wk-tl-name")?.textContent)).toEqual([
    "Implement · Part 1",
    "Implement · Part 2",
  ]);
  expect([...spawns].map((row) => row.querySelector(".wk-tl-parent")?.textContent)).toEqual(["← Build", "← Build"]);
  expect([...spawns].map((row) => row.querySelector(".wk-tl-tag")?.textContent ?? null)).toEqual([null, "queued"]);
});

test("Given agents on the main line only When the Timeline renders Then no row is a spawn", () => {
  // Given
  const item = workItem(VISITS);

  // When
  render(<Timeline item={item} />);

  // Then
  expect(screen.getByTestId("work-item-timeline").querySelectorAll(".tl-row.spawn")).toHaveLength(0);
});
