import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { mount, setupOverview, worldSnapshot } from "./FactoryOverviewPage.testkit";

setupOverview();

describe("Factory overview pan and zoom", () => {
  const mountView = (hash = "#overview/factory=core") => {
    window.location.hash = hash;
    mount(worldSnapshot(["overview"]));
  };
  const view = () => {
    const match = /translate\((-?[\d.]+)px, (-?[\d.]+)px\) scale\(([\d.]+)\)/.exec(screen.getByTestId("fe-map").style.transform);
    return match ? { x: Number(match[1]), y: Number(match[2]), scale: Number(match[3]) } : { x: 0, y: 0, scale: 1 };
  };
  const zoomText = () => screen.getByTestId("zoom-value").textContent;
  const background = () => screen.getByTestId("canvas");
  const dragBackground = (dx: number, dy: number) => {
    fireEvent.mouseDown(background(), { button: 0, clientX: 300, clientY: 300 });
    fireEvent.mouseMove(window, { clientX: 300 + dx, clientY: 300 + dy });
    fireEvent.mouseUp(window, { clientX: 300 + dx, clientY: 300 + dy });
  };
  const wheel = (deltaY: number, clientX = 300, clientY = 300) =>
    fireEvent.wheel(background(), { ctrlKey: true, deltaY, clientX, clientY });

  it("Given the normal map When the background is dragged Then the map pans by the drag distance", () => {
    // Given
    mountView();

    // When
    dragBackground(40, 20);

    // Then
    expect(view()).toMatchObject({ x: 40, y: 20, scale: 1 });
  });

  it("Given the normal map When a wheel without Ctrl scrolls over it Then the map pans the other way and the zoom is unchanged", () => {
    // Given
    mountView();

    // When
    fireEvent.wheel(background(), { deltaX: 30, deltaY: 50, clientX: 300, clientY: 300 });

    // Then
    expect(view()).toMatchObject({ x: -30, y: -50, scale: 1 });
  });

  it("Given the normal map When a wheel scrolls over the toolbar Then the map does not pan", () => {
    // Given
    mountView();

    // When
    fireEvent.wheel(screen.getByTestId("live-pill"), { deltaY: 80, clientX: 30, clientY: 30 });

    // Then
    expect(view()).toMatchObject({ x: 0, y: 0 });
  });

  it("Given the normal map When the background is dragged with the right button Then the map does not pan", () => {
    // Given
    mountView();

    // When
    fireEvent.mouseDown(background(), { button: 2, clientX: 300, clientY: 300 });
    fireEvent.mouseMove(window, { clientX: 340, clientY: 320 });
    fireEvent.mouseUp(window, { clientX: 340, clientY: 320 });

    // Then
    expect(view()).toMatchObject({ x: 0, y: 0 });
  });

  it("Given the normal map When a drag starts on the toolbar Then the map does not pan", () => {
    // Given
    mountView();

    // When
    fireEvent.mouseDown(screen.getByTestId("live-pill"), { button: 0, clientX: 30, clientY: 30 });
    fireEvent.mouseMove(window, { clientX: 70, clientY: 50 });
    fireEvent.mouseUp(window, { clientX: 70, clientY: 50 });

    // Then
    expect(view()).toMatchObject({ x: 0, y: 0 });
  });

  it("Given the normal map When Ctrl and the wheel scroll Then the zoom is unchanged", () => {
    // Given
    mountView();

    // When
    wheel(-500);

    // Then
    expect(zoomText()).toBe("100%");
  });

  it("Given #overview/factory=core/zoom=80 When it opens Then the map shows at 80%", () => {
    // Given the hash of core's floor at 80%
    const hash = "#overview/factory=core/zoom=80";

    // When the floor opens on it
    mountView(hash);

    // Then
    expect(zoomText()).toBe("80%");
    expect(view().scale).toBe(0.8);
  });

  it("Given the map at the lowest zoom When zoom-minus is clicked Then the zoom stays at 50%", () => {
    // Given
    mountView("#overview/factory=core/zoom=50");

    // When
    fireEvent.click(screen.getByTestId("zoom-minus"));

    // Then
    expect(zoomText()).toBe("50%");
    expect(window.location.hash).toBe("#overview/factory=core/zoom=50");
  });

  it.each([
    ["zoom-plus", "#overview/factory=core/zoom=110"],
    ["zoom-minus", "#overview/factory=core/zoom=90"],
  ])("Given the map at 100%% When %s is clicked Then the hash names the new zoom", (testId, hash) => {
    // Given
    mountView();

    // When
    fireEvent.click(screen.getByTestId(testId));

    // Then
    expect(window.location.hash).toBe(hash);
  });

  it("Given the map at 80% with a station open When the zoom figure is clicked Then the hash keeps the station and drops the zoom", () => {
    // Given
    mountView("#overview/factory=core/zoom=80/station=review");

    // When
    fireEvent.click(screen.getByTestId("zoom-value"));

    // Then
    expect(zoomText()).toBe("100%");
    expect(window.location.hash).toBe("#overview/factory=core/station=review");
  });
});
