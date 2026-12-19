import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { createSnapshotApi } from "./fixtures/workItemsStreams";
import { App } from "./App";
import type { StreamFactory } from "./lib/feed";
import { strictFetch, type RouteTable } from "./lib/strictFetch";
import type { FactoryMapResponse, FactoryWire, MapStationWire, WorkItemDetailResponse, WorkItemsResponse, WorkItemWire } from "./types";

afterEach(() => {
  cleanup();
  window.location.hash = "";
  localStorage.clear();
});

const silentStreams: StreamFactory = () => ({ onopen: null, onmessage: null, onerror: null, close: () => {} });

const floor = (key: string, letter: string, stations: string[]): FactoryWire => ({
  key, name: key, letter, color: "#f80", stations: stations.map((name) => ({ name, kind: "agent" })), pendingEdits: [],
});
const FLOORS = [floor("core", "C", ["build", "review"]), floor("minimal", "M", ["build"])];

const item = (id: string, factory: string, patch: Partial<WorkItemWire> = {}): WorkItemWire => ({
  id, issue: Number(id.slice(2)), title: `Item ${id}`, repo: "acme/billing-api", factory, station: "build", status: "running", startedAt: "2026-12-01T11:00:00Z", ...patch,
});

const TITLE_118 = "Prorate seat changes mid-cycle";

const WORLD: WorkItemWire[] = [
  item("C-118", "core", { title: TITLE_118, station: "review" }),
  item("C-39", "core", { title: "Snap guides between frames", repo: "acme/layout-studio" }),
  item("M-7", "minimal", { title: "Minimal work" }),
];

const detail = (wire: WorkItemWire): WorkItemDetailResponse => ({
  ...wire,
  agentNumber: 1,
  seq: 1,
  waitingOnSpawns: 0,
  run: { provider: "claude", startedAt: wire.startedAt, elapsedSeconds: 60, entries: [] },
  agents: [{ station: wire.station, number: 1, status: wire.status === "needs-input" ? "waiting" : wire.status, startedAt: wire.startedAt, provider: "claude" }],
});

const station = (name: string): MapStationWire => ({ name, title: name[0]!.toUpperCase() + name.slice(1), kind: "agent", spawned: 0 });

const map = (f: FactoryWire): FactoryMapResponse => ({
  key: f.key,
  name: f.name,
  letter: f.letter,
  color: f.color,
  stations: f.stations.map((s) => station(s.name)),
  edges: f.stations.map((s, i) => ({ from: s.name, to: f.stations[i + 1]?.name ?? "end", kind: "next" })),
  workItems: WORLD.filter((w) => w.factory === f.key),
});

async function mountWorld() {
  const list: WorkItemsResponse = { items: WORLD, repos: ["acme/billing-api"], factoryLabel: "factory:core", triggerLabel: "ready", github: { ok: true } };
  const routes: RouteTable = {
    "GET /api/session": { status: 204 },
    "GET /api/work-items": { status: 200, body: list },
    "GET /api/factories": { status: 200, body: FLOORS },
  };
  for (const wire of WORLD) routes[`GET /api/work-items/${wire.id}`] = { status: 200, body: detail(wire) };
  for (const f of FLOORS) routes[`GET /api/factories/${f.key}/map`] = { status: 200, body: map(f) };
  render(<App api={createSnapshotApi(strictFetch(routes), silentStreams)} />);
  await screen.findByTestId("inbox-tile");
  await shown();
}

// The page the hash names has its content.
async function shown() {
  const hash = window.location.hash;
  if (hash.startsWith("#work-item")) await waitFor(() => expect(document.querySelector(".ticket-head-title")).not.toBeNull());
  else if (hash.startsWith("#overview/factory=")) await screen.findByTestId("fe-map");
  else if (hash.startsWith("#overview")) await screen.findByTestId("building");
  else if (hash.startsWith("#issues")) await screen.findByTestId("page-issues");
}

const navigate = async (hash: string) => {
  act(() => {
    window.location.hash = hash;
  });
  await shown();
};

// jsdom does not follow a clicked link, so the test follows its href as the browser would.
const follow = async (testId: string) => {
  const link = screen.getByTestId(testId);
  fireEvent.click(link);
  await navigate(link.getAttribute("href")!);
};

// A building card's row is a button that writes the work item's hash itself.
const openRow = async (testId: string) => {
  fireEvent.click(screen.getByTestId(testId));
  await shown();
};

