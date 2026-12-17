import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { FactoryMapResponse } from "../types";
import { FULL, mountApp, setupMap, station, withWorkItems, workItem } from "./FactoryMapPage.testkit";

setupMap();

const serve = (body: FactoryMapResponse) => ({ [`GET /api/factories/${body.key}/map`]: { status: 200, body } });

const withTriageStartsOn = (startsOn: NonNullable<FactoryMapResponse["stations"][number]["startsOn"]>): FactoryMapResponse => ({
  ...FULL,
  stations: FULL.stations.map((s) => (s.name === "triage" ? { ...s, startsOn } : s)),
});

describe("Station panel", () => {
  it("Given the full factory with w-14 at Triage When opened at station=triage Then Triage's panel lists its factory:ready trigger and w-14", async () => {
    // Given
    const served = withWorkItems(workItem("w-14", "triage", "running", 14));

    // When
    mountApp("#overview/factory=full/station=triage", serve(served));
    await screen.findByTestId("station-panel");

    // Then
    expect(screen.getByTestId("station-panel").textContent).toContain("Triage");
    expect(screen.getByTestId("station-panel-trigger-0").textContent).toContain("factory:ready");
    expect(screen.getByTestId("station-panel-row-w-14").textContent).toContain("Work item w-14");
  });

  it("Given the open map When the Review card is clicked Then Review's panel opens and the hash names it", async () => {
    // Given
    mountApp("#overview/factory=full", serve(FULL));
    await screen.findByTestId("fe-map");

    // When
    fireEvent.click(station("review"));

    // Then
    expect(screen.getByTestId("station-panel").textContent).toContain("Review");
    expect(window.location.hash).toBe("#overview/factory=full/station=review");
  });

  it("Given the map zoomed to 80 When the Review card is clicked Then the hash keeps the zoom and names the station", async () => {
    // Given
    mountApp("#overview/factory=full/zoom=80", serve(FULL));
    await screen.findByTestId("fe-map");

    // When
    fireEvent.click(station("review"));

    // Then
    expect(window.location.hash).toBe("#overview/factory=full/zoom=80/station=review");
  });

  it("Given a station with no work items When its panel opens Then it shows the empty message and no Run button", async () => {
    // Given
    const served = withWorkItems(workItem("w-14", "triage", "running", 14));

    // When
    mountApp("#overview/factory=full/station=merge", serve(served));
    await screen.findByTestId("station-panel");

    // Then
    expect(screen.getByTestId("station-panel-empty").textContent).toBe("No open work items at this station");
    expect(screen.queryByRole("button", { name: /run/i })).toBeNull();
  });

  it("Given Review's open panel When its close button is clicked Then the panel closes and the hash drops station=", async () => {
    // Given
    mountApp("#overview/factory=full/station=review", serve(FULL));
    await screen.findByTestId("station-panel");

    // When
    fireEvent.click(screen.getByTestId("station-panel-close"));

    // Then
    expect(screen.queryByTestId("station-panel")).toBeNull();
    expect(window.location.hash).toBe("#overview/factory=full");
  });

  it("Given Review's panel opened by a click When the hash navigates to the same factory's map Then the panel closes", async () => {
    // Given
    mountApp("#overview/factory=full", serve(FULL));
    await screen.findByTestId("fe-map");
    fireEvent.click(station("review"));

    // When
    window.location.hash = "#overview/factory=full";

    // Then
    await waitFor(() => expect(screen.queryByTestId("station-panel")).toBeNull());
  });

  it("Given Triage's open panel When Escape is pressed Then the panel closes and the hash drops station=", async () => {
    // Given
    mountApp("#overview/factory=full/station=triage", serve(FULL));
    await screen.findByTestId("station-panel");

    // When
    fireEvent.keyDown(document, { key: "Escape" });

    // Then
    expect(screen.queryByTestId("station-panel")).toBeNull();
    expect(window.location.hash).toBe("#overview/factory=full");
  });

  it("Given a station that nothing starts When its panel opens Then it has no starts-on list", async () => {
    // Given
    const served = FULL;

    // When
    mountApp("#overview/factory=full/station=build", serve(served));
    await screen.findByTestId("station-panel");

    // Then
    expect(screen.queryByTestId("station-panel-starts")).toBeNull();
  });
});

describe("Station panel starts on", () => {
  it("Given Triage starts on a label only When its panel opens Then it lists the label and has no Run button", async () => {
    // Given
    const served = withTriageStartsOn({ label: "factory:triage" });

    // When
    mountApp("#overview/factory=full/station=triage", serve(served));
    await screen.findByTestId("station-panel");

    // Then
    expect(screen.getByTestId("station-panel-trigger-0").textContent).toContain("factory:triage");
    expect(screen.queryByTestId("station-panel-trigger-1")).toBeNull();
    expect(screen.queryByRole("button", { name: /run/i })).toBeNull();
  });

  it("Given Triage starts on a label, a schedule and manual When its panel opens Then it lists one row for each in that order", async () => {
    // Given
    const served = withTriageStartsOn({ label: "factory:ready", schedule: "0 9 * * 1", manual: true });

    // When
    mountApp("#overview/factory=full/station=triage", serve(served));
    await screen.findByTestId("station-panel");

    // Then
    expect(screen.getByTestId("station-panel-trigger-0").textContent).toContain("factory:ready");
    expect(screen.getByTestId("station-panel-trigger-1").textContent).toContain("0 9 * * 1");
    expect(screen.getByTestId("station-panel-trigger-2").textContent).toContain("Manual");
  });

  it("Given Triage starts manually When its panel opens Then the manual row is read-only with no Run button", async () => {
    // Given
    const served = withTriageStartsOn({ manual: true });

    // When
    mountApp("#overview/factory=full/station=triage", serve(served));
    await screen.findByTestId("station-panel");

    // Then
    expect(screen.getByTestId("station-panel-trigger-0").querySelector("button")).toBeNull();
    expect(screen.queryByRole("button", { name: /run/i })).toBeNull();
  });
});

describe("Links to work items", () => {
  it("Given w-14 at Triage on the full factory's map When the map shows Then w-14's chip links to it with a way back to that map", async () => {
    // Given
    const served = withWorkItems(workItem("w-14", "triage", "running", 14));

    // When
    mountApp("#overview/factory=full", serve(served));
    await screen.findByTestId("fe-map");

    // Then
    expect(screen.getByTestId("chip-w-14").getAttribute("href")).toBe("#work-item/w-14/back=overview/factory=full");
  });

  it("Given w-14 at Triage When Triage's panel is open Then w-14's row links to it with a way back to the full factory's map", async () => {
    // Given
    const served = withWorkItems(workItem("w-14", "triage", "running", 14));

    // When
    mountApp("#overview/factory=full/station=triage", serve(served));
    await screen.findByTestId("station-panel");

    // Then
    expect(screen.getByTestId("station-panel-row-w-14").getAttribute("href")).toBe("#work-item/w-14/back=overview/factory=full");
  });
});
