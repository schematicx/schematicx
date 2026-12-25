import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { createSnapshotApi } from "./fixtures/workItemsStreams";
import { App } from "./App";
import type { StreamFactory } from "./lib/feed";
import { strictFetch, type RouteTable } from "./lib/strictFetch";
import type { FactoryWire, PullRequestWire, WorkItemDetailResponse, WorkItemsResponse, WorkItemWire } from "./types";

afterEach(() => {
  cleanup();
  window.location.hash = "";
});

const silentStreams: StreamFactory = () => ({ onopen: null, onmessage: null, onerror: null, close: () => {} });

const item = (id: string, factory: string, patch: Partial<WorkItemWire> = {}): WorkItemWire => ({
  id, issue: Number(id.slice(2)), title: `Item ${id}`, repo: "acme/app", factory, station: "build", status: "running", startedAt: "2026-12-01T12:00:00Z", ...patch,
});

const detail = (wire: WorkItemWire): WorkItemDetailResponse => ({
  ...wire,
  agentNumber: 1,
  seq: 1,
  waitingOnSpawns: 0,
  run: { provider: "claude", startedAt: wire.startedAt, elapsedSeconds: 60, entries: [] },
  agents: [{ station: wire.station, number: 1, status: wire.status === "needs-input" ? "waiting" : wire.status, startedAt: wire.startedAt, provider: "claude" }],
});

const factory = (key: string, name: string): FactoryWire => ({
  key, name, letter: name[0]!, color: "#f80", stations: [{ name: "build", kind: "agent" }], pendingEdits: [],
});
const FACTORIES = [factory("core", "Core"), factory("bugs", "Bugs")];

// A running item with the open PR #141 on Core, one with the open PR #77 on Bugs, and a done item with the merged PR #90.
const ITEMS = [
  item("C-1", "core", { pr: { number: 141, url: "https://github.com/acme/app/pull/141" } }),
  item("B-2", "bugs", { pr: { number: 77, url: "https://github.com/acme/app/pull/77" } }),
  item("C-3", "core", { status: "done", station: "merge", pr: { number: 90, url: "https://github.com/acme/app/pull/90", merged: true } }),
];

function open(hash: string) {
  window.location.hash = hash;
  const list: WorkItemsResponse = { items: ITEMS, repos: ["acme/app"], factoryLabel: "factory:core", triggerLabel: "ready", github: { ok: true } };
  const routes: RouteTable = {
    "GET /api/session": { status: 204 },
    "GET /api/work-items": { status: 200, body: list },
    "GET /api/factories": { status: 200, body: FACTORIES },
  };
  for (const wire of ITEMS) routes[`GET /api/work-items/${wire.id}`] = { status: 200, body: detail(wire) };
  for (const f of FACTORIES) routes[`GET /api/factories/${f.key}/map`] = { status: 404 };
  render(<App api={createSnapshotApi(strictFetch(routes), silentStreams)} />);
}

const listedPrs = () => within(screen.getByTestId("pr-list")).queryAllByTestId(/^pr-row-/).map((row) => row.dataset['testid']!);

describe("App on the Pull requests page", () => {
  it("Given work items with an open and a merged PR When clicking the sidebar's Pull requests row Then #prs lists the open PR only", async () => {
    // Given
    open("#issues");
    await screen.findByTestId("page-issues");

    // When
    fireEvent.click(screen.getByTestId("nav-prs"));

    // Then
    await screen.findByTestId("page-prs");
    expect(window.location.hash).toBe("#prs");
    expect(screen.getByTestId("pr-row-141")).toBeTruthy();
    expect(screen.queryByTestId("pr-row-90")).toBeNull();
  });

  it("Given a floor no factory has When #prs/floor=nope opens Then the Floor picker shows All and the open PRs of every floor are listed", async () => {
    // Given
    const hash = "#prs/floor=nope";

    // When
    open(hash);

    // Then
    await screen.findByTestId("pr-row-141");
    expect(screen.getByTestId("prs-floor").textContent).toBe("Floor All▾");
    expect(listedPrs().sort()).toEqual(["pr-row-141", "pr-row-77"]);
  });

  it("Given the Pull requests page When clicking the row of PR #141 Then its work item opens with the way back to #prs", async () => {
    // Given
    open("#prs");
    const row = await screen.findByTestId("pr-row-141");

    // When
    fireEvent.click(row);

    // Then
    await waitFor(() => expect(window.location.hash).toBe("#work-item/C-1/back=prs"));
  });
});

