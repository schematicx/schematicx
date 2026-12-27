import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { createApi, type Fetcher } from "./api";
import { createSnapshotApi, fakeEventStream, type FakeEventStream } from "./fixtures/workItemsStreams";
import { App, POLL_INTERVAL_MS } from "./App";
import type { Stream, StreamFactory } from "./lib/feed";
import { strictFetch, type Answer, type RouteTable } from "./lib/strictFetch";
import type { WorkItemDetailResponse, WorkItemEventWire, WorkItemWire, WorkItemsResponse } from "./types";
import { settle } from "./test/settle";
import { hidePage, showPage } from "./test/visibility";

const TOKEN = "sxk_8f3a1c9e7b2d4f60a5e1c3b7";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  window.location.hash = "";
  showPage();
});

// Event streams stay silent unless the test passes its own.
function renderApp(routes: RouteTable, streams: StreamFactory = fakeStreams().factory) {
  render(<App api={createSnapshotApi(strictFetch(routes), streams)} />);
}

async function pasteAndContinue(token: string) {
  const input = await screen.findByTestId("token-input");
  fireEvent.change(input, { target: { value: token } });
  fireEvent.click(screen.getByTestId("token-continue"));
}

test("Given no session When the app loads Then it shows the token card", async () => {
  // Given
  const routes: RouteTable = { "GET /api/session": { status: 401 } };

  // When
  renderApp(routes);

  // Then
  expect(await screen.findByTestId("token-card")).toBeTruthy();
});

test("Given a session When the app loads Then it shows the app", async () => {
  // Given
  const routes: RouteTable = { "GET /api/session": { status: 204 } };

  // When
  renderApp(routes);

  // Then
  expect(await screen.findByRole("navigation", { name: "Work items" })).toBeTruthy();
});

test("Given a server that accepts the token When Continue is pressed Then the app shows", async () => {
  // Given
  renderApp({
    "GET /api/session": { status: 401 },
    "POST /api/session": ({ body }) => ({ status: typeof body === "object" && body !== null && "token" in body && body.token === TOKEN ? 204 : 401 }),
  });

  // When
  await pasteAndContinue(TOKEN);

  // Then
  expect(await screen.findByRole("navigation", { name: "Work items" })).toBeTruthy();
});

test("Given a server that refuses the token When Continue is pressed Then it says the token is not valid", async () => {
  // Given
  renderApp({ "GET /api/session": { status: 401 }, "POST /api/session": { status: 401 } });

  // When
  await pasteAndContinue(TOKEN);

  // Then
  expect((await screen.findByTestId("token-error")).textContent).toBe("That token is not valid.");
});

test("Given a refused token When the error shows Then the pasted token stays in the field", async () => {
  // Given
  renderApp({ "GET /api/session": { status: 401 }, "POST /api/session": { status: 401 } });

  // When
  await pasteAndContinue(TOKEN);
  await screen.findByTestId("token-error");

  // Then
  expect(screen.getByTestId<HTMLInputElement>("token-input").value).toBe(TOKEN);
});

test("Given a locked-out server When Continue is pressed Then it shows the server's minutes and disables Continue", async () => {
  // Given
  renderApp({
    "GET /api/session": { status: 401 },
    "POST /api/session": { status: 429, body: { retryAfterMinutes: 5 } },
  });

  // When
  await pasteAndContinue(TOKEN);

  // Then
  expect((await screen.findByTestId("token-error")).textContent).toBe("Too many attempts. Try again in 5 minutes.");
  expect(screen.getByTestId<HTMLButtonElement>("token-continue").disabled).toBe(true);
});

test("Given a lock-out of 5 minutes When the 5 minutes pass Then Continue signs in again", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
  let attempts = 0;
  renderApp({
    "GET /api/session": { status: 401 },
    "POST /api/session": () => {
      attempts += 1;
      return attempts === 1 ? { status: 429, body: { retryAfterMinutes: 5 } } : { status: 204 };
    },
  });
  await pasteAndContinue(TOKEN);
  await screen.findByTestId("token-error");

  // When
  await act(() => vi.advanceTimersByTimeAsync(5 * 60_000));
  vi.useRealTimers();
  await pasteAndContinue(TOKEN);

  // Then
  expect(await screen.findByRole("navigation", { name: "Work items" })).toBeTruthy();
});

test("Given an unreachable server When Continue is pressed Then it says the server could not be reached", async () => {
  // Given
  renderApp({ "GET /api/session": { status: 401 }, "POST /api/session": "network down" });

  // When
  await pasteAndContinue(TOKEN);

  // Then
  expect((await screen.findByTestId("token-error")).textContent).toBe("The server could not be reached. Try again.");
});

const ITEMS: WorkItemWire[] = [
  {
    id: "w-2",
    issue: 52,
    title: "Add a CSV export to the invoice list",
    repo: "acme/billing",
    factory: "full",
    station: "Build",
    status: "running",
    startedAt: "2026-12-03T14:20:00Z",
    elapsedSeconds: 252,
  },
  {
    id: "w-1",
    issue: 119,
    title: "Retry flaky uploads",
    repo: "acme/layout-studio",
    factory: "full",
    station: "Build",
    status: "failed",
    startedAt: "2026-12-02T09:30:00Z",
  },
];

function workItems(overrides: Partial<WorkItemsResponse> = {}): RouteTable {
  const body: WorkItemsResponse = {
    items: ITEMS,
    repos: ["acme/layout-studio", "acme/billing"],
    factoryLabel: "factory:minimal",
    triggerLabel: "ready",
    github: { ok: true },
    ...overrides,
  };
  return { "GET /api/session": { status: 204 }, "GET /api/work-items": { status: 200, body } };
}

test("Given a server with no work items When the list loads Then the empty state names each repository and both labels", async () => {
  // Given
  const routes = workItems({
    items: [],
    repos: ["acme/layout-studio", "acme/billing"],
    factoryLabel: "factory:minimal",
    triggerLabel: "ready",
  });

  // When
  renderApp(routes);

  // Then
  const how = within(await screen.findByTestId("work-items-empty")).getByTestId("work-items-empty-how");
  expect(how.textContent).toContain("acme/layout-studio");
  expect(how.textContent).toContain("acme/billing");
  expect(within(how).getByText("factory:minimal")).toBeTruthy();
  expect(within(how).getByText("ready")).toBeTruthy();
});

const FAILED_ITEM: WorkItemDetailResponse = {
  ...ITEMS[1]!,
  seq: 1,
  waitingOnSpawns: 0,
  run: {
    provider: "claude",
    startedAt: "2026-12-02T09:30:00Z",
    endedAt: "2026-12-02T10:00:00Z",
    elapsedSeconds: 1800,
    failureReason: "Stopped at the 30-minute time limit.",
    entries: [{ kind: "failed", at: "2026-12-02T10:00:00Z", text: "Stopped at the 30-minute time limit." }],
  },
  agents: [
    { station: ITEMS[1]!.station, number: 1, status: "failed", startedAt: "2026-12-02T09:30:00Z", provider: "claude", endedAt: "2026-12-02T10:00:00Z" },
  ],
};

test("Given a work item the server does not know When its page loads Then it shows not found with a way back to the list", async () => {
  // Given
  window.location.hash = "#work-item/w-999";

  // When
  renderApp({ "GET /api/session": { status: 204 }, "GET /api/work-items/w-999": { status: 404 } });

  // Then
  expect(await screen.findByTestId("work-item-not-found")).toBeTruthy();
  expect(screen.getByTestId("work-item-back").getAttribute("href")).toBe("#work-items");
});

const bannerTitle = () => document.querySelector(".banner-title")?.textContent;
const timelineRows = () => screen.queryAllByTestId(/^tl-agent-/);

