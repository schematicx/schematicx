import { describe, expect, it } from "vitest";
import type { PullRequestLink, WorkItem } from "../issueTypes";
import {
  floorPullRequestRows,
  listedPullRequests,
  prFloorCounts,
  prMatchesStatus,
  prsHash,
  prsRouteFromHash,
  prStatusCounts,
  PRS_START,
  pullRequestRows,
  searchPullRequests,
  sortPullRequests,
  type PrStatus,
  type PrsRoute,
} from "./pullRequests";

const pr = (number: number, merged = false, spec = false): PullRequestLink => ({ number, title: `PR ${number}`, url: "", spec, merged });
const ticket = (number: number, pullRequests: PullRequestLink[], patch: Partial<WorkItem> = {}): WorkItem => ({
  id: `t${number}`, number, ref: `C-${number}`, links: [], title: `Ticket ${number}`, repo: "o/r", route: [], currentStation: "build", currentTitle: "Build", status: "running", since: 0, agents: [], pullRequests, subIssues: [], stations: {}, ...patch,
});
const stateOf = (tickets: WorkItem[], number: number) => pullRequestRows(tickets).find((r) => r.pr.number === number)?.state;

describe("pullRequestRows", () => {
  it("Given a merged PR When derived Then its state is merged", () => {
    // Given
    const tickets = [ticket(1, [pr(10, true)])];

    // When
    const state = stateOf(tickets, 10);

    // Then
    expect(state).toBe("merged");
  });

  it("Given an unmerged PR the ticket waits on When derived Then its state is needs-you", () => {
    // Given
    const tickets = [ticket(1, [pr(10)], { waitingPr: 10 })];

    // When
    const state = stateOf(tickets, 10);

    // Then
    expect(state).toBe("needs-you");
  });

  it("Given an unmerged PR the ticket waits on for its checks When derived Then its state is in-review", () => {
    // Given
    const tickets = [ticket(1, [pr(10)], { waitingPr: 10, waitingFor: "pr_settled" })];

    // When
    const state = stateOf(tickets, 10);

    // Then
    expect(state).toBe("in-review");
  });

  it("Given an unmerged PR the ticket does not wait on When derived Then its state is in-review", () => {
    // Given
    const tickets = [ticket(1, [pr(10), pr(11)], { waitingPr: 11 })];

    // When
    const state = stateOf(tickets, 10);

    // Then
    expect(state).toBe("in-review");
  });

  it("Given an unmerged spec PR the ticket waits on When derived Then its state is needs-you", () => {
    // Given
    const tickets = [ticket(1, [pr(10, false, true)], { waitingPr: 10 })];

    // When
    const state = stateOf(tickets, 10);

    // Then
    expect(state).toBe("needs-you");
  });

  it("Given a ticket with a PR When derived Then the row carries the ticket and its since as age", () => {
    // Given
    const tickets = [ticket(1, [pr(10)], { since: 500 })];

    // When
    const [row] = pullRequestRows(tickets);

    // Then
    expect([row?.workItem.number, row?.age]).toEqual([1, 500]);
  });
});

describe("floorPullRequestRows", () => {
  it("Given PRs on bugs and core When derived Then each row carries its work item's floor", () => {
    // Given
    const tickets = [
      { factory: "bugs", workItem: ticket(1, [pr(5), pr(6)]) },
      { factory: "core", workItem: ticket(2, [pr(7)]) },
    ];

    // When
    const rows = floorPullRequestRows(tickets).map((r) => [r.floor, r.pr.number]);

    // Then
    expect(rows).toEqual(expect.arrayContaining([["bugs", 5], ["bugs", 6], ["core", 7]]));
  });

  it("Given a floor whose tickets have no PRs between two that do When derived Then that floor adds no rows", () => {
    // Given
    const tickets = [
      { factory: "bugs", workItem: ticket(1, [pr(5)]) },
      { factory: "core", workItem: ticket(2, []) },
      { factory: "minimal", workItem: ticket(3, [pr(9)]) },
    ];

    // When
    const floors = floorPullRequestRows(tickets).map((r) => r.floor);

    // Then
    expect(floors).toEqual(["bugs", "minimal"]);
  });

  it("Given no PRs on any floor When derived Then there are no rows", () => {
    // Given
    const tickets = [
      { factory: "bugs", workItem: ticket(1, []) },
      { factory: "core", workItem: ticket(2, []) },
    ];

    // When
    const rows = floorPullRequestRows(tickets);

    // Then
    expect(rows).toEqual([]);
  });
});

