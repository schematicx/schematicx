import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { FactoryWorkItem } from "../lib/inbox";
import { prsHash, PRS_START, type PrsRoute } from "../lib/pullRequests";
import type { PullRequestLink, WorkItem } from "../issueTypes";
import { PullRequestsPage } from "./PullRequestsPage";

afterEach(cleanup);

const NOW = 1_000_000_000_000;
const MIN = 60_000;

const pr = (number: number, patch: Partial<PullRequestLink> = {}): PullRequestLink => ({ number, title: `PR ${number}`, url: "", spec: false, merged: false, ...patch });
const ticket = (number: number, pullRequests: PullRequestLink[], patch: Partial<WorkItem> = {}): WorkItem => ({
  id: `t${number}`, number, ref: `C-${number}`, links: [], title: `Ticket ${number}`, repo: "o/r", route: [], currentStation: "build", currentTitle: "Build", status: "running", since: NOW - 5 * MIN, agents: [], pullRequests, subIssues: [], stations: {}, ...patch,
});

const FLOORS = [
  { key: "bugs", name: "bugs", color: "oklch(0.66 0.15 30)" },
  { key: "core", name: "core", color: "oklch(0.68 0.12 230)" },
  { key: "minimal", name: "minimal", color: "oklch(0.66 0.08 160)" },
];

interface HarnessProps {
  tickets: FactoryWorkItem[];
  start: Partial<PrsRoute>;
  onSelect: (floor: string, workItemId: string) => void;
  onHash: (hash: string) => void;
}

function Harness({ tickets, start, onSelect, onHash }: HarnessProps) {
  const [route, setRoute] = useState<PrsRoute>({ ...PRS_START, ...start });
  return (
    <PullRequestsPage
      workItems={tickets}
      floors={FLOORS}
      route={route}
      onRoute={(next) => {
        onHash(prsHash(next));
        setRoute(next);
      }}
      onSelect={onSelect}
      now={NOW}
    />
  );
}

const mountFloors = (tickets: FactoryWorkItem[], onSelect = vi.fn(), start: Partial<PrsRoute> = {}, onHash: (hash: string) => void = () => {}) => {
  render(<Harness tickets={tickets} start={start} onSelect={onSelect} onHash={onHash} />);
  return onSelect;
};
const mount = (tickets: WorkItem[], onSelect = vi.fn(), start: Partial<PrsRoute> = {}) => mountFloors(tickets.map((t) => ({ factory: "core", workItem: t })), onSelect, start);
const rowOf = (n: number) => screen.getByTestId(`pr-row-${n}`);
const order = () => [...document.querySelectorAll("[data-testid^='pr-row-']")].map((el) => el.getAttribute("data-testid")!);
const type = (text: string) => fireEvent.change(screen.getByTestId("prs-search"), { target: { value: text } });
const menuCounts = () => ["open", "need", "merged", "all"].map((key) => Number(screen.getByTestId(`prs-status-count-${key}`).textContent));

// #10 waits for the person, #20 is in review, #30 and #31 are merged; newest first that is #10, #20, then #31, #30.
const EVERY_STATE = () => [
  ticket(1, [pr(30, { merged: true, title: "Fix login" }), pr(31, { merged: true })], { since: NOW - 9 * MIN }),
  ticket(2, [pr(20, { title: "Export invoices" })], { since: NOW - 7 * MIN }),
  ticket(3, [pr(10)], { status: "needs-input", waitingOn: "github", waitingPr: 10 }),
];

