import { act, cleanup, isInaccessible, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { createSnapshotApi } from "./fixtures/workItemsStreams";
import { App, PAGES } from "./App";
import { LOADING_DELAY_MS } from "./components/PageWaiting";
import type { StreamFactory } from "./lib/feed";
import { parseRoute } from "./router";
import { strictFetch, type Answer, type RouteTable } from "./lib/strictFetch";
import type { FactoryWire, WorkItemDetailResponse, WorkItemWire } from "./types";

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  window.location.hash = "";
});

const silentStreams: StreamFactory = () => ({ onopen: null, onmessage: null, onerror: null, close: () => {} });

const CORE: FactoryWire = {
  key: "core", name: "Core", letter: "C", color: "#f80", stations: [{ name: "spec", kind: "agent" }, { name: "build", kind: "agent" }], pendingEdits: [],
};

const startedAt = "2026-12-01T12:00:00Z";

const ITEM: WorkItemWire = { id: "C-7", issue: 7, title: "Item C-7", repo: "acme/app", factory: "core", station: "build", status: "running", startedAt };

const DETAIL: WorkItemDetailResponse = {
  ...ITEM,
  agentNumber: 1,
  seq: 1,
  waitingOnSpawns: 0,
  run: { provider: "claude", startedAt, elapsedSeconds: 60, entries: [] },
  agents: [
    { station: "spec", number: 1, status: "done", startedAt, provider: "claude" },
    { station: "build", number: 1, status: "running", startedAt, provider: "claude" },
  ],
};

const MAP = { key: "core", name: "Core", stations: [], lines: [] };

const LISTED: Answer = { status: 200, body: { items: [ITEM], repos: ["acme/app"], factoryLabel: "factory:core", triggerLabel: "ready", github: { ok: true } } };

const MERGED = { repo: "acme/app", number: 7, ref: "C-7", title: "Item C-7", factory: "core", mergedAt: new Date(Date.now() - 86_400_000).toISOString(), changedLines: 120, tokens: { build: 9000 } };

const USAGE: Answer = { status: 200, body: { factories: [{ key: "core", name: "Core", letter: "C", stations: ["spec", "build"] }], pullRequests: [MERGED] } };

const ANSWERED: RouteTable = {
  "GET /api/usage": USAGE,
  "GET /api/activity": { status: 200, body: { events: [], more: false } },
  "GET /api/session": { status: 204 },
  "GET /api/work-items": LISTED,
  "GET /api/factories": { status: 200, body: [CORE] },
  "GET /api/factories/core/map": { status: 200, body: MAP },
  "GET /api/work-items/C-7": { status: 200, body: DETAIL },
};

const never = () => new Promise<Answer>(() => {});

function renderAt(hash: string, routes: RouteTable) {
  window.location.hash = hash;
  render(<App api={createSnapshotApi(strictFetch(routes), silentStreams)} />);
}

async function advance(ms: number) {
  await act(() => vi.advanceTimersByTimeAsync(ms));
}

const PAGES_COVERED = () => PAGES_WAITING.map(({ hash }) => parseRoute(hash).page);

// Each page with no data yet, the request it waits on, and the title or crumb shown above its message.
const PAGES_WAITING: { hash: string; request: string; top: string }[] = [
  { hash: "#issues", request: "GET /api/work-items", top: "Issues" },
  { hash: "#prs", request: "GET /api/work-items", top: "Pull requests" },
  { hash: "#inbox", request: "GET /api/work-items", top: "Inbox" },
  { hash: "#work-items", request: "GET /api/work-items", top: "Work items" },
  { hash: "#overview", request: "GET /api/work-items", top: "Overview" },
  { hash: "#overview", request: "GET /api/factories", top: "Overview" },
  { hash: "#overview/factory=core", request: "GET /api/factories/core/map", top: "Overview" },
  { hash: "#work-item/C-7", request: "GET /api/work-items/C-7", top: "Work items" },
  { hash: "#work-item/C-7/agent=build", request: "GET /api/work-items/C-7", top: "Work items" },
  { hash: "#work-item/C-7/agent/build/1", request: "GET /api/work-items/C-7", top: "Work items" },
  { hash: "#work-item/C-7/agent=spec", request: "GET /api/work-items/C-7/agents/spec/1", top: "Work items" },
  { hash: "#metrics", request: "GET /api/usage", top: "Metrics" },
  { hash: "#activity", request: "GET /api/activity", top: "Activity" },
];

