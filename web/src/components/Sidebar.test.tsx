import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Factory, WorkItem, WorkItemStatus } from "../issueTypes";
import type { FactoryWorkItem } from "../lib/inbox";
import { MAX_WIDTH } from "../lib/sidebarLayout";
import { Sidebar } from "./Sidebar";

afterEach(() => {
  cleanup();
  document.body.style.cursor = "";
  document.body.style.userSelect = "";
});

const ticket = (number: number, status: WorkItemStatus, title = `Ticket ${number}`): WorkItem => ({
  id: `t${number}`, number, ref: `C-${number}`, links: [], title, repo: "o/r", route: [], currentStation: "build", currentTitle: "Build", open: "build", status, since: 0, agents: [], pullRequests: [], subIssues: [], stations: {},
});

const onFloor = (factory: string, workItems: WorkItem[]): FactoryWorkItem[] => workItems.map((t) => ({ factory, workItem: t }));
const handlers = () => ({ onResize: vi.fn(), onResizeEnd: vi.fn(), onResetWidth: vi.fn(), onPage: vi.fn(), onOpenFloor: vi.fn(), onOpenWorkItem: vi.fn() });
const CORE: Factory = { key: "core", name: "core", letter: "C", color: "red" };
const mount = (workItems: WorkItem[], extra: Partial<Parameters<typeof Sidebar>[0]> = {}) => {
  const h = handlers();
  render(<Sidebar workItems={onFloor("core", workItems)} floors={[CORE]} width={304} collapsed={false} page={null} inboxCount={0} {...h} {...extra} />);
  return h;
};
const handle = () => screen.getByRole("separator", { name: "Resize sidebar" });

describe("the ticket list", () => {
  it("Given tickets of every status When the sidebar renders Then it lists no ticket", () => {
    // When
    mount([ticket(1, "done"), ticket(2, "idle"), ticket(3, "running"), ticket(4, "failed"), ticket(5, "needs-input")]);

    // Then
    expect(screen.queryByText("Ticket 5")).toBeNull();
    expect(screen.queryByRole("button", { name: /^Done/ })).toBeNull();
  });
});

describe("factory label", () => {
  it("Given the sidebar When the header is looked at Then it names the factory as plain text, not a button", () => {
    // When
    mount([]);

    // Then
    const name = screen.getByTestId("sidebar-name");
    expect(name.textContent).toBe("Factory");
    expect(name.closest("button")).toBeNull();
  });

  it("Given the sidebar When the header is looked at Then it holds no button", () => {
    // When
    mount([], { inboxCount: 3 });

    // Then
    expect(within(screen.getByTestId("sidebar-header")).queryAllByRole("button")).toEqual([]);
  });

  it("Given the sidebar When looked at Then the mark is 26px tall and a divider follows it before the name", () => {
    // When
    mount([]);

    // Then
    const mark = screen.getByTestId("sidebar-mark");
    expect(mark.getAttribute("height")).toBe("26");
    const divider = mark.nextElementSibling!;
    expect(divider.className).toBe("sidebar-mark-divider");
    expect(divider.nextElementSibling!.firstElementChild).toBe(screen.getByTestId("sidebar-name"));
  });

  it("Given the owner acme When the header is looked at Then it shows Factory over the organisation acme", () => {
    // When
    mount([], { organisation: "acme" });

    // Then
    const name = screen.getByTestId("sidebar-name");
    const org = screen.getByTestId("sidebar-org");
    expect([name.textContent, org.textContent]).toEqual(["Factory", "acme"]);
    expect(name.nextElementSibling).toBe(org);
  });

  it("Given no owner When the header is looked at Then it has no organisation line and is not a button", () => {
    // When
    mount([]);

    // Then
    expect(screen.queryByTestId("sidebar-org")).toBeNull();
    const header = screen.getByTestId("sidebar-header");
    expect(header.tagName).not.toBe("BUTTON");
    expect(screen.getByTestId("sidebar-name").closest("button")).toBeNull();
  });

  it("Given the sidebar When the header is looked at Then it holds only the name block and no Inbox slot", () => {
    // When
    mount([]);

    // Then
    const header = screen.getByTestId("sidebar-header");
    expect([...header.children].map((el) => el.className)).toEqual(["sb-brand"]);
    expect(screen.queryByTestId("inbox-slot")).toBeNull();
  });

  it("Given the sidebar When looked at Then it has no collapse button, no heading and no bell", () => {
    // When
    mount([]);

    // Then
    expect(screen.queryByRole("button", { name: "Collapse sidebar" })).toBeNull();
    expect(screen.queryByRole("heading", { name: "Factory" })).toBeNull();
    expect(screen.queryByRole("button", { name: /notifications/i })).toBeNull();
  });

});