describe("Pull requests page", () => {
  it("Given a needs-you, an in-review and a merged PR, newest first, and Status All When rendered Then rows show in that order with their state classes and text", () => {
    // Given
    const tickets = [
      ticket(1, [pr(30, { merged: true })], { since: NOW - 9 * MIN }),
      ticket(2, [pr(20)], { since: NOW - 7 * MIN }),
      ticket(3, [pr(10)], { status: "needs-input", waitingOn: "github", waitingPr: 10 }),
    ];

    // When
    mount(tickets, vi.fn(), { status: "all" });

    // Then
    expect(order()).toEqual(["pr-row-10", "pr-row-20", "pr-row-30"]);
    expect(rowOf(10).querySelector(".list-glyph")!.className).toContain("pr-needs-you");
    expect(rowOf(20).querySelector(".list-glyph")!.className).toContain("pr-in-review");
    expect(rowOf(30).querySelector(".list-glyph")!.className).toContain("pr-merged");
    expect(rowOf(10).querySelector(".is-sub")!.textContent).toBe("Work item C-3 · Approved · waiting for you to merge · 5m");
    expect(rowOf(20).querySelector(".is-sub")!.textContent).toBe("Work item C-2 · In review · 7m");
    expect(rowOf(30).querySelector(".is-sub")!.textContent).toBe("Work item C-1 · Merged · 9m");
  });

  it.each([
    ["person_approval", "Work item C-3 · Waiting for you to approve · 5m"],
    ["person_reply", "Work item C-3 · Waiting for your reply · 5m"],
    ["github_approvals", "Work item C-3 · Waiting for approvals · 5m"],
  ] as const)("Given an open PR its work item is held on for %s When rendered Then its subline says what the person owes", (waitingFor, text) => {
    // Given
    const tickets = [ticket(3, [pr(12)], { status: "needs-input", waitingOn: "github", waitingFor, waitingPr: 12 })];

    // When
    mount(tickets);

    // Then
    expect(rowOf(12).querySelector(".is-sub")!.textContent).toBe(text);
  });

  it("Given an open PR its work item waits on for its checks When rendered Then its subline says it waits for its checks", () => {
    // Given
    const tickets = [ticket(3, [pr(12)], { waitingOn: "github", waitingFor: "pr_settled", waitingPr: 12 })];

    // When
    mount(tickets);

    // Then
    expect(rowOf(12).querySelector(".is-sub")!.textContent).toBe("Work item C-3 · Waiting for its checks · 5m");
  });

  it("Given a PR of a work item C-70 without an issue When rendered Then its subline names the work item by its ref", () => {
    // Given
    const tickets = [ticket(0, [pr(20)], { id: "w1", ref: "C-70", number: undefined, title: "Tidy the copy" })];

    // When
    mount(tickets);

    // Then
    expect(rowOf(20).querySelector(".is-sub")!.textContent).toBe("Work item C-70 · In review · 5m");
  });

  it("Given PRs of one state with different ages When rendered Then newest first and, on equal age, the higher number first", () => {
    // Given
    const tickets = [
      ticket(1, [pr(5), pr(9)], { since: NOW - 10 * MIN }),
      ticket(2, [pr(3)], { since: NOW - 2 * MIN }),
    ];

    // When
    mount(tickets);

    // Then
    expect(order()).toEqual(["pr-row-3", "pr-row-9", "pr-row-5"]);
  });

  it("Given a PR five minutes old When rendered Then its age ends the second line and no age column is drawn", () => {
    // Given
    const tickets = [ticket(7, [pr(141, { title: "Export invoices" })])];

    // When
    mount(tickets);

    // Then
    expect(rowOf(141).querySelector(".is-title")!.textContent).toBe("#141 Export invoices");
    expect(rowOf(141).querySelector(".is-sub")!.textContent).toBe("Work item C-7 · In review · 5m");
    expect(rowOf(141).querySelector(".list-age")).toBeNull();
  });

  it("Given a PR with 214 additions and 38 deletions When rendered Then the row shows the diff as counts and blocks", () => {
    // Given
    const tickets = [ticket(7, [pr(141, { additions: 214, deletions: 38 })])];

    // When
    mount(tickets);

    // Then
    const stat = within(rowOf(141)).getByTestId("diff-stat");
    expect(stat.querySelector(".diff-add")!.textContent).toBe("+214");
    expect(stat.querySelector(".diff-del")!.textContent).toBe("−38");
    expect(stat.querySelectorAll(".diff-block.add")).toHaveLength(4);
    expect(stat.querySelectorAll(".diff-block.del")).toHaveLength(1);
  });

  it("Given a PR with additions only When rendered Then the diff counts no deletions", () => {
    // Given
    const tickets = [ticket(7, [pr(23, { additions: 12 })])];

    // When
    mount(tickets);

    // Then
    const stat = within(rowOf(23)).getByTestId("diff-stat");
    expect(stat.querySelector(".diff-add")!.textContent).toBe("+12");
    expect(stat.querySelector(".diff-del")!.textContent).toBe("−0");
  });

  it("Given a PR without diff stats When rendered Then the row has no diff", () => {
    // Given
    const tickets = [ticket(7, [pr(22)])];

    // When
    mount(tickets);

    // Then
    expect(within(rowOf(22)).queryByTestId("diff-stat")).toBeNull();
  });

  it("Given a PR row When clicked Then the ticket of that PR is selected on its floor", () => {
    // Given
    const onSelect = mount([ticket(1, [pr(5)]), ticket(2, [pr(6)])]);

    // When
    fireEvent.click(rowOf(6));

    // Then
    expect(onSelect).toHaveBeenCalledWith("core", "t2");
  });

  it("Given open PRs on bugs and core When rendered Then the rows are newest first across floors, not grouped by floor", () => {
    // Given
    const tickets = [
      { factory: "bugs", workItem: ticket(57, [pr(58)], { since: NOW - 9 * MIN }) },
      { factory: "bugs", workItem: ticket(55, [pr(56)], { since: NOW - MIN }) },
      { factory: "core", workItem: ticket(140, [pr(141)], { status: "needs-input", waitingOn: "github", waitingPr: 141, since: NOW - 3 * MIN }) },
      { factory: "core", workItem: ticket(118, [pr(130)], { since: NOW - 12 * MIN }) },
    ];

    // When
    mountFloors(tickets);

    // Then
    expect(order()).toEqual(["pr-row-56", "pr-row-141", "pr-row-58", "pr-row-130"]);
  });

  it("Given bugs as floor 1 and a PR on core When the core row is clicked Then core and that ticket are selected", () => {
    // Given
    const onSelect = mountFloors([
      { factory: "bugs", workItem: ticket(57, [pr(58)]) },
      { factory: "core", workItem: ticket(140, [pr(141)]) },
    ]);

    // When
    fireEvent.click(rowOf(141));

    // Then
    expect(onSelect).toHaveBeenCalledWith("core", "t140");
  });

  it("Given a floor without PRs between two floors with PRs When rendered Then only the two floors' rows show", () => {
    // Given
    const tickets = [
      { factory: "bugs", workItem: ticket(57, [pr(58)]) },
      { factory: "core", workItem: ticket(42, []) },
      { factory: "minimal", workItem: ticket(9, [pr(10)]) },
    ];

    // When
    mountFloors(tickets);

    // Then
    expect(order()).toEqual(["pr-row-58", "pr-row-10"]);
  });

  it("Given no PRs on any floor When rendered Then it says there are no pull requests yet", () => {
    // Given
    const tickets = [
      { factory: "bugs", workItem: ticket(57, []) },
      { factory: "core", workItem: ticket(42, []) },
    ];

    // When
    mountFloors(tickets);

    // Then
    expect(screen.getByTestId("prs-empty").textContent).toBe("No pull requests yet.");
  });

  it("Given a spec PR on ticket 42 When rendered Then its subline reads Work item C-42 · In review", () => {
    // Given
    const tickets = [ticket(42, [pr(150, { spec: true, title: "Spec: Save canvas layout" })])];

    // When
    mount(tickets);

    // Then
    expect(rowOf(150).querySelector(".is-sub")!.textContent).toBe("Work item C-42 · In review · 5m");
  });

  it("Given no PRs at all When rendered Then it says there are no pull requests yet", () => {
    // Given / When
    mount([ticket(1, [])]);

    // Then
    expect(screen.getByTestId("prs-empty").textContent).toBe("No pull requests yet.");
  });
});

