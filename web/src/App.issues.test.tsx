import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createApi } from "./api";
import { App } from "./App";
import type { StreamFactory } from "./lib/feed";
import { strictFetch } from "./lib/strictFetch";
import type { FactoryWire, WorkItemsResponse, WorkItemWire } from "./types";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  window.location.hash = "";
});

const silentStreams: StreamFactory = () => ({ onopen: null, onmessage: null, onerror: null, close: () => {} });

const item = (id: string, patch: Partial<WorkItemWire> = {}): WorkItemWire => ({
  id, issue: Number(id.slice(2)), title: `Item ${id}`, repo: "acme/app", factory: "core", station: "build", status: "running", startedAt: "2026-12-01T10:00:00Z", ...patch,
});

const CORE: FactoryWire = {
  key: "core", name: "Core", letter: "C", color: "#f80", stations: [{ name: "build", kind: "agent" }, { name: "review", kind: "agent" }], pendingEdits: [],
};

const ITEMS: WorkItemWire[] = [
  item("w-1", { title: "Snap guides between frames", status: "failed" }),
  item("w-2", { title: "Fix the snapshot export", status: "failed", startedAt: "2026-12-01T11:00:00Z" }),
  item("w-3", { title: "Prorate seat changes", status: "failed", startedAt: "2026-12-01T12:00:00Z" }),
  item("w-4", { title: "Snap to grid", status: "running", startedAt: "2026-12-01T13:00:00Z" }),
  item("w-5", { title: "Persist layouts", status: "needs-input", station: "review", startedAt: "2026-12-01T14:00:00Z" }),
  item("w-6", { title: "Rename the invoice tab", status: "done", factory: "gone", startedAt: "2026-12-01T15:00:00Z" }),
];

// Renders App on `hash` over a server that has `items` in the core factory, and waits for the Issues page.
async function openIssues(hash: string, items: WorkItemWire[] = ITEMS) {
  window.location.hash = hash;
  const list: WorkItemsResponse = { items, repos: ["acme/app"], factoryLabel: "factory:core", triggerLabel: "ready", github: { ok: true } };
  const routes = {
    "GET /api/session": { status: 204 },
    "GET /api/work-items": { status: 200, body: list },
    "GET /api/factories": { status: 200, body: [CORE] },
  };
  render(<App api={createApi(strictFetch(routes), silentStreams)} />);
  await screen.findByTestId("page-issues");
}

// Rows are `issue-row-<floor>-<id>`.
const listed = () => screen.queryAllByTestId(/^issue-row-/).map((row) => row.dataset.testid);

describe("the Issues list", () => {
  it("Given failed work items When #issues/state=fail/q=snap opens Then only the failed ones whose title has snap are listed", async () => {
    // When
    await openIssues("#issues/state=fail/q=snap");

    // Then
    await waitFor(() => expect(listed().sort()).toEqual(["issue-row-core-w-1", "issue-row-core-w-2"]));
  });

  it("Given #issues When Needs you is chosen in the Status menu Then the hash becomes #issues/state=need", async () => {
    // Given
    await openIssues("#issues");
    fireEvent.click(screen.getByTestId("issues-status"));

    // When
    fireEvent.click(await screen.findByTestId("issues-status-need"));

    // Then
    expect(window.location.hash).toBe("#issues/state=need");
  });

  it("Given a floor key no factory has When #issues/floor=nope opens Then the Floor picker reads All and every work item is listed", async () => {
    // When
    await openIssues("#issues/floor=nope");

    // Then
    await waitFor(() => expect(listed()).toHaveLength(ITEMS.length));
    expect(screen.getByTestId("issues-floor").textContent).toBe("FloorAll▾");
  });

  it("Given a work item whose factory GET /api/factories leaves out When #issues opens Then it is still listed", async () => {
    // When
    await openIssues("#issues");

    // Then
    await waitFor(() => expect(listed()).toContain("issue-row-gone-w-6"));
  });

  it("Given the Issues list When a row is clicked Then that work item opens with the way back to the Issues list", async () => {
    // Given
    await openIssues("#issues");

    // When
    fireEvent.click(await screen.findByTestId("issue-row-core-w-5"));

    // Then
    expect(window.location.hash).toBe("#work-item/w-5/back=issues");
  });

  it("Given #issues When a search is typed Then the hash holds it and no history entry is added", async () => {
    // Given
    await openIssues("#issues");
    const entries = window.history.length;

    // When
    fireEvent.change(screen.getByTestId("issues-search"), { target: { value: "snap" } });

    // Then
    expect([window.location.hash, window.history.length]).toEqual(["#issues/q=snap", entries]);
  });

  it("Given a title that looks like markup When listed Then it shows as text and creates no element", async () => {
    // When
    await openIssues("#issues", [item("w-9", { title: "<img src=x onerror=alert(1)> **bold**" })]);

    // Then
    expect((await screen.findByTestId("issue-row-core-w-9")).textContent).toContain("<img src=x onerror=alert(1)> **bold**");
    expect(document.querySelector("img")).toBeNull();
  });
});
