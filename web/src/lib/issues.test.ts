import { describe, expect, it } from "vitest";
import type { WorkItemStatus, WorkItemSummary } from "../data/types";
import type { FactoryStationWire, FactoryWire } from "../types";
import { defaultSort, factoryCounts, issueEmpty, ISSUE_SORTS, ISSUE_STATUSES, ISSUES_START, issueReason, issueRows, issuesHash, issuesRouteFromHash, knownFactory, knownStation, pillOf, stationCounts, stationMenu, statusCounts } from "./issues";

const item = (id: string, status: WorkItemStatus, more: Partial<WorkItemSummary> = {}): WorkItemSummary => ({
  id,
  factory: "full",
  issue: 1,
  title: id,
  repo: "acme/billing",
  station: "Build",
  status,
  started: "3 Dec 14:20",
  startedAt: "2026-12-03T14:20:00Z",
  ...more,
});

const factory = (key: string, stations: FactoryStationWire[]): FactoryWire => ({ key, name: key, letter: "F", color: "oklch(0.66 0.08 160)", stations, pendingEdits: [] });

describe("the status of a work item", () => {
  it.each([
    ["waiting", "need"],
    ["failed", "fail"],
    ["running", "run"],
    ["done", "done"],
  ] as const)("Given a %s work item When its pill is asked Then it is %s", (status, pill) => {
    // Given
    const workItem = item("w-1", status);

    // When
    const shown = pillOf(workItem.status);

    // Then
    expect(shown).toBe(pill);
  });

  it("Given the Status menu When listed Then it reads All, Needs you, Failed, Running, Done", () => {
    // Given
    const menu = ISSUE_STATUSES;

    // When
    const labels = menu.map((s) => s.label);

    // Then
    expect(labels).toEqual(["All", "Needs you", "Failed", "Running", "Done"]);
  });
});

describe("the counts", () => {
  it("Given work items of every status When counted Then each status has its own count and All counts them all", () => {
    // Given
    const items = [item("a", "waiting"), item("b", "failed"), item("c", "failed"), item("d", "running"), item("e", "done"), item("f", "done"), item("g", "done")];

    // When
    const counts = statusCounts(items);

    // Then
    expect(counts).toEqual({ all: 7, need: 1, fail: 2, run: 1, done: 3 });
  });

  it("Given no work items When counted Then every count is 0", () => {
    // Given
    const items: WorkItemSummary[] = [];

    // When
    const counts = statusCounts(items);

    // Then
    expect(counts).toEqual({ all: 0, need: 0, fail: 0, run: 0, done: 0 });
  });
});

describe("the factories", () => {
  const items = [
    item("w-1", "waiting", { factory: "full" }),
    item("w-2", "failed", { factory: "full" }),
    item("w-3", "done", { factory: "full" }),
    item("w-4", "failed", { factory: "minimal" }),
    item("w-5", "done", { factory: "minimal" }),
    item("w-6", "done", { factory: "minimal" }),
  ];

  it("Given work items of two factories When counted per factory under Done Then each factory counts its own done ones", () => {
    // Given the items above

    // When
    const counts = factoryCounts(items, "done", ["full", "minimal"]);

    // Then
    expect(counts).toEqual({ full: 1, minimal: 2 });
  });

  it("Given work items of two factories When counted per factory under All Then the counts add up to All's", () => {
    // Given the items above

    // When
    const counts = factoryCounts(items, "all", ["full", "minimal"]);

    // Then
    expect(counts).toEqual({ full: 3, minimal: 3 });
    expect(counts.full! + counts.minimal!).toBe(statusCounts(items).all);
  });

  it("Given a factory with no work items When counted per factory Then its count is 0", () => {
    // Given the items above and a factory none of them belong to

    // When
    const counts = factoryCounts(items, "all", ["empty", "full", "minimal"]);

    // Then
    expect(counts.empty).toBe(0);
  });

  it("Given minimal chosen When the status counts are asked Then they count minimal's work items alone", () => {
    // Given the items above

    // When
    const counts = statusCounts(items, "minimal");

    // Then
    expect(counts).toEqual({ all: 3, need: 0, fail: 1, run: 0, done: 2 });
  });

  it("Given minimal chosen When the rows are asked Then only minimal's work items are listed", () => {
    // Given the items above

    // When
    const rows = issueRows(items, "all", { factory: "minimal", sort: "number" });

    // Then
    expect(rows.map((row) => row.id)).toEqual(["w-4", "w-5", "w-6"]);
  });

  it.each([
    ["full", "full"],
    ["nope", null],
    [null, null],
  ])("Given the factories full and minimal When the key %s is looked up Then the chosen factory is %s", (key, chosen) => {
    // Given
    const keys = ["full", "minimal"];

    // When
    const known = knownFactory(key, keys);

    // Then
    expect(known).toBe(chosen);
  });
});