describe("Pull requests across floors", () => {
  const T0 = Date.parse("2026-12-01T12:00:00Z");
  const at = (ms: number) => new Date(ms).toISOString();
  const NINE = Date.parse("2026-12-01T09:00:00Z");
  const pr = (number: number, merged = false): PullRequestWire => ({ number, url: `https://github.com/acme/app/pull/${number}`, title: `PR ${number}`, merged, spec: false });

  const floor = (key: string, stations: string[]): FactoryWire => ({
    key, name: key, letter: key[0]!.toUpperCase(), color: "#f80", stations: stations.map((name) => ({ name, kind: "agent" })), pendingEdits: [],
  });
  // Bugs is floor 1, so a core row opening with core's stations shows the row's floor is used, not the first one.
  const FLOORS = [floor("bugs", ["triage", "fix"]), floor("core", ["spec", "build"]), floor("minimal", ["build"])];

  // #57 (bugs) waits 5 minutes and #140 (core) 14; #129 and #51 started at 09:00, so their PRs go by PR number; #9 is oldest.
  const WORLD: WorkItemWire[] = [
    item("B-57", "bugs", { station: "triage", startedAt: at(T0 - 5 * 60_000), pullRequests: [pr(58)] }),
    item("C-140", "core", { title: "Export invoices as CSV", station: "spec", startedAt: at(T0 - 14 * 60_000), pullRequests: [pr(141)] }),
    item("C-129", "core", { startedAt: at(NINE), pullRequests: [pr(129, true), pr(130)] }),
    item("C-51", "core", { status: "done", station: "build", startedAt: at(NINE), pullRequests: [pr(52, true)] }),
    item("M-9", "minimal", { status: "done", startedAt: at(NINE - 60 * 60_000), pullRequests: [pr(10, true)] }),
  ];

  async function mountWorld() {
    const list: WorkItemsResponse = { items: WORLD, repos: ["acme/app"], factoryLabel: "factory:core", triggerLabel: "ready", github: { ok: true } };
    const routes: RouteTable = {
      "GET /api/session": { status: 204 },
      "GET /api/work-items": { status: 200, body: list },
      "GET /api/factories": { status: 200, body: FLOORS },
    };
    for (const wire of WORLD) routes[`GET /api/work-items/${wire.id}`] = { status: 200, body: detail(wire) };
    for (const f of FLOORS) routes[`GET /api/factories/${f.key}/map`] = { status: 404 };
    render(<App api={createSnapshotApi(strictFetch(routes), silentStreams)} />);
    await screen.findByTestId("inbox-tile");
    await waitFor(() => expect(screen.getByTestId("main").childElementCount).toBeGreaterThan(0));
    if (window.location.hash.startsWith("#prs")) await screen.findByTestId("pr-list");
  }

  const prRows = () => within(screen.getByTestId("page-prs")).queryAllByTestId(/^pr-row-/).map((row) => row.dataset['testid']);
  const openPrs = async () => {
    fireEvent.click(screen.getByTestId("nav-prs"));
    await screen.findByTestId("pr-list");
  };
  // Go heads a work item from an issue with `#<issue> <title>`.
  const opened = async (heading: string) => (await screen.findByTestId("page-ticket")).querySelector(".ticket-head-title")?.textContent === heading;
  const crumbLabels = () => [...screen.getByTestId("breadcrumb").querySelectorAll("[data-testid^='crumb-']")].map((crumb) => crumb.textContent);
  const goTo = async (hash: string) => {
    window.location.hash = hash;
    act(() => void window.dispatchEvent(new HashChangeEvent("hashchange")));
    await waitFor(() => expect(window.location.hash).toBe(hash));
  };
  const open140 = async () => {
    await openPrs();
    fireEvent.click(screen.getByTestId("pr-row-141"));
    await screen.findByTestId("page-ticket");
  };

  it("Given PRs on bugs, core and minimal and the route on Status All When the Pull requests row is clicked Then every row shows newest first across floors", async () => {
    // Given
    window.location.hash = "#prs/state=all";
    await mountWorld();

    // When
    fireEvent.click(screen.getByTestId("nav-prs"));

    // Then
    await waitFor(() => expect(prRows()).toEqual([58, 141, 130, 129, 52, 10].map((n) => `pr-row-${n}`)));
  });

  it("Given the route #prs/floor=minimal/state=all When the app loads Then only minimal's PR shows and the Floor reads minimal", async () => {
    // Given
    window.location.hash = "#prs/floor=minimal/state=all";

    // When
    await mountWorld();

    // Then
    expect(prRows()).toEqual(["pr-row-10"]);
    expect(screen.getByTestId("prs-floor").getAttribute("aria-label")).toBe("Floor minimal");
  });

  it("Given the route #prs/floor=unknown When the app loads Then the Floor reads All and open PRs of every floor show", async () => {
    // Given
    window.location.hash = "#prs/floor=unknown";

    // When
    await mountWorld();

    // Then
    expect(screen.getByTestId("prs-floor").getAttribute("aria-label")).toBe("Floor All");
    expect(prRows()).toEqual(["pr-row-58", "pr-row-141", "pr-row-130"]);
  });

  it.each(["floor", "sort"])("Given the route #prs/%s-menu When the app loads Then that menu is open", async (menu) => {
    // Given
    window.location.hash = `#prs/${menu}-menu`;

    // When
    await mountWorld();

    // Then
    expect(screen.getByTestId(`prs-${menu}-menu`)).toBeTruthy();
  });

  it("Given the Pull requests page When bugs is chosen in the Floor menu Then only bugs' open PR shows and the hash holds floor=bugs", async () => {
    // Given
    window.location.hash = "#prs";
    await mountWorld();
    fireEvent.click(screen.getByTestId("prs-floor"));

    // When
    fireEvent.click(screen.getByTestId("prs-floor-bugs"));

    // Then
    await waitFor(() => expect(prRows()).toEqual(["pr-row-58"]));
    expect(window.location.hash).toBe("#prs/floor=bugs");
  });

  it("Given the Pull requests page When Oldest is chosen in the sort menu Then the open PRs reverse and the hash holds sort=oldest", async () => {
    // Given
    window.location.hash = "#prs";
    await mountWorld();
    fireEvent.click(screen.getByTestId("prs-sort"));

    // When
    fireEvent.click(screen.getByTestId("prs-sort-oldest"));

    // Then
    await waitFor(() => expect(prRows()).toEqual(["pr-row-130", "pr-row-141", "pr-row-58"]));
    expect(window.location.hash).toBe("#prs/sort=oldest");
  });

  it("Given bugs as floor 1 When a core row is clicked on Pull requests Then ticket 140 opens with core's stations", async () => {
    // Given
    await mountWorld();
    await openPrs();

    // When
    fireEvent.click(screen.getByTestId("pr-row-141"));

    // Then
    expect(await opened("C-140 Export invoices as CSV")).toBe(true);
    expect(screen.getByRole("button", { name: "Open Spec" })).toBeTruthy();
  });

  it("Given ticket 57 open When the Pull requests row is clicked Then the hash is #prs", async () => {
    // Given
    window.location.hash = "#work-item/B-57";
    await mountWorld();

    // When
    fireEvent.click(screen.getByTestId("nav-prs"));

    // Then
    await waitFor(() => expect(window.location.hash).toBe("#prs"));
  });

  it("Given ticket 140 opened from Pull requests When the hash goes back to #prs Then the list shows with Pull requests current", async () => {
    // Given
    await mountWorld();
    await open140();

    // When
    await goTo("#prs");

    // Then
    await waitFor(() => expect(prRows()).toContain("pr-row-141"));
    expect(screen.getByTestId("nav-prs").getAttribute("aria-current")).toBe("true");
  });

  it("Given ticket 140 opened from Pull requests and the hash back at #prs When the hash goes forward to #work-item/140/back=prs Then ticket 140 shows with the breadcrumb starting at Pull requests", async () => {
    // Given
    await mountWorld();
    await open140();
    await goTo("#prs");
    await screen.findByTestId("pr-list");

    // When
    await goTo("#work-item/C-140/back=prs");

    // Then
    expect(await opened("C-140 Export invoices as CSV")).toBe(true);
    expect(screen.queryByTestId("page-prs")).toBeNull();
    expect(crumbLabels()[0]).toBe("Pull requests");
  });

  it("Given the route #prs/state=all/factory=core When the app loads Then the Pull requests page shows every floor and the hash is kept", async () => {
    // Given
    window.location.hash = "#prs/state=all/factory=core";

    // When
    await mountWorld();

    // Then
    expect(prRows()).toContain("pr-row-58");
    expect(prRows()).toContain("pr-row-10");
    expect(window.location.hash).toBe("#prs/state=all/factory=core");
  });

  it("Given the route #prs When the app loads Then the filter row reads Status: Open and no merged PR is listed", async () => {
    // Given
    window.location.hash = "#prs";

    // When
    await mountWorld();

    // Then
    expect(screen.getByTestId("prs-status").getAttribute("aria-label")).toBe("Status Open 3");
    expect(prRows()).toContain("pr-row-58");
    expect(prRows()).not.toContain("pr-row-52");
    expect(prRows()).not.toContain("pr-row-10");
  });

  it("Given the route #prs/status-menu When the app loads Then the Status menu is open", async () => {
    // Given
    window.location.hash = "#prs/status-menu";

    // When
    await mountWorld();

    // Then
    expect(screen.getByTestId("prs-status-menu")).toBeTruthy();
  });

  it("Given the route #prs/state=bogus When the app loads Then the Status reads Open", async () => {
    // Given
    window.location.hash = "#prs/state=bogus";

    // When
    await mountWorld();

    // Then
    expect(screen.getByTestId("prs-status").getAttribute("aria-label")).toBe("Status Open 3");
  });

  it("Given the Pull requests page When Merged is chosen in the Status menu Then only merged PRs show, the menu closes and the hash holds state=merged", async () => {
    // Given
    window.location.hash = "#prs";
    await mountWorld();
    fireEvent.click(screen.getByTestId("prs-status"));

    // When
    fireEvent.click(screen.getByTestId("prs-status-merged"));

    // Then
    await waitFor(() => expect(prRows()).toContain("pr-row-52"));
    expect(prRows()).not.toContain("pr-row-58");
    expect(screen.queryByTestId("prs-status-menu")).toBeNull();
    expect(window.location.hash).toBe("#prs/state=merged");
  });
});

