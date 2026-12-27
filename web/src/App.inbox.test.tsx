import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Fetcher } from "./api";
import { createSnapshotApi, type FakeEventStream } from "./fixtures/workItemsStreams";
import { App } from "./App";
import { hidePage, showPage } from "./test/visibility";
import type { StreamFactory } from "./lib/feed";
import { strictFetch, type RouteTable } from "./lib/strictFetch";
import type { FactoryWire, WorkItemDetailResponse, WorkItemsResponse, WorkItemWire } from "./types";

const T0 = Date.parse("2026-12-01T12:00:00Z");
const at = (ms: number) => new Date(ms).toISOString();

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date", "setTimeout", "clearTimeout"], shouldAdvanceTime: true });
  vi.setSystemTime(T0);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  window.location.hash = "";
  showPage();
});

const silentStreams: StreamFactory = () => ({ onopen: null, onmessage: null, onerror: null, close: () => {} });

const item = (id: string, patch: Partial<WorkItemWire> = {}): WorkItemWire => ({
  id, issue: Number(id.slice(2)), title: `Item ${id}`, repo: "acme/app", factory: "core", station: "build", status: "running", startedAt: at(T0 - 60_000), ...patch,
});

const detail = (wire: WorkItemWire): WorkItemDetailResponse => {
  const status = wire.status === "needs-input" ? "waiting" : wire.status;
  return {
    ...wire,
    agentNumber: 1,
    seq: 1,
    waitingOnSpawns: 0,
    run: { provider: "claude", startedAt: wire.startedAt, elapsedSeconds: 60, entries: [] },
    agents: [{ station: wire.station, number: 1, status, startedAt: wire.startedAt, provider: "claude" }],
  };
};

const CORE: FactoryWire = {
  key: "core", name: "Core", letter: "C", color: "#f80", stations: [{ name: "spec", kind: "agent" }, { name: "build", kind: "agent" }], pendingEdits: [],
};
const BUGS: FactoryWire = {
  key: "bugs", name: "Bugs", letter: "B", color: "#08f", stations: [{ name: "triage", kind: "agent" }, { name: "fix", kind: "agent" }], pendingEdits: [],
};

type Items = WorkItemWire[] | (() => WorkItemWire[]);

let streams: FakeEventStream[] = [];
let snapshot: () => WorkItemsResponse;

// Renders App on `hash` over a server whose work items list and stream answer `items`; every work item listed at
// first can be opened. Waits for the sidebar's Inbox tile and the first list; `sent` holds each request as `METHOD path`.
async function open(hash: string, items: Items, factories: FactoryWire[] = [CORE]) {
  window.location.hash = hash;
  const current = typeof items === "function" ? items : () => items;
  const list = (): WorkItemsResponse => ({ items: current(), repos: ["acme/app"], factoryLabel: "factory:core", triggerLabel: "ready", github: { ok: true } });
  snapshot = list;
  streams = [];
  const routes: RouteTable = {
    "GET /api/session": { status: 204 },
    "GET /api/work-items": () => ({ status: 200, body: list() }),
    "GET /api/factories": { status: 200, body: factories },
  };
  for (const wire of current()) routes[`GET /api/work-items/${wire.id}`] = { status: 200, body: detail(wire) };
  for (const factory of factories) routes[`GET /api/factories/${factory.key}/map`] = { status: 404 };
  const sent: string[] = [];
  const answer = strictFetch(routes);
  const fetcher: Fetcher = (path, init) => {
    sent.push(`${(init?.method ?? "GET").toUpperCase()} ${path}`);
    return answer(path, init);
  };
  render(<App api={createSnapshotApi(fetcher, silentStreams, streams)} />);
  await screen.findByTestId("inbox-tile");
  await waitFor(() => expect(screen.getByTestId("main").childElementCount).toBeGreaterThan(0));
  return { sent };
}