describe("the stations", () => {
  const items = [
    item("w-1", "waiting", { factory: "full", station: "Build" }),
    item("w-2", "failed", { factory: "full", station: "Build" }),
    item("w-3", "failed", { factory: "full", station: "Review" }),
    item("w-4", "done", { factory: "full", station: "Docs" }),
    item("w-5", "failed", { factory: "minimal", station: "Build" }),
    item("w-6", "done", { factory: "minimal", station: "Build" }),
    item("w-7", "done", { factory: "minimal", station: "Docs" }),
  ];

  it("Given work items at three stations, some at the same one When the Station menu is built Then each name shows once, in alphabetical order", () => {
    // Given the items above

    // When
    const menu = stationMenu([], items);

    // Then
    expect(menu).toEqual(["Build", "Docs", "Review"]);
  });

  it("Given a factory with an agent station no work item is at When the Station menu is built Then that station is listed", () => {
    // Given the items above and Full defining the agent station Merge
    const factories: FactoryWire[] = [factory("full", [{ name: "Merge", kind: "agent" }])];

    // When
    const menu = stationMenu(factories, items);

    // Then
    expect(menu).toEqual(["Build", "Docs", "Merge", "Review"]);
  });

  it("Given a factory with a wait station no work item is at When the Station menu is built Then that station is not listed", () => {
    // Given the items above and Full defining the wait station Sign-off
    const factories: FactoryWire[] = [factory("full", [{ name: "Sign-off", kind: "wait" }])];

    // When
    const menu = stationMenu(factories, items);

    // Then
    expect(menu).toEqual(["Build", "Docs", "Review"]);
  });

  it("Given a work item at a wait station When the Station menu is built Then that station is listed", () => {
    // Given a work item held at the wait station Sign-off
    const factories: FactoryWire[] = [factory("full", [{ name: "Sign-off", kind: "wait" }])];
    const held = [item("w-8", "waiting", { factory: "full", station: "Sign-off" })];

    // When
    const menu = stationMenu(factories, held);

    // Then
    expect(menu).toEqual(["Sign-off"]);
  });

  it("Given a chosen station no factory defines nor any work item is at When the Station menu is built Then the chosen one is kept", () => {
    // Given the items above

    // When
    const menu = stationMenu([], items, "Archive");

    // Then
    expect(menu).toEqual(["Archive", "Build", "Docs", "Review"]);
  });

  it.each([
    ["all", { Build: 4, Docs: 2, Review: 1 }],
    ["need", { Build: 1, Docs: 0, Review: 0 }],
    ["fail", { Build: 2, Docs: 0, Review: 1 }],
    ["run", { Build: 0, Docs: 0, Review: 0 }],
    ["done", { Build: 1, Docs: 2, Review: 0 }],
  ] as const)("Given work items at three stations When counted per station under %s Then each station counts its own", (status, want) => {
    // Given the items above

    // When
    const counts = stationCounts(items, status, null, ["Build", "Docs", "Review"]);

    // Then
    expect(counts).toEqual(want);
  });

  it("Given Failed and Minimal chosen When counted per station Then only Minimal's failed work items count", () => {
    // Given the items above

    // When
    const counts = stationCounts(items, "fail", "minimal", ["Build", "Docs", "Review"]);

    // Then
    expect(counts).toEqual({ Build: 1, Docs: 0, Review: 0 });
  });

  it("Given Full and Build chosen When the status counts are asked Then they count Full's work items at Build alone", () => {
    // Given the items above

    // When
    const counts = statusCounts(items, "full", "Build");

    // Then
    expect(counts).toEqual({ all: 2, need: 1, fail: 1, run: 0, done: 0 });
  });

  it("Given Build chosen When counted per factory under Failed Then each factory counts its failed work items at Build alone", () => {
    // Given the items above

    // When
    const counts = factoryCounts(items, "fail", ["full", "minimal"], "Build");

    // Then
    expect(counts).toEqual({ full: 1, minimal: 1 });
  });

  it("Given Build chosen When the rows are asked Then only the work items at Build are listed, of every factory", () => {
    // Given the items above

    // When
    const rows = issueRows(items, "all", { station: "Build", sort: "number" });

    // Then
    expect(rows.map((row) => row.id).sort()).toEqual(["w-1", "w-2", "w-5", "w-6"]);
  });

  it.each([
    ["Build", "Build"],
    ["nowhere", null],
    [null, null],
  ])("Given the stations Build and Docs When the name %s is looked up Then the chosen station is %s", (name, chosen) => {
    // Given
    const menu = ["Build", "Docs"];

    // When
    const known = knownStation(name, menu);

    // Then
    expect(known).toBe(chosen);
  });
});