// One PR of each state: #10 needs you, #20 in review, #30 merged.
const everyState = () => pullRequestRows([ticket(1, [pr(10)], { waitingPr: 10 }), ticket(2, [pr(20)]), ticket(3, [pr(30, true)])]);
const listed = (status: PrStatus) => everyState().filter((row) => prMatchesStatus(row, status)).map((row) => row.pr.number);

describe("prMatchesStatus", () => {
  it.each<[PrStatus, number[]]>([
    ["open", [10, 20]],
    ["need", [10]],
    ["merged", [30]],
    ["all", [10, 20, 30]],
  ])("Given a needs-you, an in-review and a merged PR When filtered by %s Then PRs %j are listed", (status, expected) => {
    // Given / When
    const numbers = listed(status);

    // Then
    expect(numbers).toEqual(expected);
  });
});

// bugs: #10 needs you, #11 merged. core: #20 and #21 in review, #30 merged. minimal: #40 merged.
const threeFloors = () =>
  floorPullRequestRows([
    { factory: "bugs", workItem: ticket(1, [pr(10), pr(11, true)], { waitingPr: 10 }) },
    { factory: "core", workItem: ticket(2, [pr(20), pr(21)]) },
    { factory: "core", workItem: ticket(3, [pr(30, true)]) },
    { factory: "minimal", workItem: ticket(4, [pr(40, true)]) },
  ]);
const FLOORS = [{ key: "bugs", name: "bugs" }, { key: "core", name: "core" }, { key: "minimal", name: "minimal" }];

describe("prStatusCounts", () => {
  it("Given two open PRs, one waiting for the person, and two merged When counted on every floor Then Open 2, Needs you 1, Merged 2, All 4", () => {
    // Given
    const rows = floorPullRequestRows([ticket(1, [pr(10)], { waitingPr: 10 }), ticket(2, [pr(20)]), ticket(3, [pr(30, true), pr(31, true)])].map((t) => ({ factory: "core", workItem: t })));

    // When
    const counts = prStatusCounts(rows, null);

    // Then
    expect(counts).toEqual({ open: 2, need: 1, merged: 2, all: 4 });
  });

  it("Given PRs on bugs, core and minimal When counted on core Then only core's PRs count", () => {
    // Given
    const rows = threeFloors();

    // When
    const counts = prStatusCounts(rows, "core");

    // Then
    expect(counts).toEqual({ open: 2, need: 0, merged: 1, all: 3 });
  });
});

describe("prFloorCounts", () => {
  it("Given PRs on bugs, core and minimal When counted under Open Then All and each floor count only open PRs", () => {
    // Given
    const rows = threeFloors();

    // When
    const counts = prFloorCounts(rows, "open", FLOORS);

    // Then
    expect(counts).toEqual({ all: 3, byFloor: { bugs: 1, core: 2, minimal: 0 } });
  });

  it("Given PRs on bugs, core and minimal When counted under Merged Then All and each floor count only merged PRs", () => {
    // Given
    const rows = threeFloors();

    // When
    const counts = prFloorCounts(rows, "merged", FLOORS);

    // Then
    expect(counts).toEqual({ all: 3, byFloor: { bugs: 1, core: 1, minimal: 1 } });
  });
});