test("Given the table of pages When compared with the pages the client routes to Then every page has a row", () => {
  // Given the pages the table covers
  const covered = new Set(PAGES_COVERED());

  // When looking for a routed page without a row
  const missing = PAGES.filter((page) => !covered.has(page));

  // Then there is none
  expect(missing).toEqual([]);
});

// The page's status saying `text`, found only when neither it nor its text is hidden from the person.
function visibleStatus(text: string): HTMLElement {
  const status = within(screen.getByTestId("main"))
    .getAllByRole("status")
    .find((element) => element.textContent.includes(text));
  if (status === undefined) throw new Error(`no visible status says "${text}"`);
  expect(isInaccessible(within(status).getByText(text))).toBe(false);
  return status;
}

describe.each(PAGES_WAITING)("$hash waiting on $request", ({ hash, request, top }) => {
  test("Given the request is never answered When a second passes Then the page says it is loading under its title", async () => {
    // Given the page's request is never answered
    renderAt(hash, { ...ANSWERED, [request]: never });

    // When more than the loading delay passes
    await advance(LOADING_DELAY_MS + 100);

    // Then the loading message shows, with the page's title or breadcrumb
    await screen.findByTestId("page-loading");
    expect(visibleStatus("Loading…")).toBeTruthy();
    expect(within(screen.getByTestId("main")).getAllByText(top).length).toBeGreaterThan(0);
  });

  test("Given the request is answered 500 When the page opens Then it says it can't load and tries again", async () => {
    // Given the page's request is answered 500
    renderAt(hash, { ...ANSWERED, [request]: { status: 500 } });

    // When the page opens
    await screen.findByTestId("page-failed");

    // Then the can't-load message shows, with the page's title or breadcrumb
    expect(visibleStatus("Can't load this page.")).toBeTruthy();
    expect(within(screen.getByTestId("main")).getAllByText(top).length).toBeGreaterThan(0);
  });
});

test("Given the work items answer within a second When the Issues page opens Then it never shows the loading message", async () => {
  // Given the work items are answered after 500 ms
  const loadingSeen: boolean[] = [];
  const observer = new MutationObserver(() => loadingSeen.push(document.querySelector('[data-testid="page-loading"]') !== null));
  observer.observe(document.body, { childList: true, subtree: true });
  renderAt("#issues", { ...ANSWERED, "GET /api/work-items": () => new Promise<Answer>((resolve) => setTimeout(() => resolve(LISTED), 500)) });

  // When the answer comes and the loading delay passes
  await advance(500);
  await screen.findByTestId("issues-list");
  await advance(LOADING_DELAY_MS);
  observer.disconnect();

  // Then the loading message never showed
  expect(loadingSeen).not.toContain(true);
  expect(screen.queryByTestId("page-loading")).toBeNull();
});

test("Given a work item answered 500 When the next try answers 200 Then the page shows the item without a reload", async () => {
  // Given the work item is answered 500 first, then 200
  let loads = 0;
  renderAt("#work-item/C-7", { ...ANSWERED, "GET /api/work-items/C-7": () => (++loads === 1 ? { status: 500 } : { status: 200, body: DETAIL }) });
  await screen.findByTestId("page-failed");

  // When the page tries again
  await advance(5000);

  // Then the item shows and the can't-load message is gone
  expect(await screen.findByTestId("page-ticket")).toBeTruthy();
  expect(screen.queryByTestId("page-failed")).toBeNull();
});

test("Given the usage answered 500 When the next try answers 200 Then Metrics shows the chart without a reload", async () => {
  // Given the usage is answered 500 first, then 200
  let loads = 0;
  renderAt("#metrics", { ...ANSWERED, "GET /api/usage": () => (++loads === 1 ? { status: 500 } : USAGE) });
  await screen.findByTestId("page-failed");

  // When the page tries again
  await advance(5000);

  // Then the chart shows and the can't-load message is gone
  expect(await screen.findByTestId("metrics-chart")).toBeTruthy();
  expect(screen.queryByTestId("page-failed")).toBeNull();
});

