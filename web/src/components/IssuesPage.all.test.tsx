import { cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ISSUES_START } from "../lib/issues";
import { buttonName, rowIds, show, showRoute, ticket, type } from "./IssuesPage.testkit";

afterEach(cleanup);

const FLOORS = [{ key: "core", name: "core", stations: [{ name: "build", title: "Build", agent: true }] }];

describe("IssuesPage in All", () => {
  const EVERY_STATUS = [
    ticket(1, "done", { since: 10 }),
    ticket(2, "running", { since: 40 }),
    ticket(3, "needs-input", { since: 20 }),
    ticket(4, "closed", { since: 50 }),
    ticket(5, "failed", { since: 30 }),
  ];

  it("Given need, fail, run and done work items When the page opens on its start route Then the Status button reads Status: All with every work item counted", () => {
    // When
    showRoute(EVERY_STATUS.map((t) => ({ factory: "core", workItem: t })), FLOORS, ISSUES_START);

    // Then
    expect(buttonName("issues-status")).toBe("Status All 5");
    expect(screen.getByTestId("issues-status").querySelector(".fr-vn")?.textContent).toBe("5");
  });

  it("Given need, fail, run and done work items When the Status menu is opened in All Then All comes first and checked, followed by need, fail, run and done", () => {
    // Given
    show(EVERY_STATUS, "all");

    // When
    fireEvent.click(screen.getByTestId("issues-status"));

    // Then
    const items = Array.from(screen.getByTestId("issues-status-menu").querySelectorAll('[role="menuitemradio"]'));
    const order = items.map((el) => el.getAttribute("data-testid"));
    const checked = items.filter((el) => el.getAttribute("aria-checked") === "true").map((el) => el.getAttribute("data-testid"));
    expect([order, checked, screen.getByTestId("issues-status-count-all").textContent]).toEqual([
      ["issues-status-all", "issues-status-need", "issues-status-fail", "issues-status-run", "issues-status-done"],
      ["issues-status-all"],
      "5",
    ]);
  });

  it("Given need, fail, run and done work items When All is shown in its own sort Then every open row comes before every done row", () => {
    // When
    show(EVERY_STATUS, "all");

    // Then
    expect(rowIds()).toEqual(["t3", "t5", "t2", "t1", "t4"].map((id) => `issue-row-core-${id}`));
  });

  it("Given need, fail, run and done work items When All is sorted newest Then every open row comes before every done row", () => {
    // Given
    show(EVERY_STATUS, "all");

    // When
    fireEvent.click(screen.getByTestId("issues-sort"));
    fireEvent.click(screen.getByTestId("issues-sort-recent"));

    // Then
    expect(rowIds()).toEqual(["t2", "t5", "t3", "t4", "t1"].map((id) => `issue-row-core-${id}`));
  });

  it("Given a done work item with a higher number than an open one When All is sorted by number Then the done row sits above the open row", () => {
    // Given
    show([ticket(3, "running"), ticket(8, "done")], "all");

    // When
    fireEvent.click(screen.getByTestId("issues-sort"));
    fireEvent.click(screen.getByTestId("issues-sort-number"));

    // Then
    expect(rowIds()).toEqual(["issue-row-core-t8", "issue-row-core-t3"]);
  });

  it("Given a done work item with a merged pull request When it is listed under All Then its row shows the check and the merged pull request, not a dot", () => {
    // Given
    const merged = ticket(6, "done", { pullRequests: [{ number: 52, title: "t", url: "", merged: true, spec: false }] });

    // When
    show([merged, ticket(7, "running")], "all");

    // Then
    const row = screen.getByTestId("issue-row-core-t6");
    expect([row.querySelector(".is-check") !== null, row.querySelector(".dot") === null, row.querySelector(".is-pr.merged")?.textContent]).toEqual([true, true, "#52"]);
  });

  it("Given a running work item When it is listed under All Then its row shows the running dot", () => {
    // When
    show([ticket(7, "running")], "all");

    // Then
    expect(screen.getByTestId("issue-row-core-t7").querySelector(".dot-run")).not.toBeNull();
  });

  it("Given work items in All When a search matches nothing Then the empty state reads No work items match “zzz” in any status", () => {
    // Given
    show(EVERY_STATUS, "all");

    // When
    type("zzz");

    // Then
    const empty = screen.getByTestId("issues-empty");
    expect([empty.querySelector(".is-empty-title")?.textContent, empty.querySelector(".is-empty-sub")?.textContent]).toEqual(["No work items match “zzz”", "in any status"]);
  });

  it("Given no work items on any floor When All is shown Then the empty state reads No work items yet", () => {
    // When
    show([], "all");

    // Then
    const empty = screen.getByTestId("issues-empty");
    expect([empty.querySelector(".is-empty-title")?.textContent, empty.querySelector(".is-empty-sub")?.textContent]).toEqual([
      "No work items yet",
      "Work items show up here when a trigger starts one.",
    ]);
  });
});
