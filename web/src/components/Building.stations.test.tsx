import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { App } from "../App";
import { fakeApi } from "../fixtures/fakeApi";
import { parseRoute } from "../router";
import { FACTORIES, FULL, mountApp, setupMap, workItem } from "./FactoryMapPage.testkit";

setupMap();

function renderFixtures(hash: string) {
  window.location.hash = hash;
  render(<App api={fakeApi(parseRoute(hash))} />);
}

const MINIMAL = { ...FULL, key: "minimal", name: "Minimal", letter: "M", stations: [{ name: "answer", title: "Answer", kind: "agent" as const, spawned: 0 }], workItems: [] };

function mountWithFull(...items: ReturnType<typeof workItem>[]) {
  mountApp("#overview", {
    "GET /api/factories": { status: 200, body: FACTORIES },
    "GET /api/factories/full/map": { status: 200, body: { ...FULL, workItems: items } },
    "GET /api/factories/minimal/map": { status: 200, body: MINIMAL },
  });
}

const dotClasses = (key: string, station: string) => [...screen.getByTestId(`bld-dot-${key}-${station}`).classList];

describe("Building's work items", () => {
  it("Given the fixtures with w-13 running at full's build When #overview opens Then build has a dot and a running glow", async () => {
    // Given
    const hash = "#overview";

    // When
    renderFixtures(hash);

    // Then
    expect(await screen.findByTestId("bld-dot-full-build")).toBeTruthy();
    expect(screen.getByTestId("bld-glow-full-build")).toBeTruthy();
  });

  it("Given the fixtures with no open work item in minimal When #overview opens Then minimal's floor has no dots and an open count of 0", async () => {
    // Given
    const hash = "#overview";

    // When
    renderFixtures(hash);

    // Then
    const floor = await screen.findByTestId("floor-minimal");
    expect(within(floor).queryAllByTestId(/^bld-dot-/)).toEqual([]);
    expect(screen.getByTestId("bld-open-minimal").textContent).toBe("0");
  });

  it("Given a failed and a needs-input work item at full's build When the building shows Then build's dot is need and the floor shows needs-you 1 and the failed mark", async () => {
    // Given
    mountWithFull(workItem("w-1", "build", "failed"), workItem("w-2", "build", "needs-input"));

    // When
    await screen.findByTestId("bld-dot-full-build");

    // Then
    expect(dotClasses("full", "build")).toEqual(["bld-dot", "need"]);
    expect(screen.getByTestId("bld-need-full").textContent).toBe("1");
    expect(screen.getByTestId("bld-fail-full")).toBeTruthy();
    expect(screen.getByTestId("bld-open-full").textContent).toBe("2");
  });

  it("Given only a needs-input work item at full's triage When the building shows Then no glow is drawn and no failed mark shows", async () => {
    // Given
    mountWithFull(workItem("w-1", "triage", "needs-input"));

    // When
    await screen.findByTestId("bld-dot-full-triage");

    // Then
    expect(document.querySelectorAll('[data-testid^="bld-glow-"]')).toHaveLength(0);
    expect(screen.queryByTestId("bld-fail-full")).toBeNull();
  });

  it("Given a work item held at a wait station of full When the building shows Then it has no dot but the floor counts it open", async () => {
    // Given
    mountWithFull({ ...workItem("w-1", "approval", "needs-input"), waitingOn: "github", waitingFor: "pr_merged", waitingPr: 3 });

    // When
    const open = await screen.findByTestId("bld-open-full");

    // Then
    expect(open.textContent).toBe("1");
    expect(within(screen.getByTestId("floor-full")).queryAllByTestId(/^bld-dot-/)).toEqual([]);
  });

  it("Given running #7 and needs-input #8 at full's build When build is hovered Then its card lists #8 then #7 with their titles", async () => {
    // Given
    mountWithFull(workItem("w-7", "build", "running", 7), workItem("w-8", "build", "needs-input", 8));
    const block = await screen.findByTestId("floor-station-full-build");

    // When
    fireEvent.mouseEnter(block);

    // Then
    const rows = within(screen.getByTestId("station-card-full-build")).getAllByRole("link");
    expect(rows.map((r) => r.textContent)).toEqual(["#8 Work item w-8", "#7 Work item w-7"]);
  });

  it("Given an open work item at full's build When build is focused Then its card shows", async () => {
    // Given
    mountWithFull(workItem("w-7", "build", "running", 7));
    const block = await screen.findByTestId("floor-station-full-build");

    // When
    fireEvent.focus(block);

    // Then
    expect(screen.getByTestId("station-card-full-build")).toBeTruthy();
  });

  it("Given the fixtures' building with full's build hovered When w-13's row is followed Then w-13's page opens with the breadcrumb back to full's map", async () => {
    // Given the fixtures answering for w-13's page too
    const page = "#work-item/w-13/back=overview/factory=full";
    window.location.hash = "#overview";
    render(<App api={fakeApi(parseRoute(page))} />);
    fireEvent.mouseEnter(await screen.findByTestId("floor-station-full-build"));
    const row = screen.getByTestId("station-row-w-13");

    // When the row is clicked and followed, as jsdom does not follow a clicked link itself
    fireEvent.click(row);
    const afterClick = window.location.hash;
    window.location.hash = row.getAttribute("href")!;

    // Then the click left the floor's own link alone, and the page shows its way back
    expect(afterClick).toBe("#overview");
    expect(row.getAttribute("href")).toBe(page);
    await waitFor(() => expect(screen.getByTestId("crumb-factory").getAttribute("href")).toBe("#overview/factory=full"));
  });
});
