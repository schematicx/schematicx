import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { App } from "../App";
import { fakeApi } from "../fixtures/fakeApi";
import { DRAG_THRESHOLD } from "../lib/zoom";
import { parseRoute } from "../router";
import { setupMap } from "./FactoryMapPage.testkit";

setupMap();

function renderFixtures(hash: string) {
  window.location.hash = hash;
  render(<App api={fakeApi(parseRoute(hash))} />);
}

const zoomValue = () => screen.getByTestId("zoom-value").textContent;
const scaleOf = () => /scale\(([\d.]+)\)/.exec(screen.getByTestId("building").style.transform)?.[1];
const panOf = () => /calc\(-50% \+ (-?[\d.]+)px\), calc\(-50% \+ (-?[\d.]+)px\)/.exec(screen.getByTestId("building").style.transform)?.slice(1).map(Number);
const dragFrom = (el: Element, dx: number) => {
  fireEvent.mouseDown(el, { button: 0, clientX: 300, clientY: 300 });
  fireEvent.mouseMove(window, { clientX: 300 + dx, clientY: 300 });
  fireEvent.mouseUp(window, { clientX: 300 + dx, clientY: 300 });
  fireEvent.click(el, { clientX: 300 + dx, clientY: 300 });
};

function stubCanvasSize(width: number, height: number) {
  // jsdom defines both on Element.prototype; shadowing them on HTMLElement.prototype is undone by deleting the shadow.
  const proto = HTMLElement.prototype as unknown as Record<string, unknown>;
  Object.defineProperty(proto, "clientWidth", { configurable: true, get: () => width });
  Object.defineProperty(proto, "clientHeight", { configurable: true, get: () => height });
  return () => {
    delete proto.clientWidth;
    delete proto.clientHeight;
  };
}

describe("Building zoom", () => {
  let restore: (() => void) | null = null;
  afterEach(() => {
    restore?.();
    restore = null;
  });

  it("Given a canvas 800 by 400 and the fixtures' two factories When #overview opens Then the building is fitted at 93% and the hash names no zoom", async () => {
    // Given two floors, 325 high in drawing units, in a canvas with 304 of height inside its margins
    restore = stubCanvasSize(800, 400);

    // When
    renderFixtures("#overview");
    await screen.findByTestId("building");

    // Then
    expect(zoomValue()).toBe("93%");
    expect(scaleOf()).toBe("0.93");
    expect(window.location.hash).toBe("#overview");
  });

  it("Given the fitted building When zoom-plus is pressed Then the zoom figure and the hash show the next step without a new history entry", async () => {
    // Given
    renderFixtures("#overview");
    await screen.findByTestId("building");
    const entries = window.history.length;

    // When
    fireEvent.click(screen.getByTestId("zoom-plus"));

    // Then
    await waitFor(() => expect(zoomValue()).toBe("110%"));
    expect(scaleOf()).toBe("1.1");
    expect(window.location.hash).toBe("#overview/zoom=110");
    expect(window.history.length).toBe(entries);
  });

  it("Given the hash #overview/zoom=80 When the building opens Then it is drawn at 80%", async () => {
    // Given
    const hash = "#overview/zoom=80";

    // When
    renderFixtures(hash);
    await screen.findByTestId("building");

    // Then
    expect(zoomValue()).toBe("80%");
    expect(scaleOf()).toBe("0.8");
  });

  it("Given the hash #overview/zoom=999 When the building opens Then it is drawn at the maximum of 200%", async () => {
    // Given
    const hash = "#overview/zoom=999";

    // When
    renderFixtures(hash);
    await screen.findByTestId("building");

    // Then
    expect(zoomValue()).toBe("200%");
  });

  it("Given the building zoomed to 110% When Fit is pressed Then it is fitted again and the hash is plain #overview", async () => {
    // Given
    renderFixtures("#overview/zoom=110");
    await screen.findByTestId("building");

    // When
    fireEvent.click(screen.getByTestId("zoom-fit"));

    // Then
    await waitFor(() => expect(zoomValue()).toBe("100%"));
    expect(window.location.hash).toBe("#overview");
  });

  it("Given the building When a floor is dragged by no more than the drag threshold Then that floor's map opens", async () => {
    // Given
    renderFixtures("#overview");
    const floor = await screen.findByTestId("floor-minimal");

    // When
    dragFrom(floor, DRAG_THRESHOLD);

    // Then
    expect(await screen.findByTestId("station-answer")).toBeTruthy();
    expect(window.location.hash).toBe("#overview/factory=minimal");
  });

  it("Given the building When a floor is dragged past the drag threshold Then the building pans by the drag and the floor's map does not open", async () => {
    // Given
    renderFixtures("#overview");
    const floor = await screen.findByTestId("floor-minimal");

    // When
    dragFrom(floor, 40);

    // Then
    expect(panOf()).toEqual([40, 0]);
    expect(screen.queryByTestId("fe-map")).toBeNull();
    expect(window.location.hash).toBe("#overview/zoom=100");
  });

  it("Given the building When a wheel without Ctrl scrolls over it Then the building pans the other way at the same zoom", async () => {
    // Given
    renderFixtures("#overview");
    await screen.findByTestId("building");

    // When
    fireEvent.wheel(screen.getByTestId("canvas"), { deltaX: 30, deltaY: 50 });

    // Then
    expect(panOf()).toEqual([-30, -50]);
    expect(zoomValue()).toBe("100%");
  });
});