describe("Pull requests filter row", () => {
  it("Given the start route When rendered Then the top bar reads Pull requests and the row has the search, Status: Open, Floor: All and Sort: Newest", () => {
    // Given / When
    mount(EVERY_STATE());

    // Then
    expect(screen.getByTestId("page-prs").querySelector(".top-bar")!.textContent).toBe("Pull requests");
    expect(screen.queryByText("Every pull request the factory has opened.")).toBeNull();
    expect(screen.getByTestId("prs-search")).toBeTruthy();
    expect(screen.getByTestId("prs-status").getAttribute("aria-label")).toBe("Status Open 2");
    expect(screen.getByTestId("prs-floor").getAttribute("aria-label")).toBe("Floor All");
    expect(screen.getByTestId("prs-sort").getAttribute("aria-label")).toBe("Sort: Newest");
  });

  it("Given PRs of every state When rendered with Open Then the open PRs show and no merged PR does", () => {
    // Given / When
    mount(EVERY_STATE());

    // Then
    expect(order()).toEqual(["pr-row-10", "pr-row-20"]);
  });

  it("Given the Status menu open When Merged is chosen Then only merged PRs show, the menu closes and the hash holds state=merged", () => {
    // Given
    const hashes: string[] = [];
    mountFloors(EVERY_STATE().map((t) => ({ factory: "core", workItem: t })), vi.fn(), { statusMenu: true }, (hash) => hashes.push(hash));

    // When
    fireEvent.click(screen.getByTestId("prs-status-merged"));

    // Then
    expect(order().sort()).toEqual(["pr-row-30", "pr-row-31"]);
    expect(screen.queryByTestId("prs-status-menu")).toBeNull();
    expect(hashes.at(-1)).toBe("#prs/state=merged");
  });

  it("Given the Status menu open When Needs you is chosen Then only the PR waiting for the person shows", () => {
    // Given
    mount(EVERY_STATE(), vi.fn(), { statusMenu: true });

    // When
    fireEvent.click(screen.getByTestId("prs-status-need"));

    // Then
    expect(order()).toEqual(["pr-row-10"]);
  });

  it("Given the Status button When clicked Then the menu opens and the hash holds status-menu", () => {
    // Given
    const hashes: string[] = [];
    mountFloors(EVERY_STATE().map((t) => ({ factory: "core", workItem: t })), vi.fn(), {}, (hash) => hashes.push(hash));

    // When
    fireEvent.click(screen.getByTestId("prs-status"));

    // Then
    expect(screen.getByTestId("prs-status-menu")).toBeTruthy();
    expect(hashes.at(-1)).toBe("#prs/status-menu");
  });

  it("Given the Status menu open with an empty search When the counts are read Then each equals the rows that status lists", () => {
    // Given
    mount(EVERY_STATE(), vi.fn(), { statusMenu: true });

    // When
    const counts = menuCounts();

    // Then
    expect(counts).toEqual([2, 1, 2, 4]);
  });

  it("Given the Status menu open When a search is typed Then the counts do not change", () => {
    // Given
    mount(EVERY_STATE(), vi.fn(), { statusMenu: true });

    // When
    type("invoices");

    // Then
    expect(menuCounts()).toEqual([2, 1, 2, 4]);
  });

  it("Given Open When a title word is typed in the search Then only the PR with that title shows", () => {
    // Given
    mount(EVERY_STATE());

    // When
    type("INVOICES");

    // Then
    expect(order()).toEqual(["pr-row-20"]);
  });

  it("Given Status All When #3 is searched Then the PR of work item 3 shows", () => {
    // Given
    mount(EVERY_STATE(), vi.fn(), { status: "all" });

    // When
    type("#3");

    // Then
    expect(order()).toContain("pr-row-10");
    expect(order()).not.toContain("pr-row-20");
  });

  it("Given a search typed When the route changes Then it is written by replacing, not pushing", () => {
    // Given
    const onRoute = vi.fn();
    render(<PullRequestsPage workItems={[]} floors={FLOORS} route={PRS_START} onRoute={onRoute} onSelect={vi.fn()} now={NOW} />);

    // When
    type("fix");

    // Then
    expect(onRoute).toHaveBeenCalledWith({ ...PRS_START, q: "fix" }, "replace");
  });

  it("Given PRs When a search matches nothing Then prs-empty says no pull requests match", () => {
    // Given
    mount(EVERY_STATE());

    // When
    type("zzz");

    // Then
    expect(order()).toEqual([]);
    expect(screen.getByTestId("prs-empty").textContent).toBe("No pull requests match “zzz”");
  });

  it("Given only merged PRs When rendered with Open Then prs-empty says no pull requests match", () => {
    // Given / When
    mount([ticket(1, [pr(30, { merged: true })])]);

    // Then
    expect(screen.getByTestId("prs-empty").textContent).toBe("No pull requests match");
  });

  it("Given an open and a merged PR with Status All When rendered Then their glyphs carry different colour classes", () => {
    // Given / When
    mount([ticket(1, [pr(30, { merged: true })]), ticket(2, [pr(20)])], vi.fn(), { status: "all" });

    // Then
    const open = rowOf(20).querySelector(".list-glyph")!;
    const merged = rowOf(30).querySelector(".list-glyph")!;
    expect([open.className, merged.className]).toEqual(["list-glyph pr-in-review", "list-glyph pr-merged"]);
  });
});

