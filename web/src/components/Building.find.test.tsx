import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { App } from "../App";
import { fakeApi } from "../fixtures/fakeApi";
import { parseRoute } from "../router";
import type { FactoryMapResponse } from "../types";
import { FACTORIES, FULL, mountApp, setupMap, workItem } from "./FactoryMapPage.testkit";

setupMap();

function renderFixtures(hash: string) {
  window.location.hash = hash;
  render(<App api={fakeApi(parseRoute(hash))} />);
}

const find = () => screen.getByTestId("building-find") as HTMLInputElement;
const type = (text: string) => fireEvent.change(find(), { target: { value: text } });
const highlightedDots = () => [...document.querySelectorAll(".bld-dot.hit")].map((dot) => dot.getAttribute("data-testid"));
const matchedFloors = () => [...document.querySelectorAll(".bld-floor.match")].map((floor) => floor.getAttribute("data-testid"));

// Minimal with a wait station after Answer, holding a work item whose title shares "snap" with the fixtures' #142.
const MINIMAL_WITH_SNAP: FactoryMapResponse = {
  ...FULL,
  key: "minimal",
  name: "Minimal",
  letter: "M",
  stations: [
    { name: "answer", title: "Answer", kind: "agent", spawned: 0 },
    { name: "approval", title: "Approval", kind: "wait", waitsFor: "pr_approved", spawned: 0 },
  ],
  edges: [
    { from: "answer", to: "approval", kind: "next" },
    { from: "approval", to: "end", kind: "next" },
  ],
  workItems: [{ ...workItem("w-90", "approval", "needs-input", 90), title: "Snap to the grid" }],
};

const FULL_WITH_SNAP: FactoryMapResponse = {
  ...FULL,
  workItems: [{ ...workItem("w-13", "build", "running", 142), title: "Snap guides between frames" }, workItem("w-14", "triage", "running", 63)],
};

describe("Building find", () => {
  it.each(["#142", "142"])("Given the fixtures' building When %s is typed Then only #142's dot on Full is highlighted and the hash keeps the find without a new entry", async (text) => {
    // Given
    renderFixtures("#overview");
    await screen.findByTestId("building");
    const entries = window.history.length;

    // When
    type(text);

    // Then
    expect(highlightedDots()).toEqual(["bld-dot-full-build"]);
    expect(matchedFloors()).toEqual(["floor-full"]);
    expect(window.location.hash).toBe(`#overview/find=${encodeURIComponent(text)}`);
    expect(window.history.length).toBe(entries);
  });

  it("Given the fixtures' building When #142 is typed Then the blocks without a match are dimmed and Build's is not", async () => {
    // Given
    renderFixtures("#overview");
    await screen.findByTestId("building");

    // When
    type("#142");

    // Then
    expect(screen.getByTestId("floor-block-full-build").classList.contains("dim")).toBe(false);
    expect(screen.getByTestId("floor-block-full-triage").classList.contains("dim")).toBe(true);
    expect(screen.getByTestId("floor-block-minimal-answer").classList.contains("dim")).toBe(true);
  });

  it("Given the fixtures' building with #142 and #57 at Build When #142 is typed and Build's card opens Then only #142's row is marked", async () => {
    // Given
    renderFixtures("#overview");
    await screen.findByTestId("building");

    // When
    type("#142");
    fireEvent.mouseEnter(screen.getByTestId("floor-station-full-build"));

    // Then
    const marked = (id: string) => screen.getByTestId(`station-row-${id}`).classList.contains("hit");
    expect({ "w-13": marked("w-13"), "w-11": marked("w-11") }).toEqual({ "w-13": true, "w-11": false });
  });

  it("Given a title part matching a work item on each floor, one at a wait station When typed Then both floors are marked with a count each", async () => {
    // Given
    mountApp("#overview", {
      "GET /api/factories": { status: 200, body: FACTORIES },
      "GET /api/factories/full/map": { status: 200, body: FULL_WITH_SNAP },
      "GET /api/factories/minimal/map": { status: 200, body: MINIMAL_WITH_SNAP },
    });
    await screen.findByTestId("building");

    // When
    type("snap");

    // Then
    expect(matchedFloors()).toEqual(["floor-full", "floor-minimal"]);
    expect(highlightedDots()).toEqual(["bld-dot-full-build", "bld-dot-minimal-approval"]);
    expect(screen.getByTestId("bld-matches-full").textContent).toBe("1 found");
    expect(screen.getByTestId("bld-matches-minimal").textContent).toBe("1 found");
  });

  it("Given the fixtures' building When zzz is typed Then Nothing matches shows and nothing is highlighted", async () => {
    // Given
    renderFixtures("#overview");
    await screen.findByTestId("building");

    // When
    type("zzz");

    // Then
    expect(screen.getByTestId("building-find-none").textContent).toBe("Nothing matches");
    expect(highlightedDots()).toEqual([]);
    expect(matchedFloors()).toEqual([]);
  });

  it("Given a find in the hash When the field is emptied Then find= leaves the hash and the highlights go", async () => {
    // Given
    renderFixtures("#overview/find=snap");
    await screen.findByTestId("building");

    // When
    type("");

    // Then
    expect(window.location.hash).toBe("#overview");
    expect(highlightedDots()).toEqual([]);
  });

  it("Given a find in the field When Esc is pressed Then the field empties and find= leaves the hash", async () => {
    // Given
    renderFixtures("#overview/find=snap");
    await screen.findByTestId("building");

    // When
    fireEvent.keyDown(find(), { key: "Escape" });

    // Then
    expect(find().value).toBe("");
    expect(window.location.hash).toBe("#overview");
  });

  it("Given a shared link #overview/find=snap When it opens Then the field holds snap and Full's Build dot is highlighted", async () => {
    // Given
    const hash = "#overview/find=snap";

    // When
    renderFixtures(hash);
    await screen.findByTestId("building");

    // Then
    expect(find().value).toBe("snap");
    expect(highlightedDots()).toEqual(["bld-dot-full-build"]);
    expect(matchedFloors()).toEqual(["floor-full"]);
  });

  it("Given a find typed on the building When a floor's map opens and history goes back Then the building shows the same find and highlights", async () => {
    // Given
    renderFixtures("#overview");
    await screen.findByTestId("building");
    type("snap");
    fireEvent.click(screen.getByTestId("floor-minimal"));
    await screen.findByTestId("station-answer");

    // When
    window.history.back();

    // Then
    expect(await screen.findByTestId("building")).toBeTruthy();
    expect(window.location.hash).toBe("#overview/find=snap");
    expect(find().value).toBe("snap");
    expect(highlightedDots()).toEqual(["bld-dot-full-build"]);
  });

  it("Given a find and a zoom in the hash When zoom-plus is pressed Then both stay in the hash", async () => {
    // Given
    renderFixtures("#overview/zoom=100/find=snap");
    await screen.findByTestId("building");

    // When
    fireEvent.click(screen.getByTestId("zoom-plus"));

    // Then
    expect(window.location.hash).toBe("#overview/zoom=110/find=snap");
    expect(find().value).toBe("snap");
  });
});