describe("App on a work item page", () => {
  // The list sends only pr, so the title and size can come only from the detail answer.
  function openWorkItem(pullRequest: PullRequestWire) {
    window.location.hash = "#work-item/C-1";
    const listed = item("C-1", "core", { pr: { number: pullRequest.number, url: pullRequest.url } });
    const list: WorkItemsResponse = { items: [listed], repos: ["acme/app"], factoryLabel: "factory:core", triggerLabel: "ready", github: { ok: true } };
    const routes: RouteTable = {
      "GET /api/session": { status: 204 },
      "GET /api/work-items": { status: 200, body: list },
      "GET /api/factories": { status: 200, body: FACTORIES },
      "GET /api/work-items/C-1": { status: 200, body: detail({ ...listed, pullRequests: [pullRequest] }) },
    };
    for (const f of FACTORIES) routes[`GET /api/factories/${f.key}/map`] = { status: 404 };
    render(<App api={createSnapshotApi(strictFetch(routes), silentStreams)} />);
  }

  it.each([
    { state: "an open", merged: false },
    { state: "a merged", merged: true },
  ])("Given a detail answer with $state PR's title and size When #work-item/C-1 opens Then the Pull requests row shows the title, #141 and the line counts", async ({ merged }) => {
    // Given
    const pullRequest: PullRequestWire = { number: 141, url: "https://github.com/acme/app/pull/141", title: "Fix the crash", merged, spec: false, additions: 214, deletions: 38 };

    // When
    openWorkItem(pullRequest);

    // Then
    const section = await screen.findByRole("region", { name: "Pull requests" });
    const row = within(section).getByRole("link");
    expect(row.querySelector(".link-text")?.textContent).toBe("Fix the crash #141");
    expect(within(row).getByText("+214")).toBeTruthy();
    expect(within(row).getByText("−38")).toBeTruthy();
    expect(row.classList.contains("finished")).toBe(merged);
  });
});