// Open: bugs #58 (+5 −5, 2m, needs you), core #141 (+100 −0, 8m) and core #130 (no diff, 1m).
// Merged: bugs #52 (30m) and minimal #10 (60m).
const ON_FLOORS = (): FactoryWorkItem[] => [
  { factory: "bugs", workItem: ticket(57, [pr(58, { additions: 5, deletions: 5 })], { status: "needs-input", waitingOn: "github", waitingPr: 58, since: NOW - 2 * MIN }) },
  { factory: "bugs", workItem: ticket(51, [pr(52, { merged: true, additions: 31, deletions: 12 })], { since: NOW - 30 * MIN }) },
  { factory: "core", workItem: ticket(140, [pr(141, { additions: 100, deletions: 0 })], { since: NOW - 8 * MIN }) },
  { factory: "core", workItem: ticket(118, [pr(130, { title: "Prorate seats" })], { since: NOW - MIN }) },
  { factory: "minimal", workItem: ticket(9, [pr(10, { merged: true, additions: 12, deletions: 4 })], { since: NOW - 60 * MIN }) },
];
const mountOnFloors = (start: Partial<PrsRoute> = {}) => {
  const hashes: string[] = [];
  mountFloors(ON_FLOORS(), vi.fn(), start, (hash) => hashes.push(hash));
  return hashes;
};
const floorCounts = () => ["all", "bugs", "core", "minimal"].map((key) => Number(screen.getByTestId(`prs-floor-count-${key}`).textContent));