describe("search field", () => {
  const input = () => screen.getByTestId("search-input") as HTMLInputElement;
  const hint = () => screen.getByTestId("search-hint").textContent;
  const strong = () => screen.getByTestId("search").classList.contains("active");

  it("Given an empty field When the sidebar renders Then it shows a 14px magnifier, the Search placeholder, the ⌘K hint and no results", () => {
    // When
    mount([]);

    // Then
    const magnifier = screen.getByTestId("search-magnifier").querySelector("svg")!;
    expect([magnifier.getAttribute("width"), magnifier.getAttribute("height")]).toEqual(["14", "14"]);
    expect(input().placeholder).toBe("Search");
    expect(hint()).toBe("⌘K");
    expect(strong()).toBe(false);
    expect(screen.queryByTestId("search-results")).toBeNull();
  });

  it("Given the sidebar When looked at Then the field sits between the header and the rows", () => {
    // When
    mount([]);

    // Then
    const search = screen.getByTestId("search");
    expect(search.previousElementSibling).toBe(screen.getByTestId("sidebar-header"));
    expect(search.nextElementSibling).toBe(screen.getByTestId("nav"));
  });

  it("Given an empty field When it is focused Then the hint reads esc and the outline is strong", () => {
    // Given
    mount([]);

    // When
    act(() => input().focus());

    // Then
    expect([hint(), strong()]).toEqual(["esc", true]);
  });

  it("Given an unfocused field When text is typed into it Then the hint reads esc and the outline is strong", () => {
    // Given
    mount([]);

    // When
    fireEvent.change(input(), { target: { value: "co" } });

    // Then
    expect([hint(), strong()]).toEqual(["esc", true]);
  });

  it("Given floor core and ticket 3 Configure core When co is typed Then the floor row comes first, highlighted, then the ticket row", () => {
    // Given
    mount([ticket(3, "running", "Configure core"), ticket(4, "running", "Other")]);

    // When
    fireEvent.change(input(), { target: { value: "co" } });

    // Then
    const rows = [...screen.getByTestId("search-results").children];
    expect(rows.map((r) => r.getAttribute("data-testid"))).toEqual(["search-result-floor-core", "search-result-t3"]);
    expect(rows.map((r) => r.classList.contains("first"))).toEqual([true, false]);
    expect(rows.map((r) => r.textContent)).toEqual(["Floor 1core2 open", "C-3Configure corecore"]);
  });

  it("Given a field holding zzz When looked at Then the list shows only Nothing matches", () => {
    // Given
    mount([ticket(3, "running")]);

    // When
    fireEvent.change(input(), { target: { value: "zzz" } });

    // Then
    const rows = [...screen.getByTestId("search-results").children];
    expect(rows.map((r) => [r.getAttribute("data-testid"), r.textContent])).toEqual([["search-empty", "Nothing matches"]]);
  });

  it("Given the results of #3 When the ticket row is clicked Then that ticket is asked to open and the field is empty", () => {
    // Given
    const h = mount([ticket(3, "running")]);
    fireEvent.change(input(), { target: { value: "#3" } });

    // When
    fireEvent.click(screen.getByTestId("search-result-t3"));

    // Then
    expect(h.onOpenWorkItem.mock.calls).toEqual([["core", "t3"]]);
    expect(input().value).toBe("");
    expect(screen.queryByTestId("search-results")).toBeNull();
  });

  it("Given the results of core When the floor row is clicked Then that floor is asked to open and the field is empty", () => {
    // Given
    const h = mount([]);
    fireEvent.change(input(), { target: { value: "core" } });

    // When
    fireEvent.click(screen.getByTestId("search-result-floor-core"));

    // Then
    expect(h.onOpenFloor.mock.calls).toEqual([["core"]]);
    expect(input().value).toBe("");
  });
});

