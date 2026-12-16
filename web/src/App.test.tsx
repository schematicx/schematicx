import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { createApi } from "./api";
import { App, POLL_INTERVAL_MS } from "./App";
import type { Stream, StreamFactory } from "./lib/feed";
import { strictFetch, type RouteTable } from "./lib/strictFetch";
import type { WorkItemDetailResponse, WorkItemEventWire, WorkItemWire, WorkItemsResponse } from "./types";

const TOKEN = "sxk_8f3a1c9e7b2d4f60a5e1c3b7";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  window.location.hash = "";
});

function renderApp(routes: RouteTable) {
  render(<App api={createApi(strictFetch(routes))} />);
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
  expect(await screen.findByTestId("sidebar")).toBeTruthy();
});

test("Given a server that accepts the token When Continue is pressed Then the app shows", async () => {
  // Given
  renderApp({
    "GET /api/session": { status: 401 },
    "POST /api/session": (request) => ({ status: (request.body as { token: string }).token === TOKEN ? 204 : 401 }),
  });

  // When
  await pasteAndContinue(TOKEN);

  // Then
  expect(await screen.findByTestId("sidebar")).toBeTruthy();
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
  expect((screen.getByTestId("token-input") as HTMLInputElement).value).toBe(TOKEN);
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
  expect((screen.getByTestId("token-continue") as HTMLButtonElement).disabled).toBe(true);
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
    station: "Build",
    status: "failed",
    startedAt: "2026-12-02T09:30:00Z",
  },
];

function workItems(overrides: Partial<WorkItemsResponse> = {}): RouteTable {
  const body: WorkItemsResponse = {
    items: ITEMS,
    repos: ["acme/layout-studio", "acme/billing"],
    triggerLabel: "ready",
    github: { ok: true },
    ...overrides,
  };
  return { "GET /api/session": { status: 204 }, "GET /api/work-items": { status: 200, body } };
}

test("Given a server with no work items When the list loads Then the empty state names each repository and the label", async () => {
  // Given
  const routes = workItems({ items: [], repos: ["acme/layout-studio", "acme/billing"], triggerLabel: "ready" });

  // When
  renderApp(routes);

  // Then
  const how = within(await screen.findByTestId("work-items-empty")).getByTestId("work-items-empty-how");
  expect(how.textContent).toContain("acme/layout-studio");
  expect(how.textContent).toContain("acme/billing");
  expect(how.querySelector(".wi-label")?.textContent).toBe("ready");
});

test("Given GitHub can't be read When the list loads Then it shows the GitHub error and still lists the work items", async () => {
  // Given
  const routes = workItems({ github: { ok: false, error: { tool: "gh", fix: "gh auth login" } } });

  // When
  renderApp(routes);

  // Then
  const error = await screen.findByTestId("work-items-github-error");
  expect(error.textContent).toContain("gh is not signed in");
  expect(error.textContent).toContain("Run gh auth login");
  const list = screen.getByTestId("work-items-list");
  expect(within(list).getByTestId("work-item-row-w-2")).toBeTruthy();
  expect(within(list).getByTestId("work-item-row-w-1")).toBeTruthy();
});

test("Given a loaded list When typing in the search Then only titles that match show and the count says so", async () => {
  // Given
  renderApp(workItems());
  const search = await screen.findByTestId("work-items-search");
  expect(screen.getByTestId("work-items-count").textContent).toBe("2 work items");

  // When
  fireEvent.change(search, { target: { value: "csv" } });

  // Then
  await waitFor(() => expect(screen.getByTestId("work-items-count").textContent).toBe("1 match"));
  expect(screen.getByTestId("work-item-row-w-2")).toBeTruthy();
  expect(screen.queryByTestId("work-item-row-w-1")).toBeNull();
});

test("Given a search with no matching title When the list loads Then it says no work items match", async () => {
  // Given
  window.location.hash = "#work-items/q=zzz";

  // When
  renderApp(workItems());

  // Then
  expect((await screen.findByTestId("work-items-no-match")).textContent).toContain("No work items match “zzz”");
  expect(screen.getByTestId("work-items-list").children).toHaveLength(0);
});