test("Given a work item from an issue When its page loads Then the Issues section links that issue", async () => {
  // Given
  window.location.hash = "#work-item/w-1";

  // When
  renderApp({ "GET /api/session": { status: 204 }, "GET /api/work-items/w-1": { status: 200, body: FAILED_ITEM } });

  // Then
  const link = within(await screen.findByRole("region", { name: "Issues" })).getByRole("link");
  expect([link.textContent, link.getAttribute("href")]).toEqual(["Retry flaky uploads #119", "https://github.com/acme/layout-studio/issues/119"]);
});

test("Given a work item's page When the poll answers with a changed status Then the page shows the new status", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
  window.location.hash = "#work-item/w-1";
  const { endedAt: _ended, ...failedAgent } = FAILED_ITEM.agents[0]!;
  const running: WorkItemDetailResponse = {
    ...FAILED_ITEM,
    status: "running",
    seq: 2,
    agents: [{ ...failedAgent, status: "running" }],
  };
  let answer = FAILED_ITEM;
  renderApp({ "GET /api/session": { status: 204 }, "GET /api/work-items/w-1": () => ({ status: 200, body: answer }) });
  await waitFor(() => expect(bannerTitle()).toBe("Build stopped"));

  // When
  answer = running;
  await advance(POLL_INTERVAL_MS);

  // Then
  await waitFor(() => expect(bannerTitle()).toBe("Build is running"));
});

test("Given a work item's page When a Timeline row is clicked Then that agent's page opens at its station and number", async () => {
  // Given
  window.location.hash = "#work-item/w-1";
  renderApp({ "GET /api/session": { status: 204 }, "GET /api/work-items/w-1": { status: 200, body: FAILED_ITEM } });

  // When
  fireEvent.click(await screen.findByTestId("tl-agent-build-1"));

  // Then
  expect(window.location.hash).toBe("#work-item/w-1/agent/Build/1");
});

test("Given a work item opened from Activity When its banner's Open button is clicked Then the agent's page keeps the origin", async () => {
  // Given
  window.location.hash = "#work-item/w-1/back=activity";
  renderApp({ "GET /api/session": { status: 204 }, "GET /api/work-items/w-1": { status: 200, body: FAILED_ITEM } });

  // When
  fireEvent.click(await screen.findByRole("button", { name: "Open Build" }));

  // Then
  expect(window.location.hash).toBe("#work-item/w-1/agent/Build/1/back=activity");
});

test("Given an unreachable server When the list loads Then it shows the offline banner, then the list once the server answers", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
  let loads = 0;
  renderApp({
    "GET /api/session": { status: 204 },
    "GET /api/work-items": () => {
      loads += 1;
      if (loads === 1) return "network down";
      return { status: 200, body: { items: ITEMS, repos: ["acme/web"], factoryLabel: "factory:minimal", triggerLabel: "ready", github: { ok: true } } };
    },
  });
  await screen.findByTestId("offline-banner");

  // When
  await advance(POLL_INTERVAL_MS);

  // Then
  expect(await screen.findByTestId("issues-list")).toBeTruthy();
  expect(screen.queryByTestId("offline-banner")).toBeNull();
});

test("Given an unreachable server When a work item's page loads Then it shows the item once the server answers", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
  window.location.hash = "#work-item/w-1";
  let loads = 0;
  renderApp({
    "GET /api/session": { status: 204 },
    "GET /api/work-items/w-1": () => {
      loads += 1;
      return loads === 1 ? "network down" : { status: 200, body: FAILED_ITEM };
    },
  });
  await screen.findByTestId("offline-banner");

  // When
  await advance(POLL_INTERVAL_MS);

  // Then
  await waitFor(() => expect(bannerTitle()).toBe("Build stopped"));
  expect(screen.queryByTestId("offline-banner")).toBeNull();
});

test("Given a server answering 503 When the list loads Then it shows the list once the server answers 200", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
  let loads = 0;
  renderApp({
    "GET /api/session": { status: 204 },
    "GET /api/work-items": () => {
      loads += 1;
      if (loads === 1) return { status: 503 };
      return { status: 200, body: { items: ITEMS, repos: ["acme/web"], factoryLabel: "factory:minimal", triggerLabel: "ready", github: { ok: true } } };
    },
  });
  await screen.findByTestId("offline-banner");

  // When
  await advance(POLL_INTERVAL_MS);

  // Then
  expect(await screen.findByTestId("issues-list")).toBeTruthy();
});

function listBody(items: WorkItemWire[]): WorkItemsResponse {
  return { items, repos: ["acme/billing"], factoryLabel: "factory:minimal", triggerLabel: "ready", github: { ok: true } };
}

// A work items stream the test drives by hand, the requests the app sent, and the app rendered over both.
function renderOnWorkItemsStream(routes: RouteTable) {
  const opened: FakeEventStream[] = [];
  const sent: string[] = [];
  const answer = strictFetch(routes);
  const fetcher: Fetcher = (path, init) => {
    sent.push(`${(init?.method ?? "GET").toUpperCase()} ${path}`);
    return answer(path, init);
  };
  const eventStreams = (url: string) => {
    const stream = fakeEventStream(url);
    opened.push(stream);
    return stream;
  };
  render(<App api={createApi(fetcher, fakeStreams().factory, eventStreams)} />);
  const send = (body: WorkItemsResponse) => act(() => opened.at(-1)!.emit("work-items", body));
  return { opened, sent, send };
}

test("Given an open list with no work items When the work items stream sends one Then the item shows with no fetch of the list", async () => {
  // Given
  const { opened, sent, send } = renderOnWorkItemsStream({ "GET /api/session": { status: 204 } });
  await waitFor(() => expect(opened).toHaveLength(1));
  send(listBody([]));
  await screen.findByTestId("work-items-empty");

  // When
  send(listBody([ITEMS[1]!]));

  // Then
  expect((await screen.findByTestId("issue-row-full-w-1")).textContent).toContain("Retry flaky uploads");
  expect(sent.filter((request) => request.startsWith("GET /api/work-items"))).toEqual([]);
});

test("Given an open list whose work items stream errors and stays closed When an item's status changes on the server Then the list shows it by polling", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"], shouldAdvanceTime: true });
  let status: WorkItemWire["status"] = "failed";
  const { opened, send } = renderOnWorkItemsStream({
    "GET /api/session": { status: 204 },
    "GET /api/work-items": () => ({ status: 200, body: listBody([{ ...ITEMS[1]!, status }]) }),
  });
  await waitFor(() => expect(opened).toHaveLength(1));
  send(listBody([{ ...ITEMS[1]!, status }]));
  expect((await screen.findByTestId("issue-row-full-w-1")).textContent).toContain("Build · Stopped");
  act(() => opened[0]!.fail());

  // When
  status = "done";
  for (let tick = 0; tick < 3; tick++) {
    await advance(3000);
    act(() => opened.at(-1)!.fail());
  }

  // Then
  await waitFor(() => expect(screen.getByTestId("issue-row-full-w-1").textContent).toContain("Merged"));
  expect(screen.getByTestId("issue-row-full-w-1").textContent).not.toContain("Stopped");
});

test("Given an open list whose work items stream closed When the retry finds the session expired Then the token page shows", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
  const { opened, send } = renderOnWorkItemsStream({ "GET /api/session": { status: 204 }, "GET /api/work-items": { status: 401 } });
  await waitFor(() => expect(opened).toHaveLength(1));
  send(listBody([ITEMS[1]!]));
  await screen.findByTestId("issue-row-full-w-1");

  // When
  act(() => opened[0]!.fail());
  await advance(3000);

  // Then
  expect(await screen.findByTestId("token-card")).toBeTruthy();
  expect(opened).toHaveLength(1);
});