describe("the rows", () => {
  it("Given work items of mixed status When Failed is chosen Then only the failed ones are listed, in their order", () => {
    // Given
    const items = [item("a", "failed"), item("b", "running"), item("c", "failed")];

    // When
    const rows = issueRows(items, "fail");

    // Then
    expect(rows.map((r) => r.id)).toEqual(["a", "c"]);
  });

  it("Given work items of mixed status When All is chosen Then every one is listed", () => {
    // Given
    const items = [item("a", "failed"), item("b", "running"), item("c", "done")];

    // When
    const rows = issueRows(items, "all");

    // Then
    expect(rows.map((r) => r.id)).toEqual(["a", "b", "c"]);
  });
});

const at = (id: string, status: WorkItemStatus, startedAt: string, issue = 1) => item(id, status, { startedAt, issue });
const ids = (rows: WorkItemSummary[]) => rows.map((r) => r.id);

describe("the sorts", () => {
  const items = [
    at("mid", "running", "2026-12-03T10:00:00Z", 7),
    at("old", "running", "2026-12-02T09:00:00Z", 142),
    at("new", "running", "2026-12-03T15:00:00Z", 30),
  ];

  it("Given the Sort menu When listed Then it reads Longest waiting, Newest, Number", () => {
    // Given
    const menu = ISSUE_SORTS;

    // When
    const labels = menu.map((s) => s.label);

    // Then
    expect(labels).toEqual(["Longest waiting", "Newest", "Number"]);
  });

  it("Given work items started at different times When sorted by Longest waiting Then the earliest start comes first", () => {
    // Given the items

    // When
    const rows = issueRows(items, "run", { sort: "waiting" });

    // Then
    expect(ids(rows)).toEqual(["old", "mid", "new"]);
  });

  it("Given work items started at different times When sorted by Newest Then the latest start comes first", () => {
    // Given the items

    // When
    const rows = issueRows(items, "run", { sort: "recent" });

    // Then
    expect(ids(rows)).toEqual(["new", "mid", "old"]);
  });

  it("Given a scheduled work item among issues When sorted by Number Then the highest issue comes first and the scheduled one last", () => {
    // Given
    const withScheduled = [item("sched", "running", { issue: 0, scheduledBy: "sweep" }), ...items];

    // When
    const rows = issueRows(withScheduled, "run", { sort: "number" });

    // Then
    expect(ids(rows)).toEqual(["old", "new", "mid", "sched"]);
  });

  it.each([
    ["all", "waiting"],
    ["need", "waiting"],
    ["fail", "waiting"],
    ["run", "waiting"],
    ["done", "recent"],
  ] as const)("Given %s When no sort is chosen Then it sorts by %s", (status, sort) => {
    // Given the status

    // When
    const chosen = defaultSort(status);

    // Then
    expect(chosen).toBe(sort);
  });

  it("Given done work items When listed with no sort chosen Then the newest comes first", () => {
    // Given
    const done = [at("a", "done", "2026-12-01T10:00:00Z"), at("b", "done", "2026-12-03T10:00:00Z"), at("c", "done", "2026-12-02T10:00:00Z")];

    // When
    const rows = issueRows(done, "done");

    // Then
    expect(ids(rows)).toEqual(["b", "c", "a"]);
  });

  it.each(["waiting", "recent"] as const)("Given open and done work items under All When sorted by %s Then the open ones come before the done ones", (sort) => {
    // Given
    const mixed = [at("done-old", "done", "2026-12-01T10:00:00Z"), at("open", "failed", "2026-12-02T10:00:00Z"), at("done-new", "done", "2026-12-03T10:00:00Z")];

    // When
    const rows = issueRows(mixed, "all", { sort });

    // Then
    expect(ids(rows)[0]).toBe("open");
  });
});