const FAILED_ITEM: WorkItemDetailResponse = {
  ...ITEMS[1]!,
  run: {
    startedAt: "2026-12-02T09:30:00Z",
    endedAt: "2026-12-02T10:00:00Z",
    elapsedSeconds: 1800,
    failureReason: "Stopped at the 30-minute time limit.",
    entries: [{ kind: "failed", at: "2026-12-02T10:00:00Z", text: "Stopped at the 30-minute time limit." }],
  },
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

test("Given a failed work item When Retry is clicked Then it asks the server to retry it and shows the item again", async () => {
  // Given
  window.location.hash = "#work-item/w-1";
  const retried: string[] = [];
  let loads = 0;
  renderApp({
    "GET /api/session": { status: 204 },
    "GET /api/work-items/w-1": () => {
      loads += 1;
      return { status: 200, body: FAILED_ITEM };
    },
    "POST /api/work-items/w-1/retry": (request) => {
      retried.push(request.path);
      return { status: 204 };
    },
  });

  // When
  fireEvent.click(await screen.findByTestId("work-item-retry"));

  // Then
  await waitFor(() => expect(loads).toBe(2));
  expect(retried).toEqual(["/api/work-items/w-1/retry"]);
  expect(screen.getByTestId("status-title").textContent).toBe("Build failed");
});

// Event streams the test drives by hand: each one stays silent until told to open, fail or send.
function fakeStreams() {
  const opened: { url: string; stream: Stream }[] = [];
  const factory: StreamFactory = (url) => {
    const stream: Stream = { onopen: null, onmessage: null, onerror: null, close: () => {} };
    opened.push({ url, stream });
    return stream;
  };
  const latest = () => {
    const last = opened.at(-1);
    if (!last) throw new Error("no stream was opened");
    return last.stream;
  };
  return {
    factory,
    urls: () => opened.map((o) => o.url),
    open: () => act(() => latest().onopen?.(new Event("open"))),
    fail: () => act(() => latest().onerror?.(new Event("error"))),
    send: (event: WorkItemEventWire) =>
      act(() => latest().onmessage?.(new MessageEvent("message", { data: JSON.stringify(event) }))),
  };
}

const RUNNING_ITEM: WorkItemDetailResponse = {
  ...ITEMS[0]!,
  run: {
    startedAt: "2026-12-03T14:20:00Z",
    elapsedSeconds: 252,
    entries: [{ kind: "message", text: "I’ll read the invoice export first." }],
  },
};

function renderChat(streams: StreamFactory) {
  window.location.hash = "#work-item/w-2/agent=build";
  const loads = { count: 0 };
  const routes: RouteTable = {
    "GET /api/session": { status: 204 },
    "GET /api/work-items/w-2": () => {
      loads.count += 1;
      return { status: 200, body: RUNNING_ITEM };
    },
  };
  render(<App api={createApi(strictFetch(routes), streams)} />);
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
  streams.send({ type: "entry", entry: { kind: "message", text: "Adding the CSV writer now." } });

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
  streams.send({ type: "status", status: "failed" });

  // Then
  expect(screen.getByTestId("agent-sub").textContent).toContain("failed");
  expect(screen.queryByTestId("work-item-thinking")).toBeNull();
});

test("Given an open chat When the stream drops Then the offline banner shows and the item is fetched again after the interval", async () => {
  // Given
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
  const streams = fakeStreams();
  const loads = renderChat(streams.factory);
  await screen.findByTestId("work-item-output");
  streams.open();
  expect(loads.count).toBe(1);

  // When
  streams.fail();
  await advance(POLL_INTERVAL_MS);

  // Then
  expect(screen.getByTestId("offline-banner")).toBeTruthy();
  await waitFor(() => expect(loads.count).toBe(2));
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
  await advance(2 * POLL_INTERVAL_MS);

  // Then
  expect(screen.queryByTestId("offline-banner")).toBeNull();
  expect(loads.count).toBe(2);
});