test("Given a manual sign-in and an open list When the stream's retry finds the session expired Then the token field is empty", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
  const { opened, send } = renderOnWorkItemsStream({
    "GET /api/session": { status: 401 },
    "POST /api/session": { status: 204 },
    "GET /api/work-items": { status: 401 },
  });
  await pasteAndContinue(TOKEN);
  await waitFor(() => expect(opened).toHaveLength(1));
  send(listBody([ITEMS[1]!]));
  await screen.findByTestId("issue-row-full-w-1");

  // When
  act(() => opened[0]!.fail());
  await advance(3000);

  // Then
  expect((await screen.findByTestId<HTMLInputElement>("token-input")).value).toBe("");
});

test("Given the list was open When the hash moves to a work item page Then the sidebar keeps following the one work items stream", async () => {
  // Given
  const { opened, send } = renderOnWorkItemsStream({
    "GET /api/session": { status: 204 },
    "GET /api/work-items/w-1": { status: 200, body: FAILED_ITEM },
  });
  await waitFor(() => expect(opened).toHaveLength(1));
  send(listBody([ITEMS[1]!]));
  await screen.findByTestId("issue-row-full-w-1");

  // When
  act(() => {
    window.location.hash = "#work-item/w-1";
  });
  await screen.findByTestId("page-ticket");

  // Then
  expect(opened.map((stream) => [stream.url, stream.closed])).toEqual([["/api/work-items/stream", false]]);
});

// An answer the test gives when it chooses, to put responses and stream events in a set order.
function deferred() {
  let give: (answer: Answer) => void = () => {};
  const answer = new Promise<Answer>((resolve) => (give = resolve));
  return { answer, give: (a: Answer) => settle(() => give(a)) };
}

// Event streams the test drives by hand: each one stays silent until told to open, fail or send.
function fakeStreams() {
  const opened: { url: string; stream: Stream; closed: boolean }[] = [];
  const factory: StreamFactory = (url) => {
    const entry: { url: string; stream: Stream; closed: boolean } = {
      url,
      stream: { onopen: null, onmessage: null, onerror: null, close: () => (entry.closed = true) },
      closed: false,
    };
    opened.push(entry);
    return entry.stream;
  };
  const last = () => {
    const entry = opened.at(-1);
    if (!entry) throw new Error("no stream was opened");
    return entry;
  };
  const latest = () => last().stream;
  return {
    factory,
    urls: () => opened.map((o) => o.url),
    latestClosed: () => last().closed,
    open: () => act(() => latest().onopen?.(new Event("open"))),
    fail: () => act(() => latest().onerror?.(new Event("error"))),
    // The server closing the stream: a browser fires error on it, even on a stream the client already closed.
    end: () => act(() => latest().onerror?.(new Event("error"))),
    send: (event: WorkItemEventWire) =>
      act(() => latest().onmessage?.(new MessageEvent("message", { data: JSON.stringify(event) }))),
  };
}

const RUNNING_ITEM: WorkItemDetailResponse = {
  ...ITEMS[0]!,
  seq: 1,
  waitingOnSpawns: 0,
  run: {
    provider: "claude",
    startedAt: "2026-12-03T14:20:00Z",
    elapsedSeconds: 252,
    entries: [{ kind: "message", text: "I’ll read the invoice export first." }],
  },
  agents: [{ station: ITEMS[0]!.station, number: 1, status: "running", startedAt: "2026-12-03T14:20:00Z", provider: "claude" }],
};

const SECOND_MESSAGE = { kind: "message", text: "Adding the CSV writer now." } as const;

const RUNNING_ITEM_LATER: WorkItemDetailResponse = {
  ...RUNNING_ITEM,
  seq: 2,
  run: { ...RUNNING_ITEM.run, entries: [...RUNNING_ITEM.run.entries, SECOND_MESSAGE] },
};

const runningItem = (): Answer => ({ status: 200, body: RUNNING_ITEM });

test("Given a work item's page When the stream says it moved on Then the page asks again and shows the new visit", async () => {
  // Given
  window.location.hash = "#work-item/w-2";
  const streams = fakeStreams();
  const build1 = { ...RUNNING_ITEM.agents[0]!, status: "done" as const, endedAt: "2026-12-03T14:30:00Z" };
  const review = { station: "Review", number: 1, status: "running" as const, startedAt: "2026-12-03T14:30:00Z", provider: "claude" as const };
  const moved: WorkItemDetailResponse = { ...RUNNING_ITEM, station: "Review", seq: 2, agents: [build1, review] };
  let answer = RUNNING_ITEM;
  renderApp(
    { "GET /api/session": { status: 204 }, "GET /api/work-items/w-2": () => ({ status: 200, body: answer }) },
    streams.factory,
  );
  await screen.findByTestId("tl-agent-build-1");
  streams.open();
  await waitFor(() => expect(bannerTitle()).toBe("Build is running"));

  // When
  answer = moved;
  streams.send({ type: "moved", seq: 2, station: "Review", number: 1 });

  // Then
  await waitFor(() => expect(timelineRows()).toHaveLength(2));
  expect(bannerTitle()).toBe("Review is running");
  expect(screen.getByRole("button", { name: "Open Review" })).toBeTruthy();
});

test("Given a work item's page with its streams open When the page is hidden Then both streams close and none opens while hidden", async () => {
  // Given
  window.location.hash = "#work-item/w-2";
  const streams = fakeStreams();
  const listStreams: FakeEventStream[] = [];
  const fetcher = strictFetch({ ...workItems(), "GET /api/work-items/w-2": runningItem() });
  render(<App api={createSnapshotApi(fetcher, streams.factory, listStreams)} />);
  await screen.findByTestId("tl-agent-build-1");
  streams.open();
  await waitFor(() => expect(listStreams).toHaveLength(1));

  // When
  act(() => hidePage());
  await settle();

  // Then
  expect([streams.urls(), streams.latestClosed()]).toEqual([["/api/work-items/w-2/events"], true]);
  expect(listStreams.map((stream) => stream.closed)).toEqual([true]);
});

test("Given a work item's page hidden while the item moved on When the page is shown Then it gives the new station", async () => {
  // Given
  window.location.hash = "#work-item/w-2";
  const streams = fakeStreams();
  const build1 = { ...RUNNING_ITEM.agents[0]!, status: "done" as const, endedAt: "2026-12-03T14:30:00Z" };
  const review = { station: "Review", number: 1, status: "running" as const, startedAt: "2026-12-03T14:30:00Z", provider: "claude" as const };
  const moved: WorkItemDetailResponse = { ...RUNNING_ITEM, station: "Review", seq: 2, agents: [build1, review] };
  let answer = RUNNING_ITEM;
  renderApp(
    { "GET /api/session": { status: 204 }, "GET /api/work-items/w-2": () => ({ status: 200, body: answer }) },
    streams.factory,
  );
  await screen.findByTestId("tl-agent-build-1");
  streams.open();
  await waitFor(() => expect(bannerTitle()).toBe("Build is running"));
  act(() => hidePage());
  answer = moved;

  // When
  act(() => showPage());
  streams.open();

  // Then
  await waitFor(() => expect(bannerTitle()).toBe("Review is running"));
  expect(streams.urls()).toEqual(["/api/work-items/w-2/events", "/api/work-items/w-2/events"]);
});