describe("search keys", () => {
  const input = () => screen.getByTestId("search-input") as HTMLInputElement;

  it("Given floor core and ticket 3 Configure core matching co When Enter is pressed Then the first result, the floor, is asked to open and the field is empty", () => {
    // Given
    const h = mount([ticket(3, "running", "Configure core")]);
    fireEvent.change(input(), { target: { value: "co" } });

    // When
    fireEvent.keyDown(input(), { key: "Enter" });

    // Then
    expect([h.onOpenFloor.mock.calls, h.onOpenWorkItem.mock.calls]).toEqual([[["core"]], []]);
    expect(input().value).toBe("");
  });

  it("Given ticket 3 matching #3 When Enter is pressed Then that ticket is asked to open and the field is empty", () => {
    // Given
    const h = mount([ticket(3, "running")]);
    fireEvent.change(input(), { target: { value: "#3" } });

    // When
    fireEvent.keyDown(input(), { key: "Enter" });

    // Then
    expect(h.onOpenWorkItem.mock.calls).toEqual([["core", "t3"]]);
    expect(input().value).toBe("");
  });

  it("Given a field showing Nothing matches When Enter is pressed Then nothing is asked to open and the list still shows Nothing matches", () => {
    // Given
    const h = mount([ticket(3, "running")]);
    fireEvent.change(input(), { target: { value: "zzz" } });

    // When
    fireEvent.keyDown(input(), { key: "Enter" });

    // Then
    expect([h.onOpenFloor.mock.calls, h.onOpenWorkItem.mock.calls]).toEqual([[], []]);
    expect(screen.getByTestId("search-empty").textContent).toBe("Nothing matches");
  });

  it("Given a focused field holding co When Esc is pressed Then the field is empty, no longer focused and shows no results", () => {
    // Given
    mount([]);
    act(() => input().focus());
    fireEvent.change(input(), { target: { value: "co" } });

    // When
    fireEvent.keyDown(input(), { key: "Escape" });

    // Then
    expect(input().value).toBe("");
    expect(document.activeElement).not.toBe(input());
    expect(screen.queryByTestId("search-results")).toBeNull();
  });

  const shortcuts: { name: string; modifier: { metaKey?: boolean; ctrlKey?: boolean } }[] = [
    { name: "Meta+K", modifier: { metaKey: true } },
    { name: "Ctrl+K", modifier: { ctrlKey: true } },
  ];

  it.each(shortcuts)("Given an unfocused field holding core and focus on the body When $name is pressed Then the field is focused with all its text selected", ({ modifier }) => {
    // Given
    mount([]);
    fireEvent.change(input(), { target: { value: "core" } });

    // When
    fireEvent.keyDown(document.body, { key: "k", ...modifier });

    // Then
    expect(document.activeElement).toBe(input());
    expect([input().selectionStart, input().selectionEnd]).toEqual([0, 4]);
  });

  it("Given focus on the body When a plain k is pressed Then the field is not focused", () => {
    // Given
    mount([]);

    // When
    fireEvent.keyDown(document.body, { key: "k" });

    // Then
    expect(document.activeElement).not.toBe(input());
  });

  it("Given the sidebar unmounted When Meta+K is pressed Then the default is kept", () => {
    // Given
    const { unmount } = render(<Sidebar workItems={[]} floors={[]} width={304} collapsed={false} page={null} inboxCount={0} {...handlers()} />);
    unmount();

    // When
    const notPrevented = fireEvent.keyDown(document.body, { key: "k", metaKey: true });

    // Then
    expect(notPrevented).toBe(true);
  });
});

