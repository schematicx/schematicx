import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createSnapshotApi } from "./fixtures/workItemsStreams";
import { App } from "./App";
import type { StreamFactory } from "./lib/feed";
import { strictFetch, type RouteTable } from "./lib/strictFetch";
import type { ActivityEvent, ActivityResponse, FactoryWire, WorkItemDetailResponse, WorkItemsResponse, WorkItemWire } from "./types";

// Local noon, so the events a few hours earlier fall on the same local day in any time zone.
const T0 = new Date(2026, 11, 1, 12).getTime();
const HOUR = 3_600_000;
const at = (ms: number) => new Date(ms).toISOString();

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(T0);
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  window.location.hash = "";
});

const silentStreams: StreamFactory = () => ({ onopen: null, onmessage: null, onerror: null, close: () => {} });

const BUGS_TITLE = "Crash when a ticket title is empty";

const floor = (key: string, letter: string, stations: string[]): FactoryWire => ({
  key, name: key, letter, color: "#f80", stations: stations.map((name) => ({ name, kind: "agent" })), pendingEdits: [],
});
const FLOORS = [floor("core", "C", ["spec", "build"]), floor("bugs", "B", ["triage", "fix"])];

const item = (id: string, factory: string, patch: Partial<WorkItemWire> = {}): WorkItemWire => ({
  id, issue: Number(id.slice(2)), title: `Item ${id}`, repo: "acme/billing-api", factory, station: "build", status: "running", startedAt: at(T0 - 60_000), ...patch,
});

// acme/layout-studio's open ticket 39 is C-39; example-org/schematicx's closed 39 is B-39, which the server no longer has.
const WORLD: WorkItemWire[] = [
  item("C-118", "core", { title: "Prorate seat changes mid-cycle" }),
  item("C-140", "core", { title: "Export invoices as CSV" }),
  item("C-39", "core", { title: "Snap guides", repo: "acme/layout-studio" }),
  item("B-57", "bugs", { title: BUGS_TITLE, repo: "example-org/schematicx", station: "triage" }),
];

const detail = (wire: WorkItemWire): WorkItemDetailResponse => ({
  ...wire,
  agentNumber: 1,
  seq: 1,
  waitingOnSpawns: 0,
  run: { provider: "claude", startedAt: wire.startedAt, elapsedSeconds: 60, entries: [] },
  agents: [{ station: wire.station, number: 1, status: wire.status === "needs-input" ? "waiting" : wire.status, startedAt: wire.startedAt, provider: "claude" }],
});

// An event of core's C-118 unless `patch` names another work item.
const happened = (ms: number, patch: Partial<ActivityEvent> = {}): ActivityEvent => ({
  at: at(ms), kind: "moved", workItem: "C-118", factory: "core", repo: "acme/billing-api", issueNumber: 118, title: "Prorate seat changes mid-cycle", text: "moved from build to review", ...patch,
});

async function mountWorld(events: ActivityEvent[], activityAnswer?: RouteTable[string]) {
  const list: WorkItemsResponse = { items: WORLD, repos: ["acme/billing-api"], factoryLabel: "factory:core", triggerLabel: "ready", github: { ok: true } };
  const activity: ActivityResponse = { events, more: false };
  const routes: RouteTable = {
    "GET /api/session": { status: 204 },
    "GET /api/work-items": { status: 200, body: list },
    "GET /api/factories": { status: 200, body: FLOORS },
    "GET /api/activity": activityAnswer ?? { status: 200, body: activity },
    "GET /api/work-items/B-39": { status: 404 },
  };
  for (const wire of WORLD) routes[`GET /api/work-items/${wire.id}`] = { status: 200, body: detail(wire) };
  for (const f of FLOORS) routes[`GET /api/factories/${f.key}/map`] = { status: 404 };
  render(<App api={createSnapshotApi(strictFetch(routes), silentStreams)} />);
  await screen.findByTestId("inbox-tile");
  await waitFor(() => expect(screen.getByTestId("main").childElementCount).toBeGreaterThan(0));
  if (window.location.hash.startsWith("#activity")) await settledActivity(events);
  if (window.location.hash.startsWith("#work-item")) await screen.findByTestId("breadcrumb");
}