// The work items stream sends the server's current list, as it does after a change.
function sendSnapshot() {
  act(() => streams.at(-1)!.emit("work-items", snapshot()));
}

const listedInboxRows = () => within(screen.getByTestId("page-inbox")).queryAllByTestId(/^inbox-row-/).map((row) => row.dataset['testid']!);
const currentNavRows = () => ["nav-overview", "nav-issues", "nav-prs"].filter((id) => screen.getByTestId(id).getAttribute("aria-current") === "true");
const overviewShown = () => screen.queryByRole("region", { name: "Status" }) !== null;
const openInbox = async () => {
  fireEvent.click(screen.getByTestId("inbox-tile"));
  await screen.findByTestId("page-inbox");
};
const search = async (text: string) => {
  fireEvent.change(screen.getByTestId("inbox-search"), { target: { value: text } });
  await waitFor(() => expect(screen.getByTestId<HTMLInputElement>("inbox-search").value).toBe(text));
};

describe("the Inbox", () => {
  const waiting = (n: number, status: WorkItemWire["status"], patch: Partial<WorkItemWire> = {}) => item(`C-${n}`, { title: `Ticket ${n}`, status, ...patch });
  const mixed = () => [
    waiting(1, "needs-input", { startedAt: at(T0 - 3_000) }),
    waiting(2, "failed", { startedAt: at(T0 - 2_000) }),
    waiting(3, "running"),
    waiting(4, "running", { agentNumber: 1 }),
    waiting(5, "done"),
  ];

  it("Given one failed and one needs-input work item among running ones When the Inbox tile is clicked Then #inbox lists those two", async () => {
    // Given
    const items = [item("C-1", { status: "failed" }), item("C-2", { status: "needs-input" }), item("C-3"), item("C-4", { status: "done" })];
    await open("#work-items", items);
    expect((await screen.findByTestId("inbox-tile-count")).textContent).toBe("2");

    // When
    fireEvent.click(screen.getByTestId("inbox-tile"));

    // Then
    await screen.findByTestId("page-inbox");
    expect(listedInboxRows().sort()).toEqual(["inbox-row-C-1", "inbox-row-C-2"]);
    expect(window.location.hash).toBe("#inbox");
  });

  it("Given a hidden tab titled with one waiting work item When another starts to wait and a minute passes Then the title counts two", async () => {
    // Given
    const items = [item("C-1", { status: "failed" }), item("C-2")];
    await open("#work-items", items);
    sendSnapshot();
    await waitFor(() => expect(document.title).toBe("(1) Factory"));
    act(() => hidePage());

    // When
    items[1] = item("C-2", { status: "needs-input" });
    await act(() => vi.advanceTimersByTimeAsync(60_000));

    // Then
    await waitFor(() => expect(document.title).toBe("(2) Factory"));
  });

  it("Given a waiting work item When #inbox opens Then the page shows one top bar, titled Inbox", async () => {
    // Given
    const items = [item("C-1", { status: "failed" })];

    // When
    await open("#inbox", items);

    // Then
    await screen.findByTestId("page-inbox");
    expect(screen.getAllByTestId("top-bar").map((bar) => bar.textContent)).toEqual(["Inbox"]);
  });

  it("Given no work item waiting for the person When #inbox opens Then the tile has no count and the page says nothing is waiting", async () => {
    // Given
    const items = [item("C-3"), item("C-4", { status: "done" })];

    // When
    await open("#inbox", items);

    // Then
    expect((await screen.findByTestId("inbox-empty")).textContent).toBe("Nothing waiting for you");
    await waitFor(() => expect(screen.queryByTestId("inbox-tile-count")).toBeNull());
  });

  it("Given a waiting ticket When the Inbox tile is clicked Then the Inbox page opens", async () => {
    // Given
    await open("", mixed());

    // When
    fireEvent.click(screen.getByTestId("inbox-tile"));

    // Then
    expect(await screen.findByTestId("page-inbox")).toBeTruthy();
  });

  it("Given the Issues page open When the Inbox tile is clicked Then the hash is #inbox", async () => {
    // Given
    await open("", mixed());
    fireEvent.click(screen.getByTestId("nav-issues"));
    await waitFor(() => expect(window.location.hash).toBe("#issues"));

    // When
    await openInbox();

    // Then
    expect(window.location.hash).toBe("#inbox");
  });

  it("Given the route #inbox When the app loads Then the Inbox page shows", async () => {
    // Given
    const hash = "#inbox";

    // When
    await open(hash, mixed());

    // Then
    await waitFor(() => expect(listedInboxRows()).toEqual(["inbox-row-C-2", "inbox-row-C-1"]));
  });

  it("Given the Issues page opened after the Inbox When the hash goes back to #inbox Then the Inbox shows with its tile current", async () => {
    // Given
    await open("", mixed());
    await openInbox();
    fireEvent.click(screen.getByTestId("nav-issues"));
    await screen.findByTestId("page-issues");

    // When
    window.location.hash = "#inbox";
    act(() => void window.dispatchEvent(new HashChangeEvent("hashchange")));

    // Then
    expect(await screen.findByTestId("page-inbox")).toBeTruthy();
    expect(screen.getByTestId("inbox-tile").getAttribute("aria-current")).toBe("true");
  });

  it("Given tickets of every status When the Inbox opens Then only the needs-input and failed tickets have rows", async () => {
    // Given
    await open("", mixed());

    // When
    await openInbox();

    // Then
    expect(listedInboxRows().sort()).toEqual(["inbox-row-C-1", "inbox-row-C-2"]);
  });

  it("Given a failed ticket stopped at Build When the Inbox opens Then its second line names the station and the failure", async () => {
    // Given
    await open("", mixed());

    // When
    await openInbox();

    // Then
    expect(screen.getByTestId("inbox-row-C-2").querySelector(".is-sub")!.textContent).toBe("Build · Stopped");
  });

  it("Given a needs-input ticket When the Inbox opens Then its second line names the station waiting for a reply", async () => {
    // Given
    await open("", mixed());

    // When
    await openInbox();

    // Then
    expect(screen.getByTestId("inbox-row-C-1").querySelector(".is-sub")!.textContent).toBe("Build · Waiting for your reply");
  });

  it("Given Build running while the Spec agent it spawned asks When the Inbox is searched for spec Then that row is found", async () => {
    // Given
    await open("", [...mixed(), waiting(6, "running", { askingStation: "spec", spawnStations: ["spec"] })]);
    await openInbox();

    // When
    await search("spec");

    // Then
    expect(listedInboxRows()).toEqual(["inbox-row-C-6"]);
    expect(screen.getByTestId("inbox-row-C-6").querySelector(".is-sub")!.textContent).toBe("Spec · Waiting for your reply");
  });

  it("Given a wait of 5 minutes When the Inbox opens Then the row shows 5m", async () => {
    // Given
    await open("", [waiting(1, "needs-input", { startedAt: at(T0 - 5 * 60_000) })]);

    // When
    await openInbox();

    // Then
    expect(screen.getByTestId("inbox-row-C-1").textContent).toContain("5m");
  });

  it("Given waits with a tie on since When the Inbox opens Then newest first and the higher number first on the tie", async () => {
    // Given
    await open("", [
      waiting(1, "needs-input", { startedAt: at(T0 - 5_000) }),
      waiting(2, "failed", { startedAt: at(T0 - 9_000) }),
      waiting(3, "failed", { startedAt: at(T0 - 5_000) }),
      waiting(4, "needs-input", { startedAt: at(T0 - 1_000) }),
    ]);

    // When
    await openInbox();

    // Then
    expect(listedInboxRows()).toEqual(["inbox-row-C-4", "inbox-row-C-3", "inbox-row-C-1", "inbox-row-C-2"]);
  });

  it("Given an open Inbox When a ticket turns running in the snapshot Then its row is gone with no read action", async () => {
    // Given
    let items = mixed();
    const { sent } = await open("", () => items);
    await openInbox();

    // When
    items = [waiting(1, "running"), waiting(2, "failed")];
    sendSnapshot();

    // Then
    await waitFor(() => expect(listedInboxRows()).toEqual(["inbox-row-C-2"]));
    expect(sent.filter((request) => !request.startsWith("GET "))).toEqual([]);
  });

  it("Given an open Inbox When a ticket turns done in the snapshot Then its row is gone", async () => {
    // Given
    let items = mixed();
    await open("", () => items);
    await openInbox();

    // When
    items = [waiting(1, "needs-input"), waiting(2, "done")];
    sendSnapshot();

    // Then
    await waitFor(() => expect(listedInboxRows()).toEqual(["inbox-row-C-1"]));
  });

  it("Given two waiting tickets When the header renders Then the badge shows 2", async () => {
    // Given
    const items = mixed();

    // When
    await open("", items);

    // Then
    expect((await screen.findByTestId("inbox-tile-count")).textContent).toBe("2");
  });

  it("Given no waiting ticket When the header renders Then there is no badge", async () => {
    // Given
    const items = [waiting(3, "running")];

    // When
    await open("", items);

    // Then
    await screen.findByTestId("page-issues");
    expect(screen.queryByTestId("inbox-tile-count")).toBeNull();
  });

  it("Given the Inbox is open When the sidebar renders Then no nav row is current and the button is current", async () => {
    // Given
    await open("", mixed());

    // When
    await openInbox();

    // Then
    expect(screen.getByTestId("inbox-tile").getAttribute("aria-current")).toBe("true");
    expect(currentNavRows()).toEqual([]);
  });

  it("Given an open Inbox When a term matching one row is typed Then only that row remains", async () => {
    // Given
    await open("", mixed());
    await openInbox();

    // When
    await search("TICKET 2");

    // Then
    expect(listedInboxRows()).toEqual(["inbox-row-C-2"]);
  });

  it("Given an open Inbox When a term matching nothing is typed Then no rows show and the message says no work items match the term", async () => {
    // Given
    await open("", mixed());
    await openInbox();

    // When
    await search("zzz");

    // Then
    expect(listedInboxRows()).toEqual([]);
    expect(screen.getByTestId("inbox-empty").textContent).toBe("No work items match “zzz”");
  });

  it("Given an Inbox search for zzz that matches nothing When the search is cleared Then the rows come back and the empty message goes", async () => {
    // Given
    await open("", mixed());
    await openInbox();
    await search("zzz");

    // When
    await search("");

    // Then
    expect([listedInboxRows().length > 0, screen.queryByTestId("inbox-empty")]).toEqual([true, null]);
  });

  it("Given an active filter When the header renders Then the badge keeps the unfiltered count", async () => {
    // Given
    await open("", mixed());
    await openInbox();

    // When
    await search("zzz");

    // Then
    expect([listedInboxRows(), screen.getByTestId("inbox-tile-count").textContent]).toEqual([[], "2"]);
  });

  it("Given a filter typed When a row is opened and the Inbox reopened Then the filter is kept", async () => {
    // Given
    await open("", mixed());
    await openInbox();
    await search("ticket 2");
    fireEvent.click(screen.getByTestId("inbox-row-C-2"));
    await screen.findByTestId("page-ticket");

    // When
    await openInbox();

    // Then
    expect(screen.getByTestId<HTMLInputElement>("inbox-search").value).toBe("ticket 2");
  });

  it("Given the Inbox is open When a row is clicked Then that ticket opens with no nav row and no Inbox tile current", async () => {
    // Given
    await open("", mixed());
    await openInbox();

    // When
    fireEvent.click(screen.getByTestId("inbox-row-C-2"));

    // Then
    await waitFor(() => expect(overviewShown()).toBe(true));
    expect(screen.queryByTestId("page-inbox")).toBeNull();
    expect(currentNavRows()).toEqual([]);
    expect(screen.getByTestId("inbox-tile").getAttribute("aria-current")).toBe("false");
  });

  it("Given the Inbox is open When a row of the only floor is clicked Then that ticket's page shows", async () => {
    // Given
    await open("", mixed());
    await openInbox();

    // When
    fireEvent.click(screen.getByTestId("inbox-row-C-2"));

    // Then
    expect((await screen.findByTestId("page-ticket")).querySelector(".ticket-head-title")?.textContent).toBe("C-2 Ticket 2");
  });
});