describe("inbox tile", () => {
  it("Given 4 waiting items When the sidebar renders Then the tile pill reads 4", () => {
    // When
    mount([], { inboxCount: 4 });

    // Then
    expect(within(screen.getByTestId("inbox-tile")).getByTestId("inbox-tile-count").textContent).toBe("4");
  });

  it("Given no waiting items When the sidebar renders Then the tile shows no pill", () => {
    // When
    mount([], { inboxCount: 0 });

    // Then
    expect(screen.queryByTestId("inbox-tile-count")).toBeNull();
  });

  it("Given the sidebar When the tile is looked at Then it is labelled Inbox", () => {
    // When
    mount([]);

    // Then
    const tile = screen.getByRole("button", { name: "Inbox" });
    expect(tile).toBe(screen.getByTestId("inbox-tile"));
    expect(tile.textContent?.trim()).toBe("Inbox");
  });

  it("Given 3 waiting items When the tile is looked at Then its name reads the count and Inbox as drawn", () => {
    // Given
    const inboxCount = 3;

    // When
    mount([], { inboxCount });

    // Then
    expect(screen.getByRole("button", { name: "3 Inbox" })).toBe(screen.getByTestId("inbox-tile"));
  });

  it("Given the Inbox page selected When looked at Then the tile is current", () => {
    // When
    mount([], { page: "inbox" });

    // Then
    expect(screen.getByTestId("inbox-tile").getAttribute("aria-current")).toBe("true");
  });

  it.each(["overview", "issues", "prs", null] as const)("Given the page %s When looked at Then the tile is not current", (page) => {
    // When
    mount([], { page });

    // Then
    expect(screen.getByTestId("inbox-tile").getAttribute("aria-current")).toBe("false");
  });

  it("Given the sidebar When the tile is clicked Then the page is asked to open the Inbox", () => {
    // Given
    const h = mount([]);

    // When
    fireEvent.click(screen.getByTestId("inbox-tile"));

    // Then
    expect(h.onPage.mock.calls).toEqual([["inbox"]]);
  });

  it("Given the sidebar When looked at Then the tile comes after the rows and before the footer", () => {
    // When
    mount([]);

    // Then
    const tile = screen.getByTestId("inbox-tile");
    expect(tile.previousElementSibling).toBe(screen.getByTestId("nav"));
    expect(tile.nextElementSibling).toBe(document.querySelector(".sidebar-foot"));
  });
});