test("Given the activity never answered When the page has waited Then Activity shows no empty state", async () => {
  // Given the activity is never answered
  renderAt("#activity", { ...ANSWERED, "GET /api/activity": never });

  // When less and then more than the loading delay passes
  await advance(LOADING_DELAY_MS - 100);
  const early = screen.queryByTestId("page-loading");
  await advance(200);

  // Then no 'no activity' message showed, and the loading message came only after the delay
  expect(screen.queryByTestId("activity-empty")).toBeNull();
  expect(early).toBeNull();
  expect(await screen.findByTestId("page-loading")).toBeTruthy();
});

test("Given a work item opened from Activity is never answered When a second passes Then its crumb goes back to Activity", async () => {
  // Given the work item, opened from Activity, is never answered
  renderAt("#work-item/C-7/back=activity", { ...ANSWERED, "GET /api/work-items/C-7": never });

  // When more than the loading delay passes
  await advance(LOADING_DELAY_MS + 100);

  // Then the first crumb is Activity
  await screen.findByTestId("page-loading");
  expect(screen.getByTestId("crumb-activity").textContent).toBe("Activity");
});

// Answers after `ms`, on the faked clock.
const answeredAfter = (ms: number, answer: Answer) => () => new Promise<Answer>((resolve) => setTimeout(() => resolve(answer), ms));

test.each([
  { mode: "the building", hash: "#overview", next: "GET /api/work-items" },
  { mode: "edit mode", hash: "#overview/edit", next: "GET /api/factories/core/map" },
])("Given $mode showing Loading… When the factories answer and $next still waits Then Loading… stays", async ({ hash, next }) => {
  // Given the factories answer after the loading message shows, and the next request never answers
  renderAt(hash, { ...ANSWERED, "GET /api/factories": answeredAfter(LOADING_DELAY_MS + 500, { status: 200, body: [CORE] }), [next]: never });
  await advance(LOADING_DELAY_MS + 100);
  await screen.findByTestId("page-loading");

  // When the factories answer
  await advance(500);

  // Then the loading message still shows
  expect(screen.getByTestId("page-loading")).toBeTruthy();
});

test("Given the building's factories never answer When the work items are answered 500 Then it says it can't load", async () => {
  // Given the factories never answer
  renderAt("#overview", { ...ANSWERED, "GET /api/factories": never, "GET /api/work-items": { status: 500 } });

  // When the work items are refused
  await advance(LOADING_DELAY_MS + 100);

  // Then the can't-load message shows
  expect(await screen.findByTestId("page-failed")).toBeTruthy();
});

const BUILDING_FACTORY: FactoryWire = { ...CORE, key: "building", name: "Building" };

test("Given the building shown for over a second When the factory keyed building opens in 200 ms Then no loading shows", async () => {
  // Given the building, with a factory keyed "building", has shown for longer than the loading delay
  renderAt("#overview", {
    ...ANSWERED,
    "GET /api/factories": { status: 200, body: [BUILDING_FACTORY] },
    "GET /api/factories/building/map": answeredAfter(200, { status: 200, body: { key: "building", name: "Building", stations: [], edges: [], workItems: [] } }),
  });
  await screen.findByTestId("building");
  await advance(LOADING_DELAY_MS + 100);

  // When that factory's floor opens and its map answers after 200 ms
  const loadingSeen: boolean[] = [];
  const observer = new MutationObserver(() => loadingSeen.push(document.querySelector('[data-testid="page-loading"]') !== null));
  observer.observe(document.body, { childList: true, subtree: true });
  window.location.hash = "#overview/factory=building";
  window.dispatchEvent(new HashChangeEvent("hashchange"));
  await advance(200);
  await screen.findByTestId("page-overview");
  observer.disconnect();

  // Then the loading message never showed
  expect(loadingSeen).not.toContain(true);
});

test("Given edit mode's factories never answer When the work items are answered 500 Then it says it can't load", async () => {
  // Given the factories never answer
  renderAt("#overview/edit", { ...ANSWERED, "GET /api/factories": never, "GET /api/work-items": { status: 500 } });

  // When the work items are refused
  await advance(LOADING_DELAY_MS + 100);

  // Then the can't-load message shows
  expect(await screen.findByTestId("page-failed")).toBeTruthy();
});