describe("Pull requests Floor picker", () => {
  it("Given the Floor menu open When core is chosen Then only core's open PRs show, the menu closes and the hash holds floor=core", () => {
    // Given
    const hashes = mountOnFloors({ floorMenu: true });

    // When
    fireEvent.click(screen.getByTestId("prs-floor-core"));

    // Then
    expect(order()).toEqual(["pr-row-130", "pr-row-141"]);
    expect(screen.queryByTestId("prs-floor-menu")).toBeNull();
    expect(screen.getByTestId("prs-floor").getAttribute("aria-label")).toBe("Floor core");
    expect(hashes.at(-1)).toBe("#prs/floor=core");
  });

  it("Given the route on floor bugs and Status Merged When rendered Then only bugs' merged PR shows", () => {
    // Given / When
    mountOnFloors({ floor: "bugs", status: "merged" });

    // Then
    expect(order()).toEqual(["pr-row-52"]);
  });

  it("Given a floor key no floor has When rendered Then the Floor reads All and every open PR shows", () => {
    // Given / When
    mountOnFloors({ floor: "unknown" });

    // Then
    expect(screen.getByTestId("prs-floor").getAttribute("aria-label")).toBe("Floor All");
    expect(order()).toEqual(["pr-row-130", "pr-row-58", "pr-row-141"]);
  });

  it("Given the Floor menu open When its options are read Then All floors comes first, then every floor with its colour dot", () => {
    // Given
    mountOnFloors({ floorMenu: true });

    // When
    const items = within(screen.getByTestId("prs-floor-menu")).getAllByRole("menuitemradio");

    // Then
    expect(items.map((item) => item.getAttribute("data-testid"))).toEqual(["prs-floor-all", "prs-floor-bugs", "prs-floor-core", "prs-floor-minimal"]);
    expect(items.map((item) => item.querySelector(".fr-dot") !== null)).toEqual([false, true, true, true]);
  });

  it("Given Status Open and an empty search When the Floor counts are read Then each equals the open PRs on that floor", () => {
    // Given
    mountOnFloors({ floorMenu: true });

    // When
    const counts = floorCounts();

    // Then
    expect(counts).toEqual([3, 1, 2, 0]);
  });

  it("Given Status Merged When the Floor counts are read Then each equals the merged PRs on that floor", () => {
    // Given
    mountOnFloors({ status: "merged", floorMenu: true });

    // When
    const counts = floorCounts();

    // Then
    expect(counts).toEqual([2, 1, 0, 1]);
  });

  it("Given the floor core When the Status counts are read Then each equals the rows that status lists on core", () => {
    // Given
    mountOnFloors({ floor: "core", statusMenu: true });

    // When
    const counts = menuCounts();

    // Then
    expect(counts).toEqual([2, 0, 0, 2]);
    expect(screen.getByTestId("prs-status").textContent).toContain("Open 2");
  });

  it("Given the Floor menu open When a search is typed Then the Floor counts do not change", () => {
    // Given
    mountOnFloors({ floorMenu: true });

    // When
    type("prorate");

    // Then
    expect(floorCounts()).toEqual([3, 1, 2, 0]);
  });

  it("Given the floor core and the Status menu open When a search is typed Then the Status counts do not change", () => {
    // Given
    mountOnFloors({ floor: "core", statusMenu: true });

    // When
    type("prorate");

    // Then
    expect(menuCounts()).toEqual([2, 0, 0, 2]);
  });

  it("Given the floor core When a search matching one of its PRs is typed Then the list is that PR only", () => {
    // Given
    mountOnFloors({ floor: "core" });

    // When
    type("prorate");

    // Then
    expect(order()).toEqual(["pr-row-130"]);
  });
});

