import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { createApi } from "./api";
import { App } from "./App";
import type { StreamFactory } from "./lib/feed";
import { strictFetch, type RouteTable } from "./lib/strictFetch";
import type { FactoryWire, WorkItemDetailResponse, WorkItemsResponse, WorkItemWire } from "./types";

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
  render(<App api={createApi(strictFetch(routes), silentStreams)} />);
}

const listedPrs = () => within(screen.getByTestId("pr-list")).queryAllByTestId(/^pr-row-/).map((row) => row.dataset.testid);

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
    expect(screen.getByTestId("prs-floor").textContent).toBe("FloorAll▾");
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
