import { act, cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { WorkItem } from "../issueTypes";
import { buttonName, MIXED, rowIds, show, sub, ticket } from "./IssuesPage.testkit";

afterEach(cleanup);

describe("IssuesPage", () => {
  it("Given the page When rendered Then its top bar reads Work items", () => {
    // When
    show([]);

    // Then
    expect(screen.getByTestId("top-bar").textContent).toBe("Work items");
  });

  it("Given a running work item C-70 without an issue When the Running list shows Then its row title is its ref and title with no issue link", () => {
    // Given
    const run = ticket(0, "running", { id: "w1", ref: "C-70", links: [], number: undefined, title: "Tidy the copy" });

    // When
    show([run], "run");

    // Then
    expect(screen.getByTestId("issue-row-core-w1").querySelector(".is-title")!.textContent).toBe("C-70 Tidy the copy");
    expect(screen.queryByRole("link")).toBeNull();
  });

  it("Given a running work item C-3 from issue o/r#57 When the Running list shows Then its row reads C-3 and the #57 link beside it opens the issue", () => {
    // Given
    const url = "https://github.com/o/r/issues/57";
    const run = ticket(57, "running", { id: "w57", ref: "C-3", links: [{ tracker: "github", key: "o/r#57", url }] });

    // When
    show([run], "run");

    // Then
    expect(screen.getByTestId("issue-row-core-w57").querySelector(".id")!.textContent).toBe("C-3");
    expect(screen.getByRole("link", { name: "#57" }).getAttribute("href")).toBe(url);
  });

  it("Given the page When rendered Then the search field's placeholder reads Search work items", () => {
    // When
    show([]);

    // Then
    expect((screen.getByTestId("issues-search") as HTMLInputElement).placeholder).toBe("Search work items");
  });

  it("Given the page When rendered Then the filter row holds the search, Status: Needs you, Floor: All, Station: All and the Sort button last", () => {
    // When
    show(MIXED);

    // Then
    const controls = Array.from(screen.getByTestId("filter-row").querySelectorAll("input, button")).map((el) => el.getAttribute("data-testid"));
    const labels = ["issues-status", "issues-floor", "issues-station"].map(buttonName);
    expect([controls, labels]).toEqual([
      ["issues-search", "issues-status", "issues-floor", "issues-station", "issues-sort"],
      ["Status: Needs you", "Floor: All", "Station: All"],
    ]);
  });

  it("Given tickets of every status When the Status menu is opened Then each status shows its count, Done included", () => {
    // Given
    show(MIXED);

    // When
    fireEvent.click(screen.getByTestId("issues-status"));

    // Then
    const rows = ["need", "fail", "run", "done"].map((k) => [screen.getByTestId(`issues-status-label-${k}`).textContent, screen.getByTestId(`issues-status-count-${k}`).textContent]);
    expect(rows).toEqual([["Needs you", "1"], ["Failed", "1"], ["Running", "1"], ["Done", "1"]]);
  });

  it("Given the Failed status chosen When the Status menu is opened Then only Failed is checked and the button reads Status: Failed", () => {
    // Given
    show(MIXED, "fail");

    // When
    fireEvent.click(screen.getByTestId("issues-status"));

    // Then
    const checked = ["need", "fail", "run", "done"].filter((k) => screen.getByTestId(`issues-status-${k}`).getAttribute("aria-checked") === "true");
    expect([checked, buttonName("issues-status")]).toEqual([["fail"], "Status: Failed"]);
  });

  it("Given two running tickets When rendered Then the Status button shows its key, the value Running, the count 2 and a caret", () => {
    // When
    show([ticket(1, "running"), ticket(2, "running"), ticket(3, "failed")], "run");

    // Then
    const button = screen.getByTestId("issues-status");
    const parts = [".fr-l", ".fr-v", ".fr-vn", ".fr-caret"].map((sel) => button.querySelector(sel)?.textContent);
    expect(parts).toEqual(["Status", "Running 2", "2", "▾"]);
  });

  it("Given the Done status When rendered Then the Status button shows no count", () => {
    // When
    show(MIXED, "done");

    // Then
    expect(screen.getByTestId("issues-status").querySelector(".fr-vn")).toBeNull();
  });

  it("Given the open Status menu When Failed is chosen Then only failed tickets are listed and the menu closes", () => {
    // Given
    show(MIXED);
    fireEvent.click(screen.getByTestId("issues-status"));

    // When
    fireEvent.click(screen.getByTestId("issues-status-fail"));

    // Then
    expect([rowIds(), screen.queryByTestId("issues-status-menu")]).toEqual([["issue-row-core-t2"], null]);
  });

  it("Given the Status menu items When read Then each is a single-choice menuitemradio", () => {
    // Given
    show(MIXED);

    // When
    fireEvent.click(screen.getByTestId("issues-status"));

    // Then
    const roles = ["need", "fail", "run", "done"].map((k) => screen.getByTestId(`issues-status-${k}`).getAttribute("role"));
    expect(roles).toEqual(["menuitemradio", "menuitemradio", "menuitemradio", "menuitemradio"]);
  });

  it("Given the Needs you pill When rendered Then only needs-input tickets are listed", () => {
    // When
    show(MIXED, "need");

    // Then
    expect(rowIds()).toEqual(["issue-row-core-t1"]);
  });

  it("Given the Failed pill When rendered Then only failed tickets are listed", () => {
    // When
    show(MIXED, "fail");

    // Then
    expect(rowIds()).toEqual(["issue-row-core-t2"]);
  });

  it("Given the Running pill When rendered Then only running tickets are listed", () => {
    // When
    show(MIXED, "run");

    // Then
    expect(rowIds()).toEqual(["issue-row-core-t3"]);
  });

  it("Given a needs-input ticket with a waiting PR When rendered Then its second line reads Station · Review approved PR #n", () => {
    // When
    show([ticket(1, "needs-input", { waitingPr: 57 })]);

    // Then
    expect(sub("t1")).toBe("Build · Review approved PR #57");
  });

  it("Given a needs-input ticket without a waiting PR When rendered Then its second line reads Waiting for your reply", () => {
    // When
    show([ticket(1, "needs-input")]);

    // Then
    expect(sub("t1")).toBe("Build · Waiting for your reply");
  });

  it("Given a failed ticket When rendered Then its second line gives the fail reason", () => {
    // When
    show([ticket(2, "failed", { failReason: "Check failed." })], "fail");

    // Then
    expect(sub("t2")).toBe("Build · Check failed");
  });

  it("Given a running ticket with an open pull request When rendered Then its second line reads Working and the pull request shows", () => {
    // Given
    const running = ticket(3, "running", {
      stations: { build: { state: "running" } },
      pullRequests: [{ number: 88, title: "t", url: "", merged: false, spec: false }],
    });

    // When
    show([running], "run");

    // Then
    const row = screen.getByTestId("issue-row-core-t3");
    expect([sub("t3"), row.querySelector(".is-pr")!.textContent]).toEqual(["Build · Working", "#88"]);
  });

  it("Given a ticket whose second Review agent runs When the Running list is rendered Then its second line reads Review (2) · Working", () => {
    // Given
    const running = ticket(3, "running", {
      currentStation: "review",
      currentTitle: "Review",
      stations: { review: { state: "running", session: "r2" } },
      agents: [
        { station: "review", number: 1, session: "r1", state: "done", startedAt: 1 },
        { station: "fix", number: 1, session: "f1", state: "done", startedAt: 2 },
        { station: "review", number: 2, session: "r2", state: "running", startedAt: 3 },
      ],
    });

    // When
    show([running], "run");

    // Then
    expect(sub("t3")).toBe("Review (2) · Working");
  });

  it("Given a ticket whose only Review agent runs When the Running list is rendered Then its second line reads Review · Working, without a number", () => {
    // Given
    const running = ticket(3, "running", {
      currentStation: "review",
      currentTitle: "Review",
      stations: { review: { state: "running", session: "r1" } },
      agents: [{ station: "review", number: 1, session: "r1", state: "running", startedAt: 1 }],
    });

    // When
    show([running], "run");

    // Then
    expect(sub("t3")).toBe("Review · Working");
  });

  it("Given a ticket whose second Review agent failed When the Failed list is rendered Then its second line names Review (2) and the reason", () => {
    // Given
    const failed = ticket(2, "failed", {
      currentStation: "review",
      currentTitle: "Review",
      failReason: "Check failed.",
      stations: { review: { state: "failed", session: "r2" } },
      agents: [
        { station: "review", number: 1, session: "r1", state: "done", startedAt: 1 },
        { station: "review", number: 2, session: "r2", state: "failed", startedAt: 3 },
      ],
    });

    // When
    show([failed], "fail");

    // Then
    expect(sub("t2")).toBe("Review (2) · Check failed");
  });

  it("Given a needs-input ticket with a pull request When rendered Then the row shows no pull request", () => {
    // When
    show([ticket(1, "needs-input", { pullRequests: [{ number: 9, title: "t", url: "", merged: false, spec: false }] })]);

    // Then
    expect(screen.getByTestId("issue-row-core-t1").querySelector(".is-pr")).toBeNull();
  });

  it("Given tickets that entered their station at different times When rendered Then the longest waiting is first", () => {
    // Given
    const tickets = [ticket(1, "needs-input", { since: 300 }), ticket(2, "needs-input", { since: 100 }), ticket(3, "needs-input", { since: 200 })];

    // When
    show(tickets);

    // Then
    expect(rowIds()).toEqual(["issue-row-core-t2", "issue-row-core-t3", "issue-row-core-t1"]);
  });

  it("Given a row When clicked Then the ticket opens", () => {
    // Given
    const onOpen = vi.fn();
    show([ticket(1, "needs-input")], "need", onOpen);

    // When
    fireEvent.click(screen.getByTestId("issue-row-core-t1"));

    // Then
    expect(onOpen).toHaveBeenCalledWith("core", "t1");
  });

  it("Given a done ticket with a merged pull request When rendered Then the row shows Merged PR #n and the pull request", () => {
    // Given
    const merged = ticket(6, "done", { pullRequests: [{ number: 52, title: "t", url: "", merged: true, spec: false }] });

    // When
    show([merged], "done");

    // Then
    const row = screen.getByTestId("issue-row-core-t6");
    expect([sub("t6"), row.querySelector(".is-pr")!.textContent, row.querySelector(".is-check") !== null]).toEqual(["Merged PR #52", "#52", true]);
  });

  it("Given a closed-as-not-planned ticket at a failed station When the Done pill is shown Then it is listed with the line Closed on GitHub as not planned", () => {
    // Given
    const closed = ticket(7, "closed", { closedReason: "not_planned", stations: { build: { state: "failed" } }, failReason: "Check failed." });

    // When
    show([closed], "done");

    // Then
    expect([rowIds(), sub("t7")]).toEqual([["issue-row-core-t7"], "Closed on GitHub as not planned"]);
  });

  it.each([
    ["completed", { closedReason: "completed" }],
    ["no", {}],
  ] as [string, Partial<WorkItem>][])("Given a ticket closed with %s reason When the Done pill is shown Then its line reads Closed on GitHub", (_, patch) => {
    // Given
    const closed = ticket(7, "closed", patch);

    // When
    show([closed], "done");

    // Then
    expect(sub("t7")).toBe("Closed on GitHub");
  });

  it("Given a closed ticket at a failed station When the Failed pill is shown Then it is not listed", () => {
    // Given
    const closed = ticket(7, "closed", { closedReason: "not_planned", stations: { build: { state: "failed" } } });

    // When
    show([closed, ticket(2, "failed")], "fail");

    // Then
    expect(rowIds()).toEqual(["issue-row-core-t2"]);
  });

  describe("paging done tickets", () => {
    type Callback = (entries: { isIntersecting: boolean }[]) => void;
    let callbacks: Callback[] = [];

    beforeEach(() => {
      callbacks = [];
      vi.stubGlobal(
        "IntersectionObserver",
        class {
          constructor(cb: Callback) {
            callbacks.push(cb);
          }
          observe() {}
          disconnect() {}
        },
      );
    });
    afterEach(() => vi.unstubAllGlobals());

    const doneTickets = (n: number) => Array.from({ length: n }, (_, i) => ticket(i + 1, "done"));
    const reachEnd = () => act(() => callbacks[callbacks.length - 1]?.([{ isIntersecting: true }]));

    it("Given 75 done tickets When the list end is reached twice Then 30, 60 and 75 rows show", () => {
      // Given
      show(doneTickets(75), "done");
      const counts = [rowIds().length];

      // When
      reachEnd();
      counts.push(rowIds().length);
      reachEnd();
      counts.push(rowIds().length);

      // Then
      expect(counts).toEqual([30, 60, 75]);
    });

    it("Given 75 done tickets When the end is reported as not reached Then only 30 rows show", () => {
      // Given
      show(doneTickets(75), "done");

      // When
      act(() => callbacks[callbacks.length - 1]?.([{ isIntersecting: false }]));

      // Then
      expect(rowIds().length).toBe(30);
    });

    it("Given 75 done tickets When rendered Then the most recent is first", () => {
      // When
      show(doneTickets(75), "done");

      // Then
      expect(rowIds()[0]).toBe("issue-row-core-t75");
    });

    it("Given 10 done tickets When rendered Then all 10 show and nothing observes for more", () => {
      // When
      show(doneTickets(10), "done");

      // Then
      expect([rowIds().length, callbacks.length]).toEqual([10, 0]);
    });
  });

  it.each([
    ["need", "Nothing needs you", "Work items waiting for your reply or approval show up here."],
    ["fail", "Nothing failed", "Work items that stop at a station show up here."],
    ["run", "Nothing running", "Work items being worked on show up here."],
    ["done", "Nothing done yet", "Merged work items and issues closed on GitHub show up here."],
  ] as const)("Given no tickets under the %s pill When rendered Then the empty state reads the reference text", (pill, title, subtitle) => {
    // When
    show([], pill);

    // Then
    expect(screen.getByTestId("issues-empty").textContent).toBe(title + subtitle);
  });

  it("Given tickets under the pill When rendered Then there is no empty state", () => {
    // When
    show(MIXED, "need");

    // Then
    expect(screen.queryByTestId("issues-empty")).toBeNull();
  });

  it("Given the open Status menu When Running is chosen Then the route's status becomes run", () => {
    // Given
    const onPill = vi.fn();
    show(MIXED, "need", () => {}, onPill);
    fireEvent.click(screen.getByTestId("issues-status"));

    // When
    fireEvent.click(screen.getByTestId("issues-status-run"));

    // Then
    expect(onPill).toHaveBeenCalledWith("run");
  });
});

describe("IssuesPage held rows", () => {
  const held = (number: number, patch: Partial<WorkItem> = {}) => ticket(number, "held", { currentStation: "triage", currentTitle: "Triage", ...patch });
  const dotOf = (id: string) => screen.getByTestId(`issue-row-core-${id}`).querySelector(".dot")!.className;

  it("Given a held work item at Triage with blocker 12 When All shows Then its row reads Triage · Blocked by #12", () => {
    // When
    show([held(7, { blockers: [12] })], "all");

    // Then
    expect(sub("t7")).toBe("Triage · Blocked by #12");
  });

  it("Given a held work item at Triage with blockers 12 and 14 When All shows Then its row reads Triage · Blocked by #12 and 1 more", () => {
    // When
    show([held(7, { blockers: [12, 14] })], "all");

    // Then
    expect(sub("t7")).toBe("Triage · Blocked by #12 and 1 more");
  });

  it("Given a held work item with a held reason and a blocker When All shows Then its row reads Triage · Held by a blocker", () => {
    // When
    show([held(7, { heldReason: "Waiting on the schema", blockers: [12] })], "all");

    // Then
    expect(sub("t7")).toBe("Triage · Held by a blocker");
  });

  it("Given held work items with and without a hold and every other status When All shows Then no row's line ends in a dot separator", () => {
    // Given
    const rows = [...MIXED, held(7), held(8, { blockers: [12] }), held(9, { heldReason: "Waiting" })];

    // When
    show(rows, "all");

    // Then
    const lines = Array.from(document.querySelectorAll(".is-sub")).map((el) => el.textContent);
    expect([sub("t7"), lines.filter((line) => line!.endsWith(" · "))]).toEqual(["Triage", []]);
  });

  it("Given a held work item with a held reason When All shows Then its dot is the lime need dot", () => {
    // When
    show([held(7, { heldReason: "Waiting on the schema" })], "all");

    // Then
    expect(dotOf("t7")).toBe("dot dot-need");
  });

  it("Given a held work item waiting on blockers When All shows Then its dot is the solid grey held dot, not the need dot", () => {
    // When
    show([held(7, { blockers: [12] })], "all");

    // Then
    expect(dotOf("t7")).toBe("dot dot-held");
  });

  it.each(["need", "fail", "run", "done"] as const)("Given held work items When the %s list shows Then no held row is listed", (pill) => {
    // Given
    const rows = [held(7, { blockers: [12] }), held(8, { heldReason: "Waiting" })];

    // When
    show(rows, pill);

    // Then
    expect(rowIds()).toEqual([]);
  });
});
