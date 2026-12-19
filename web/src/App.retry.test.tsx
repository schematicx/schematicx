import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import type { Fetcher } from "./api";
import { createSnapshotApi } from "./fixtures/workItemsStreams";
import { App } from "./App";
import type { StreamFactory } from "./lib/feed";
import { strictFetch, type Answer, type RouteTable } from "./lib/strictFetch";
import type { FactoryWire, WorkItemDetailResponse, WorkItemWire } from "./types";

afterEach(() => {
  cleanup();
  window.location.hash = "";
});

const silentStreams: StreamFactory = () => ({ onopen: null, onmessage: null, onerror: null, close: () => {} });

const CORE: FactoryWire = {
  key: "core", name: "Core", letter: "C", color: "#f80", stations: [{ name: "spec", kind: "agent" }, { name: "build", kind: "agent" }], pendingEdits: [],
};

const startedAt = "2026-12-01T12:00:00Z";

const detail = (status: "failed" | "running"): WorkItemDetailResponse => {
  const wire: WorkItemWire = { id: "C-7", issue: 7, title: "Item C-7", repo: "acme/app", factory: "core", station: "build", status, startedAt };
  return {
    ...wire,
    agentNumber: 1,
    seq: 1,
    waitingOnSpawns: 0,
    run: { provider: "claude", startedAt, elapsedSeconds: 60, entries: [] },
    agents: [{ station: "build", number: 1, status, startedAt, provider: "claude" }],
  };
};

// Renders App on the failed work item C-7, whose server answers the retry with `retryAnswer` and thereafter shows the
// item running when that answer was a success. `sent` holds each request as `METHOD path`.
async function openFailed(retryAnswer: Exclude<Answer, "network down">) {
  let retried = false;
  const routes: RouteTable = {
    "GET /api/session": { status: 204 },
    "GET /api/work-items": { status: 200, body: { items: [], repos: ["acme/app"], factoryLabel: "factory:core", triggerLabel: "ready", github: { ok: true } } },
    "GET /api/factories": { status: 200, body: [CORE] },
    "GET /api/factories/core/map": { status: 404 },
    "GET /api/work-items/C-7": () => ({ status: 200, body: detail(retried ? "running" : "failed") }),
    "POST /api/work-items/C-7/retry": () => {
      retried = retryAnswer.status === 204;
      return retryAnswer;
    },
  };
  const sent: string[] = [];
  const answer = strictFetch(routes);
  const fetcher: Fetcher = (path, init) => {
    sent.push(`${(init?.method ?? "GET").toUpperCase()} ${path}`);
    return answer(path, init);
  };
  window.location.hash = "#work-item/C-7";
  render(<App api={createSnapshotApi(fetcher, silentStreams)} />);
  await screen.findByText("Build stopped");
  return { sent };
}

test("Given a failed work item When Retry is clicked Then the retry is posted and the page shows it running", async () => {
  // Given a failed work item whose server accepts the retry
  const { sent } = await openFailed({ status: 204 });

  // When Retry is clicked
  fireEvent.click(screen.getByRole("button", { name: "Retry Build" }));

  // Then the retry is posted and the refreshed item shows Build running
  expect(await screen.findByText("Build is running")).toBeTruthy();
  expect(sent).toContain("POST /api/work-items/C-7/retry");
});

test("Given a failed work item When the server refuses its retry with a reason Then the reason shows and it stays failed", async () => {
  // Given a failed work item whose server refuses the retry
  await openFailed({ status: 409, body: { error: "only a failed work item can be retried" } });

  // When Retry is clicked
  fireEvent.click(screen.getByRole("button", { name: "Retry Build" }));

  // Then the reason shows and the banner still says Build stopped
  expect((await screen.findByRole("alert")).textContent).toBe("only a failed work item can be retried");
  expect(screen.getByText("Build stopped")).toBeTruthy();
});
