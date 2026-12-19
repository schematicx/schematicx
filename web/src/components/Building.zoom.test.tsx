import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Building } from "./Building";
import { FLOORS, mount } from "./Building.testkit";

afterEach(cleanup);

describe("Building", () => {
  describe("the zoom control", () => {
    const zoomValue = () => screen.getByTestId("zoom-value").textContent;
    const clickTimes = (testId: string, times: number) => {
      for (let i = 0; i < times; i += 1) fireEvent.click(screen.getByTestId(testId));
    };

    beforeEach(() => window.history.replaceState(null, "", "/#overview"));
    afterEach(() => window.history.replaceState(null, "", "/"));

    it("Given the Overview hash with no zoom When the building is drawn Then a zoom control with −, the zoom, + and Fit reads 100%", () => {
      // Given
      const snapshots = {};

      // When
      mount(snapshots);

      // Then
      const control = screen.getByTestId("zoom");
      expect([...control.querySelectorAll("button")].map((b) => b.getAttribute("data-testid"))).toEqual(["zoom-minus", "zoom-value", "zoom-plus", "zoom-fit"]);
      expect(zoomValue()).toBe("100%");
      expect(screen.getByTestId("building").style.transform).toBe("");
    });

    it("Given the building at 100% When − is clicked ten times Then the zoom stops at 50%", () => {
      // Given
      mount();

      // When
      clickTimes("zoom-minus", 10);

      // Then
      expect(zoomValue()).toBe("50%");
    });

    it("Given the building at 100% When + is clicked twelve times Then the zoom stops at 200%", () => {
      // Given
      mount();

      // When
      clickTimes("zoom-plus", 12);

      // Then
      expect(zoomValue()).toBe("200%");
    });

    it("Given the building at 100% When + is clicked once Then it reads 110%, scales the building and the hash is #overview/zoom=110", () => {
      // Given
      mount();

      // When
      fireEvent.click(screen.getByTestId("zoom-plus"));

      // Then
      expect(zoomValue()).toBe("110%");
      expect(screen.getByTestId("building").style.transform).toContain("scale(1.1)");
      expect(window.location.hash).toBe("#overview/zoom=110");
    });

    it("Given a find segment in the hash When + is clicked Then the hash keeps the find segment after the zoom", () => {
      // Given
      window.history.replaceState(null, "", "/#overview/find=co");
      mount();

      // When
      fireEvent.click(screen.getByTestId("zoom-plus"));

      // Then
      expect(window.location.hash).toBe("#overview/zoom=110/find=co");
    });

    it("Given the hash #overview/zoom=150 When the building is drawn Then the control reads 150%", () => {
      // Given
      window.history.replaceState(null, "", "/#overview/zoom=150");

      // When
      mount();

      // Then
      expect(zoomValue()).toBe("150%");
    });

    it("Given the hash #overview and an initial viewport of 150% at (40, -25) When the building is drawn Then it reads 150% and is moved and scaled by it", () => {
      // Given
      const initial = { zoom: 150, x: 40, y: -25 };

      // When
      render(<Building floors={FLOORS} snapshots={{}} onOpen={vi.fn()} onWorkItem={vi.fn()} initial={initial} />);

      // Then
      expect(zoomValue()).toBe("150%");
      expect(screen.getByTestId("building").style.transform).toContain("translate(40px, -25px)");
      expect(screen.getByTestId("building").style.transform).toContain("scale(1.5)");
    });

    it("Given the building at 100% When + is clicked Then the viewport it reports last is 110% at rest", () => {
      // Given
      const onViewport = vi.fn();
      render(<Building floors={FLOORS} snapshots={{}} onOpen={vi.fn()} onWorkItem={vi.fn()} onViewport={onViewport} />);

      // When
      fireEvent.click(screen.getByTestId("zoom-plus"));

      // Then
      expect(onViewport).toHaveBeenLastCalledWith({ zoom: 110, x: 0, y: 0 });
    });

    it.each(["abc", "900"])("Given the hash #overview/zoom=%s When the building is drawn Then the control reads a zoom from 50% to 200%", (value) => {
      // Given
      window.history.replaceState(null, "", `/#overview/zoom=${value}`);

      // When
      mount();

      // Then
      const zoom = parseInt(zoomValue() ?? "", 10);
      expect(zoom).toBeGreaterThanOrEqual(50);
      expect(zoom).toBeLessThanOrEqual(200);
    });

    it("Given the building zoomed to 130% by three clicks When the hash changes to #overview/zoom=170 Then it reads 170% and scales the building", () => {
      // Given
      mount();
      clickTimes("zoom-plus", 3);

      // When
      act(() => {
        window.history.replaceState(null, "", "/#overview/zoom=170");
        window.dispatchEvent(new HashChangeEvent("hashchange"));
      });

      // Then
      expect(zoomValue()).toBe("170%");
      expect(screen.getByTestId("building").style.transform).toContain("scale(1.7)");
    });

    it("Given the building zoomed to 130% When the hash changes to #overview without a zoom Then it reads 100%", () => {
      // Given
      mount();
      clickTimes("zoom-plus", 3);

      // When
      act(() => {
        window.history.replaceState(null, "", "/#overview");
        window.dispatchEvent(new HashChangeEvent("hashchange"));
      });

      // Then
      expect(zoomValue()).toBe("100%");
    });

    it("Given a hash naming a floor with zoom=150 When the building is drawn Then the control reads 100%", () => {
      // Given
      window.history.replaceState(null, "", "/#overview/factory=nowhere/zoom=150");

      // When
      mount();

      // Then
      expect(zoomValue()).toBe("100%");
    });

    it("Given the building at 130% When the zoom value is clicked Then it reads 100% and the hash is #overview/zoom=100", () => {
      // Given
      mount();
      clickTimes("zoom-plus", 3);
      expect(window.location.hash).toBe("#overview/zoom=130");

      // When
      fireEvent.click(screen.getByTestId("zoom-value"));

      // Then
      expect(zoomValue()).toBe("100%");
      expect(window.location.hash).toBe("#overview/zoom=100");
      expect(screen.getByTestId("building").style.transform).toBe("");
    });
  });

  describe("fitting the drawing to the canvas", () => {
    // jsdom lays the labels out at no width, so the three floors' drawing spans x 137.4 to 509.8 and y 40 to 463.
    const canvasOf = (width: number, height: number) => {
      vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(width);
      vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(height);
    };
    // A stand-in for the browser's ResizeObserver, so a test can tell the building that the canvas changed size.
    let observed: (() => void)[] = [];
    class FakeResizeObserver {
      constructor(callback: () => void) {
        observed.push(callback);
      }
      observe() {}
      disconnect() {}
    }
    const resizeTo = (width: number, height: number) => {
      canvasOf(width, height);
      act(() => observed.forEach((callback) => callback()));
    };
    const zoomValue = () => screen.getByTestId("zoom-value").textContent;
    const transform = () => screen.getByTestId("building").style.transform;
    const drag = (dx: number, dy: number) => {
      fireEvent.mouseDown(screen.getByTestId("canvas"), { button: 0, clientX: 100, clientY: 100 });
      fireEvent.mouseMove(window, { clientX: 100 + dx, clientY: 100 + dy });
      fireEvent.mouseUp(window, { clientX: 100 + dx, clientY: 100 + dy });
    };
    // A real click: pressed and released in place, so it is not taken for the end of the drag before it.
    const pressFit = () => {
      const fit = screen.getByTestId("zoom-fit");
      fireEvent.mouseDown(fit, { button: 0 });
      fireEvent.mouseUp(fit);
      fireEvent.click(fit);
    };

    beforeEach(() => {
      observed = [];
      vi.stubGlobal("ResizeObserver", FakeResizeObserver);
      window.history.replaceState(null, "", "/#overview");
    });
    afterEach(() => {
      vi.restoreAllMocks();
      vi.unstubAllGlobals();
      window.history.replaceState(null, "", "/");
    });

    it("Given a 640 by 600 canvas When the building opens Then it reads 100% with the drawing's centre moved onto the canvas's", () => {
      // Given
      canvasOf(640, 600);

      // When
      mount();

      // Then
      expect(zoomValue()).toBe("100%");
      expect(transform()).toBe("translate(-50%, -50%) translate(116px, 9px) scale(1)");
      expect(window.location.hash).toBe("#overview");
    });

    it("Given a 200 px wide canvas When the building opens Then the zoom stops at the 50% minimum", () => {
      // Given
      canvasOf(200, 700);

      // When
      mount();

      // Then
      expect(zoomValue()).toBe("50%");
    });

    it("Given the building opened in a 640 by 600 canvas When the canvas resizes to 2000 by 350 Then it is fitted again at 60% and centred", () => {
      // Given
      canvasOf(640, 600);
      mount();

      // When
      resizeTo(2000, 350);

      // Then
      expect(zoomValue()).toBe("60%");
      expect(transform()).toBe("translate(-50%, -50%) translate(70px, 5px) scale(0.6)");
      expect(window.location.hash).toBe("#overview");
    });

    it("Given the opened building dragged by (40, -25) When the canvas resizes to 2000 by 350 Then it stays at 100% where it was dragged", () => {
      // Given
      canvasOf(640, 600);
      mount();
      drag(40, -25);

      // When
      resizeTo(2000, 350);

      // Then
      expect(zoomValue()).toBe("100%");
      expect(transform()).toBe("translate(-50%, -50%) translate(156px, -16px) scale(1)");
    });

    it("Given the opened building zoomed in once When the canvas resizes to 2000 by 350 Then it stays at 110% in place", () => {
      // Given
      canvasOf(640, 600);
      mount();
      fireEvent.click(screen.getByTestId("zoom-plus"));

      // When
      resizeTo(2000, 350);

      // Then
      expect(zoomValue()).toBe("110%");
      expect(transform()).toBe("translate(-50%, -50%) translate(116px, 9px) scale(1.1)");
    });

    it("Given the building opened fitted at 60% When the canvas is scrolled Then the hash names the 60% the user took over", () => {
      // Given
      canvasOf(2000, 350);
      mount();

      // When
      fireEvent.wheel(screen.getByTestId("canvas"), { deltaY: 40 });

      // Then
      expect(window.location.hash).toBe("#overview/zoom=60");
    });

    it("Given the building zoomed to 130% and dragged When Fit is clicked Then it is fitted and centred again with no zoom in the hash", () => {
      // Given
      canvasOf(640, 600);
      mount();
      for (let i = 0; i < 3; i += 1) fireEvent.click(screen.getByTestId("zoom-plus"));
      drag(40, -25);

      // When
      pressFit();

      // Then
      expect(zoomValue()).toBe("100%");
      expect(transform()).toBe("translate(-50%, -50%) translate(116px, 9px) scale(1)");
      expect(window.location.hash).toBe("#overview");
    });

    it("Given the building dragged and then Fit clicked When the canvas resizes to 2000 by 350 Then it follows the canvas again at 60%", () => {
      // Given
      canvasOf(640, 600);
      mount();
      drag(40, -25);
      pressFit();

      // When
      resizeTo(2000, 350);

      // Then
      expect(transform()).toBe("translate(-50%, -50%) translate(70px, 5px) scale(0.6)");
    });

    it("Given an initial fitted viewport When the building opens in a 2000 by 350 canvas Then it is fitted to that canvas", () => {
      // Given
      canvasOf(2000, 350);

      // When
      render(<Building floors={FLOORS} snapshots={{}} onOpen={vi.fn()} onWorkItem={vi.fn()} initial={{ zoom: 100, x: 0, y: 0, fitted: true }} />);

      // Then
      expect(zoomValue()).toBe("60%");
    });
  });
});
