import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { App } from "../App";
import { fakeApi } from "../fixtures/fakeApi";
import { parseRoute } from "../router";
import type { FactoryMapResponse } from "../types";
import { FACTORIES, FULL, mountApp, setupMap } from "./FactoryMapPage.testkit";

setupMap();

function renderFixtures(hash: string) {
  window.location.hash = hash;
  render(<App api={fakeApi(parseRoute(hash))} />);
}

const blocksOf = (key: string) => within(screen.getByTestId(`floor-${key}`)).queryAllByTestId(/^floor-block-/);

const WAITING_ONLY: FactoryMapResponse = {
  ...FULL,
  key: "minimal",
  name: "Minimal",
  stations: [{ name: "approval", title: "Approval", kind: "wait", waitsFor: "pr_approved", spawned: 0 }],
  edges: [{ from: "approval", to: "end", kind: "next" }],
};

describe("Building", () => {
  it("Given the fixtures When #overview opens Then its top bar is the old client's: Factory / Factory Overview", async () => {
    // Given
    const hash = "#overview";

    // When
    renderFixtures(hash);

    // Then
    expect((await screen.findByTestId("breadcrumb")).textContent).toBe("Factory / Factory Overview");
  });

  it("Given the fixtures' full and minimal factories When #overview opens Then the building shows both floors with a block per agent station and no map", async () => {
    // Given
    const hash = "#overview";

    // When
    renderFixtures(hash);

    // Then
    expect(await screen.findByTestId("building")).toBeTruthy();
    expect(blocksOf("full").map((b) => b.getAttribute("data-testid"))).toEqual([
      "floor-block-full-build",
      "floor-block-full-implement",
      "floor-block-full-merge",
      "floor-block-full-review",
      "floor-block-full-triage",
    ]);
    expect(blocksOf("minimal").map((b) => b.getAttribute("data-testid"))).toEqual(["floor-block-minimal-answer"]);
    expect(screen.queryByTestId("fe-map")).toBeNull();
  });

  it("Given the fixtures' two factories When #overview opens Then each floor's label shows the factory's letter and name", async () => {
    // Given
    const hash = "#overview";

    // When
    renderFixtures(hash);

    // Then
    const label = await screen.findByTestId("floor-label-minimal");
    expect(label.querySelector(".bld-letter")?.textContent).toBe("M");
    expect(screen.getByTestId("bld-name-minimal").textContent).toBe("Minimal");
    expect(screen.getByTestId("floor-label-full").querySelector(".bld-letter")?.textContent).toBe("F");
    expect(screen.getByTestId("bld-name-full").textContent).toBe("Full");
  });

  it("Given the building When floor-minimal is clicked Then minimal's map shows at #overview/factory=minimal", async () => {
    // Given
    renderFixtures("#overview");
    const floor = await screen.findByTestId("floor-minimal");

    // When
    fireEvent.click(floor);

    // Then
    expect(await screen.findByTestId("station-answer")).toBeTruthy();
    expect(window.location.hash).toBe("#overview/factory=minimal");
    expect(screen.queryByTestId("building")).toBeNull();
  });

  it("Given the building When minimal's floor outline is clicked Then minimal's map shows", async () => {
    // Given
    renderFixtures("#overview");
    const outline = await screen.findByTestId("bld-hit-minimal");

    // When
    fireEvent.click(outline);

    // Then
    expect(await screen.findByTestId("station-answer")).toBeTruthy();
    expect(window.location.hash).toBe("#overview/factory=minimal");
  });

  it("Given the building When full's floor label is clicked Then full's map shows", async () => {
    // Given
    renderFixtures("#overview");
    const label = await screen.findByTestId("floor-label-full");

    // When
    fireEvent.click(label);

    // Then
    expect(await screen.findByTestId("station-triage")).toBeTruthy();
    expect(window.location.hash).toBe("#overview/factory=full");
  });

  it("Given minimal's map opened from the building When history goes back Then the building shows again", async () => {
    // Given
    renderFixtures("#overview");
    fireEvent.click(await screen.findByTestId("floor-minimal"));
    await screen.findByTestId("station-answer");

    // When
    window.history.back();

    // Then
    expect(await screen.findByTestId("building")).toBeTruthy();
    expect(window.location.hash).toBe("#overview");
  });

  it("Given a factory with only wait stations When the building shows Then its floor is drawn with no blocks", async () => {
    // Given
    const routes = {
      "GET /api/factories": { status: 200, body: FACTORIES },
      "GET /api/factories/full/map": { status: 200, body: FULL },
      "GET /api/factories/minimal/map": { status: 200, body: WAITING_ONLY },
    };

    // When
    mountApp("#overview", routes);

    // Then
    expect(await screen.findByTestId("floor-minimal")).toBeTruthy();
    expect(blocksOf("minimal")).toEqual([]);
    expect(blocksOf("full")).toHaveLength(5);
  });

  it("Given a server answering one factory When #overview opens Then that factory's map shows and no building", async () => {
    // Given
    const routes = {
      "GET /api/factories": { status: 200, body: [FACTORIES[0]] },
      "GET /api/factories/full/map": { status: 200, body: FULL },
    };

    // When
    mountApp("#overview", routes);

    // Then
    expect(await screen.findByTestId("fe-map")).toBeTruthy();
    expect(screen.queryByTestId("building")).toBeNull();
  });

  it("Given a server answering one factory When #overview's map shows Then the factory list was asked for once by the map and once by the sidebar", async () => {
    // Given
    let listed = 0;
    const routes = {
      "GET /api/factories": () => {
        listed += 1;
        return { status: 200, body: [FACTORIES[0]] };
      },
      "GET /api/factories/full/map": { status: 200, body: FULL },
    };

    // When
    mountApp("#overview", routes);
    await screen.findByTestId("fe-map");

    // Then
    expect(listed).toBe(2);
  });

  it("Given a server that can't be reached When #overview opens Then the offline banner shows and no building", async () => {
    // Given
    const routes = { "GET /api/factories": "network down" as const };

    // When
    mountApp("#overview", routes);

    // Then
    expect(await screen.findByTestId("offline-banner")).toBeTruthy();
    expect(screen.queryByTestId("building")).toBeNull();
    expect(screen.queryByTestId("page-overview")).toBeNull();
  });
});