const click = async (testId: string) => {
  fireEvent.click(screen.getByTestId(testId));
  await shown();
};

const opened = (heading: string) => document.querySelector(".ticket-head-title")?.textContent === heading;
const crumbs = () => [...screen.getByTestId("breadcrumb").querySelectorAll("[data-testid^='crumb-']")];
const barText = () => crumbs().map((crumb) => crumb.textContent).join(" › ");
const currentNavRows = () => document.querySelectorAll('.nav-row[aria-current="true"], .inbox-tile[aria-current="true"]').length;

describe("the floors", () => {
  describe("the building on #overview", () => {
    it("Given two factories from the API When #overview opens Then the building draws a floor group for each", async () => {
      // Given
      window.location.hash = "#overview";

      // When
      await mountWorld();

      // Then
      expect([screen.queryByTestId("floor-core"), screen.queryByTestId("floor-minimal")].map((g) => g !== null)).toEqual([true, true]);
    });

    it("Given two factories from the API When #overview/factory=core opens Then core's map shows and no building does", async () => {
      // Given
      window.location.hash = "#overview/factory=core";

      // When
      await mountWorld();

      // Then
      expect(screen.getByTestId("page-bar").textContent).toBe("core");
      expect(screen.queryByTestId("building")).toBeNull();
    });
  });

  describe("tickets opened from the building and floors", () => {
    const zoomBuildingTo150 = () => {
      for (let i = 0; i < 5; i++) fireEvent.click(screen.getByTestId("zoom-plus"));
    };
    const open118FromBuilding = async () => {
      fireEvent.mouseEnter(screen.getByTestId("floor-station-core-review"));
      await openRow("station-row-C-118");
    };

    it("Given the building with the pointer on core's review When station-row-C-118 is clicked Then the hash names the building, no nav row is current and the breadcrumb reads Factory Overview › C-118", async () => {
      // Given
      window.location.hash = "#overview";
      await mountWorld();
      fireEvent.mouseEnter(screen.getByTestId("floor-station-core-review"));

      // When
      await openRow("station-row-C-118");

      // Then
      expect(window.location.hash).toBe("#work-item/C-118/back=building");
      expect(currentNavRows()).toBe(0);
      expect(barText()).toBe(`Factory Overview › C-118 ${TITLE_118}`);
    });

    it("Given the building at 150% and #118 opened from it When the Factory Overview crumb is clicked Then the hash is #overview/zoom=150 and the zoom reads 150%", async () => {
      // Given
      window.location.hash = "#overview";
      await mountWorld();
      zoomBuildingTo150();
      await open118FromBuilding();
      expect(opened(`C-118 ${TITLE_118}`)).toBe(true);

      // When
      await click("crumb-overview");

      // Then
      expect(window.location.hash).toBe("#overview/zoom=150");
      expect(screen.getByTestId("building")).toBeTruthy();
      expect(screen.getByTestId("zoom-value").textContent).toBe("150%");
    });

    const dragBuilding = (dx: number, dy: number) => {
      fireEvent.mouseDown(screen.getByTestId("canvas"), { button: 0, clientX: 100, clientY: 100 });
      fireEvent.mouseMove(window, { clientX: 100 + dx, clientY: 100 + dy });
      fireEvent.mouseUp(window, { clientX: 100 + dx, clientY: 100 + dy });
    };
    // A real click: pressed and released in place, so it is not taken for the end of the drag before it.
    const press = async (testId: string) => {
      const target = screen.getByTestId(testId);
      fireEvent.mouseDown(target, { button: 0 });
      fireEvent.mouseUp(target);
      await click(testId);
    };

    it("Given the building at 150% dragged by (40, -25) and #118 opened from it When the Factory Overview crumb is clicked Then the building is where it was dragged", async () => {
      // Given the building zoomed to 150%, dragged, and #118 opened from its card
      window.location.hash = "#overview";
      await mountWorld();
      zoomBuildingTo150();
      dragBuilding(40, -25);
      fireEvent.mouseEnter(screen.getByTestId("floor-station-core-review"));
      await press("station-row-C-118");

      // When the Factory Overview crumb is clicked
      await click("crumb-overview");

      // Then the building is at 150% and moved by the drag
      expect(screen.getByTestId("zoom-value").textContent).toBe("150%");
      expect(screen.getByTestId("building").style.transform).toContain("translate(40px, -25px)");
    });

    it("Given the building at 150% dragged, core opened from it and #118 from core When crumb-overview is clicked Then the building is where it was dragged", async () => {
      // Given the building zoomed to 150% and dragged, core opened from it and #118 from core's map
      window.location.hash = "#overview";
      await mountWorld();
      zoomBuildingTo150();
      dragBuilding(40, -25);
      await press("floor-core");
      await follow("chip-C-118");

      // When the Factory Overview crumb is clicked
      await click("crumb-overview");

      // Then the building is at 150% and moved by the drag
      expect(screen.getByTestId("zoom-value").textContent).toBe("150%");
      expect(screen.getByTestId("building").style.transform).toContain("translate(40px, -25px)");
    });

    it("Given the building at 150% dragged and the Issues page opened When the sidebar's Overview row is clicked Then the building starts fitted", async () => {
      // Given the building zoomed and dragged, then left for the Issues page
      window.location.hash = "#overview";
      await mountWorld();
      zoomBuildingTo150();
      dragBuilding(40, -25);
      await navigate("#issues");

      // When the Overview is opened afresh
      await navigate("#overview");

      // Then the building is fitted, not where it was dragged
      expect(screen.getByTestId("zoom-value").textContent).toBe("100%");
      expect(screen.getByTestId("building").style.transform).not.toContain("translate(40px, -25px)");
    });

    it("Given #39 opened from core's build card on the building and closed with Escape When history goes back to #work-item/39/back=building Then #39 opens with the breadcrumb Factory Overview › C-39", async () => {
      // Given
      window.location.hash = "#overview";
      await mountWorld();
      fireEvent.mouseEnter(screen.getByTestId("floor-station-core-build"));
      await openRow("station-row-C-39");
      fireEvent.keyDown(document.body, { key: "Escape" });
      await shown();
      expect(window.location.hash).toBe("#overview");

      // When
      await navigate("#work-item/C-39/back=building");

      // Then
      expect(barText()).toBe("Factory Overview › C-39 Snap guides between frames");
    });

    it("Given the route #work-item/118/back=building When the Factory Overview crumb is clicked Then the building shows at 100% and the hash is #overview", async () => {
      // Given
      window.location.hash = "#work-item/C-118/back=building";
      await mountWorld();

      // When
      await click("crumb-overview");

      // Then
      expect(window.location.hash).toBe("#overview");
      expect(screen.getByTestId("zoom-value").textContent).toBe("100%");
    });

    it("Given core's map When chip-118 is clicked Then the hash names the floor, no nav row is current and the breadcrumb reads Factory Overview › core floor › C-118", async () => {
      // Given
      window.location.hash = "#overview/factory=core";
      await mountWorld();

      // When
      await follow("chip-C-118");

      // Then
      expect(window.location.hash).toBe("#work-item/C-118/back=floor");
      expect(currentNavRows()).toBe(0);
      await waitFor(() => expect(barText()).toBe(`Factory Overview › core floor › C-118 ${TITLE_118}`));
    });

    it("Given core's map When chip-118 is clicked Then the breadcrumb's first crumb is Factory Overview, not Work items", async () => {
      // Given
      window.location.hash = "#overview/factory=core";
      await mountWorld();

      // When
      await follow("chip-C-118");

      // Then
      expect(crumbs()[0]?.textContent).toBe("Factory Overview");
    });

    const open118FromSearch = async () => {
      fireEvent.change(screen.getByTestId("search-input"), { target: { value: "#118" } });
      fireEvent.click(await screen.findByTestId("search-result-C-118"));
      await shown();
    };

    it("Given core's map When #118 is opened from the sidebar search Then the hash names Work items and the breadcrumb leaves out the floor", async () => {
      // Given
      window.location.hash = "#overview/factory=core";
      await mountWorld();

      // When
      await open118FromSearch();

      // Then
      expect(window.location.hash).toBe("#work-item/C-118/back=issues");
      expect(barText()).toBe(`Work items › C-118 ${TITLE_118}`);
    });

    it("Given the building When #118 is opened from the sidebar search Then the breadcrumb starts at Work items, not Factory Overview", async () => {
      // Given
      window.location.hash = "#overview";
      await mountWorld();

      // When
      await open118FromSearch();

      // Then
      expect(barText()).toBe(`Work items › C-118 ${TITLE_118}`);
    });

    it("Given #118 opened from the sidebar search on core's map When Esc is pressed Then the Work items page shows at #issues", async () => {
      // Given
      window.location.hash = "#overview/factory=core";
      await mountWorld();
      await open118FromSearch();
      (document.activeElement as HTMLElement | null)?.blur();

      // When
      fireEvent.keyDown(document, { key: "Escape" });
      await shown();

      // Then
      expect(window.location.hash).toBe("#issues");
      expect(screen.getByTestId("page-issues")).toBeTruthy();
    });

    it("Given #118 opened from core's map When the core floor crumb is clicked Then core's map shows and the hash names core", async () => {
      // Given
      window.location.hash = "#overview/factory=core";
      await mountWorld();
      await follow("chip-C-118");
      await waitFor(() => expect(screen.getByTestId("crumb-factory").textContent).toBe("core floor"));

      // When
      await click("crumb-factory");

      // Then
      expect(window.location.hash).toBe("#overview/factory=core");
      expect(screen.getByTestId("fe-map")).toBeTruthy();
      expect(screen.getByTestId("chip-C-118")).toBeTruthy();
    });

    it("Given the building at 150%, core opened from it and #118 from core When crumb-overview is clicked Then the building shows at 150%", async () => {
      // Given
      window.location.hash = "#overview";
      await mountWorld();
      zoomBuildingTo150();
      await click("floor-core");
      await follow("chip-C-118");

      // When
      await click("crumb-overview");

      // Then
      expect(window.location.hash).toBe("#overview/zoom=150");
      expect(screen.getByTestId("building")).toBeTruthy();
      expect(screen.getByTestId("zoom-value").textContent).toBe("150%");
    });

    it("Given the route #work-item/118/back=floor When the core floor crumb is clicked Then the map of #118's floor core opens", async () => {
      // Given
      window.location.hash = "#work-item/C-118/back=floor";
      await mountWorld();
      await waitFor(() => expect(screen.getByTestId("crumb-factory").textContent).toBe("core floor"));

      // When
      await click("crumb-factory");

      // Then
      expect(window.location.hash).toBe("#overview/factory=core");
      expect(screen.getByTestId("fe-map")).toBeTruthy();
    });

    it("Given Go's older address #work-item/118/back=overview/factory=core When it opens Then the breadcrumb reads Factory Overview › core floor › C-118", async () => {
      // Given
      window.location.hash = "#work-item/C-118/back=overview/factory=core";

      // When
      await mountWorld();

      // Then
      await waitFor(() => expect(barText()).toBe(`Factory Overview › core floor › C-118 ${TITLE_118}`));
    });

    it("Given an address with an unknown back= value When it opens Then the work item shows with the breadcrumb Work items › C-118", async () => {
      // Given
      window.location.hash = "#work-item/C-118/back=nowhere";

      // When
      await mountWorld();

      // Then
      expect(opened(`C-118 ${TITLE_118}`)).toBe(true);
      expect(barText()).toBe(`Work items › C-118 ${TITLE_118}`);
    });

    const open118FromFloor = async () => {
      window.location.hash = "#overview/factory=core";
      await mountWorld();
      await follow("chip-C-118");
    };

    it("Given #118 opened from core's chip When its breadcrumb shows Then no back chevron, Esc hint or back bar is drawn", async () => {
      // Given
      window.location.hash = "#overview/factory=core";
      await mountWorld();

      // When
      await follow("chip-C-118");

      // Then
      const bar = screen.getByTestId("breadcrumb");
      expect(document.querySelector(".back-bar")).toBeNull();
      expect(bar.querySelector("kbd")).toBeNull();
      expect(bar.textContent).not.toContain("‹");
    });

    it("Given #118 opened from core's chip When the Factory Overview crumb is clicked Then the building shows and the hash is #overview", async () => {
      // Given
      await open118FromFloor();

      // When
      await click("crumb-overview");

      // Then
      expect(window.location.hash).toBe("#overview");
      expect(screen.getByTestId("building")).toBeTruthy();
    });

    it("Given #118 opened from core's chip When the last crumb is clicked Then the ticket and the hash stay as they were", async () => {
      // Given
      await open118FromFloor();

      // When
      fireEvent.click(screen.getByTestId("crumb-current"));
      await shown();

      // Then
      expect(window.location.hash).toBe("#work-item/C-118/back=floor");
      expect(opened(`C-118 ${TITLE_118}`)).toBe(true);
    });
  });
});