describe("the Inbox across factories", () => {
  const BUGS_TITLE = "Crash when a ticket title is empty";
  const CORE_TITLE = "Save canvas layout per project";
  const WORLD = [
    item("B-57", { factory: "bugs", station: "triage", status: "needs-input", title: BUGS_TITLE, startedAt: at(T0 - 1_000) }),
    item("B-12", { factory: "bugs", station: "fix", status: "running" }),
    item("C-42", { station: "spec", status: "failed", title: CORE_TITLE, startedAt: at(T0 - 2_000) }),
    item("C-39", { status: "needs-input", startedAt: at(T0 - 3_000) }),
    item("C-140", { status: "failed", startedAt: at(T0 - 4_000) }),
    item("C-41", { status: "running" }),
    item("C-38", { status: "done" }),
  ];
  const mountWorld = () => open(window.location.hash, WORLD, [CORE, BUGS]);
  const EVERY_ROW = ["inbox-row-B-57", "inbox-row-C-140", "inbox-row-C-39", "inbox-row-C-42"];
  const sortedRows = () => listedInboxRows().sort();
  // Go heads a work item from an issue with `#<issue> <title>`.
  const opened = async (heading: string) => (await screen.findByTestId("page-ticket")).querySelector(".ticket-head-title")?.textContent === heading;
  const crumbLabels = () => [...screen.getByTestId("breadcrumb").querySelectorAll("[data-testid^='crumb-']")].map((crumb) => crumb.textContent);
  const open57 = async () => {
    fireEvent.click(screen.getByTestId("inbox-row-B-57"));
    await screen.findByTestId("breadcrumb");
  };

  it("Given the first factory selected When the Inbox opens Then it lists the waiting tickets of every factory", async () => {
    // Given
    await mountWorld();

    // When
    await openInbox();

    // Then
    expect(sortedRows()).toEqual(EVERY_ROW);
    expect(screen.getByTestId("inbox-tile-count").textContent).toBe("4");
  });

  it("Given the Inbox with rows of two factories When shown Then each row carries a status dot and no factory letter", async () => {
    // Given
    await mountWorld();

    // When
    await openInbox();

    // Then
    const row = screen.getByTestId("inbox-row-B-57");
    expect([row.querySelector(".dot") !== null, row.querySelector(".ficon")]).toEqual([true, null]);
  });

  it("Given the Inbox counted on floor 1 When core's floor is opened Then the count and the rows are unchanged", async () => {
    // Given
    await mountWorld();
    expect((await screen.findByTestId("inbox-tile-count")).textContent).toBe("4");

    // When
    window.location.hash = "#overview/factory=core";
    act(() => void window.dispatchEvent(new HashChangeEvent("hashchange")));
    await openInbox();

    // Then
    expect(screen.getByTestId("inbox-tile-count").textContent).toBe("4");
    expect(sortedRows()).toEqual(EVERY_ROW);
  });

  it("Given waiting tickets of other factories When the tab title is read Then it counts the Inbox tickets of every factory", async () => {
    // Given
    window.location.hash = "#issues";

    // When
    await mountWorld();

    // Then
    await waitFor(() => expect(document.title).toBe("(4) Factory"));
  });

  it("Given core's map shown When a bugs row is opened from the Inbox Then ticket 57's page shows with no context bar and no flash", async () => {
    // Given
    window.location.hash = "#overview/factory=core";
    await mountWorld();
    await openInbox();

    // When
    fireEvent.click(screen.getByTestId("inbox-row-B-57"));

    // Then
    expect(await opened(`B-57 ${BUGS_TITLE}`)).toBe(true);
    expect(screen.queryByTestId("context-bar")).toBeNull();
    expect(document.querySelectorAll(".flash")).toHaveLength(0);
  });

  it("Given a bugs row opened from the Inbox while core's map was shown When the timers run past 1.5 s Then no element has a flash class and the ticket stays open", async () => {
    // Given
    window.location.hash = "#overview/factory=core";
    await mountWorld();
    await openInbox();
    fireEvent.click(screen.getByTestId("inbox-row-B-57"));
    await screen.findByTestId("page-ticket");

    // When
    await act(() => vi.advanceTimersByTimeAsync(2000));

    // Then
    expect(document.querySelectorAll(".flash")).toHaveLength(0);
    expect(await opened(`B-57 ${BUGS_TITLE}`)).toBe(true);
  });

  it("Given floor 1 shown When a core row is opened from the Inbox Then ticket 42 shows with core's stations", async () => {
    // Given
    await mountWorld();
    await openInbox();

    // When
    fireEvent.click(screen.getByTestId("inbox-row-C-42"));

    // Then
    expect(await opened(`C-42 ${CORE_TITLE}`)).toBe(true);
    expect(screen.getByRole("button", { name: "Open Spec" })).toBeTruthy();
  });

  it("Given core's map shown When a bugs row is opened from the Inbox Then the bugs ticket shows with bugs' stations, not core's", async () => {
    // Given
    window.location.hash = "#overview/factory=core";
    await mountWorld();
    await openInbox();

    // When
    fireEvent.click(screen.getByTestId("inbox-row-B-57"));

    // Then
    expect(await opened(`B-57 ${BUGS_TITLE}`)).toBe(true);
    expect(screen.getByRole("button", { name: "Open Triage" })).toBeTruthy();
    expect(screen.queryByText(/^Open Spec\b/)).toBeNull();
  });

  it("Given the Inbox searched for #57 When its row is clicked Then the hash names Work items, the Inbox tile is not current and the breadcrumb starts at Work items", async () => {
    // Given
    await mountWorld();
    await openInbox();
    await search("#57");

    // When
    await open57();

    // Then
    expect(window.location.hash).toBe("#work-item/B-57/back=issues");
    expect(screen.getByTestId("inbox-tile").getAttribute("aria-current")).toBe("false");
    expect(crumbLabels()).toEqual(["Work items", `B-57 ${BUGS_TITLE}`]);
  });

  it("Given the Inbox open When row 57 is opened Then the crumbs are Work items then ticket 57", async () => {
    // Given
    await mountWorld();
    await openInbox();

    // When
    await open57();

    // Then
    expect(crumbLabels()).toEqual(["Work items", `B-57 ${BUGS_TITLE}`]);
  });

  it("Given ticket 57 opened from the Inbox When Esc is pressed Then the Work items page shows at #issues", async () => {
    // Given
    await mountWorld();
    await openInbox();
    await open57();

    // When
    fireEvent.keyDown(document, { key: "Escape" });

    // Then
    expect(await screen.findByTestId("page-issues")).toBeTruthy();
    expect(window.location.hash).toBe("#issues");
  });

  it("Given the route #work-item/57/back=issues When the app loads Then the crumbs are Work items then ticket 57, as after opening it from the Inbox", async () => {
    // Given
    window.location.hash = "#work-item/B-57/back=issues";

    // When
    await mountWorld();
    await screen.findByTestId("breadcrumb");

    // Then
    expect(crumbLabels()).toEqual(["Work items", `B-57 ${BUGS_TITLE}`]);
  });

  it("Given the old route #work-item/57/back=inbox When the app loads Then ticket 57 opens with the crumbs Work items then ticket 57", async () => {
    // Given
    window.location.hash = "#work-item/B-57/back=inbox";

    // When
    await mountWorld();
    await screen.findByTestId("breadcrumb");

    // Then
    expect(crumbLabels()).toEqual(["Work items", `B-57 ${BUGS_TITLE}`]);
  });

  it("Given a core ticket opened from the Inbox When the Inbox button is clicked Then the Inbox shows again with every row", async () => {
    // Given
    await mountWorld();
    await openInbox();
    fireEvent.click(screen.getByTestId("inbox-row-C-42"));
    await screen.findByTestId("page-ticket");

    // When
    await openInbox();

    // Then
    expect(sortedRows()).toEqual(EVERY_ROW);
  });
});

