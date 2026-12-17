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
  startedAt: "2026-12-03T14:20:00Z",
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

interface Navigation {
  route: IssuesRoute;
  replace: boolean;
}

function Routed({ items, start, navigations }: { items: WorkItemSummary[]; start: Partial<IssuesRoute>; navigations: Navigation[] }) {
  const [route, setRoute] = useState<IssuesRoute>({ ...ISSUES_START, ...start });
  return (
    <IssuesPage
      items={items}
      route={route}
      onRoute={(next, how) => {
        navigations.push({ route: next, replace: how?.replace ?? false });
        setRoute(next);
      }}
    />
  );
}

const mount = (start: Partial<IssuesRoute> = {}, items = ITEMS, navigations: Navigation[] = []) => render(<Routed items={items} start={start} navigations={navigations} />);
const rowIds = () => screen.queryAllByTestId(/^issue-row-/).map((row) => row.dataset.testid!.slice("issue-row-".length));

describe("the Status filter", () => {
  it.each([
    ["all", ["w-1", "w-2", "w-3", "w-4", "w-5", "w-6", "w-7"]],
    ["need", ["w-1"]],
    ["fail", ["w-2", "w-3"]],
    ["run", ["w-4"]],
    ["done", ["w-7", "w-6", "w-5"]],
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

const DATED = [
  item("w-1", "running", { issue: 7, startedAt: "2026-12-03T10:00:00Z" }),
  item("w-2", "done", { issue: 142, startedAt: "2026-12-01T09:00:00Z" }),
  item("w-3", "done", { issue: 30, startedAt: "2026-12-03T15:00:00Z" }),
  item("w-4", "failed", { issue: 90, startedAt: "2026-12-02T08:00:00Z" }),
];

describe("the sort", () => {
  it("Given Done with no sort chosen When the page shows Then done rows are newest first", () => {
    // Given
    const start = { status: "done" } as const;

    // When
    mount(start, DATED);

    // Then
    expect(rowIds()).toEqual(["w-3", "w-2"]);
  });

  it("Given All with no sort chosen When the page shows Then open rows come first, longest waiting first, then done ones", () => {
    // Given
    const start = {};

    // When
    mount(start, DATED);

    // Then
    expect(rowIds()).toEqual(["w-4", "w-1", "w-2", "w-3"]);
  });

  it("Given Done When Number is chosen in the Sort menu Then the rows go by issue number, highest first", () => {
    // Given
    mount({ status: "done" }, DATED);
    fireEvent.click(screen.getByTestId("issues-sort"));

    // When
    fireEvent.click(screen.getByTestId("issues-sort-number"));

    // Then
    expect(rowIds()).toEqual(["w-2", "w-3"]);
  });

  it("Given the Sort menu open When Newest is chosen Then it is a new history entry, not a replaced one", () => {
    // Given
    const navigations: Navigation[] = [];
    mount({ sortMenu: true }, DATED, navigations);

    // When
    fireEvent.click(screen.getByTestId("issues-sort-recent"));

    // Then
    expect(navigations).toEqual([{ route: { ...ISSUES_START, sort: "recent" }, replace: false }]);
  });
});

describe("the search", () => {
  it("Given work items When #142 is searched Then only issue 142 is listed", () => {
    // Given
    const start = { q: "#142" };

    // When
    mount(start, DATED);

    // Then
    expect(rowIds()).toEqual(["w-2"]);
  });

  it("Given a search When the Status menu opens Then the counts are those of every work item", () => {
    // Given
    mount({ q: "#142" }, DATED);

    // When
    fireEvent.click(screen.getByTestId("issues-status"));

    // Then
    const counts = ["all", "need", "fail", "run", "done"].map((key) => screen.getByTestId(`issues-status-count-${key}`).textContent);
    expect(counts).toEqual(["4", "0", "1", "1", "2"]);
  });

  it("Given the page When three characters are typed Then each replaces the history entry", () => {
    // Given
    const navigations: Navigation[] = [];
    mount({}, DATED, navigations);
    const field = screen.getByTestId("issues-search");

    // When
    for (const text of ["s", "sn", "sna"]) fireEvent.change(field, { target: { value: text } });

    // Then
    expect(navigations.map((n) => [n.route.q, n.replace])).toEqual([
      ["s", true],
      ["sn", true],
      ["sna", true],
    ]);
  });

  it("Given Failed and a search with no match When the page shows Then it names the search and the status", () => {
    // Given
    const start = { status: "fail", q: "zebra" } as const;

    // When
    mount(start, DATED);

    // Then
    expect(screen.getByTestId("issues-empty").textContent).toBe("No work items match “zebra”in Failed");
  });
});
