import { describe, expect, it } from "vitest";
import type { WorkItemStatus, WorkItemSummary } from "../data/types";
import { ISSUE_STATUSES, ISSUES_START, issueReason, issueRows, issuesHash, issuesRouteFromHash, pillOf, statusCounts } from "./issues";

const item = (id: string, status: WorkItemStatus, more: Partial<WorkItemSummary> = {}): WorkItemSummary => ({
  id,
  issue: 1,
  title: id,
  repo: "acme/billing",
  station: "Build",
  status,
  started: "3 Dec 14:20",
  ...more,
});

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

describe("the reason", () => {
  it.each([
    ["a waiting item with a PR", item("a", "waiting", { waitingPr: 12 }), "Review approved PR #12"],
    ["a waiting item without a PR", item("a", "waiting"), "Waiting for your reply"],
    ["a failed item", item("a", "failed"), "Failed"],
    ["a running item", item("a", "running"), "Working"],
    ["a done item", item("a", "done"), "Done"],
  ])("Given %s When its reason is asked Then it reads as the old page did", (_, workItem, reason) => {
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

  it.each(["#issues", "#issues/state=need", "#issues/status-menu", "#issues/state=done/status-menu"])(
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
    expect(route).toEqual({ status: "fail", statusMenu: true });
  });
});
