import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { OLD_FACTORIES as FACTORIES, oldWorkItems } from "../fixtures/oldWorld";
import type { WorkItem } from "../issueTypes";
import { INBOX_START, inboxItems, type InboxItem, type InboxRoute } from "../lib/inbox";
import { issueWorkItems } from "../lib/issueItems";
import { InboxPage } from "./InboxPage";

afterEach(cleanup);

const NOW = 1_000_000_000_000;
const world = () => issueWorkItems(oldWorkItems([]), FACTORIES);
const everyWaiting = () => inboxItems(world());
const firstWorkItem = () => world()[0]!.workItem;

const show = (onOpen = vi.fn(), items = everyWaiting()) => {
  render(<InboxPage items={items} floors={FACTORIES} route={INBOX_START} onRoute={() => undefined} onOpen={onOpen} now={NOW} />);
  return onOpen;
};

describe("InboxPage", () => {
  it("Given waiting tickets When the Inbox shows Then its top bar reads only Inbox and no big page title is drawn", () => {
    // Given
    const items = everyWaiting();

    // When
    show(vi.fn(), items);

    // Then
    expect(screen.getByTestId("top-bar").textContent).toBe("Inbox");
    expect(screen.getByTestId("page-inbox").querySelector(".page-title")).toBeNull();
  });

  it("Given a search typed in the Inbox When the field changes Then the page reports the route with the new query", () => {
    // Given
    const onRoute = vi.fn();
    render(<InboxPage items={everyWaiting()} floors={FACTORIES} route={{ ...INBOX_START, ask: "failed" }} onRoute={onRoute} onOpen={() => undefined} now={NOW} />);

    // When
    fireEvent.change(screen.getByTestId("inbox-search"), { target: { value: "seat" } });

    // Then
    expect(onRoute).toHaveBeenCalledWith({ ...INBOX_START, ask: "failed", q: "seat" });
  });
  it("Given a waiting work item C-70 without an issue When the Inbox shows Then its row, keyed by its ref, reads its ref and title with no issue link", () => {
    // Given
    const run = { ...firstWorkItem(), id: "70", ref: "C-70", links: [], number: undefined, title: "Tidy the copy" };

    // When
    render(<InboxPage items={inboxItems([{ factory: "core", workItem: run }])} floors={FACTORIES} route={INBOX_START} onRoute={() => undefined} onOpen={() => undefined} now={NOW} />);

    // Then
    expect(screen.getByTestId("inbox-row-C-70").querySelector(".is-title")!.textContent).toBe("C-70 Tidy the copy");
    expect(screen.queryByRole("link")).toBeNull();
  });

  it("Given a waiting work item C-3 from issue o/r#57 When the Inbox shows Then its row reads C-3 and the #57 link beside it opens the issue", () => {
    // Given
    const url = "https://github.com/o/r/issues/57";
    const item = { ...firstWorkItem(), status: "needs-input" as const, ref: "C-3", number: 57, links: [{ tracker: "github", key: "o/r#57", url }] };

    // When
    render(<InboxPage items={inboxItems([{ factory: "core", workItem: item }])} floors={FACTORIES} route={INBOX_START} onRoute={() => undefined} onOpen={() => undefined} now={NOW} />);

    // Then
    expect(screen.getByTestId("inbox-row-C-3").querySelector(".id")!.textContent).toBe("C-3");
    expect(screen.getByRole("link", { name: "#57" }).getAttribute("href")).toBe(url);
  });

  it("Given waiting tickets When the Inbox shows Then its filter row holds the search, then the Asks and Floor pickers, and no sort button", () => {
    // Given
    const items = everyWaiting();

    // When
    show(vi.fn(), items);

    // Then
    const row = screen.getByTestId("filter-row");
    expect([
      row.contains(screen.getByTestId("inbox-search")),
      screen.getByTestId<HTMLInputElement>("inbox-search").placeholder,
      [...row.querySelectorAll(".fr-pick")].map((pick) => pick.getAttribute("data-testid")),
      row.querySelectorAll(".fr-sort").length,
    ]).toEqual([true, "Search the inbox", ["inbox-ask", "inbox-floor"], 0]);
  });

  it("Given focus on the body When / is pressed Then the Inbox search is focused and no / is typed", () => {
    // Given
    show();

    // When
    const typed = fireEvent.keyDown(document.body, { key: "/" });

    // Then
    const search = screen.getByTestId<HTMLInputElement>("inbox-search");
    expect([typed, document.activeElement === search, search.value]).toEqual([false, true, ""]);
  });

  it("Given waiting tickets of two factories When shown Then each row has a status dot and no factory letter square", () => {
    // Given
    const items = everyWaiting();

    // When
    show(vi.fn(), items);

    // Then
    const row = screen.getByTestId("inbox-row-B-57");
    expect([row.querySelector(".dot") !== null, row.querySelector(".ficon")]).toEqual([true, null]);
  });

  it("Given a failed ticket at Build When shown Then its row's second line names Build and the failure, without the title", () => {
    // Given
    const failed: WorkItem = { ...firstWorkItem(), id: "C-12", ref: "C-12", number: 12, title: "Prorate", status: "failed", currentTitle: "Build", failReason: "Tests broke" };

    // When
    render(<InboxPage items={inboxItems([{ factory: "core", workItem: failed }])} floors={FACTORIES} route={INBOX_START} onRoute={() => undefined} onOpen={() => undefined} now={NOW} />);

    // Then
    expect(screen.getByTestId("inbox-row-C-12").querySelector(".is-sub")!.textContent).toBe("Build · Tests broke");
  });

  it("Given a row of the bugs factory When clicked Then the page reports that factory and the ticket id", () => {
    // Given
    const onOpen = show();

    // When
    fireEvent.click(screen.getByTestId("inbox-row-B-57"));

    // Then
    expect(onOpen).toHaveBeenCalledWith("bugs", "B-57");
  });

  it("Given a held ticket with a reason When shown Then its row names the blocker", () => {
    // Given
    const held = {
      id: "t10", number: 10, ref: "C-10", links: [], title: "Prorate", repo: "o/r", route: [], currentStation: "build", currentTitle: "Build",
      status: "held" as const, since: 0, agents: [], pullRequests: [], subIssues: [], stations: {},
      heldReason: "acme/api#10 (closed as not planned)",
    };
    const items = inboxItems([{ factory: "core", workItem: held }]);

    // When
    render(<InboxPage items={items} floors={FACTORIES} route={INBOX_START} onRoute={() => undefined} onOpen={() => undefined} now={NOW} />);

    // Then
    expect(screen.getByTestId("inbox-row-C-10").querySelector(".is-sub")!.textContent).toBe("Build · acme/api#10 (closed as not planned)");
  });

  it("Given the closed scene with ticket 64 closed as not planned at a failed station When the Inbox renders Then 64 is not listed and the failed 39 is", () => {
    // Given
    const closed: WorkItem = {
      ...firstWorkItem(), id: "C-64", ref: "C-64", number: 64, title: "Drop the legacy importer", currentStation: "build", currentTitle: "Build",
      status: "closed", closedReason: "not_planned", stations: { build: { state: "failed" } }, failReason: "check failed",
    };
    const tickets = [...world(), { factory: "core", workItem: closed }];

    // When
    render(<InboxPage items={inboxItems(tickets)} floors={FACTORIES} route={INBOX_START} onRoute={() => undefined} onOpen={() => undefined} now={NOW} />);

    // Then
    expect([screen.queryByTestId("inbox-row-C-64"), screen.queryByTestId("inbox-row-C-39") !== null]).toEqual([null, true]);
  });

  it("Given no waiting tickets When shown Then it says nothing is waiting and shows no row", () => {
    // Given
    const items: ReturnType<typeof inboxItems> = [];

    // When
    render(<InboxPage items={items} floors={FACTORIES} route={INBOX_START} onRoute={() => undefined} onOpen={() => undefined} />);

    // Then
    expect(screen.getByTestId("inbox-empty").textContent).toBe("Nothing waiting for you");
    expect(screen.queryAllByTestId(/^inbox-row-/)).toHaveLength(0);
  });

  it("Given a search that matches no waiting ticket When shown Then the empty message says no work items match the search", () => {
    // Given
    const query = " qqq ";

    // When
    render(<InboxPage items={[]} floors={FACTORIES} route={{ ...INBOX_START, q: query }} onRoute={() => undefined} onOpen={() => undefined} />);

    // Then
    expect(screen.getByTestId("inbox-empty").textContent).toBe("No work items match “qqq”");
  });

  describe("the pickers", () => {
    const base: WorkItem = {
      id: "C-12", number: 12, ref: "C-12", links: [], title: "Prorate", repo: "o/r", route: [], currentStation: "build", currentTitle: "Build",
      status: "failed", since: 0, agents: [], pullRequests: [], subIssues: [], stations: {},
    };
    const failed: WorkItem = { ...base, failReason: "Tests broke" };
    const asking: WorkItem = { ...base, id: "C-13", ref: "C-13", number: 13, title: "Seats", status: "needs-input", waitingOn: "person" };
    const merging: WorkItem = { ...failed, id: "B-14", ref: "B-14", number: 14, status: "needs-input", waitingOn: "github", waitingFor: "pr_merged", waitingPr: 9 };
    const items = (): InboxItem[] => inboxItems([{ factory: "core", workItem: failed }, { factory: "core", workItem: asking }, { factory: "bugs", workItem: merging }]);
    const showRoute = (route: InboxRoute, onRoute = vi.fn(), shown = items()) => {
      render(<InboxPage items={shown} floors={FACTORIES} route={route} onRoute={onRoute} onOpen={() => undefined} now={NOW} />);
      return onRoute;
    };
    const rows = () => screen.queryAllByTestId(/^inbox-row-/).map((row) => row.dataset["testid"]);

    it("Given the Asks menu open When shown Then it offers All and the asks that occur, each with its count", () => {
      // When
      showRoute({ ...INBOX_START, menu: "ask" });

      // Then
      const menu = screen.getByTestId("inbox-ask-menu");
      const items = [...menu.querySelectorAll(".fr-item")].map((item) => `${item.querySelector(".fr-name")?.textContent} ${item.querySelector(".fr-n")?.textContent}`);
      expect(items).toEqual(["All 3", "Answer 1", "Merge 1", "Failed 1"]);
    });

    it("Given Floor core and the Asks menu open When shown Then All and each ask count core's work items only", () => {
      // When
      showRoute({ ...INBOX_START, floor: "core", menu: "ask" });

      // Then
      const menu = screen.getByTestId("inbox-ask-menu");
      const items = [...menu.querySelectorAll(".fr-item")].map((item) => `${item.querySelector(".fr-name")?.textContent} ${item.querySelector(".fr-n")?.textContent}`);
      expect(items).toEqual(["All 2", "Answer 1", "Failed 1"]);
    });

    it("Given the Asks menu open When Merge is chosen Then the page reports Asks Merge with the menu closed", () => {
      // Given
      const onRoute = showRoute({ ...INBOX_START, q: "x", menu: "ask" });

      // When
      fireEvent.click(screen.getByTestId("inbox-ask-merge"));

      // Then
      expect(onRoute).toHaveBeenCalledWith({ ...INBOX_START, q: "x", ask: "merge" });
    });

    it("Given Asks Failed and Floor core When shown Then the buttons read those picks and only core's failure is listed", () => {
      // When
      showRoute({ ...INBOX_START, ask: "failed", floor: "core" });

      // Then
      expect([screen.getByTestId("inbox-ask").textContent, screen.getByTestId("inbox-floor").textContent, rows()]).toEqual(["Asks Failed 1▾", "Floor core▾", ["inbox-row-C-12"]]);
    });

    it("Given the Floor menu open When shown Then it offers All and only the floors with a waiting work item", () => {
      // When
      showRoute({ ...INBOX_START, menu: "floor" });

      // Then
      const menu = screen.getByTestId("inbox-floor-menu");
      expect([...menu.querySelectorAll(".fr-item")].map((item) => item.getAttribute("data-testid"))).toEqual(["inbox-floor-all", "inbox-floor-bugs", "inbox-floor-core"]);
    });

    it("Given Asks Merge and Floor core, which hide every row, When shown Then it says no work items match these filters", () => {
      // When
      showRoute({ ...INBOX_START, ask: "merge", floor: "core" });

      // Then
      expect([screen.getByTestId("inbox-empty").textContent, rows()]).toEqual(["No work items match these filters", []]);
    });
  });
});
