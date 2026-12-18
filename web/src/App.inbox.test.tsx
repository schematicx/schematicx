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

const CORE: FactoryWire = { key: "core", name: "Core", letter: "C", color: "#f80", stations: [{ name: "build", kind: "agent" }], pendingEdits: [] };

// Renders App on `hash` over a server whose work items list holds `items`, and waits for the sidebar.
async function open(hash: string, items: WorkItemWire[]) {
  window.location.hash = hash;
  const list: WorkItemsResponse = { items, repos: ["acme/app"], factoryLabel: "factory:core", triggerLabel: "ready", github: { ok: true } };
  const routes = {
    "GET /api/session": { status: 204 },
    "GET /api/work-items": { status: 200, body: list },
    "GET /api/factories": { status: 200, body: [CORE] },
  };
  render(<App api={createApi(strictFetch(routes), silentStreams)} />);
  await screen.findByTestId("inbox-tile");
}

describe("the Inbox", () => {
  it("Given one failed and one needs-input work item among running ones When the Inbox tile is clicked Then #inbox lists those two", async () => {
    // Given
    const items = [item("C-1", { status: "failed" }), item("C-2", { status: "needs-input" }), item("C-3"), item("C-4", { status: "done" })];
    await open("#work-items", items);
    expect((await screen.findByTestId("inbox-tile-count")).textContent).toBe("2");

    // When
    fireEvent.click(screen.getByTestId("inbox-tile"));

    // Then
    await screen.findByTestId("page-inbox");
    expect(screen.queryAllByTestId(/^inbox-row-/).map((row) => row.dataset.testid).sort()).toEqual(["inbox-row-C-1", "inbox-row-C-2"]);
    expect(window.location.hash).toBe("#inbox");
  });

  it("Given no work item waiting for the person When #inbox opens Then the tile has no count and the page says nothing is waiting", async () => {
    // Given
    const items = [item("C-3"), item("C-4", { status: "done" })];

    // When
    await open("#inbox", items);

    // Then
    expect((await screen.findByTestId("inbox-empty")).textContent).toBe("Nothing waiting for you.");
    await waitFor(() => expect(screen.queryByTestId("inbox-tile-count")).toBeNull());
  });
});