describe("the search", () => {
  const items = [
    item("w-13", "running", { issue: 142, title: "Snap guides between frames" }),
    item("w-12", "done", { issue: 138, title: "Document the new grid settings" }),
    item("w-16", "running", { issue: 0, scheduledBy: "sweep", title: "Sweep · Wed 09:00" }),
  ];

  it.each([
    ["the issue number with a leading #", "#142", ["w-13"]],
    ["the issue number", "138", ["w-12"]],
    ["a word of the title in another case", "GRID", ["w-12"]],
    ["the id", "w-16", ["w-16"]],
  ])("Given work items When searched by %s Then only the matching ones are listed", (_, q, expected) => {
    // Given the items

    // When
    const rows = issueRows(items, "all", { q });

    // Then
    expect(ids(rows)).toEqual(expected);
  });

  it("Given work items When searched with blank text Then every one is listed", () => {
    // Given the items

    // When
    const rows = issueRows(items, "all", { q: "  " });

    // Then
    expect(rows).toHaveLength(3);
  });

  it("Given a search with no match When the empty text is asked Then it names the search and the status", () => {
    // Given
    const q = "zebra";

    // When
    const empty = issueEmpty("fail", q);

    // Then
    expect(empty).toEqual({ title: "No work items match “zebra”", sub: "in Failed" });
  });

  it("Given no search When the empty text is asked Then it is the status's own", () => {
    // Given
    const q = "";

    // When
    const empty = issueEmpty("done", q);

    // Then
    expect(empty.title).toBe("Nothing done yet");
  });

  it("Given Failed, a factory and a station but no search When the empty text is asked Then it names the status, factory and station", () => {
    // Given
    const q = "";

    // When
    const empty = issueEmpty("fail", q, "Full", "build");

    // Then
    expect(empty).toEqual({ title: "No work items match", sub: "in Failed on Full at build" });
  });

  it("Given All, a station and a search When the empty text is asked Then it names the search, any status and the station", () => {
    // Given
    const q = "zebra";

    // When
    const empty = issueEmpty("all", q, null, "Docs");

    // Then
    expect(empty).toEqual({ title: "No work items match “zebra”", sub: "in any status at Docs" });
  });
});