describe("the Inbox pickers in the address", () => {
  const WORLD = [
    item("B-57", { factory: "bugs", station: "triage", status: "needs-input", title: "Crash", startedAt: at(T0 - 1_000) }),
    item("B-58", { factory: "bugs", station: "fix", status: "needs-input", waitingOn: "github", waitingFor: "pr_merged", waitingPr: 9, title: "Snap merge on bugs" }),
    item("C-42", { station: "build", status: "needs-input", waitingOn: "github", waitingFor: "person_approval", waitingPr: 8, title: "Approve snap" }),
    item("C-43", { station: "build", status: "needs-input", waitingOn: "github", waitingFor: "pr_merged", waitingPr: 7, title: "Merge snap" }),
    item("C-44", { station: "spec", status: "failed", title: "Snap failed" }),
  ];
  const mountWorld = () => open(window.location.hash, WORLD, [CORE, BUGS]);

  it("Given the address #inbox/q=snap/ask=merge/floor=core When the app loads Then it shows that search and those picks and core's merges of snap", async () => {
    // Given
    window.location.hash = "#inbox/q=snap/ask=merge/floor=core";

    // When
    await mountWorld();
    await screen.findByTestId("page-inbox");

    // Then
    expect([
      screen.getByTestId<HTMLInputElement>("inbox-search").value,
      screen.getByTestId("inbox-ask").querySelector(".fr-v")?.firstChild?.textContent,
      screen.getByTestId("inbox-floor").querySelector(".fr-v")?.textContent,
      listedInboxRows().sort(),
    ]).toEqual(["snap", "Merge", "Core", ["inbox-row-C-42", "inbox-row-C-43"]]);
  });

  it("Given the Inbox opened When Asks Merge is chosen Then the address names it", async () => {
    // Given
    await open("#inbox", WORLD, [CORE, BUGS]);
    fireEvent.click(await screen.findByTestId("inbox-ask"));

    // When
    fireEvent.click(await screen.findByTestId("inbox-ask-merge"));

    // Then
    await waitFor(() => expect(window.location.hash).toBe("#inbox/ask=merge"));
    expect(listedInboxRows().sort()).toEqual(["inbox-row-B-58", "inbox-row-C-42", "inbox-row-C-43"]);
  });

  it("Given the Inbox searched for snap with Asks Merge and Floor core When a row is opened and the Inbox reopened Then search and picks are kept", async () => {
    // Given
    window.location.hash = "#inbox/q=snap/ask=merge/floor=core";
    await mountWorld();
    fireEvent.click(await screen.findByTestId("inbox-row-C-43"));
    await screen.findByTestId("page-ticket");

    // When
    await openInbox();

    // Then
    expect([window.location.hash, screen.getByTestId<HTMLInputElement>("inbox-search").value, listedInboxRows().sort()]).toEqual([
      "#inbox/q=snap/ask=merge/floor=core",
      "snap",
      ["inbox-row-C-42", "inbox-row-C-43"],
    ]);
  });
});
