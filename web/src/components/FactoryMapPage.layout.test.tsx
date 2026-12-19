import { act, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { createApi } from "../api";
import { stationMap } from "../lib/editStationMap";
import { strictFetch, type Answer } from "../lib/strictFetch";
import type { FactoryLayout } from "../types";
import { FactoryMapPage } from "./FactoryMapPage";
import { FULL, editServer, mountApp, setupMap, station } from "./FactoryMapPage.testkit";

setupMap();

const REVIEW_MOVED: FactoryLayout = { pos: { review: [40, 220] }, lines: {} };
const placeOf = (name: string) => ({ left: station(name).style.left, top: station(name).style.top });

function mountWithLayout(layout: Answer | (() => Answer)) {
  const api = createApi(
    strictFetch({
      "GET /api/factories/full/map": { status: 200, body: FULL },
      "GET /api/factories/full/layout": layout,
    }),
  );
  render(<FactoryMapPage api={api} factoryKey="full" />);
}

describe("FactoryMapPage stored layout", () => {
  it("Given Review's position is stored When the map opens Then Review's card is drawn at it", async () => {
    // Given
    const layout = { status: 200, body: REVIEW_MOVED };

    // When
    mountWithLayout(layout);

    // Then
    await waitFor(() => expect(placeOf("review")).toEqual({ left: "40px", top: "220px" }));
  });

  it("Given Review's position is stored When the map opens in edit mode Then Review's card is drawn at it", async () => {
    // Given
    const server = editServer();
    server.routes["GET /api/factories/full/layout"] = { status: 200, body: REVIEW_MOVED };

    // When
    mountApp("#overview/factory=full/edit", server.routes);
    await screen.findByTestId("fe-changes");

    // Then
    await waitFor(() => expect(placeOf("review")).toEqual({ left: "40px", top: "220px" }));
  });

  it("Given the layout can't be read When the map opens Then every card is drawn at its computed position", async () => {
    // Given
    let asked = false;
    const failing = () => {
      asked = true;
      return { status: 500, body: { error: "disk full" } };
    };

    // When
    mountWithLayout(failing);
    await screen.findByTestId("fe-map");
    await waitFor(() => expect(asked).toBe(true));
    await act(async () => {});

    // Then
    const computed = stationMap(FULL.stations, FULL.edges).cards.map((c) => [c.name, { left: `${c.x}px`, top: `${c.y}px` }]);
    expect(computed.map(([name]) => [name, placeOf(name as string)])).toEqual(computed);
  });

  it("Given the Merge to Build line's shape is stored When the map opens Then its path runs through the stored corner", async () => {
    // Given
    const shaped: FactoryLayout = { pos: {}, lines: { "merge>build": { c: [[835, 340], [470, 340], [470, 99]] } } };

    // When
    mountWithLayout({ status: 200, body: shaped });

    // Then
    const path = () => document.querySelector("svg.edges path[data-edge='merge>build']")!.getAttribute("d");
    await waitFor(() => expect(path()).toContain("L470,340"));
  });
});