test("Given a visit queued at a move When its run starts Then the Timeline shows when it started", async () => {
  // Given
  window.location.hash = "#work-item/w-2";
  const streams = fakeStreams();
  const build1 = { ...RUNNING_ITEM.agents[0]!, status: "done" as const, endedAt: "2026-12-03T14:30:00Z" };
  const queued = { station: "Review", number: 1, status: "running" as const, startedAt: "2026-12-03T14:30:00Z", provider: "claude" as const };
  const moved: WorkItemDetailResponse = {
    ...RUNNING_ITEM,
    station: "Review",
    seq: 2,
    run: { ...RUNNING_ITEM.run, startedAt: "2026-12-03T14:30:00Z" },
    agents: [build1, queued],
  };
  const started: WorkItemDetailResponse = {
    ...moved,
    seq: 3,
    run: { ...RUNNING_ITEM.run, startedAt: "2026-12-03T14:35:00Z" },
    agents: [build1, { ...queued, startedAt: "2026-12-03T14:35:00Z" }],
  };
  let answer = RUNNING_ITEM;
  renderApp(
    { "GET /api/session": { status: 204 }, "GET /api/work-items/w-2": () => ({ status: 200, body: answer }) },
    streams.factory,
  );
  await screen.findByTestId("tl-agent-build-1");
  streams.open();
  answer = moved;
  streams.send({ type: "moved", seq: 2, station: "Review", number: 1 });
  await waitFor(() => expect(timelineRows()).toHaveLength(2));

  // When
  answer = started;
  streams.send({
    type: "entry",
    seq: 3,
    entry: { kind: "issue", title: "Export", body: "", label: "ready", at: "2026-12-03T14:35:00Z" },
  });

  // Then
  const local = new Intl.DateTimeFormat("en-GB", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  const startedAt = local.format(new Date("2026-12-03T14:35:00Z"));
  await waitFor(() => expect(timelineRows()[1]!.textContent).toContain(startedAt));
});

test("Given a work item's page after a move When the stream says the run is done Then the page shows the item done", async () => {
  // Given
  window.location.hash = "#work-item/w-2";
  const streams = fakeStreams();
  const build1 = { ...RUNNING_ITEM.agents[0]!, status: "done" as const, endedAt: "2026-12-03T14:30:00Z" };
  const review = { station: "Review", number: 1, status: "running" as const, startedAt: "2026-12-03T14:30:00Z", provider: "claude" as const };
  const moved: WorkItemDetailResponse = { ...RUNNING_ITEM, station: "Review", seq: 2, agents: [build1, review] };
  const done: WorkItemDetailResponse = {
    ...moved,
    status: "done",
    seq: 3,
    agents: [build1, { ...review, status: "done", endedAt: "2026-12-03T14:40:00Z" }],
  };
  let answer = RUNNING_ITEM;
  renderApp(
    { "GET /api/session": { status: 204 }, "GET /api/work-items/w-2": () => ({ status: 200, body: answer }) },
    streams.factory,
  );
  await screen.findByTestId("tl-agent-build-1");
  streams.open();
  answer = moved;
  streams.send({ type: "moved", seq: 2, station: "Review", number: 1 });
  await waitFor(() => expect(bannerTitle()).toBe("Review is running"));

  // When
  answer = done;
  streams.send({ type: "status", seq: 3, status: "done" });

  // Then
  await waitFor(() => expect(bannerTitle()).toBe("Done"));
});

// Opens w-2's chat; `answer` gives the nth GET of the work item.
function renderChat(streams: StreamFactory, answer: (n: number) => Answer | Promise<Answer> = runningItem) {
  window.location.hash = "#work-item/w-2/agent=build";
  const loads = { count: 0 };
  const routes: RouteTable = {
    "GET /api/session": { status: 204 },
    "GET /api/work-items/w-2": () => {
      loads.count += 1;
      return answer(loads.count);
    },
  };
  render(<App api={createSnapshotApi(strictFetch(routes), streams)} />);
  return loads;
}

async function advance(ms: number) {
  await act(() => vi.advanceTimersByTimeAsync(ms));
}

test("Given an open chat When a new entry arrives on the stream Then the output shows the message", async () => {
  // Given
  const streams = fakeStreams();
  renderChat(streams.factory);
  await screen.findByTestId("work-item-entry-1");
  streams.open();

  // When
  streams.send({ type: "entry", seq: 2, entry: SECOND_MESSAGE });

  // Then
  const output = screen.getByTestId("work-item-output");
  expect(within(output).getByTestId("work-item-entry-2").textContent).toContain("Adding the CSV writer now.");
  expect(streams.urls()).toEqual(["/api/work-items/w-2/events"]);
});

test("Given an open chat When its status changes to failed Then the header says failed", async () => {
  // Given
  const streams = fakeStreams();
  renderChat(streams.factory);
  await screen.findByTestId("agent-sub");
  streams.open();

  // When
  streams.send({ type: "status", seq: 2, status: "failed" });

  // Then
  expect(screen.getByTestId("agent-sub").textContent).toContain("failed");
  expect(screen.queryByTestId("work-item-thinking")).toBeNull();
});

test("Given a chat whose first answer is late When an entry arrives before it Then the entry shows after the answer", async () => {
  // Given
  const streams = fakeStreams();
  const first = deferred();
  renderChat(streams.factory, () => first.answer);
  await waitFor(() => expect(streams.urls()).toHaveLength(1));
  streams.open();
  streams.send({ type: "entry", seq: 2, entry: SECOND_MESSAGE });

  // When
  await first.give({ status: 200, body: RUNNING_ITEM });

  // Then
  const output = await screen.findByTestId("work-item-output");
  expect(within(output).getByTestId("work-item-entry-2").textContent).toContain("Adding the CSV writer now.");
});

test("Given a poll in flight when the stream returns with a new entry When the poll answers Then the entry stays", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  const streams = fakeStreams();
  const poll = deferred();
  const loads = renderChat(streams.factory, (n) => (n === 1 ? runningItem() : poll.answer));
  await screen.findByTestId("work-item-output");
  streams.fail();
  await advance(POLL_INTERVAL_MS);
  await waitFor(() => expect(loads.count).toBe(2));
  streams.open();
  streams.send({ type: "entry", seq: 2, entry: SECOND_MESSAGE });

  // When
  await poll.give({ status: 200, body: RUNNING_ITEM });

  // Then
  expect(screen.getByTestId("work-item-entry-2").textContent).toContain("Adding the CSV writer now.");
});

test("Given an open chat When the stream drops Then the offline banner shows and the poll's answer adds the new entry", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  const streams = fakeStreams();
  const loads = renderChat(streams.factory, (n) => (n <= 2 ? runningItem() : { status: 200, body: RUNNING_ITEM_LATER }));
  await screen.findByTestId("work-item-output");
  streams.open();
  await waitFor(() => expect(loads.count).toBe(2));
  expect(screen.queryByTestId("work-item-entry-2")).toBeNull();

  // When
  streams.fail();
  await advance(POLL_INTERVAL_MS);

  // Then
  expect(screen.getByTestId("offline-banner")).toBeTruthy();
  expect((await screen.findByTestId("work-item-entry-2")).textContent).toContain("Adding the CSV writer now.");
});

test.each(["done", "failed"] as const)(
  "Given an open running chat When the stream says %s and the server ends it Then the feed is closed without a banner or polling",
  async (status) => {
    // Given
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    const streams = fakeStreams();
    const loads = renderChat(streams.factory);
    await screen.findByTestId("work-item-output");
    streams.open();
    await waitFor(() => expect(loads.count).toBe(2));

    // When
    streams.send({ type: "status", seq: 2, status });
    streams.end();
    await advance(3 * POLL_INTERVAL_MS);

    // Then
    expect(streams.latestClosed()).toBe(true);
    expect(screen.queryByTestId("offline-banner")).toBeNull();
    expect(loads.count).toBe(2);
    expect(streams.urls()).toHaveLength(1);
  },
);