describe("sortPullRequests", () => {
  const aged = () =>
    pullRequestRows([
      ticket(1, [pr(5), pr(9)], { since: 100 }),
      ticket(2, [pr(3)], { since: 300 }),
      ticket(3, [pr(7, true)], { since: 200 }),
    ]);

  it("Given PRs of tickets with different since When sorted Newest Then since descending and, on equal since, the higher number first", () => {
    // Given
    const rows = aged();

    // When
    const numbers = sortPullRequests(rows, "newest").map((r) => r.pr.number);

    // Then
    expect(numbers).toEqual([3, 7, 9, 5]);
  });

  it("Given PRs of tickets with different since When sorted Oldest Then since ascending and, on equal since, the lower number first", () => {
    // Given
    const rows = aged();

    // When
    const numbers = sortPullRequests(rows, "oldest").map((r) => r.pr.number);

    // Then
    expect(numbers).toEqual([5, 9, 7, 3]);
  });

  it("Given PRs of +5 −5, +100 −0 and no diff When sorted Biggest change Then the 100 change, the 10 change, then the one without a diff", () => {
    // Given
    const rows = pullRequestRows([
      ticket(1, [{ ...pr(1), additions: 5, deletions: 5 }], { since: 100 }),
      ticket(2, [{ ...pr(2), additions: 100, deletions: 0 }], { since: 50 }),
      ticket(3, [pr(3)], { since: 300 }),
    ]);

    // When
    const numbers = sortPullRequests(rows, "biggest").map((r) => r.pr.number);

    // Then
    expect(numbers).toEqual([2, 1, 3]);
  });

  it("Given two PRs with the same change size When sorted Biggest change Then the newer comes first", () => {
    // Given
    const rows = pullRequestRows([
      ticket(1, [{ ...pr(1), additions: 4, deletions: 6 }], { since: 100 }),
      ticket(2, [{ ...pr(2), additions: 10, deletions: null }], { since: 200 }),
    ]);

    // When
    const numbers = sortPullRequests(rows, "biggest").map((r) => r.pr.number);

    // Then
    expect(numbers).toEqual([2, 1]);
  });
});

describe("listedPullRequests", () => {
  it("Given PRs on three floors When listed under Open on core with a search for #21 Then only PR 21 is listed", () => {
    // Given
    const rows = threeFloors();

    // When
    const numbers = listedPullRequests(rows, { status: "open", floor: "core", q: "#21", sort: "newest" }).map((r) => r.pr.number);

    // Then
    expect(numbers).toEqual([21]);
  });

  it("Given PRs on three floors When listed under All on every floor sorted Oldest Then every PR shows across floors in that order", () => {
    // Given
    const rows = floorPullRequestRows([
      { factory: "bugs", workItem: ticket(1, [pr(10)], { since: 300 }) },
      { factory: "core", workItem: ticket(2, [pr(20, true)], { since: 100 }) },
      { factory: "minimal", workItem: ticket(3, [pr(30)], { since: 200 }) },
    ]);

    // When
    const numbers = listedPullRequests(rows, { status: "all", floor: null, q: "", sort: "oldest" }).map((r) => r.pr.number);

    // Then
    expect(numbers).toEqual([20, 30, 10]);
  });
});

describe("searchPullRequests", () => {
  const rows = () => pullRequestRows([ticket(7, [{ ...pr(141), title: "Export invoices" }]), ticket(42, [{ ...pr(58), title: "Fix crash" }])]);
  const found = (q: string) => searchPullRequests(rows(), q).map((row) => row.pr.number);

  it("Given two PRs When searched by a title word in another case Then only the PR with that title is found", () => {
    // Given / When
    const numbers = found("INVOICES");

    // Then
    expect(numbers).toEqual([141]);
  });

  it("Given two PRs When searched by #58 Then the PR numbered 58 is found", () => {
    // Given / When
    const numbers = found("#58");

    // Then
    expect(numbers).toEqual([58]);
  });

  it("Given two PRs When searched by #42 Then the PR of work item 42 is found", () => {
    // Given / When
    const numbers = found("#42");

    // Then
    expect(numbers).toEqual([58]);
  });

  it("Given the PR of a work item without an issue When searched by undefined Then no PR is found", () => {
    // Given
    const noIssue = pullRequestRows([ticket(0, [{ ...pr(77), title: "Add export" }], { id: "w5", number: undefined })]);

    // When
    const numbers = searchPullRequests(noIssue, "undefined").map((row) => row.pr.number);

    // Then
    expect(numbers).toEqual([]);
  });

  it("Given two PRs When searched by blank text Then both are found", () => {
    // Given / When
    const numbers = found("  ");

    // Then
    expect(numbers.sort((a, b) => a - b)).toEqual([58, 141]);
  });
});