// The page has its floors and, when there are any, its events.
async function settledActivity(events: ActivityEvent[]) {
  await screen.findByTestId("page-activity");
  if (window.location.hash.includes("floor-menu")) await screen.findByTestId("activity-floor-core");
  if (events.length > 0) await waitFor(() => expect(screen.getAllByTestId(/^activity-bar-\d+$/).some((b) => !b.className.split(" ").includes("zero"))).toBe(true));
}

// The work item page heads a work item with `<ref> <title>`.
const opened = (heading: string) => document.querySelector(".ticket-head-title")?.textContent === heading;
const barText = () => [...screen.getByTestId("breadcrumb").querySelectorAll("[data-testid^='crumb-']")].map((crumb) => crumb.textContent).join(" › ");
const currentNavRows = () => document.querySelectorAll('.nav-row[aria-current="true"], .inbox-tile[aria-current="true"]').length;
const clickRow = async () => {
  fireEvent.click(screen.getByTestId("activity-row"));
  await screen.findByTestId("breadcrumb");
};

describe("Activity across floors", () => {
  it("Given two events today When the app loads Then the Activity row under Pull requests reads only Activity", async () => {
    // Given
    const events = [happened(T0 - HOUR), happened(T0 - 2 * HOUR)];

    // When
    await mountWorld(events);

    // Then
    expect(screen.getByTestId("nav-prs").nextElementSibling).toBe(screen.getByTestId("nav-activity"));
    expect(screen.getByTestId("nav-activity").textContent).toBe("Activity");
  });

  it("Given the app on a ticket When the Activity row is clicked Then the hash is #activity and the Activity page shows its rows", async () => {
    // Given
    window.location.hash = "#work-item/C-118";
    await mountWorld([happened(T0 - HOUR)]);

    // When
    fireEvent.click(screen.getByTestId("nav-activity"));

    // Then
    await waitFor(() => expect(screen.getAllByTestId("activity-row")).toHaveLength(1));
    expect(window.location.hash).toBe("#activity");
    expect(screen.getByTestId("page-activity")).toBeTruthy();
  });

  it("Given the route #activity When the app loads Then the Activity page shows", async () => {
    // Given
    window.location.hash = "#activity";

    // When
    await mountWorld([]);

    // Then
    expect(screen.getByTestId("page-activity")).toBeTruthy();
    expect(screen.getByTestId("nav-activity").getAttribute("aria-current")).toBe("true");
  });

  it("Given an event of core's ticket 118 When its row is clicked Then ticket 118's page opens and the hash names it and Activity", async () => {
    // Given
    window.location.hash = "#activity";
    await mountWorld([happened(T0 - HOUR)]);

    // When
    await clickRow();

    // Then
    await waitFor(() => expect(opened("C-118 Prorate seat changes mid-cycle")).toBe(true));
    expect(window.location.hash).toBe("#work-item/C-118/back=activity");
  });

  it("Given an event of bugs' ticket 57 When its row is clicked Then ticket 57 opens by its ref on its own floor", async () => {
    // Given
    window.location.hash = "#activity";
    await mountWorld([happened(T0 - HOUR, { workItem: "B-57", repo: "example-org/schematicx", issueNumber: 57, title: BUGS_TITLE, factory: "bugs" })]);

    // When
    await clickRow();

    // Then
    await waitFor(() => expect(opened(`B-57 ${BUGS_TITLE}`)).toBe(true));
    expect(window.location.hash).toBe("#work-item/B-57/back=activity");
  });

  const SEARCHED_57 = "#activity/q=crash/floor=bugs/event=fail,need/period=30d";
  const event57 = () => happened(T0 - HOUR, { workItem: "B-57", repo: "example-org/schematicx", issueNumber: 57, title: BUGS_TITLE, factory: "bugs", kind: "fail" });

  it("Given Activity filtered to bugs, failed or needs you, 30 days and crash When an event's row is clicked Then ticket 57 opens from Activity with nothing selected and the breadcrumb", async () => {
    // Given
    window.location.hash = SEARCHED_57;
    await mountWorld([event57()]);

    // When
    await clickRow();

    // Then
    await waitFor(() => expect(barText()).toBe(`Activity › B-57 ${BUGS_TITLE}`));
    expect(window.location.hash).toBe("#work-item/B-57/back=activity");
    expect(currentNavRows()).toBe(0);
  });

  it("Given ticket 57 opened from a filtered Activity page When the Activity crumb is clicked Then the Activity hash and its filters, period and search come back", async () => {
    // Given
    window.location.hash = SEARCHED_57;
    await mountWorld([event57()]);
    await clickRow();

    // When
    fireEvent.click(await screen.findByTestId("crumb-activity"));

    // Then
    await waitFor(() => expect(screen.getAllByTestId("activity-row")).toHaveLength(1));
    expect(window.location.hash).toBe(SEARCHED_57);
    expect(screen.getByTestId("activity-floor").getAttribute("aria-label")).toBe("Floor bugs");
    expect(screen.getByTestId("activity-event").getAttribute("aria-label")).toBe("Event 2 kinds");
    expect(screen.getByTestId("activity-period").getAttribute("aria-label")).toBe("Period: 30d");
    expect(screen.getByTestId<HTMLInputElement>("activity-search").value).toBe("crash");
    expect(screen.queryByTestId("breadcrumb")).toBeNull();
  });

  it("Given the route #work-item/118/back=activity When the Activity crumb is clicked Then the hash is #activity and the Activity page shows", async () => {
    // Given
    window.location.hash = "#work-item/C-118/back=activity";
    await mountWorld([happened(T0 - HOUR)]);
    await waitFor(() => expect(opened("C-118 Prorate seat changes mid-cycle")).toBe(true));
    const shownBar = barText();

    // When
    fireEvent.click(screen.getByTestId("crumb-activity"));

    // Then
    expect(await screen.findByTestId("page-activity")).toBeTruthy();
    expect(shownBar).toBe("Activity › C-118 Prorate seat changes mid-cycle");
    expect(window.location.hash).toBe("#activity");
  });

  it("Given the route #work-item/118 When the app loads Then the breadcrumb starts at Work items and no sidebar row is selected", async () => {
    // Given
    window.location.hash = "#work-item/C-118";

    // When
    await mountWorld([happened(T0 - HOUR)]);

    // Then
    await waitFor(() => expect(opened("C-118 Prorate seat changes mid-cycle")).toBe(true));
    expect(barText()).toBe("Work items › C-118 Prorate seat changes mid-cycle");
    expect(currentNavRows()).toBe(0);
  });

  it("Given the route #work-item/118 When the Work items crumb is clicked Then the Work items page shows", async () => {
    // Given
    window.location.hash = "#work-item/C-118";
    await mountWorld([]);

    // When
    fireEvent.click(await screen.findByTestId("crumb-work-items"));

    // Then
    expect(await screen.findByTestId("page-issues")).toBeTruthy();
    expect(window.location.hash).toBe("#work-items");
  });

  const openFromSearch = async (text: string, result: string) => {
    fireEvent.change(screen.getByTestId("search-input"), { target: { value: text } });
    fireEvent.click(await screen.findByTestId(result));
    await waitFor(() => expect(window.location.hash.startsWith("#work-item/C-140")).toBe(true));
  };

  it("Given #118 opened from Activity When #140 is opened from the sidebar search Then the hash names Work items and the breadcrumb reads Work items › C-140", async () => {
    // Given
    window.location.hash = "#activity";
    await mountWorld([happened(T0 - HOUR)]);
    await clickRow();

    // When
    await openFromSearch("#140", "search-result-C-140");

    // Then
    await waitFor(() => expect(barText()).toBe("Work items › C-140 Export invoices as CSV"));
    expect(window.location.hash).toBe("#work-item/C-140/back=issues");
  });

  it("Given #140 opened from the search on #57 opened from a filtered Activity When Esc is pressed Then the Work items page shows at #issues, not Activity", async () => {
    // Given
    window.location.hash = SEARCHED_57;
    await mountWorld([event57()]);
    await clickRow();
    await openFromSearch("#140", "search-result-C-140");
    await waitFor(() => expect(opened("C-140 Export invoices as CSV")).toBe(true));
    if (document.activeElement instanceof HTMLElement) document.activeElement.blur();

    // When
    fireEvent.keyDown(document.body, { key: "Escape" });

    // Then
    expect(await screen.findByTestId("page-issues")).toBeTruthy();
    expect(window.location.hash).toBe("#issues");
  });

  it("Given the route #work-item/118 When #140 is opened from the sidebar search Then the hash names Work items and the breadcrumb starts at Work items", async () => {
    // Given
    window.location.hash = "#work-item/C-118";
    await mountWorld([]);

    // When
    await openFromSearch("#140", "search-result-C-140");

    // Then
    await waitFor(() => expect(opened("C-140 Export invoices as CSV")).toBe(true));
    expect(window.location.hash).toBe("#work-item/C-140/back=issues");
    expect(barText()).toBe("Work items › C-140 Export invoices as CSV");
  });

  it("Given the Activity page When #140 is opened from the sidebar search Then the hash names Work items, not Activity, as the way back", async () => {
    // Given
    window.location.hash = "#activity";
    await mountWorld([]);

    // When
    await openFromSearch("#140", "search-result-C-140");

    // Then
    expect(window.location.hash).toBe("#work-item/C-140/back=issues");
  });

  it("Given the Issues page When #140 is opened from the sidebar search Then the hash names Issues as the way back", async () => {
    // Given
    window.location.hash = "#issues";
    await mountWorld([]);

    // When
    await openFromSearch("#140", "search-result-C-140");

    // Then
    await waitFor(() => expect(barText()).toBe("Work items › C-140 Export invoices as CSV"));
    expect(window.location.hash).toBe("#work-item/C-140/back=issues");
  });

  it("Given acme/layout-studio's open ticket 39 and an event of example-org/schematicx's closed ticket 39 When its row is clicked Then layout-studio's 39 does not open", async () => {
    // Given
    window.location.hash = "#activity";
    await mountWorld([happened(T0 - HOUR, { workItem: "B-39", factory: "bugs", repo: "example-org/schematicx", issueNumber: 39, title: "Other 39" })]);

    // When
    await clickRow();

    // Then
    expect(window.location.hash).toBe("#work-item/B-39/back=activity");
    expect((await screen.findByTestId("crumb-current")).textContent).toBe("Not found");
    expect(screen.queryByText("#39 Snap guides")).toBeNull();
  });

  it("Given the route #activity/period=24h When the app loads Then 24 hour bars show with the current hour white", async () => {
    // Given
    window.location.hash = "#activity/period=24h";

    // When
    await mountWorld([happened(T0 - HOUR)]);

    // Then
    const bars = screen.getAllByTestId(/^activity-bar-\d+$/);
    expect(bars).toHaveLength(24);
    expect(bars.flatMap((b, i) => (b.className.split(" ").includes("now") ? [i] : []))).toEqual([new Date(T0).getHours()]);
  });

  it("Given the Activity page with the period menu open When 7d is chosen Then the menu closes, the hash is #activity/period=7d and 7 day bars show", async () => {
    // Given
    window.location.hash = "#activity/period-menu";
    await mountWorld([happened(T0 - HOUR)]);

    // When
    fireEvent.click(screen.getByTestId("activity-period-7d"));

    // Then
    await waitFor(() => expect(screen.getAllByTestId(/^activity-bar-\d+$/)).toHaveLength(7));
    expect(window.location.hash).toBe("#activity/period=7d");
    expect(screen.queryByTestId("activity-period-menu")).toBeNull();
  });

  it("Given the route #activity/period-menu When the app loads Then the period menu is open with 14d checked", async () => {
    // Given
    window.location.hash = "#activity/period-menu";

    // When
    await mountWorld([happened(T0 - HOUR)]);

    // Then
    expect(screen.getByTestId("activity-period-menu")).toBeTruthy();
    expect(screen.getByTestId("activity-period-14d").getAttribute("aria-checked")).toBe("true");
  });

  it("Given the period menu open When the Floor button is clicked Then the hash is #activity/floor-menu and only the floor menu is open", async () => {
    // Given
    window.location.hash = "#activity/period-menu";
    await mountWorld([happened(T0 - HOUR)]);

    // When
    fireEvent.click(screen.getByTestId("activity-floor"));

    // Then
    await waitFor(() => expect(window.location.hash).toBe("#activity/floor-menu"));
    expect([screen.queryByTestId("activity-floor-menu") !== null, screen.queryByTestId("activity-period-menu") !== null]).toEqual([true, false]);
  });

  it("Given the Activity page on 7d When the sidebar's Activity row is clicked Then the hash is #activity and 14 day bars show", async () => {
    // Given
    window.location.hash = "#activity/period=7d";
    await mountWorld([happened(T0 - HOUR)]);

    // When
    fireEvent.click(screen.getByTestId("nav-activity"));

    // Then
    await waitFor(() => expect(screen.getAllByTestId(/^activity-bar-\d+$/)).toHaveLength(14));
    expect(window.location.hash).toBe("#activity");
  });

  it("Given the route #activity/floor-menu/floor=core When the app loads Then the floor menu is open with core checked and each floor counts its events", async () => {
    // Given
    window.location.hash = "#activity/floor-menu/floor=core";

    // When
    await mountWorld([happened(T0 - HOUR), happened(T0 - 2 * HOUR, { factory: "bugs" }), happened(T0 - 3 * HOUR, { factory: "bugs" })]);

    // Then
    expect(screen.getByTestId("activity-floor-menu")).toBeTruthy();
    expect(screen.getByTestId("activity-floor-core").getAttribute("aria-checked")).toBe("true");
    expect(screen.getByTestId("activity-floor-bugs").getAttribute("aria-checked")).toBe("false");
    expect(screen.getByTestId("activity-floor-count-core").textContent).toBe("1");
    expect(screen.getByTestId("activity-floor-count-bugs").textContent).toBe("2");
  });

  it("Given the route #activity/event=fail,need/event-menu When the app loads Then the event menu is open with Failed and Needs you checked and the button reads 2 kinds", async () => {
    // Given
    window.location.hash = "#activity/event=fail,need/event-menu";

    // When
    await mountWorld([happened(T0 - HOUR, { kind: "fail" })]);

    // Then
    expect(screen.getByTestId("activity-event-menu")).toBeTruthy();
    expect(screen.getByTestId("activity-event-fail").getAttribute("aria-checked")).toBe("true");
    expect(screen.getByTestId("activity-event-need").getAttribute("aria-checked")).toBe("true");
    expect(screen.getByTestId("activity-event").getAttribute("aria-label")).toBe("Event 2 kinds");
  });

  const kindsShown = () => screen.queryAllByTestId("activity-row").map((r) => r.querySelector(".dot")!.className.replace("dot dot-", ""));
  const barTotal = () => screen.getAllByTestId(/^activity-bar-\d+$/).reduce((sum, b) => sum + Number(b.querySelector(".ac-bn")!.textContent || 0), 0);

  it("Given the event menu open When Failed and then Needs you are clicked Then the menu stays open with both checked, the hash names them and only those kinds show", async () => {
    // Given
    window.location.hash = "#activity/event-menu";
    await mountWorld([happened(T0 - HOUR, { kind: "fail" }), happened(T0 - 2 * HOUR, { kind: "need" }), happened(T0 - 3 * HOUR, { kind: "merged" })]);

    // When
    fireEvent.click(screen.getByTestId("activity-event-fail"));
    fireEvent.click(screen.getByTestId("activity-event-need"));

    // Then
    await waitFor(() => expect(window.location.hash).toBe("#activity/event=fail,need/event-menu"));
    expect(screen.getByTestId("activity-event-menu")).toBeTruthy();
    expect([screen.getByTestId("activity-event-fail"), screen.getByTestId("activity-event-need")].map((i) => i.getAttribute("aria-checked"))).toEqual(["true", "true"]);
    expect(kindsShown()).toEqual(["fail", "need"]);
    expect(barTotal()).toBe(2);
  });

  it("Given the route #activity/floor=bugs/event=fail,need/period=30d When the app loads Then the list and the bars hold only bugs' failed and needs-you events", async () => {
    // Given
    window.location.hash = "#activity/floor=bugs/event=fail,need/period=30d";
    const events = [
      happened(T0 - HOUR, { factory: "bugs", kind: "fail", workItem: "B-1" }),
      happened(T0 - 2 * HOUR, { factory: "bugs", kind: "need", workItem: "B-2" }),
      happened(T0 - 3 * HOUR, { factory: "bugs", kind: "merged", workItem: "B-3" }),
      happened(T0 - 4 * HOUR, { factory: "core", kind: "fail", workItem: "C-4" }),
    ];

    // When
    await mountWorld(events);

    // Then
    expect(kindsShown()).toEqual(["fail", "need"]);
    expect(screen.getAllByTestId("activity-row").map((r) => r.querySelector(".ac-id")!.textContent)).toEqual(["B-1", "B-2"]);
    expect(barTotal()).toBe(2);
  });

  it("Given events on bugs and core When bugs is picked in the Floor picker Then only bugs' events are listed and no row names its floor", async () => {
    // Given
    window.location.hash = "#activity/floor-menu";
    await mountWorld([
      happened(T0 - HOUR, { factory: "bugs", workItem: "B-1" }),
      happened(T0 - 2 * HOUR, { factory: "core", workItem: "C-2" }),
      happened(T0 - 3 * HOUR, { factory: "bugs", workItem: "B-3" }),
    ]);

    // When
    fireEvent.click(screen.getByTestId("activity-floor-bugs"));

    // Then
    await waitFor(() => expect(screen.getAllByTestId("activity-row").map((r) => r.querySelector(".ac-id")!.textContent)).toEqual(["B-1", "B-3"]));
    expect(screen.getAllByTestId("activity-row").filter((r) => /bugs|core/.test(r.textContent))).toEqual([]);
  });

  it("Given the floor menu open When bugs is clicked Then the hash names the floor and keeps the menu open", async () => {
    // Given
    window.location.hash = "#activity/floor-menu";
    await mountWorld([happened(T0 - HOUR, { factory: "bugs" })]);

    // When
    fireEvent.click(screen.getByTestId("activity-floor-bugs"));

    // Then
    await waitFor(() => expect(window.location.hash).toBe("#activity/floor=bugs/floor-menu"));
    expect(screen.getByTestId("activity-floor-menu")).toBeTruthy();
  });

  it("Given Failed picked with the event menu open When Failed is clicked again Then the hash is #activity/event-menu and the Event button reads All", async () => {
    // Given
    window.location.hash = "#activity/event=fail/event-menu";
    await mountWorld([happened(T0 - HOUR, { factory: "bugs", kind: "fail" })]);

    // When
    fireEvent.click(screen.getByTestId("activity-event-fail"));

    // Then
    await waitFor(() => expect(window.location.hash).toBe("#activity/event-menu"));
    expect(screen.getByTestId("activity-event-fail").getAttribute("aria-checked")).toBe("false");
    expect(screen.getByTestId("activity-event").getAttribute("aria-label")).toBe("Event All");
  });

  it("Given the route #activity/floor-menu When the Event button is clicked Then the hash is #activity/event-menu and only the event menu is open", async () => {
    // Given
    window.location.hash = "#activity/floor-menu";
    await mountWorld([happened(T0 - HOUR)]);

    // When
    fireEvent.click(screen.getByTestId("activity-event"));

    // Then
    await waitFor(() => expect(window.location.hash).toBe("#activity/event-menu"));
    expect(screen.getByTestId("activity-event-menu")).toBeTruthy();
    expect(screen.queryByTestId("activity-floor-menu")).toBeNull();
  });

  const invoice = { workItem: "C-140", issueNumber: 140, title: "Export invoices as CSV" };
  const SEARCHED = [
    happened(T0 - HOUR, { ...invoice, text: "moved from build to review" }),
    happened(T0 - 2 * HOUR),
    happened(T0 - 3 * HOUR, { ...invoice, kind: "fail", text: "failed at build" }),
    happened(T0 - 4 * HOUR, { workItem: "C-39", issueNumber: 39, title: "Snap guides", text: "moved from spec to build" }),
    happened(T0 - 5 * HOUR, { ...invoice, kind: "merged", text: "was merged (PR #141)" }),
  ];
  const rowIds = () => screen.queryAllByTestId("activity-row").map((r) => r.querySelector(".ac-id")!.textContent);

  it("Given the Activity page When invoices is typed one key at a time Then focus stays, the rows narrow and the hash ends in q=invoices with no history entry added", async () => {
    // Given
    window.location.hash = "#activity";
    await mountWorld(SEARCHED);
    const input = screen.getByTestId<HTMLInputElement>("activity-search");
    input.focus();
    const entries = window.history.length;
    const seen: { focused: boolean; rows: number }[] = [];

    // When
    for (let typed = 1; typed <= "invoices".length; typed++) {
      fireEvent.change(screen.getByTestId("activity-search"), { target: { value: "invoices".slice(0, typed) } });
      seen.push({ focused: document.activeElement === input, rows: rowIds().length });
    }

    // Then
    expect(seen.every((s) => s.focused)).toBe(true);
    expect(seen.map((s) => s.rows).every((n, i, all) => i === 0 || n <= all[i - 1]!)).toBe(true);
    expect(rowIds()).toEqual(["C-140", "C-140", "C-140"]);
    expect(window.history.length).toBe(entries);
    expect(window.location.hash.endsWith("q=invoices")).toBe(true);
  });

  it("Given the route #activity/q=invoices When the app loads Then every event of #140 shows and only those", async () => {
    // Given
    window.location.hash = "#activity/q=invoices";

    // When
    await mountWorld(SEARCHED);

    // Then
    expect(screen.getByTestId<HTMLInputElement>("activity-search").value).toBe("invoices");
    expect(rowIds()).toEqual(["C-140", "C-140", "C-140"]);
  });

  it("Given the Activity page When zzz is typed Then Nothing matches shows with no rows, every bar a stub and no bar counted", async () => {
    // Given
    window.location.hash = "#activity";
    await mountWorld(SEARCHED);

    // When
    fireEvent.change(screen.getByTestId("activity-search"), { target: { value: "zzz" } });

    // Then
    expect(screen.getByTestId("activity-empty").textContent).toBe("Nothing matches.");
    expect(rowIds()).toHaveLength(0);
    expect(screen.getAllByTestId(/^activity-bar-\d+$/).every((b) => b.className.split(" ").includes("zero"))).toBe(true);
    expect(barTotal()).toBe(0);
  });

  it("Given Activity left for Work items When Activity is opened again and its reload is refused Then the events last shown stay", async () => {
    // Given
    window.location.hash = "#activity";
    let refused = false;
    const events = [happened(T0 - HOUR)];
    await mountWorld(events, () => (refused ? { status: 500 } : { status: 200, body: { events, more: false } }));
    fireEvent.click(screen.getByTestId("nav-issues"));
    await waitFor(() => expect(screen.queryByTestId("page-activity")).toBeNull());
    refused = true;

    // When
    fireEvent.click(screen.getByTestId("nav-activity"));
    await screen.findByTestId("page-activity");

    // Then
    await waitFor(() => expect(screen.getAllByTestId("activity-row")).toHaveLength(1));
    expect(screen.queryByTestId("activity-empty")).toBeNull();
  });
});