test.each(["done", "failed"] as const)(
  "Given a chat whose ask on open got 503 When the stream says %s and ends Then no poll follows",
  async (status) => {
    // Given
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    const streams = fakeStreams();
    const loads = renderChat(streams.factory, (n) => (n === 2 ? { status: 503 } : runningItem()));
    await screen.findByTestId("work-item-output");
    streams.open();
    await waitFor(() => expect(loads.count).toBe(2));

    // When
    streams.send({ type: "status", seq: 2, status });
    streams.end();
    await advance(3 * POLL_INTERVAL_MS);

    // Then
    expect(loads.count).toBe(2);
  },
);

test("Given an open running chat When the stream drops before any end status Then it stays open, the banner shows and it polls", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  const streams = fakeStreams();
  const loads = renderChat(streams.factory);
  await screen.findByTestId("work-item-output");
  streams.open();
  await waitFor(() => expect(loads.count).toBe(2));

  // When
  streams.fail();
  await advance(2 * POLL_INTERVAL_MS);

  // Then
  expect(streams.latestClosed()).toBe(false);
  expect(screen.getByTestId("offline-banner")).toBeTruthy();
  await waitFor(() => expect(loads.count).toBe(4));
});

test("Given a chat whose feed ended on failed When Retry brings the item back to running Then a new stream brings its entries", async () => {
  // Given
  const streams = fakeStreams();
  window.location.hash = "#work-item/w-1/agent=build";
  let retried = false;
  const rerun: WorkItemDetailResponse = { ...FAILED_ITEM, status: "running", seq: 2, run: { ...FAILED_ITEM.run, entries: [] } };
  render(
    <App
      api={createSnapshotApi(
        strictFetch({
          "GET /api/session": { status: 204 },
          "GET /api/work-items/w-1": () => ({ status: 200, body: retried ? rerun : FAILED_ITEM }),
          "POST /api/work-items/w-1/retry": () => {
            retried = true;
            return { status: 204 };
          },
        }),
        streams.factory,
      )}
    />,
  );
  await screen.findByTestId("work-item-failed");
  streams.open();
  streams.send({ type: "status", seq: 1, status: "failed" });
  streams.end();
  expect(streams.latestClosed()).toBe(true);

  // When
  fireEvent.click(screen.getByTestId("work-item-retry"));
  await waitFor(() => expect(streams.urls()).toHaveLength(2));
  streams.open();
  streams.send({ type: "entry", seq: 3, entry: SECOND_MESSAGE });

  // Then
  const output = await screen.findByTestId("work-item-output");
  await waitFor(() => expect(within(output).getByTestId("work-item-entry-1").textContent).toContain("Adding the CSV writer now."));
});

test("Given a dropped stream that is polling When the stream opens again Then the banner hides and polling stops", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  const streams = fakeStreams();
  const loads = renderChat(streams.factory);
  await screen.findByTestId("work-item-output");
  streams.fail();
  await advance(POLL_INTERVAL_MS);
  await waitFor(() => expect(loads.count).toBe(2));

  // When
  streams.open();
  await waitFor(() => expect(loads.count).toBe(3));
  await advance(2 * POLL_INTERVAL_MS);

  // Then
  expect(screen.queryByTestId("offline-banner")).toBeNull();
  expect(loads.count).toBe(3);
});

test("Given a stream that drops and comes back before any poll When it stays quiet Then the change made meanwhile shows", async () => {
  // Given
  const streams = fakeStreams();
  const loads = renderChat(streams.factory, (n) => (n <= 2 ? runningItem() : { status: 200, body: RUNNING_ITEM_LATER }));
  await screen.findByTestId("work-item-output");
  streams.open();
  await waitFor(() => expect(loads.count).toBe(2));
  streams.fail();
  expect(screen.queryByTestId("work-item-entry-2")).toBeNull();

  // When
  streams.open();

  // Then
  expect((await screen.findByTestId("work-item-entry-2")).textContent).toContain("Adding the CSV writer now.");
});

test("Given a run that failed before the stream listened When the stream opens and stays quiet Then the chat says failed", async () => {
  // Given
  const streams = fakeStreams();
  const failed: WorkItemDetailResponse = { ...RUNNING_ITEM, status: "failed", seq: 2 };
  renderChat(streams.factory, (n) => (n === 1 ? runningItem() : { status: 200, body: failed }));
  await screen.findByTestId("work-item-output");

  // When
  streams.open();

  // Then
  await waitFor(() => expect(screen.getByTestId("agent-sub").textContent).toContain("failed"));
});

test("Given a quiet reconnect whose first ask gets 503 When the next poll gets 200 Then the change made meanwhile shows", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  const streams = fakeStreams();
  const loads = renderChat(streams.factory, (n) => {
    if (n <= 2) return runningItem();
    return n === 3 ? { status: 503 } : { status: 200, body: RUNNING_ITEM_LATER };
  });
  await screen.findByTestId("work-item-output");
  streams.open();
  await waitFor(() => expect(loads.count).toBe(2));
  streams.fail();
  streams.open();
  await waitFor(() => expect(loads.count).toBe(3));
  expect(screen.queryByTestId("work-item-entry-2")).toBeNull();

  // When
  await advance(POLL_INTERVAL_MS);

  // Then
  expect((await screen.findByTestId("work-item-entry-2")).textContent).toContain("Adding the CSV writer now.");
});

test("Given a failed chat When the stream says it runs again Then the new run replaces the old outcome", async () => {
  // Given
  const streams = fakeStreams();
  window.location.hash = "#work-item/w-1/agent=build";
  const rerun: WorkItemDetailResponse = { ...FAILED_ITEM, status: "running", seq: 2, run: { ...FAILED_ITEM.run, entries: [] } };
  let loads = 0;
  const routes: RouteTable = {
    "GET /api/session": { status: 204 },
    "GET /api/work-items/w-1": () => {
      loads += 1;
      return { status: 200, body: loads <= 2 ? FAILED_ITEM : rerun };
    },
  };
  render(<App api={createSnapshotApi(strictFetch(routes), streams.factory)} />);
  await screen.findByTestId("work-item-failed");
  streams.open();
  await waitFor(() => expect(loads).toBe(2));

  // When
  streams.send({ type: "status", seq: 2, status: "running" });

  // Then
  await waitFor(() => expect(screen.queryByTestId("work-item-failed")).toBeNull());
  expect(screen.getByTestId("agent-sub").textContent).toContain("running");
});

test("Given a reconnect that sends seq 3 before the answer holding seq 2 When that answer comes Then both entries show", async () => {
  // Given
  const streams = fakeStreams();
  const late = deferred();
  renderChat(streams.factory, (n) => (n === 1 ? runningItem() : late.answer));
  await screen.findByTestId("work-item-output");
  streams.open();
  streams.fail();
  streams.open();
  streams.send({ type: "entry", seq: 3, entry: { kind: "message", text: "Tests pass." } });

  // When
  await late.give({ status: 200, body: RUNNING_ITEM_LATER });

  // Then
  expect(screen.getByTestId("work-item-entry-2").textContent).toContain("Adding the CSV writer now.");
  expect(screen.getByTestId("work-item-entry-3").textContent).toContain("Tests pass.");
});

test("Given a server answering 503 When the chat loads Then it shows the chat once the server answers 200", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  const streams = fakeStreams();
  const loads = renderChat(streams.factory, (n) => (n === 1 ? { status: 503 } : runningItem()));
  await waitFor(() => expect(loads.count).toBe(1));
  await screen.findByTestId("offline-banner");

  // When
  await advance(POLL_INTERVAL_MS);

  // Then
  expect(await screen.findByTestId("work-item-entry-1")).toBeTruthy();
});