describe("prsRouteFromHash", () => {
  it("Given a hash of another page When read Then there is no route", () => {
    // Given / When
    const route = prsRouteFromHash("#issues/state=done");

    // Then
    expect(route).toBeNull();
  });

  it("Given plain #prs When read Then it is the start route, Open on every floor, Newest, no search and every menu closed", () => {
    // Given / When
    const route = prsRouteFromHash("#prs");

    // Then
    expect(route).toEqual(PRS_START);
    expect(PRS_START).toEqual({ status: "open", floor: null, sort: "newest", q: "", statusMenu: false, floorMenu: false, sortMenu: false });
  });

  it("Given #prs/state=bogus When read Then the status is Open", () => {
    // Given / When
    const route = prsRouteFromHash("#prs/state=bogus");

    // Then
    expect(route?.status).toBe("open");
  });

  it("Given #prs/status-menu When read Then the Status menu is open on Open", () => {
    // Given / When
    const route = prsRouteFromHash("#prs/status-menu");

    // Then
    expect(route).toEqual({ ...PRS_START, statusMenu: true });
  });

  it("Given #prs/state=merged/q=fix%20crash/factory=core When read Then Merged with the decoded search and the factory segment ignored", () => {
    // Given / When
    const route = prsRouteFromHash("#prs/state=merged/q=fix%20crash/factory=core");

    // Then
    expect(route).toEqual({ ...PRS_START, status: "merged", q: "fix crash" });
  });

  it("Given #prs/floor=bugs/floor-menu When read Then the floor is bugs with the Floor menu open", () => {
    // Given / When
    const route = prsRouteFromHash("#prs/floor=bugs/floor-menu");

    // Then
    expect(route).toEqual({ ...PRS_START, floor: "bugs", floorMenu: true });
  });

  it.each<[string, PrsRoute["sort"]]>([
    ["#prs/sort=oldest", "oldest"],
    ["#prs/sort=biggest", "biggest"],
    ["#prs/sort=bogus", "newest"],
    ["#prs", "newest"],
  ])("Given %s When read Then the sort is %s", (hash, sort) => {
    // Given / When
    const route = prsRouteFromHash(hash);

    // Then
    expect(route?.sort).toBe(sort);
  });

  it("Given #prs/sort-menu When read Then the sort menu is open", () => {
    // Given / When
    const route = prsRouteFromHash("#prs/sort-menu");

    // Then
    expect(route).toEqual({ ...PRS_START, sortMenu: true });
  });
});

describe("prsHash", () => {
  it("Given the start route When written Then the hash is plain #prs", () => {
    // Given / When
    const hash = prsHash(PRS_START);

    // Then
    expect(hash).toBe("#prs");
  });

  it("Given Needs you, a search and the open menu When written Then every segment is in the hash", () => {
    // Given
    const route: PrsRoute = { ...PRS_START, status: "need", q: "a/b c", statusMenu: true };

    // When
    const hash = prsHash(route);

    // Then
    expect(hash).toBe("#prs/state=need/q=a%2Fb%20c/status-menu");
  });

  it("Given All on bugs sorted Biggest change with the sort menu open When written Then the hash holds state, floor, sort and the menu", () => {
    // Given
    const route: PrsRoute = { ...PRS_START, status: "all", floor: "bugs", sort: "biggest", sortMenu: true };

    // When
    const hash = prsHash(route);

    // Then
    expect(hash).toBe("#prs/state=all/floor=bugs/sort=biggest/sort-menu");
  });

  it.each<[PrsRoute["sort"], string]>([
    ["newest", "#prs"],
    ["oldest", "#prs/sort=oldest"],
    ["biggest", "#prs/sort=biggest"],
  ])("Given the sort %s When written Then the hash is %s", (sort, expected) => {
    // Given / When
    const hash = prsHash({ ...PRS_START, sort });

    // Then
    expect(hash).toBe(expected);
  });

  it.each<PrsRoute>([
    { ...PRS_START },
    { ...PRS_START, status: "need", statusMenu: true },
    { ...PRS_START, status: "merged", q: "#58 crash" },
    { ...PRS_START, status: "all", q: "x/y", statusMenu: true },
    { ...PRS_START, floor: "core", sort: "oldest", floorMenu: true },
    { ...PRS_START, floor: "bugs", sort: "biggest", sortMenu: true },
  ])("Given the route %j When written and read back Then it is the same route", (route) => {
    // Given / When
    const back = prsRouteFromHash(prsHash(route));

    // Then
    expect(back).toEqual(route);
  });
});