describe("page rows", () => {
  it("Given open, needs-you and done tickets When looked at Then the Overview row reads exactly Factory Overview and the Issues row exactly Work items", () => {
    // When
    mount([ticket(1, "needs-input"), ticket(2, "failed"), ticket(3, "running"), ticket(4, "done")]);

    // Then
    expect(screen.getByTestId("nav-overview").textContent).toBe("Factory Overview");
    expect(screen.getByTestId("nav-issues").textContent).toBe("Work items");
  });

  it("Given a PR waiting on the person When looked at Then the Pull requests and Activity rows read only their names", () => {
    // Given
    const waiting: WorkItem = { ...ticket(1, "needs-input"), waitingFor: "pr_merged", waitingPr: 10 };

    // When
    mount([waiting]);

    // Then
    expect(screen.getByTestId("nav-prs").textContent).toBe("Pull requests");
    expect(screen.getByTestId("nav-activity").textContent).toBe("Activity");
  });

  it("Given tickets When looked at Then no row has a subline", () => {
    // When
    mount([ticket(1, "needs-input"), ticket(2, "done")]);

    // Then
    expect(document.querySelectorAll(".nav-sub")).toHaveLength(0);
  });

  it("Given the sidebar When looked at Then every row's icon is 18 by 18", () => {
    // When
    mount([]);

    // Then
    const sizes = [...screen.getByTestId("nav").children].map((row) => {
      const svg = row.querySelector("svg");
      return [svg?.getAttribute("width"), svg?.getAttribute("height")];
    });
    expect(sizes).toEqual([["18", "18"], ["18", "18"], ["18", "18"], ["18", "18"], ["18", "18"]]);
  });

  it("Given the sidebar When looked at Then the rows are Overview, Issues, Pull requests, Activity and Metrics in that order", () => {
    // When
    mount([]);

    // Then
    const ids = [...screen.getByTestId("nav").children].map((el) => el.getAttribute("data-testid"));
    expect(ids).toEqual(["nav-overview", "nav-issues", "nav-prs", "nav-activity", "nav-metrics"]);
  });

  it("Given the Activity page open When looked at Then only the Activity row is current", () => {
    // When
    mount([], { page: "activity" });

    // Then
    expect(screen.getByTestId("nav-activity").getAttribute("aria-current")).toBe("true");
    expect(screen.getByTestId("nav-prs").getAttribute("aria-current")).toBe("false");
  });

  it("Given the sidebar When the Activity row is clicked Then the Activity page is asked for", () => {
    // Given
    const h = mount([]);

    // When
    fireEvent.click(screen.getByTestId("nav-activity"));

    // Then
    expect(h.onPage).toHaveBeenCalledWith("activity");
  });

  it("Given the sidebar When looked at Then the last row reads Metrics", () => {
    // When
    mount([]);

    // Then
    expect(screen.getByTestId("nav-metrics").textContent).toBe("Metrics");
  });

  it("Given the sidebar When the Metrics row is clicked Then the Metrics page is asked for", () => {
    // Given
    const h = mount([]);

    // When
    fireEvent.click(screen.getByTestId("nav-metrics"));

    // Then
    expect(h.onPage).toHaveBeenCalledWith("metrics");
  });

  it("Given the Metrics page open When looked at Then only the Metrics row is current", () => {
    // When
    mount([], { page: "metrics" });

    // Then
    expect(screen.getByTestId("nav-metrics").getAttribute("aria-current")).toBe("true");
    expect(screen.getByTestId("nav-activity").getAttribute("aria-current")).toBe("false");
  });

  it("Given the Overview page selected When looked at Then only the Overview row is current", () => {
    // When
    mount([], { page: "overview" });

    // Then
    expect(screen.getByTestId("nav-overview").getAttribute("aria-current")).toBe("true");
    expect(screen.getByTestId("nav-issues").getAttribute("aria-current")).toBe("false");
    expect(screen.getByTestId("nav-prs").getAttribute("aria-current")).toBe("false");
  });

  it("Given the Issues page selected When looked at Then only the Issues row is current", () => {
    // When
    mount([], { page: "issues" });

    // Then
    expect(screen.getByTestId("nav-issues").getAttribute("aria-current")).toBe("true");
    expect(screen.getByTestId("nav-overview").getAttribute("aria-current")).toBe("false");
    expect(screen.getByTestId("nav-prs").getAttribute("aria-current")).toBe("false");
  });

  it("Given no page selected When looked at Then no row is current", () => {
    // When
    mount([ticket(1, "running")], { page: null });

    // Then
    const current = ["nav-overview", "nav-issues", "nav-prs"].filter((id) => screen.getByTestId(id).getAttribute("aria-current") === "true");
    expect(current).toEqual([]);
  });

  it("Given each row When clicked Then the page is asked to open that page", () => {
    // Given
    const h = mount([]);

    // When
    fireEvent.click(screen.getByRole("button", { name: "Factory Overview" }));
    fireEvent.click(screen.getByRole("button", { name: "Work items" }));
    fireEvent.click(screen.getByRole("button", { name: "Pull requests" }));

    // Then
    expect(h.onPage.mock.calls).toEqual([["overview"], ["issues"], ["prs"]]);
  });
});

describe("account", () => {
  it("Given an account passed in When rendered Then it is in the footer", () => {
    // When
    mount([], { account: <p>Account row</p> });

    // Then
    expect(screen.getByText("Account row").closest(".sidebar-foot")).toBeTruthy();
  });

  it("Given an account and an Inbox count When rendered Then the footer holding the account directly follows the tile", () => {
    // Given
    const account = <p>Account row</p>;

    // When
    mount([], { account, inboxCount: 2 });

    // Then
    const foot = screen.getByText("Account row").closest(".sidebar-foot");
    expect(foot).toBeTruthy();
    expect(screen.getByTestId("inbox-tile").nextElementSibling).toBe(foot);
  });
});

describe("collapse", () => {
  it("Given collapsed When rendered Then the sidebar is hidden from the page", () => {
    // When
    mount([ticket(1, "idle")], { collapsed: true });

    // Then
    expect(screen.queryByRole("navigation", { name: "Work items" })).toBeNull();
  });
});