test("Given a failed chat whose Retry did not reach the server When Retry is pressed again Then the item runs", async () => {
  // Given
  const streams = fakeStreams();
  window.location.hash = "#work-item/w-1/agent=build";
  let posts = 0;
  const rerun: WorkItemDetailResponse = { ...FAILED_ITEM, status: "running", seq: 2, run: { ...FAILED_ITEM.run, entries: [] } };
  render(
    <App
      api={createSnapshotApi(
        strictFetch({
          "GET /api/session": { status: 204 },
          "GET /api/work-items/w-1": () => ({ status: 200, body: posts >= 2 ? rerun : FAILED_ITEM }),
          "POST /api/work-items/w-1/retry": () => {
            posts += 1;
            return posts === 1 ? "network down" : { status: 204 };
          },
        }),
        streams.factory,
      )}
    />,
  );
  fireEvent.click(await screen.findByTestId("work-item-retry"));
  await screen.findByTestId("work-item-retry-failed");

  // When
  fireEvent.click(screen.getByTestId("work-item-retry"));

  // Then
  await waitFor(() => expect(screen.getByTestId("agent-sub").textContent).toContain("running"));
  expect(screen.queryByTestId("work-item-retry-failed")).toBeNull();
});

const QUESTION = { kind: "question", text: "Should the export include voided invoices?", at: "2026-12-03T14:24:00Z" } as const;

const WAITING_ITEM: WorkItemDetailResponse = {
  ...RUNNING_ITEM,
  status: "needs-input",
  seq: 3,
  run: { ...RUNNING_ITEM.run, entries: [...RUNNING_ITEM.run.entries, QUESTION] },
  agents: [{ ...RUNNING_ITEM.agents[0]!, status: "waiting" }],
};

// Opens w-2's chat while its Build agent waits; `reply` answers the reply POST.
function renderWaitingChat(streams: StreamFactory, reply: RouteTable[string]) {
  window.location.hash = "#work-item/w-2/agent=build";
  render(
    <App
      api={createSnapshotApi(
        strictFetch({
          "GET /api/session": { status: 204 },
          "GET /api/work-items/w-2": { status: 200, body: WAITING_ITEM },
          "POST /api/work-items/w-2/agents/Build/1/reply": reply,
        }),
        streams,
      )}
    />,
  );
}

async function typeReply(text: string) {
  fireEvent.change(await screen.findByRole("textbox", { name: "Reply" }), { target: { value: text } });
  fireEvent.click(screen.getByRole("button", { name: "Send" }));
}

test("Given an agent that asked the person When its turn ended Then the chip says Your turn, the question shows and the reply box is open with the agent's name", async () => {
  // Given
  const streams = fakeStreams();
  renderChat(streams.factory);
  await screen.findByTestId("work-item-entry-1");
  streams.open();

  // When
  streams.send({ type: "entry", seq: 2, entry: QUESTION });
  streams.send({ type: "status", seq: 3, status: "waiting" });

  // Then
  expect(screen.getByTestId("agent-chip").textContent).toBe("Your turn");
  expect(screen.getByTestId("work-item-entry-2").textContent).toBe("BuildShould the export include voided invoices?");
  const reply = screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Reply" });
  expect([reply.disabled, reply.placeholder]).toEqual([false, "Message Build"]);
  expect(screen.getByRole("button", { name: "Send" })).toBeTruthy();
  expect(screen.queryByTestId("work-item-thinking")).toBeNull();
});

test("Given a running agent When its chat shows Then there is no reply box", async () => {
  // Given
  const streams = fakeStreams();

  // When
  renderChat(streams.factory);
  await screen.findByTestId("work-item-entry-1");

  // Then
  expect(screen.queryByRole("textbox", { name: "Reply" })).toBeNull();
  expect(screen.queryByTestId("agent-chip")).toBeNull();
});

test("Given a finished agent When its chat shows Then there is no reply box", async () => {
  // Given
  const streams = fakeStreams();
  const done: WorkItemDetailResponse = {
    ...RUNNING_ITEM,
    status: "done",
    run: { ...RUNNING_ITEM.run, endedAt: "2026-12-03T14:30:00Z" },
    agents: [{ ...RUNNING_ITEM.agents[0]!, status: "done", endedAt: "2026-12-03T14:30:00Z" }],
  };

  // When
  renderChat(streams.factory, () => ({ status: 200, body: done }));
  await screen.findByTestId("work-item-entry-1");

  // Then
  expect(screen.queryByRole("textbox", { name: "Reply" })).toBeNull();
});

