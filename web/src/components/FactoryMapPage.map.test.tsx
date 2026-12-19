import { act, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { POLL_INTERVAL_MS } from "../App";
import type { FactoryMapResponse } from "../types";
import { FACTORIES, FULL, WAITING, mount, mountApp, mountMap, setupMap, station, withWorkItems, workItem } from "./FactoryMapPage.testkit";

setupMap();

const MINIMAL: FactoryMapResponse = {
  ...FULL,
  key: "minimal",
  name: "Minimal",
  stations: [{ name: "answer", title: "Answer", kind: "agent", startsOn: { label: "ready" }, spawned: 0 }],
  edges: [{ from: "answer", to: "end", kind: "next" }],
  workItems: [],
};
const path = (edge: string) => document.querySelector(`svg.edges path[data-edge='${edge}']`)!;

describe("Factory map page", () => {
  it("Given three open work items When the map renders Then the pill reads Live · 3 open", async () => {
    // Given
    const body = withWorkItems(workItem("w-1", "triage", "running"), workItem("w-2", "build", "failed"), workItem("w-3", "build", "needs-input"));

    // When
    await mount(body);

    // Then
    expect(screen.getByTestId("live-pill").textContent).toBe("Live · 3 open");
  });

  it("Given the minimal factory with no open work items When the map renders Then the pill reads Live · 0 open and the cards are still drawn", async () => {
    // Given
    const body = MINIMAL;

    // When
    await mount(body);

    // Then
    expect(screen.getByTestId("live-pill").textContent).toBe("Live · 0 open");
    expect([...document.querySelectorAll("[data-testid^='station-']")].map((c) => c.getAttribute("data-testid"))).toEqual(["station-answer", "station-end"]);
  });

  it("Given the full factory When the map renders Then each station is a card with its title and next lines carry outcome labels", async () => {
    // Given
    const body = FULL;

    // When
    await mount(body);

    // Then
    expect(station("triage").textContent).toContain("Triage");
    expect(station("end").textContent).toContain("End");
    expect(screen.getByTestId("edge-label-merged").textContent).toBe("merged");
    expect(document.querySelectorAll("svg.edges path[data-edge]").length).toBe(7);
  });

  it("Given Build spawns Implement When the map renders Then that arrow is dashed and has no label, and a next arrow is solid", async () => {
    // Given
    const body = FULL;

    // When
    await mount(body);

    // Then
    expect(path("build>implement").getAttribute("stroke-dasharray")).toBeTruthy();
    expect(path("build>review").getAttribute("stroke-dasharray")).toBeNull();
    expect(document.querySelectorAll(".edge-label").length).toBe(4);
  });

  it("Given a wait station and an agent station When the map renders Then only the wait station has a meta line naming what it waits for", async () => {
    // Given
    const body = WAITING;

    // When
    await mount(body);

    // Then
    expect(station("spec_review").querySelector(".station-meta")!.textContent).toBe("waits for spec_pr_approved");
    expect(station("spec").querySelector(".station-meta")).toBeNull();
  });

  it("Given Implement has two spawned agents and no work items When the map renders Then its card reads 2 spawned with the running outline", async () => {
    // Given
    const body = { ...FULL, stations: FULL.stations.map((s) => (s.name === "implement" ? { ...s, spawned: 2 } : s)) };

    // When
    await mount(body);

    // Then
    expect(station("implement").querySelector(".station-meta")!.textContent).toBe("2 spawned");
    expect(station("implement").classList.contains("run")).toBe(true);
    expect(station("implement").classList.contains("breathe")).toBe(true);
  });

  it("Given three open work items at Build When the map renders Then two chips show their references and +1 shows", async () => {
    // Given
    const body = withWorkItems(workItem("w-1", "build", "running", 11), workItem("w-2", "build", "failed", 12), workItem("w-3", "build", "failed", 13));

    // When
    await mount(body);

    // Then
    expect(station("build").querySelectorAll("[data-testid^='chip-w-']").length).toBe(2);
    expect(screen.getByTestId("chip-w-1").textContent).toBe("w-1");
    expect(screen.getByTestId("chip-more-build").textContent).toBe("+1");
  });

  it("Given a work item at a wait station When the map renders Then its card shows both the meta line and the chip", async () => {
    // Given
    const body = { ...WAITING, workItems: [workItem("w-1", "spec_review", "needs-input")] };

    // When
    await mount(body);

    // Then
    expect(station("spec_review").querySelector(".station-meta")!.textContent).toBe("waits for spec_pr_approved");
    expect(station("spec_review").querySelector("[data-testid='chip-w-1']")).not.toBeNull();
  });

  it("Given two open work items at a station When the map renders Then there is no +n chip", async () => {
    // Given
    const body = withWorkItems(workItem("w-1", "build", "running"), workItem("w-2", "build", "failed"));

    // When
    await mount(body);

    // Then
    expect(station("build").querySelectorAll("[data-testid^='chip-w-']").length).toBe(2);
    expect(screen.queryByTestId("chip-more-build")).toBeNull();
  });

  it("Given a work item a schedule made When the map renders Then its chip reads its id", async () => {
    // Given
    const body = withWorkItems({ ...workItem("w-16", "triage", "running", 0), scheduledBy: "sweep" });

    // When
    await mount(body);

    // Then
    expect(screen.getByTestId("chip-w-16").textContent).toBe("w-16");
  });

  it.each([
    ["running", "run", true],
    ["needs-input", "need", false],
    ["failed", "fail", false],
  ] as const)("Given a %s work item at a station When the map renders Then the card has the %s outline, breathing: %s", async (status, outline, breathing) => {
    // Given
    const body = withWorkItems(workItem("w-1", "review", status));

    // When
    await mount(body);

    // Then
    expect(station("review").classList.contains(outline)).toBe(true);
    expect(station("review").classList.contains("breathe")).toBe(breathing);
  });

  it("Given a running and a failed work item at a station When the map renders Then the running outline wins", async () => {
    // Given
    const body = withWorkItems(workItem("w-1", "review", "failed"), workItem("w-2", "review", "running"));

    // When
    await mount(body);

    // Then
    expect(station("review").classList.contains("run")).toBe(true);
    expect(station("review").classList.contains("fail")).toBe(false);
  });

  it("Given a failed and a needs-input work item at a station When the map renders Then the failed outline wins", async () => {
    // Given
    const body = withWorkItems(workItem("w-1", "review", "needs-input"), workItem("w-2", "review", "failed"));

    // When
    await mount(body);

    // Then
    expect(station("review").classList.contains("fail")).toBe(true);
    expect(station("review").classList.contains("need")).toBe(false);
  });

  it("Given a station with no work items When the map renders Then it has no outline class", async () => {
    // Given
    const body = withWorkItems(workItem("w-1", "review", "running"));

    // When
    await mount(body);

    // Then
    expect(station("merge").className).toBe("station");
  });

  it("Given an open map When a new work item opens on the server Then its chip shows after POLL_INTERVAL_MS", async () => {
    // Given
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"], shouldAdvanceTime: true });
    let opened = false;
    mountMap("#overview/factory=full", {
      "GET /api/factories/full/map": () => ({ status: 200, body: opened ? withWorkItems(workItem("w-1", "triage", "running")) : FULL }),
    });
    await screen.findByTestId("fe-map");

    // When
    opened = true;
    await act(() => vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS));

    // Then
    expect(await screen.findByTestId("chip-w-1")).toBeTruthy();
  });
});

