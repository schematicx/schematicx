import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { App } from "./App";
import { createSnapshotApi } from "./fixtures/workItemsStreams";
import { strictFetch, type Answer, type RouteTable } from "./lib/strictFetch";
import { POLL_INTERVAL_MS } from "./lib/useAnswer";
import type { FactoryMapResponse, FactoryWire, MapStationWire } from "./types";

const agent = (name: string, title: string, patch: Partial<MapStationWire> = {}): MapStationWire => ({ name, title, kind: "agent", spawned: 0, ...patch });

// The map of a factory shaped as examples/full: Triage starts work, Build spawns Implement, Merge ends it.
const FULL: FactoryMapResponse = {
  key: "full",
  name: "Full",
  letter: "F",
  color: "oklch(0.66 0.08 160)",
  stations: [agent("build", "Build"), agent("implement", "Implement"), agent("merge", "Merge"), agent("review", "Review"), agent("triage", "Triage", { startsOn: { label: "factory:ready" } })],
  edges: [
    { from: "build", to: "review", kind: "next" },
    { from: "build", to: "implement", kind: "spawn" },
    { from: "merge", to: "build", outcome: "conflict", kind: "next" },
    { from: "merge", to: "end", outcome: "merged", kind: "next" },
    { from: "review", to: "build", outcome: "changes", kind: "next" },
    { from: "review", to: "merge", outcome: "pass", kind: "next" },
    { from: "triage", to: "build", kind: "next" },
  ],
  workItems: [],
};

const FACTORIES: FactoryWire[] = [
  { key: "full", name: "Full", letter: "F", color: "oklch(0.66 0.08 160)", stations: [{ name: "triage", kind: "agent" }, { name: "build", kind: "agent" }, { name: "review", kind: "agent" }, { name: "merge", kind: "agent" }], pendingEdits: [] },
  { key: "minimal", name: "Minimal", letter: "M", color: "oklch(0.68 0.12 230)", stations: [{ name: "build", kind: "agent" }], pendingEdits: [] },
];

const NO_WORK_ITEMS: Answer = { status: 200, body: { items: [], repos: [], factoryLabel: "factory:full", triggerLabel: "ready", github: { ok: true } } };

function mountApp(hash: string, routes: RouteTable) {
  window.location.hash = hash;
  render(<App api={createSnapshotApi(strictFetch({ "GET /api/session": { status: 204 }, "GET /api/work-items": NO_WORK_ITEMS, ...routes }))} />);
}

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  window.location.hash = "";
});

const NO_LAYOUT = { status: 200, body: { pos: {}, lines: {} } };

function serve(map: () => FactoryMapResponse) {
  return {
    "GET /api/factories": { status: 200, body: FACTORIES },
    "GET /api/factories/full/map": () => ({ status: 200, body: map() }),
    "GET /api/factories/full/layout": NO_LAYOUT,
  };
}

const navigate = (hash: string) =>
  act(() => {
    window.location.hash = hash;
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });

describe("a floor's map following the app's navigation", () => {
  it("Given Full's floor at 80% with Review's panel open When the hash moves to the bare floor Then the panel closes and the zoom is 100%", async () => {
    // Given
    mountApp("#overview/factory=full/zoom=80/station=review", serve(() => FULL));
    await screen.findByTestId("station-panel");

    // When
    await navigate("#overview/factory=full");

    // Then
    await waitFor(() => expect(screen.queryByTestId("station-panel")).toBeNull());
    expect(screen.getByTestId("zoom-value").textContent).toBe("100%");
  });

  it("Given Full's floor with no panel When the hash moves to Triage's panel at 80% Then Triage's panel opens at 80%", async () => {
    // Given
    mountApp("#overview/factory=full", serve(() => FULL));
    await screen.findByTestId("station-triage");

    // When
    await navigate("#overview/factory=full/zoom=80/station=triage");

    // Then
    const panel = await screen.findByTestId("station-panel");
    expect([panel.querySelector(".panel-name")?.textContent, screen.getByTestId("zoom-value").textContent]).toEqual(["Triage", "80%"]);
  });

  it("Given Full's open floor When the server's map gains a Docs station Then its card shows after POLL_INTERVAL_MS", async () => {
    // Given
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
    let added = false;
    const withDocs: FactoryMapResponse = {
      ...FULL,
      stations: [...FULL.stations, { name: "docs", title: "Docs", kind: "agent", spawned: 0 }],
      edges: [...FULL.edges, { from: "merge", to: "docs", outcome: "docs", kind: "next" }],
    };
    mountApp("#overview/factory=full", serve(() => (added ? withDocs : FULL)));
    await screen.findByTestId("station-triage");

    // When
    added = true;
    await act(() => vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS));

    // Then
    expect(await screen.findByTestId("station-docs")).toBeTruthy();
  });
});
