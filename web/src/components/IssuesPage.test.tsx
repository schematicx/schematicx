import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { WorkItemStatus, WorkItemSummary } from "../data/types";
import { ISSUES_START, type IssuesRoute, issuesHash } from "../lib/issues";
import type { FactoryWire } from "../types";
import { IssuesPage } from "./IssuesPage";

afterEach(() => {
  cleanup();
  window.location.hash = "";
});

const item = (id: string, status: WorkItemStatus, more: Partial<WorkItemSummary> = {}): WorkItemSummary => ({
  id,
  factory: "full",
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
  item("w-1", "waiting", { waitingFor: "person_approval", waitingPr: 12 }),
  item("w-2", "failed"),
  item("w-3", "failed"),
  item("w-4", "running"),
  item("w-5", "done"),
  item("w-6", "done"),
  item("w-7", "done"),
];

const FACTORIES: FactoryWire[] = [
  { key: "full", name: "Full", letter: "F", color: "oklch(0.66 0.08 160)", stations: [{ name: "Build", kind: "agent" }, { name: "Review", kind: "agent" }, { name: "Docs", kind: "agent" }], pendingEdits: [] },
  { key: "minimal", name: "Minimal", letter: "M", color: "oklch(0.68 0.12 230)", stations: [{ name: "Build", kind: "agent" }, { name: "Docs", kind: "agent" }], pendingEdits: [] },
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
      factories={FACTORIES}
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

describe("the Factory filter", () => {
  const TWO_FACTORIES = [
    item("w-1", "waiting", { factory: "full" }),
    item("w-2", "failed", { factory: "full" }),
    item("w-3", "done", { factory: "full" }),
    item("w-4", "failed", { factory: "minimal" }),
    item("w-5", "done", { factory: "minimal" }),
    item("w-6", "done", { factory: "minimal" }),
  ];

  it("Given work items of two factories When Minimal is chosen in the Factory menu Then only its rows are listed and the hash names it", () => {
    // Given
    const navigations: Navigation[] = [];
    mount({}, TWO_FACTORIES, navigations);
    fireEvent.click(screen.getByTestId("issues-factory"));

    // When
    fireEvent.click(screen.getByTestId("issues-factory-minimal"));

    // Then
    expect(rowIds()).toEqual(["w-4", "w-5", "w-6"]);
    expect(issuesHash(navigations.at(-1)!.route)).toBe("#issues/factory=minimal");
  });

  it("Given Done is chosen When the Factory menu opens Then it lists All factories and each factory with its count under Done", () => {
    // Given
    mount({ status: "done" }, TWO_FACTORIES);

    // When
    fireEvent.click(screen.getByTestId("issues-factory"));

    // Then
    const keys = ["all", "full", "minimal"];
    expect(keys.map((key) => screen.getByTestId(`issues-factory-label-${key}`).textContent)).toEqual(["All factories", "Full", "Minimal"]);
    expect(keys.map((key) => screen.getByTestId(`issues-factory-count-${key}`).textContent)).toEqual(["3", "1", "2"]);
  });

  it("Given Minimal is chosen When the Status menu opens Then its counts are Minimal's alone", () => {
    // Given
    mount({ factory: "minimal" }, TWO_FACTORIES);

    // When
    fireEvent.click(screen.getByTestId("issues-status"));

    // Then
    const counts = ["all", "need", "fail", "run", "done"].map((key) => screen.getByTestId(`issues-status-count-${key}`).textContent);
    expect(counts).toEqual(["3", "0", "1", "0", "2"]);
  });

  it("Given a factory key no factory has When the page shows Then every factory's rows are listed under Factory All", () => {
    // Given
    const start = { factory: "nope" };

    // When
    mount(start, TWO_FACTORIES);

    // Then
    expect(rowIds()).toHaveLength(6);
    expect(screen.getByTestId("issues-factory").textContent).toBe("FactoryAll▾");
  });
});

describe("the Station filter", () => {
  const SPREAD = [
    item("w-1", "waiting", { factory: "full", station: "Build" }),
    item("w-2", "failed", { factory: "full", station: "Build" }),
    item("w-3", "failed", { factory: "full", station: "Review" }),
    item("w-4", "done", { factory: "full", station: "Docs" }),
    item("w-5", "failed", { factory: "minimal", station: "Build" }),
    item("w-6", "done", { factory: "minimal", station: "Build" }),
    item("w-7", "done", { factory: "minimal", station: "Docs" }),
  ];
  const countsOf = (picker: string, keys: string[]) => keys.map((key) => screen.getByTestId(`${picker}-count-${key}`).textContent);

  it("Given work items at three stations When Build is chosen in the Station menu Then only Build's rows are listed and the hash names it", () => {
    // Given
    const navigations: Navigation[] = [];
    mount({}, SPREAD, navigations);
    fireEvent.click(screen.getByTestId("issues-station"));

    // When
    fireEvent.click(screen.getByTestId("issues-station-Build"));

    // Then
    expect(rowIds().sort()).toEqual(["w-1", "w-2", "w-5", "w-6"]);
    expect(issuesHash(navigations.at(-1)!.route)).toBe("#issues/station=Build");
  });

  it("Given Failed is chosen When the Station menu opens Then it lists All stations then each station alphabetically with its failed count", () => {
    // Given
    mount({ status: "fail" }, SPREAD);

    // When
    fireEvent.click(screen.getByTestId("issues-station"));

    // Then
    const keys = ["all", "Build", "Docs", "Review"];
    expect(keys.map((key) => screen.getByTestId(`issues-station-label-${key}`).textContent)).toEqual(["All stations", "Build", "Docs", "Review"]);
    expect(countsOf("issues-station", keys)).toEqual(["3", "2", "0", "1"]);
  });

  it("Given Failed, Minimal and Build are chosen When each menu is opened Then every count is narrowed by the other two choices", () => {
    // Given
    mount({ status: "fail", factory: "minimal", station: "Build" }, SPREAD);

    // When
    fireEvent.click(screen.getByTestId("issues-status"));
    const status = countsOf("issues-status", ["all", "need", "fail", "run", "done"]);
    fireEvent.click(screen.getByTestId("issues-factory"));
    const factory = countsOf("issues-factory", ["all", "full", "minimal"]);
    fireEvent.click(screen.getByTestId("issues-station"));
    const station = countsOf("issues-station", ["all", "Build", "Docs", "Review"]);

    // Then
    expect({ status, factory, station }).toEqual({
      status: ["2", "0", "1", "0", "1"],
      factory: ["2", "1", "1"],
      station: ["1", "1", "0", "0"],
    });
  });

  it("Given the Status menu is open When the Station menu opens Then it is the only menu open", () => {
    // Given
    const navigations: Navigation[] = [];
    mount({ statusMenu: true, factoryMenu: true, sortMenu: true }, SPREAD, navigations);

    // When
    fireEvent.click(screen.getByTestId("issues-station"));

    // Then
    expect(issuesHash(navigations.at(-1)!.route)).toBe("#issues/station-menu");
  });

  it("Given a station name no work item is at When the page shows Then every row is listed under Station All", () => {
    // Given
    const start = { station: "nowhere" };

    // When
    mount(start, SPREAD);

    // Then
    expect(rowIds()).toHaveLength(7);
    expect(screen.getByTestId("issues-station").textContent).toBe("StationAll▾");
  });

  it("Given a factory's station with no work items at it When the page opens on it Then that station stays chosen with no rows", () => {
    // Given
    const elsewhere = SPREAD.map((workItem) => (workItem.station === "Build" ? { ...workItem, station: "Review" } : workItem));
    const navigations: Navigation[] = [];

    // When
    mount({ station: "Build" }, elsewhere, navigations);

    // Then
    expect(screen.getByTestId("issues-station").textContent).toBe("StationBuild▾");
    expect(screen.getByTestId("issues-empty").textContent).toBe("No work items matchin any status at Build");
    expect(navigations).toEqual([]);
  });

  it("Given Failed and a station with no failed work items When the page shows Then it says no work items match, in Failed at that station", () => {
    // Given
    const start = { status: "fail" as const, station: "Docs" };

    // When
    mount(start, SPREAD);

    // Then
    expect(screen.getByTestId("issues-empty").textContent).toBe("No work items matchin Failed at Docs");
  });

  it("Given Done, Full and Build with nothing there When the page shows Then the empty text names the status, factory and station", () => {
    // Given
    const start = { status: "done" as const, factory: "full", station: "Build" };

    // When
    mount(start, SPREAD);

    // Then
    expect(screen.getByTestId("issues-empty").textContent).toBe("No work items matchin Done on Full at Build");
  });
});

describe("a row", () => {
  it("Given a row waiting for approval of its PR When the page shows Then it reads its number, title, repo, station and reason", () => {
    // Given
    const items = [item("w-1", "waiting", { waitingFor: "person_approval", waitingPr: 12 })];

    // When
    mount({}, items);

    // Then
    expect(screen.getByTestId("issue-row-w-1").textContent).toBe("#101 Item w-1acme/billing · Build · Waiting for you to approve PR #12›");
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

describe("paging Done and All", () => {
  let observers: Set<FakeObserver>;

  class FakeObserver {
    constructor(private readonly callback: IntersectionObserverCallback) {}
    observe() {
      observers.add(this);
    }
    disconnect() {
      observers.delete(this);
    }
    fire() {
      this.callback([{ isIntersecting: true } as IntersectionObserverEntry], this as unknown as IntersectionObserver);
    }
  }

  const scrollToEnd = () => act(() => [...observers].forEach((o) => o.fire()));
  const many = (prefix: string, status: WorkItemStatus, n: number) => Array.from({ length: n }, (_, i) => item(`${prefix}-${i + 1}`, status));

  beforeEach(() => {
    observers = new Set();
    vi.stubGlobal("IntersectionObserver", FakeObserver);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("Given 70 done work items When Done is shown Then 30 rows are listed with the sentinel after them", () => {
    // Given
    const items = many("d", "done", 70);

    // When
    mount({ status: "done" }, items);

    // Then
    expect([rowIds().length, screen.queryByTestId("issues-more") !== null]).toEqual([30, true]);
  });

  it("Given 70 done work items shown under Done When the end of the list scrolls into view twice Then 60 and then all 70 rows are listed and the sentinel is gone", () => {
    // Given
    mount({ status: "done" }, many("d", "done", 70));

    // When
    scrollToEnd();
    const afterOne = rowIds().length;
    scrollToEnd();

    // Then
    expect([afterOne, rowIds().length, screen.queryByTestId("issues-more")]).toEqual([60, 70, null]);
  });

  it("Given 40 failed work items When Failed is shown Then all 40 rows are listed with no sentinel", () => {
    // Given
    const items = many("f", "failed", 40);

    // When
    mount({ status: "fail" }, items);

    // Then
    expect([rowIds().length, screen.queryByTestId("issues-more")]).toEqual([40, null]);
  });

  it("Given Done scrolled to 60 rows of 70 When All is chosen in the Status menu Then All starts again at 30 rows", () => {
    // Given
    mount({ status: "done" }, many("d", "done", 70));
    scrollToEnd();

    // When
    fireEvent.click(screen.getByTestId("issues-status"));
    fireEvent.click(screen.getByTestId("issues-status-all"));

    // Then
    expect([rowIds().length, screen.queryByTestId("issues-more") !== null]).toEqual([30, true]);
  });
});