describe("Overview route", () => {
  const routes = {
    "GET /api/factories": { status: 200, body: FACTORIES },
    "GET /api/factories/full/map": { status: 200, body: FULL },
    "GET /api/factories/minimal/map": { status: 200, body: MINIMAL },
    "GET /api/factories/nope/map": { status: 404, body: { error: "no such factory" } },
    "GET /api/work-items": { status: 200, body: { items: [], repos: [], factoryLabel: "factory:core", triggerLabel: "ready", github: { ok: true } } },
  };

  it("Given factories full and minimal When #overview/factory=full opens Then the old floor page shows full's map", async () => {
    // Given
    const hash = "#overview/factory=full";

    // When
    mountApp(hash, routes);

    // Then
    await screen.findByTestId("fe-map");
    expect(screen.getByTestId("breadcrumb").textContent).toBe("Factory Overview›Full floor");
    expect(station("triage")).toBeTruthy();
  });

  it("Given factories full and minimal When #overview/factory=minimal opens Then the old floor page shows minimal's map", async () => {
    // Given
    const hash = "#overview/factory=minimal";

    // When
    mountApp(hash, routes);

    // Then
    await screen.findByTestId("fe-map");
    expect(screen.getByTestId("breadcrumb").textContent).toBe("Factory Overview›Minimal floor");
    expect(station("answer")).toBeTruthy();
  });

  it("Given no factory with key nope When #overview/factory=nope opens Then it says No such factory with a link to #overview", async () => {
    // Given
    const hash = "#overview/factory=nope";

    // When
    mountApp(hash, routes);

    // Then
    expect((await screen.findByTestId("factory-not-found")).textContent).toContain("No such factory");
    expect(screen.getByTestId("factory-back").getAttribute("href")).toBe("#overview");
  });

  it("Given the app When #overview opens Then the Overview sidebar row is selected and Work items is not", async () => {
    // Given
    const hash = "#overview";

    // When
    mountApp(hash, routes);

    // Then
    await screen.findByTestId("building");
    expect(screen.getByTestId("nav-overview").getAttribute("aria-current")).toBe("true");
    expect(screen.getByTestId("nav-issues").getAttribute("aria-current")).toBe("false");
  });
});
