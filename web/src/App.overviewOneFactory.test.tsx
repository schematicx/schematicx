import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { createSnapshotApi } from "./fixtures/workItemsStreams";
import { App } from "./App";
import type { StreamFactory } from "./lib/feed";
import { strictFetch, type RouteTable } from "./lib/strictFetch";
import type { FactoryMapResponse, FactoryWire, WorkItemsResponse, WorkItemWire } from "./types";

afterEach(() => {
  cleanup();
  window.location.hash = "";
  localStorage.clear();
});

const silentStreams: StreamFactory = () => ({ onopen: null, onmessage: null, onerror: null, close: () => {} });

const CORE: FactoryWire = {
  key: "core", name: "core", letter: "C", color: "#f80", stations: [{ name: "build", kind: "agent" }, { name: "review", kind: "agent" }], pendingEdits: [],
};

const WORLD: WorkItemWire[] = [
  { id: "C-118", issue: 118, title: "Prorate seat changes mid-cycle", repo: "acme/billing-api", factory: "core", station: "review", status: "running", startedAt: "2026-12-01T11:00:00Z" },
];

const coreMap: FactoryMapResponse = {
  key: CORE.key,
  name: CORE.name,
  letter: CORE.letter,
  color: CORE.color,
  stations: [
    { name: "build", title: "Build", kind: "agent", spawned: 0 },
    { name: "review", title: "Review", kind: "agent", spawned: 0 },
  ],
  edges: [
    { from: "build", to: "review", kind: "next" },
    { from: "review", to: "end", kind: "next" },
  ],
  workItems: WORLD,
};

async function mount(factories: FactoryWire[]) {
  const list: WorkItemsResponse = { items: factories.length ? WORLD : [], repos: ["acme/billing-api"], factoryLabel: "factory:core", triggerLabel: "ready", github: { ok: true } };
  const routes: RouteTable = {
    "GET /api/session": { status: 204 },
    "GET /api/work-items": { status: 200, body: list },
    "GET /api/factories": { status: 200, body: factories },
    "GET /api/factories/core/map": { status: 200, body: coreMap },
    "GET /api/factories/nope/map": { status: 404, body: { error: "no such factory" } },
  };
  render(<App api={createSnapshotApi(strictFetch(routes), silentStreams)} />);
  await screen.findByTestId("inbox-tile");
}

const floorGroups = () => [...screen.getByTestId("building").querySelectorAll("[data-testid^='floor-']")].filter((el) => el.classList.contains("bld-floor"));

describe("#overview with one factory", () => {
  it("Given one factory from the API When #overview opens Then the building shows with exactly one floor", async () => {
    // Given
    window.location.hash = "#overview";

    // When
    await mount([CORE]);

    // Then
    await screen.findByTestId("building");
    expect(floorGroups().map((el) => el.getAttribute("data-testid"))).toEqual(["floor-core"]);
  });

  it("Given the building with one factory When its floor is clicked Then the hash names that factory and its map shows", async () => {
    // Given
    window.location.hash = "#overview";
    await mount([CORE]);
    await screen.findByTestId("building");

    // When
    fireEvent.click(screen.getByTestId("floor-core"));

    // Then
    await screen.findByTestId("fe-map");
    expect([window.location.hash, screen.getByTestId("crumb-floor").textContent]).toEqual(["#overview/factory=core", "core floor"]);
  });

  it("Given the one factory's map When the Factory Overview crumb is clicked Then the hash is #overview and the building shows", async () => {
    // Given
    window.location.hash = "#overview/factory=core";
    await mount([CORE]);
    await screen.findByTestId("fe-map");

    // When
    fireEvent.click(screen.getByTestId("crumb-overview"));

    // Then
    await screen.findByTestId("building");
    expect(window.location.hash).toBe("#overview");
  });

  it("Given one factory When #overview/factory=nope opens Then it shows No such factory and no building", async () => {
    // Given
    window.location.hash = "#overview";
    await mount([CORE]);
    await screen.findByTestId("building");

    // When
    act(() => {
      window.location.hash = "#overview/factory=nope";
    });

    // Then
    await screen.findByText("No such factory");
    expect(screen.queryByTestId("building")).toBeNull();
  });
});

describe("#overview with no factories", () => {
  it("Given no factories from the API When #overview opens Then it shows No factories yet and no building", async () => {
    // Given
    window.location.hash = "#overview";

    // When
    await mount([]);

    // Then
    await screen.findByText("No factories yet");
    expect(screen.queryByTestId("building")).toBeNull();
  });
});
