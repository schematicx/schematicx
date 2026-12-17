import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it } from "vitest";
import type { WorkItemStatus, WorkItemSummary } from "../data/types";
import { ISSUES_START, type IssuesRoute } from "../lib/issues";
import { IssuesPage } from "./IssuesPage";

afterEach(() => {
  cleanup();
  window.location.hash = "";
});

const item = (id: string, status: WorkItemStatus, more: Partial<WorkItemSummary> = {}): WorkItemSummary => ({
  id,
  issue: Number(id.slice(2)) + 100,
  title: `Item ${id}`,
  repo: "acme/billing",
  station: "Build",
  status,
  started: "3 Dec 14:20",
  ...more,
});

const ITEMS = [
  item("w-1", "waiting", { waitingPr: 12 }),
  item("w-2", "failed"),
  item("w-3", "failed"),
  item("w-4", "running"),
  item("w-5", "done"),
  item("w-6", "done"),
  item("w-7", "done"),
];

function Routed({ items, start }: { items: WorkItemSummary[]; start: Partial<IssuesRoute> }) {
  const [route, setRoute] = useState<IssuesRoute>({ ...ISSUES_START, ...start });
  return <IssuesPage items={items} route={route} onRoute={setRoute} />;
}

const mount = (start: Partial<IssuesRoute> = {}, items = ITEMS) => render(<Routed items={items} start={start} />);
const rowIds = () => screen.queryAllByTestId(/^issue-row-/).map((row) => row.dataset.testid!.slice("issue-row-".length));

describe("the Status filter", () => {
  it.each([
    ["all", ["w-1", "w-2", "w-3", "w-4", "w-5", "w-6", "w-7"]],
    ["need", ["w-1"]],
    ["fail", ["w-2", "w-3"]],
    ["run", ["w-4"]],
    ["done", ["w-5", "w-6", "w-7"]],
  ] as const)("Given work items of every status When %s is chosen in the menu Then only its rows are listed", (status, ids) => {
    // Given
    mount();
    fireEvent.click(screen.getByTestId("issues-status"));

    // When
    fireEvent.click(screen.getByTestId(`issues-status-${status}`));

    // Then
    expect(rowIds()).toEqual(ids);
  });

  it("Given work items of every status When the Status menu opens Then each status shows its count", () => {
    // Given
    mount();

    // When
    fireEvent.click(screen.getByTestId("issues-status"));

    // Then
    const counts = ["all", "need", "fail", "run", "done"].map((key) => screen.getByTestId(`issues-status-count-${key}`).textContent);
    expect(counts).toEqual(["7", "1", "2", "1", "3"]);
  });

  it("Given Failed is chosen When the page shows Then the Status button shows Failed's count", () => {
    // Given
    const start = { status: "fail" } as const;

    // When
    mount(start);

    // Then
    expect(screen.getByTestId("issues-status").textContent).toBe("StatusFailed 2▾");
  });

  it("Given Done is chosen When the page shows Then the Status button shows no count", () => {
    // Given
    const start = { status: "done" } as const;

    // When
    mount(start);

    // Then
    expect(screen.getByTestId("issues-status").textContent).toBe("StatusDone▾");
  });
});

describe("a row", () => {
  it("Given a waiting row with an approved PR When the page shows Then it reads its number, title, repo, station and reason", () => {
    // Given
    const items = [item("w-1", "waiting", { waitingPr: 12 })];

    // When
    mount({}, items);

    // Then
    expect(screen.getByTestId("issue-row-w-1").textContent).toBe("#101 Item w-1acme/billing · Build · Review approved PR #12›");
  });

  it("Given a scheduled work item When the page shows Then its row has no issue number", () => {
    // Given
    const items = [item("w-1", "running", { issue: 0, scheduledBy: "sweep", title: "Sweep · Wed 09:00", station: "sweep" })];

    // When
    mount({}, items);

    // Then
    expect(screen.getByTestId("issue-row-w-1").textContent).toBe("Sweep · Wed 09:00acme/billing · sweep · Working›");
  });

  it("Given the list When a row is clicked Then the address goes to its work item", () => {
    // Given
    mount();

    // When
    fireEvent.click(screen.getByTestId("issue-row-w-3"));

    // Then
    expect(window.location.hash).toBe("#work-item/w-3");
  });
});

describe("the empty list", () => {
  it.each([
    ["all", "No work items yet"],
    ["need", "Nothing needs you"],
    ["done", "Nothing done yet"],
  ] as const)("Given no work items When %s is shown Then the status's own empty text shows", (status, title) => {
    // Given
    const items: WorkItemSummary[] = [];

    // When
    mount({ status }, items);

    // Then
    expect(screen.getByTestId("issues-empty").textContent).toContain(title);
  });
});
