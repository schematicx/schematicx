import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { FULL, mount, mountMap, setupMap, station } from "./FactoryMapPage.testkit";

setupMap();

const view = () => {
  const match = /translate\((-?[\d.]+)px, (-?[\d.]+)px\) scale\(([\d.]+)\)/.exec(screen.getByTestId("fe-map").style.transform);
  return match ? { x: Number(match[1]), y: Number(match[2]), scale: Number(match[3]) } : { x: 0, y: 0, scale: 1 };
};
const zoomText = () => screen.getByTestId("zoom-value").textContent;
const background = () => screen.getByTestId("canvas");
const dragFrom = (el: HTMLElement, dx: number, dy: number, button = 0) => {
  fireEvent.mouseDown(el, { button, clientX: 300, clientY: 300 });
  fireEvent.mouseMove(window, { clientX: 300 + dx, clientY: 300 + dy });
  fireEvent.mouseUp(window, { clientX: 300 + dx, clientY: 300 + dy });
};
const ctrlWheel = (deltaY: number) => fireEvent.wheel(background(), { ctrlKey: true, deltaY, clientX: 300, clientY: 300 });
const setCanvasWidth = (width: number) => Object.defineProperty(background(), "clientWidth", { value: width, configurable: true });
const mapWidth = () => Number.parseFloat(screen.getByTestId("fe-map").style.width);
// Resolves in the microtask after the commit that adds the map, before React runs that render's passive effects.
const mapCommitted = () =>
  new Promise<void>((resolve) => {
    const observer = new MutationObserver(() => {
      if (!document.querySelector('[data-testid="fe-map"]')) return;
      observer.disconnect();
      resolve();
    });
    observer.observe(document.body, { childList: true, subtree: true });
  });
const openMap = () =>
  mountMap("#overview/factory=full", { "GET /api/factories/full/map": { status: 200, body: FULL } });

describe("Factory map pan", () => {
  it("Given the map When the background is dragged Then the map pans by the drag distance", async () => {
    // Given
    await mount(FULL);

    // When
    dragFrom(background(), 40, 20);

    // Then
    expect(view()).toEqual({ x: 40, y: 20, scale: 1 });
  });

  it("Given the map When a wheel without Ctrl scrolls over it Then the map pans the other way and the zoom is unchanged", async () => {
    // Given
    await mount(FULL);

    // When
    fireEvent.wheel(background(), { deltaX: 30, deltaY: 50, clientX: 300, clientY: 300 });

    // Then
    expect(view()).toEqual({ x: -30, y: -50, scale: 1 });
    expect(zoomText()).toBe("100%");
  });

  it("Given the map just committed to the page When a wheel scrolls over it at once Then the map pans", async () => {
    // Given
    const committed = mapCommitted();
    void mount(FULL);
    await committed;

    // When
    fireEvent.wheel(background(), { deltaX: 30, deltaY: 50, clientX: 300, clientY: 300 });

    // Then
    expect(view()).toEqual({ x: -30, y: -50, scale: 1 });
  });

  it("Given the map When a wheel scrolls over the toolbar Then the map does not pan", async () => {
    // Given
    await mount(FULL);

    // When
    fireEvent.wheel(screen.getByTestId("live-pill"), { deltaY: 80, clientX: 30, clientY: 30 });

    // Then
    expect(view()).toEqual({ x: 0, y: 0, scale: 1 });
  });

  it("Given the map When the background is dragged with the right button Then the map does not pan", async () => {
    // Given
    await mount(FULL);

    // When
    dragFrom(background(), 40, 20, 2);

    // Then
    expect(view()).toEqual({ x: 0, y: 0, scale: 1 });
  });

  it("Given the map When a drag starts on a station card Then the map does not pan", async () => {
    // Given
    await mount(FULL);

    // When
    dragFrom(station("build"), 40, 20);

    // Then
    expect(view()).toEqual({ x: 0, y: 0, scale: 1 });
  });

  it("Given the map When a drag starts on the toolbar Then the map does not pan", async () => {
    // Given
    await mount(FULL);

    // When
    dragFrom(screen.getByTestId("live-pill"), 40, 20);

    // Then
    expect(view()).toEqual({ x: 0, y: 0, scale: 1 });
  });

  it("Given a panned map When Ctrl and the wheel scroll Then the zoom and the pan are unchanged", async () => {
    // Given
    await mount(FULL);
    dragFrom(background(), 40, 20);

    // When
    ctrlWheel(-500);

    // Then
    expect(zoomText()).toBe("100%");
    expect(view()).toEqual({ x: 40, y: 20, scale: 1 });
  });
});