describe("the reason", () => {
  it.each([
    ["an item waiting for approval of its PR", item("a", "waiting", { waitingFor: "person_approval", waitingPr: 12 }), "Waiting for you to approve PR #12"],
    ["an item waiting for an answer on its PR", item("a", "waiting", { waitingFor: "person_reply", waitingPr: 12 }), "Waiting for you to answer on PR #12"],
    ["an item waiting for its PR to be merged", item("a", "waiting", { waitingFor: "pr_merged", waitingPr: 12 }), "Waiting for you to merge PR #12"],
    ["an item waiting on GitHub with no PR yet", item("a", "waiting", { waitingFor: "pr_merged" }), "Waiting for a PR"],
    ["an item waiting for a reply in its chat", item("a", "waiting"), "Waiting for your reply"],
    ["a failed item", item("a", "failed"), "Failed"],
    ["a running item", item("a", "running"), "Working"],
    ["a done item", item("a", "done"), "Done"],
  ])("Given %s When its reason is asked Then it says what it waits for, as its status card does", (_, workItem, reason) => {
    // Given the work item

    // When
    const shown = issueReason(workItem);

    // Then
    expect(shown).toBe(reason);
  });
});

describe("the route", () => {
  it("Given a hash of another page When read Then it is no Issues route", () => {
    // Given
    const hash = "#metrics/state=need";

    // When
    const route = issuesRouteFromHash(hash);

    // Then
    expect(route).toBeNull();
  });

  it("Given an unknown state When read Then the status is All", () => {
    // Given
    const hash = "#issues/state=bogus";

    // When
    const route = issuesRouteFromHash(hash);

    // Then
    expect(route).toEqual(ISSUES_START);
  });

  it.each(["#issues", "#issues/state=need", "#issues/status-menu", "#issues/state=done/status-menu", "#issues/q=snap%20guides", "#issues/state=fail/sort=number/sort-menu", "#issues/factory=minimal", "#issues/factory-menu", "#issues/state=done/factory=full/q=snap", "#issues/station=Build", "#issues/station=Code%20review/station-menu", "#issues/state=fail/factory=full/station=Build"])(
    "Given %s When read and written again Then the hash is the same",
    (hash) => {
      // Given the hash

      // When
      const written = issuesHash(issuesRouteFromHash(hash)!);

      // Then
      expect(written).toBe(hash);
    },
  );

  it("Given the start route When written Then it is plain #issues", () => {
    // Given
    const route = ISSUES_START;

    // When
    const hash = issuesHash(route);

    // Then
    expect(hash).toBe("#issues");
  });

  it("Given a hash with Failed and the menu open When read Then both are taken", () => {
    // Given
    const hash = "#issues/state=fail/status-menu";

    // When
    const route = issuesRouteFromHash(hash);

    // Then
    expect(route).toEqual({ ...ISSUES_START, status: "fail", statusMenu: true });
  });

  it("Given a hash with an encoded search, a sort and the Sort menu open When read Then all three are taken", () => {
    // Given
    const hash = "#issues/q=%23142/sort=recent/sort-menu";

    // When
    const route = issuesRouteFromHash(hash);

    // Then
    expect(route).toEqual({ ...ISSUES_START, q: "#142", sort: "recent", sortMenu: true });
  });

  it("Given a hash with a factory and the Factory menu open When read Then both are taken", () => {
    // Given
    const hash = "#issues/factory=minimal/factory-menu";

    // When
    const route = issuesRouteFromHash(hash);

    // Then
    expect(route).toEqual({ ...ISSUES_START, factory: "minimal", factoryMenu: true });
  });

  it("Given a hash with an encoded station and the Station menu open When read Then both are taken", () => {
    // Given
    const hash = "#issues/station=Code%20review/station-menu";

    // When
    const route = issuesRouteFromHash(hash);

    // Then
    expect(route).toEqual({ ...ISSUES_START, station: "Code review", stationMenu: true });
  });

  it("Given an unknown sort When read Then no sort is chosen", () => {
    // Given
    const hash = "#issues/sort=nonsense";

    // When
    const route = issuesRouteFromHash(hash);

    // Then
    expect(route?.sort).toBeNull();
  });
});
