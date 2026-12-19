import { act, cleanup, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { POLL_INTERVAL_MS } from "./lib/useAnswer";
import { FACTORIES, FULL, mountApp } from "./components/FactoryMapPage.testkit";
import type { FactoryMapResponse } from "./types";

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