describe("Pull requests sort", () => {
  it.each<[string, PrsRoute["sort"], string[], string]>([
    ["oldest", "newest", ["pr-row-141", "pr-row-58", "pr-row-130"], "#prs/sort=oldest"],
    ["newest", "oldest", ["pr-row-130", "pr-row-58", "pr-row-141"], "#prs"],
    ["biggest", "newest", ["pr-row-141", "pr-row-58", "pr-row-130"], "#prs/sort=biggest"],
  ])("Given the sort menu open When %s is chosen from %s Then the rows reorder, the menu closes and the hash is written", (key, from, expected, hash) => {
    // Given
    const hashes = mountOnFloors({ sort: from, sortMenu: true });

    // When
    fireEvent.click(screen.getByTestId(`prs-sort-${key}`));

    // Then
    expect(order()).toEqual(expected);
    expect(screen.queryByTestId("prs-sort-menu")).toBeNull();
    expect(hashes.at(-1)).toBe(hash);
  });

  it("Given PRs of +5 −5, +100 −0 and no diff When sorted by Biggest change Then the order is the 100, the 10, then the 0 change", () => {
    // Given / When
    mountOnFloors({ sort: "biggest" });

    // Then
    expect(order()).toEqual(["pr-row-141", "pr-row-58", "pr-row-130"]);
    expect(screen.getByTestId("prs-sort").getAttribute("aria-label")).toBe("Sort: Biggest change");
  });

  it("Given the sort menu open When its options are read Then they are Newest, Oldest and Biggest change with Newest checked", () => {
    // Given
    mountOnFloors({ sortMenu: true });

    // When
    const items = within(screen.getByTestId("prs-sort-menu")).getAllByRole("menuitemradio");

    // Then
    expect(items.map((item) => [item.querySelector(".fr-name")!.textContent, item.getAttribute("aria-checked")])).toEqual([
      ["Newest", "true"],
      ["Oldest", "false"],
      ["Biggest change", "false"],
    ]);
  });
});

describe("Pull requests menus", () => {
  it("Given the Status menu open When the Floor button is clicked Then the Floor menu opens, the Status menu closes and the hash holds floor-menu only", () => {
    // Given
    const hashes = mountOnFloors({ statusMenu: true });

    // When
    fireEvent.click(screen.getByTestId("prs-floor"));

    // Then
    expect(screen.getByTestId("prs-floor-menu")).toBeTruthy();
    expect(screen.queryByTestId("prs-status-menu")).toBeNull();
    expect(hashes.at(-1)).toBe("#prs/floor-menu");
  });

  it("Given the Floor menu open When the sort button is clicked Then the sort menu opens and the Floor menu closes", () => {
    // Given
    const hashes = mountOnFloors({ floorMenu: true });

    // When
    fireEvent.click(screen.getByTestId("prs-sort"));

    // Then
    expect(screen.getByTestId("prs-sort-menu")).toBeTruthy();
    expect(screen.queryByTestId("prs-floor-menu")).toBeNull();
    expect(hashes.at(-1)).toBe("#prs/sort-menu");
  });

  it("Given the Floor menu open When Escape is pressed Then the menu closes and the hash drops floor-menu", () => {
    // Given
    const hashes = mountOnFloors({ floor: "core", floorMenu: true });

    // When
    fireEvent.keyDown(document, { key: "Escape" });

    // Then
    expect(screen.queryByTestId("prs-floor-menu")).toBeNull();
    expect(hashes.at(-1)).toBe("#prs/floor=core");
  });

  it("Given the sort menu open When the pointer goes down outside it Then the menu closes and the hash drops sort-menu", () => {
    // Given
    const hashes = mountOnFloors({ sort: "oldest", sortMenu: true });

    // When
    fireEvent.mouseDown(document.body);

    // Then
    expect(screen.queryByTestId("prs-sort-menu")).toBeNull();
    expect(hashes.at(-1)).toBe("#prs/sort=oldest");
  });
});
