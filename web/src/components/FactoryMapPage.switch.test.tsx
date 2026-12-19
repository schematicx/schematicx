import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { FactoryMapPage } from "./FactoryMapPage";
import { fakeApi } from "../fixtures/fakeApi";
import { parseRoute } from "../router";
import { FULL, mountApp, setupMap } from "./FactoryMapPage.testkit";

setupMap();

describe("factory menu", () => {
  it("Given Go's map of the fixtures' full factory with a station open When choosing overview-factory-minimal Then the hash names minimal's map", async () => {
    // Given
    const hash = "#overview/factory=full/station=triage";
    window.location.hash = hash;
    render(<FactoryMapPage api={fakeApi(parseRoute(hash))} factoryKey="full" station="triage" />);
    fireEvent.click(await screen.findByTestId("overview-factory"));

    // When
    fireEvent.click(await screen.findByTestId("overview-factory-minimal"));

    // Then
    expect(window.location.hash).toBe("#overview/factory=minimal");
  });

  it("Given a server with a single factory When its map opens Then its name is plain text with no overview-factory menu", async () => {
    // Given
    const routes = {
      "GET /api/factories": { status: 200, body: [{ key: "full", name: "Full", letter: "F", color: FULL.color, pendingEdits: [] }] },
      "GET /api/factories/full/map": { status: 200, body: FULL },
    };

    // When
    mountApp("#overview", routes);

    // Then
    await screen.findByTestId("fe-map");
    expect(screen.getByTestId("page-bar").textContent).toBe("Full");
    expect(screen.queryByTestId("overview-factory")).toBeNull();
  });
});