describe("resize", () => {
  const drag = (from: number, to: number) => {
    fireEvent.mouseDown(handle(), { clientX: from });
    fireEvent.mouseMove(document, { clientX: to });
    fireEvent.mouseUp(document, { clientX: to });
  };

  it("Given a drag When moving Then the width follows the pointer, and when released it is committed", () => {
    // Given
    const h = mount([]);

    // When
    drag(304, 354);

    // Then
    expect(h.onResize).toHaveBeenLastCalledWith(354);
    expect(h.onResizeEnd).toHaveBeenCalledWith(354);
  });

  it.each([
    [-500, 180],
    [900, 440],
  ])("Given a drag by %i px When released Then the committed width is clamped to %i", (delta, expected) => {
    // Given
    const h = mount([]);

    // When
    drag(300, 300 + delta);

    // Then
    expect(h.onResizeEnd).toHaveBeenCalledWith(expected);
  });

  it("Given a drag in progress When looked at Then the body has a col-resize cursor and no text selection, and it is undone on release", () => {
    // Given
    mount([]);
    fireEvent.mouseDown(handle(), { clientX: 304 });

    // Then
    expect(document.body.style.cursor).toBe("col-resize");
    expect(document.body.style.userSelect).toBe("none");

    // When
    fireEvent.mouseUp(document);

    // Then
    expect(document.body.style.cursor).toBe("");
    expect(document.body.style.userSelect).toBe("");
  });

  it("Given a pointer that moves with no drag When it moves Then nothing resizes", () => {
    // Given
    const h = mount([]);

    // When
    fireEvent.mouseMove(document, { clientX: 400 });

    // Then
    expect(h.onResize).not.toHaveBeenCalled();
  });

  it("Given no drag started When a mouseup fires on the document Then nothing is committed and the body styles are untouched", () => {
    // Given
    const h = mount([]);
    document.body.style.cursor = "wait";

    // When
    fireEvent.mouseUp(document);

    // Then
    expect(h.onResizeEnd).not.toHaveBeenCalled();
    expect(document.body.style.cursor).toBe("wait");
  });

  it("Given a sidebar at width 300 When ArrowRight is pressed on the handle Then 316 is committed and the default is prevented", () => {
    // Given
    const h = mount([], { width: 300 });

    // When
    const notPrevented = fireEvent.keyDown(handle(), { key: "ArrowRight" });

    // Then
    expect(h.onResizeEnd).toHaveBeenCalledWith(316);
    expect(notPrevented).toBe(false);
  });

  it("Given a sidebar at the maximum width When ArrowRight is pressed Then the committed width stays at the maximum", () => {
    // Given
    const h = mount([], { width: MAX_WIDTH });

    // When
    fireEvent.keyDown(handle(), { key: "ArrowRight" });

    // Then
    expect(h.onResizeEnd).toHaveBeenCalledWith(MAX_WIDTH);
  });

  it.each(["Tab", "a"])("Given the focused handle When %s is pressed Then nothing is committed and the default is kept", (key) => {
    // Given
    const h = mount([]);

    // When
    const notPrevented = fireEvent.keyDown(handle(), { key });

    // Then
    expect(h.onResizeEnd).not.toHaveBeenCalled();
    expect(notPrevented).toBe(true);
  });

  it.each([
    ["ArrowRight", 320],
    ["ArrowLeft", 288],
  ])("Given the focused handle When pressing %s Then the width changes by one step and is committed", (key, expected) => {
    // Given
    const h = mount([]);

    // When
    fireEvent.keyDown(handle(), { key });

    // Then
    expect(h.onResizeEnd).toHaveBeenCalledWith(expected);
  });

  it("Given a drag in progress When the sidebar unmounts Then the body cursor and selection are restored", () => {
    // Given
    const { unmount } = render(<Sidebar workItems={[]} floors={[]} width={304} collapsed={false} page={null} inboxCount={0} {...handlers()} />);
    fireEvent.mouseDown(handle(), { clientX: 304 });

    // When
    unmount();

    // Then
    expect(document.body.style.cursor).toBe("");
    expect(document.body.style.userSelect).toBe("");
  });

  it("Given the handle When double-clicked Then the width is reset", () => {
    // Given
    const h = mount([]);

    // When
    fireEvent.doubleClick(handle());

    // Then
    expect(h.onResetWidth).toHaveBeenCalledOnce();
  });
});