test("Given a waiting agent When the person types a reply and presses Send Then the server gets it and it shows as the person's message", async () => {
  // Given
  const streams = fakeStreams();
  const posted: unknown[] = [];
  renderWaitingChat(streams.factory, (request) => {
    posted.push(request.body);
    return { status: 202 };
  });

  // When
  await typeReply("Leave voided invoices out.");

  // Then
  await waitFor(() => expect(screen.getByTestId("work-item-entry-3").textContent).toBe("YouLeave voided invoices out."));
  expect(posted).toEqual([{ text: "Leave voided invoices out." }]);
  expect(screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Reply" }).value).toBe("");
});

test("Given a sent reply When the stream sends the reply and running Then the reply shows once and the reply box is gone", async () => {
  // Given
  const streams = fakeStreams();
  renderWaitingChat(streams.factory, { status: 202 });
  await screen.findByTestId("work-item-entry-2");
  streams.open();
  await typeReply("Leave voided invoices out.");
  await screen.findByTestId("work-item-entry-3");

  // When
  streams.send({ type: "entry", seq: 4, entry: { kind: "reply", text: "Leave voided invoices out.", at: "2026-12-03T14:25:00Z" } });
  streams.send({ type: "status", seq: 5, status: "running" });

  // Then
  expect(screen.queryByRole("textbox", { name: "Reply" })).toBeNull();
  expect(screen.getAllByText("Leave voided invoices out.")).toHaveLength(1);
  expect(screen.getByTestId("agent-sub").textContent).toContain("running");
});

test("Given an agent that no longer waits When the person sends a reply Then the text stays in the reply box with an error", async () => {
  // Given
  const streams = fakeStreams();
  renderWaitingChat(streams.factory, { status: 409, body: { error: "not waiting for a reply" } });

  // When
  await typeReply("Leave voided invoices out.");

  // Then
  expect((await screen.findByTestId("agent-reply-error")).textContent).toBe("Not sent: the agent is not waiting for a reply.");
  expect(screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Reply" }).value).toBe("Leave voided invoices out.");
  expect(screen.queryByTestId("work-item-entry-3")).toBeNull();
});

test("Given a work item waiting for the person When its page loads Then the status card says its agent waits for an answer in its chat", async () => {
  // Given
  window.location.hash = "#work-item/w-2";

  // When
  renderApp({ "GET /api/session": { status: 204 }, "GET /api/work-items/w-2": { status: 200, body: WAITING_ITEM } });

  // Then
  const card = await screen.findByRole("region", { name: "Status" });
  expect(card.textContent).toContain("Build is waiting for your reply. Open its chat to answer.");
});

const SCHEDULED_WIRE: WorkItemWire = {
  id: "w-3", issue: 0, scheduledBy: "sweep", title: "Sweep · Wed 09:00", repo: "acme/billing", factory: "full",
  station: "sweep", status: "running", startedAt: "2026-12-03T09:00:00Z", elapsedSeconds: 60,
};

test("Given a scheduled item and an issue item When the list loads Then only the issue item shows its issue number", async () => {
  // Given
  const items: WorkItemWire[] = [SCHEDULED_WIRE, ITEMS[0]!];

  // When
  renderApp(workItems({ items }));

  // Then
  const scheduled = await screen.findByTestId("issue-row-full-w-3");
  const issue = screen.getByTestId("issue-row-full-w-2");
  const issueLink = issue.parentElement?.querySelector('a[href*="github.com"]');
  expect([scheduled.textContent.includes("#0"), issueLink?.textContent]).toEqual([false, "#52"]);
  expect(scheduled.closest(".row-item")?.querySelector("a") ?? null).toBeNull();
});

test("Given a scheduled item When its page loads Then the header says started by Sweep and nothing links to an issue", async () => {
  // Given
  window.location.hash = "#work-item/w-3";
  const item: WorkItemDetailResponse = {
    ...RUNNING_ITEM,
    ...SCHEDULED_WIRE,
    agents: [{ station: "sweep", number: 1, status: "running", startedAt: "2026-12-03T09:00:00Z", provider: "claude" }],
  };

  // When
  renderApp({ "GET /api/session": { status: 204 }, "GET /api/work-items/w-3": { status: 200, body: item } });

  // Then
  const header = (await screen.findByTestId("page-ticket")).querySelector(".ticket-header")!;
  expect(header.querySelector(".ticket-started-by")?.textContent).toBe("started by Sweep");
  expect([header.querySelector(".ticket-head-title")?.textContent, screen.getByTestId("crumb-current").textContent]).toEqual([
    "w-3 Sweep · Wed 09:00",
    "Sweep · Wed 09:00",
  ]);
  expect(header.querySelector("a")).toBeNull();
});

test("Given an item made from an issue When its page loads Then it links to that issue", async () => {
  // Given
  window.location.hash = "#work-item/w-1";

  // When
  renderApp({ "GET /api/session": { status: 204 }, "GET /api/work-items/w-1": { status: 200, body: FAILED_ITEM } });

  // Then
  const header = (await screen.findByTestId("page-ticket")).querySelector(".ticket-header")!;
  expect(header.querySelector("a")?.getAttribute("href")).toBe("https://github.com/acme/layout-studio/issues/119");
  expect(header.querySelector(".ticket-started-by")).toBeNull();
});

const SPAWNER_ITEM: WorkItemDetailResponse = {
  ...RUNNING_ITEM,
  waitingOnSpawns: 2,
  agents: [
    RUNNING_ITEM.agents[0]!,
    { station: "Review", number: 1, status: "running", startedAt: "2026-12-03T14:22:00Z", provider: "claude", parent: { station: "Build", number: 1 }, title: "Review the export" },
    { station: "Review", number: 2, status: "running", startedAt: "2026-12-03T14:23:00Z", provider: "claude", parent: { station: "Build", number: 1 }, title: "Review the docs" },
  ],
};

const REVIEW_MESSAGE = { kind: "message", text: "The export reads well." } as const;

// Opens w-2's chat of agent `param` while Build waits on two reviews; `review` answers each GET of a review agent.
function renderSpawnChat(param: string, streams: StreamFactory, routes: RouteTable = {}) {
  window.location.hash = `#work-item/w-2/agent=${param}`;
  const reviewRun = { startedAt: "2026-12-03T14:22:00Z", elapsedSeconds: 60, entries: [REVIEW_MESSAGE] };
  renderApp(
    {
      "GET /api/session": { status: 204 },
      "GET /api/work-items/w-2": { status: 200, body: SPAWNER_ITEM },
      "GET /api/work-items/w-2/agents/Review/1": { status: 200, body: reviewRun },
      "GET /api/work-items/w-2/agents/Review/2": { status: 200, body: reviewRun },
      ...routes,
    },
    streams,
  );
}

test("Given a spawner with two reviews When the last review's chat opens Then it shows that review, not the spawner", async () => {
  // Given
  const streams = fakeStreams();

  // When
  renderSpawnChat("review-2", streams.factory);

  // Then
  await waitFor(() => expect(screen.getByTestId("agent-title").textContent).toBe("Review (2)"));
  expect(screen.getByTestId("work-item-output").textContent).toContain("The export reads well.");
});

test("Given a spawned review's chat When the stream says the review is done Then the stream stays open and the chat reads finished", async () => {
  // Given
  const streams = fakeStreams();
  renderSpawnChat("review-1", streams.factory);
  await screen.findByTestId("agent-title");
  streams.open();

  // When
  streams.send({ type: "status", seq: 2, status: "done", agent: { station: "Review", number: 1 } });

  // Then
  await waitFor(() => expect(screen.getByTestId("agent-sub").textContent).toContain("finished"));
  expect(streams.latestClosed()).toBe(false);
});

test("Given a failed spawned review When its chat opens Then it offers no Retry", async () => {
  // Given
  const streams = fakeStreams();
  const failedRun = {
    startedAt: "2026-12-03T14:22:00Z",
    endedAt: "2026-12-03T14:25:00Z",
    elapsedSeconds: 180,
    failureReason: "stopped at the time limit",
    entries: [{ kind: "failed", at: "2026-12-03T14:25:00Z", text: "stopped at the time limit" } as const],
  };

  // When
  renderSpawnChat("review-1", streams.factory, {
    "GET /api/work-items/w-2/agents/Review/1": { status: 200, body: failedRun },
  });

  // Then
  await screen.findByTestId("work-item-failed");
  expect(screen.queryByTestId("work-item-retry")).toBeNull();
});

// The ask_person call's result, stored after the question it parked the run on.
const ASK_TOOL = { kind: "tools", tools: [{ name: "ask_person", arg: "", detail: "", state: "ok" }] } as const;

test("Given a spawned review that asked the person When the person replies in its chat Then the reply goes to that review", async () => {
  // Given
  const streams = fakeStreams();
  let replied = false;
  const asking: WorkItemDetailResponse = {
    ...SPAWNER_ITEM,
    agents: SPAWNER_ITEM.agents.map((a) => (a.number === 1 && a.parent ? { ...a, status: "waiting" as const } : a)),
  };
  const askedRun = { startedAt: "2026-12-03T14:22:00Z", elapsedSeconds: 60, entries: [REVIEW_MESSAGE, QUESTION, ASK_TOOL] };
  renderSpawnChat("review-1", streams.factory, {
    "GET /api/work-items/w-2": { status: 200, body: asking },
    "GET /api/work-items/w-2/agents/Review/1": { status: 200, body: askedRun },
    "POST /api/work-items/w-2/agents/Review/1/reply": () => {
      replied = true;
      return { status: 202 };
    },
  });

  // When
  await typeReply("Yes, include them.");

  // Then
  await waitFor(() => expect(replied).toBe(true));
});

test("Given a spawned agent waiting on its own spawns When its chat opens Then it offers no reply box", async () => {
  // Given
  const streams = fakeStreams();
  const nested: WorkItemDetailResponse = {
    ...SPAWNER_ITEM,
    agents: SPAWNER_ITEM.agents.map((a) => (a.number === 1 && a.parent ? { ...a, status: "waiting" as const } : a)),
  };

  // When
  renderSpawnChat("review-1", streams.factory, { "GET /api/work-items/w-2": { status: 200, body: nested } });

  // Then
  await waitFor(() => expect(screen.getByTestId("agent-sub").textContent).toContain("waiting"));
  expect(screen.queryByTestId("agent-composer")).toBeNull();
});

test("Given the chat of the only review When a second review appears under the same address Then the first review's chat is gone until the second's loads", async () => {
  // Given
  const streams = fakeStreams();
  const review1 = SPAWNER_ITEM.agents[1]!;
  const one: WorkItemDetailResponse = { ...SPAWNER_ITEM, agents: [SPAWNER_ITEM.agents[0]!, review1] };
  const two: WorkItemDetailResponse = { ...SPAWNER_ITEM, seq: 3 };
  let answer = one;
  const second = deferred();
  renderSpawnChat("review", streams.factory, {
    "GET /api/work-items/w-2": () => ({ status: 200, body: answer }),
    "GET /api/work-items/w-2/agents/Review/2": () => second.answer,
  });
  await waitFor(() => expect(screen.getByTestId("agent-title").textContent).toBe("Review"));
  streams.open();

  // When
  answer = two;
  streams.send({ type: "status", seq: 3, status: "running", agent: { station: "Review", number: 2 } });

  // Then
  await waitFor(() => expect(screen.queryByTestId("agent-title")).toBeNull());
  expect(screen.queryByText("The export reads well.")).toBeNull();
});

test("Given a spawned agent whose question was answered and that now waits on its own spawns When its chat opens Then it offers no reply box", async () => {
  // Given
  const streams = fakeStreams();
  const nested: WorkItemDetailResponse = {
    ...SPAWNER_ITEM,
    agents: SPAWNER_ITEM.agents.map((a) => (a.number === 1 && a.parent ? { ...a, status: "waiting" as const } : a)),
  };
  const reply = { kind: "reply", text: "Yes.", at: "2026-12-03T14:25:00Z" } as const;
  const answeredRun = { startedAt: "2026-12-03T14:22:00Z", elapsedSeconds: 60, entries: [QUESTION, ASK_TOOL, reply] };

  // When
  renderSpawnChat("review-1", streams.factory, {
    "GET /api/work-items/w-2": { status: 200, body: nested },
    "GET /api/work-items/w-2/agents/Review/1": { status: 200, body: answeredRun },
  });

  // Then
  await waitFor(() => expect(screen.getByTestId("agent-sub").textContent).toContain("waiting"));
  expect(screen.queryByTestId("agent-composer")).toBeNull();
});

test("Given Metrics loaded once When it is reopened from Work items and the reload fails Then it still shows the PR", async () => {
  // Given
  const usage = {
    factories: [{ key: "core", name: "Core", letter: "C", stations: ["build"] }],
    pullRequests: [
      {
        repo: "acme/billing",
        number: 7,
        ref: "C-1",
        title: "Add x",
        factory: "core",
        mergedAt: new Date(Date.now() - 60 * 60 * 1000).toISOString(),
        changedLines: 120,
        tokens: { build: 90_000 },
      },
    ],
  };
  const answers: Answer[] = [{ status: 200, body: usage }, { status: 500, body: { error: "boom" } }];
  let usageLoads = 0;
  window.location.hash = "#metrics";
  renderApp({ ...workItems(), "GET /api/usage": () => answers[usageLoads++]! });
  await screen.findByTestId("metrics-pr-7");
  act(() => {
    window.location.hash = "#work-items";
  });
  await screen.findByTestId("issue-row-full-w-1");

  // When
  act(() => {
    window.location.hash = "#metrics";
  });
  await waitFor(() => expect(usageLoads).toBe(2));

  // Then
  expect(await screen.findByTestId("metrics-pr-7")).toBeTruthy();
});

const METRICS_USAGE = {
  factories: [
    { key: "bugs", name: "bugs", letter: "B", stations: ["build"] },
    { key: "core", name: "core", letter: "C", stations: ["build"] },
  ],
  pullRequests: [
    {
      repo: "acme/billing",
      number: 7,
      ref: "B-1",
      title: "Fix x",
      factory: "bugs",
      mergedAt: new Date(Date.now() - 60 * 60 * 1000).toISOString(),
      changedLines: 120,
      tokens: { build: 90_000 },
    },
  ],
};

test("Given a usage load that failed When Metrics is reopened and the reload answers Then the PR is shown", async () => {
  // Given
  const answers: Answer[] = [{ status: 500, body: { error: "boom" } }, { status: 200, body: METRICS_USAGE }];
  let usageLoads = 0;
  window.location.hash = "#metrics";
  renderApp({ ...workItems(), "GET /api/usage": () => answers[usageLoads++]! });
  await waitFor(() => expect(usageLoads).toBe(1));
  expect(screen.queryByTestId("metrics-pr-7")).toBeNull();
  act(() => {
    window.location.hash = "#work-items";
  });
  await screen.findByTestId("issue-row-full-w-1");

  // When
  act(() => {
    window.location.hash = "#metrics";
  });

  // Then
  expect(await screen.findByTestId("metrics-pr-7")).toBeTruthy();
});

test.each([
  ["#metrics/floor=bugs", "Floor bugs"],
  ["#metrics/floor=nope", "Floor All"],
])("Given the address %s When Metrics opens Then the floor menu reads %s", async (hash, label) => {
  // Given
  window.location.hash = hash;

  // When
  renderApp({ ...workItems(), "GET /api/usage": { status: 200, body: METRICS_USAGE } });

  // Then
  await waitFor(() => expect(screen.getByTestId("metrics-floor").getAttribute("aria-label")).toBe(label));
});

// Records the path of each GET /api/activity, answering no events.
function activityServer() {
  const paths: string[] = [];
  const routes: RouteTable = {
    "GET /api/session": { status: 204 },
    "GET /api/factories": { status: 200, body: [] },
    "GET /api/activity": (request) => {
      paths.push(request.path);
      return { status: 200, body: { events: [], more: false } };
    },
  };
  return { routes, paths };
}

test("Given the Activity page When the 7d period is picked Then it filters the events it has without asking again", async () => {
  // Given the Activity page with its period menu open
  const server = activityServer();
  window.location.hash = "#activity/period-menu";
  renderApp(server.routes);
  await waitFor(() => expect(server.paths).toEqual(["/api/activity"]));

  // When
  fireEvent.click(await screen.findByTestId("activity-period-7d"));

  // Then the page shows seven day bars from the one request for every event
  await waitFor(() => expect(screen.getAllByTestId(/^activity-bar-\d+$/)).toHaveLength(7));
  expect(server.paths).toEqual(["/api/activity"]);
});

test("Given the Activity server refuses the feed When the page opens Then the page shows no rows", async () => {
  // Given
  let asked = 0;
  window.location.hash = "#activity";
  renderApp({
    "GET /api/session": { status: 204 },
    "GET /api/factories": { status: 200, body: [] },
    "GET /api/activity": () => {
      asked += 1;
      return { status: 500 };
    },
  });

  // When
  await screen.findByTestId("page-activity");
  await waitFor(() => expect(asked).toBe(1));

  // Then
  expect(screen.queryAllByTestId("activity-row")).toEqual([]);
  expect(screen.getByTestId("activity-empty")).toBeTruthy();
});

test("Given the Activity server answers an event When the page opens Then its row shows with its issue link", async () => {
  // Given
  const now = new Date().toISOString();
  window.location.hash = "#activity";
  renderApp({
    "GET /api/session": { status: 204 },
    "GET /api/factories": { status: 200, body: [] },
    "GET /api/activity": {
      status: 200,
      body: { events: [{ at: now, kind: "moved", workItem: "C-118", factory: "core", repo: "o/r", issueNumber: 118, title: "Prorate seat changes", text: "moved from build to review" }], more: false },
    },
  });

  // When
  const row = await screen.findByTestId("activity-row");

  // Then
  expect(row.querySelector(".ac-id")!.textContent).toBe("C-118");
  expect(screen.getByRole("link", { name: "#118" }).getAttribute("href")).toBe("https://github.com/o/r/issues/118");
});