describe("Factory map Fit", () => {
  it("Given a panned and zoomed-in map on a wide canvas When Fit is clicked Then the zoom is 100% and the pan is reset", async () => {
    // Given
    await mount(FULL);
    setCanvasWidth(mapWidth() * 4);
    dragFrom(background(), 40, 20);
    fireEvent.click(screen.getByTestId("zoom-plus"));

    // When
    fireEvent.click(screen.getByTestId("zoom-fit"));

    // Then
    expect(zoomText()).toBe("100%");
    expect(view()).toEqual({ x: 0, y: 0, scale: 1 });
  });

  it("Given a canvas far narrower than the map When Fit is clicked Then the zoom is 50% and the pan is reset", async () => {
    // Given
    await mount(FULL);
    setCanvasWidth(100);
    dragFrom(background(), 40, 20);

    // When
    fireEvent.click(screen.getByTestId("zoom-fit"));

    // Then
    expect(zoomText()).toBe("50%");
    expect(view()).toEqual({ x: 0, y: 0, scale: 0.5 });
  });

  it("Given a canvas a little narrower than the map When Fit is clicked Then the map is scaled to the canvas width", async () => {
    // Given
    await mount(FULL);
    setCanvasWidth(Math.round(mapWidth() * 0.75) + 76);

    // When
    fireEvent.click(screen.getByTestId("zoom-fit"));

    // Then
    const zoom = Number.parseInt(zoomText() ?? "", 10);
    expect(zoom).toBeGreaterThanOrEqual(74);
    expect(zoom).toBeLessThanOrEqual(75);
  });
});

describe("Factory map zoom route", () => {
  it("Given #overview/factory=full/zoom=80 When it opens Then the map shows at 80%", async () => {
    // Given a server with the full factory's map
    const routes = { "GET /api/factories/full/map": { status: 200, body: FULL } };

    // When #overview/factory=full/zoom=80 opens
    mountMap("#overview/factory=full/zoom=80", routes);
    await screen.findByTestId("fe-map");

    // Then
    expect(zoomText()).toBe("80%");
    expect(view().scale).toBe(0.8);
  });

  it("Given #overview/factory=full/zoom=500 When it opens Then the map shows at 200%", async () => {
    // Given a server with the full factory's map
    const routes = { "GET /api/factories/full/map": { status: 200, body: FULL } };

    // When #overview/factory=full/zoom=500 opens
    mountMap("#overview/factory=full/zoom=500", routes);
    await screen.findByTestId("fe-map");

    // Then
    expect(zoomText()).toBe("200%");
  });

  it("Given the map opened at zoom=80 When the hash navigates to the same factory without a zoom Then the map shows at 100%", async () => {
    // Given
    mountMap("#overview/factory=full/zoom=80", { "GET /api/factories/full/map": { status: 200, body: FULL } });
    await screen.findByTestId("fe-map");

    // When
    window.location.hash = "#overview/factory=full";

    // Then
    await waitFor(() => expect(zoomText()).toBe("100%"));
  });

  it("Given the open map at 100% When zoom-plus is clicked Then the hash names the new zoom", async () => {
    // Given
    openMap();
    await screen.findByTestId("fe-map");

    // When
    fireEvent.click(screen.getByTestId("zoom-plus"));

    // Then
    expect(window.location.hash).toBe("#overview/factory=full/zoom=110");
  });

  it("Given the open map at 100% When zoom-minus is clicked Then the hash names the new zoom", async () => {
    // Given
    openMap();
    await screen.findByTestId("fe-map");

    // When
    fireEvent.click(screen.getByTestId("zoom-minus"));

    // Then
    expect(window.location.hash).toBe("#overview/factory=full/zoom=90");
  });
});
