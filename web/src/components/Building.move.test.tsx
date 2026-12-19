import { cleanup, fireEvent, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { hitOf, isHighlighted, mount, snapshot, stationOf, STATIONS, ticket } from "./Building.testkit";

afterEach(cleanup);

describe("Building", () => {
  describe("moving the building", () => {
    const BUILD_ONE = [ticket(1, "running", "build")];
    // A building at rest has no transform, which is an offset of 0,0.
    const offset = () => {
      const found = /translate\((-?[\d.]+)px, (-?[\d.]+)px\)/.exec(screen.getByTestId("building").style.transform);
      return { x: found ? Number(found[1]) : 0, y: found ? Number(found[2]) : 0 };
    };
    const drag = (from: Element, dx: number, dy: number) => {
      fireEvent.mouseDown(from, { button: 0, clientX: 100, clientY: 100 });
      fireEvent.mouseMove(window, { clientX: 100 + dx, clientY: 100 + dy });
      fireEvent.mouseUp(window, { clientX: 100 + dx, clientY: 100 + dy });
    };
    // A real click: pressed and released in place, as a browser fires it.
    const press = (target: Element) => {
      fireEvent.mouseDown(target, { button: 0, clientX: 10, clientY: 10 });
      fireEvent.mouseUp(target, { clientX: 10, clientY: 10 });
      fireEvent.click(target, { clientX: 10, clientY: 10 });
    };

    beforeEach(() => window.history.replaceState(null, "", "/#overview"));
    afterEach(() => window.history.replaceState(null, "", "/"));

    it("Given the building at rest When the canvas is scrolled by deltaY 40 without Ctrl Then the building moves up by 40", () => {
      // Given
      mount();

      // When
      fireEvent.wheel(screen.getByTestId("canvas"), { deltaY: 40 });

      // Then
      expect(offset()).toEqual({ x: 0, y: -40 });
    });

    it("Given the building at rest When the canvas is scrolled by deltaX 30 without Ctrl Then the building moves left by 30", () => {
      // Given
      mount();

      // When
      fireEvent.wheel(screen.getByTestId("canvas"), { deltaX: 30 });

      // Then
      expect(offset()).toEqual({ x: -30, y: 0 });
    });

    it.each(["ctrlKey", "metaKey"])("Given the building at rest When the canvas is scrolled by deltaY 40 with %s Then the building does not move", (key) => {
      // Given
      mount();

      // When
      fireEvent.wheel(screen.getByTestId("canvas"), { deltaY: 40, [key]: true });

      // Then
      expect(offset()).toEqual({ x: 0, y: 0 });
    });

    it("Given the building at rest When the empty canvas is dragged by (40, -25) Then the building moves by (40, -25)", () => {
      // Given
      mount();

      // When
      drag(screen.getByTestId("canvas"), 40, -25);

      // Then
      expect(offset()).toEqual({ x: 40, y: -25 });
    });

    it("Given the building at rest When a drag by (40, -25) starts on core's hit outline and ends with a click there Then the building moves and core does not open", () => {
      // Given
      const { onOpen } = mount();

      // When
      drag(hitOf("core"), 40, -25);
      fireEvent.click(hitOf("core"));

      // Then
      expect(offset()).toEqual({ x: 40, y: -25 });
      expect(onOpen).not.toHaveBeenCalled();
    });

    it("Given core's build card open When a drag by (40, -25) starts on the card Then the building does not move", () => {
      // Given
      mount({ core: snapshot(STATIONS, BUILD_ONE) });
      fireEvent.mouseEnter(stationOf("core", "build"));

      // When
      drag(screen.getByTestId("station-card-core-build"), 40, -25);

      // Then
      expect(offset()).toEqual({ x: 0, y: 0 });
    });

    it("Given the building at rest When a drag by (40, -25) starts on the zoom control's + Then the building does not move", () => {
      // Given
      mount();

      // When
      drag(screen.getByTestId("zoom-plus"), 40, -25);

      // Then
      expect(offset()).toEqual({ x: 0, y: 0 });
    });

    it("Given the building When the pointer is pressed on core's hit outline, moved 3 px and released with a click Then core opens", () => {
      // Given
      const { onOpen } = mount();

      // When
      drag(hitOf("core"), 3, 0);
      fireEvent.click(hitOf("core"));

      // Then
      expect(onOpen).toHaveBeenCalledExactlyOnceWith("core");
    });

    it("Given the building When the pointer is pressed on core's hit outline, moved 4 px and released with a click Then core does not open", () => {
      // Given
      const { onOpen } = mount();

      // When
      drag(hitOf("core"), 4, 0);
      fireEvent.click(hitOf("core"));

      // Then
      expect(onOpen).not.toHaveBeenCalled();
    });

    it("Given core's build card open When the pointer is pressed on the row of #1, moved 4 px and released with a click Then the ticket does not open", () => {
      // Given
      const { onWorkItem } = mount({ core: snapshot(STATIONS, BUILD_ONE) });
      fireEvent.mouseEnter(stationOf("core", "build"));

      // When
      drag(screen.getByTestId("station-row-C-1"), 4, 0);
      fireEvent.click(screen.getByTestId("station-row-C-1"));

      // Then
      expect(onWorkItem).not.toHaveBeenCalled();
    });

    it("Given core's build card open When the row of #1 is pressed, released in place and clicked Then ticket t1 on core opens", () => {
      // Given
      const { onWorkItem } = mount({ core: snapshot(STATIONS, BUILD_ONE) });
      fireEvent.mouseEnter(stationOf("core", "build"));

      // When
      drag(screen.getByTestId("station-row-C-1"), 0, 0);
      fireEvent.click(screen.getByTestId("station-row-C-1"));

      // Then
      expect(onWorkItem).toHaveBeenCalledExactlyOnceWith("core", "t1");
    });

    it("Given a drag that did not end in a click When core's hit outline is pressed and released in place later Then core opens", () => {
      // Given
      const { onOpen } = mount();
      drag(screen.getByTestId("canvas"), 40, -25);

      // When
      press(hitOf("core"));

      // Then
      expect(onOpen).toHaveBeenCalledExactlyOnceWith("core");
    });

    it("Given the building zoomed to 110% When it is dragged by (40, -25) Then the hash keeps only the zoom", () => {
      // Given
      mount();
      fireEvent.click(screen.getByTestId("zoom-plus"));

      // When
      drag(screen.getByTestId("canvas"), 40, -25);

      // Then
      expect(window.location.hash).toBe("#overview/zoom=110");
    });

    it.each(["zoom-value", "zoom-fit"])("Given the building dragged by (40, -25) When %s is clicked Then it is back at 0,0 at 100%", (testId) => {
      // Given
      mount();
      drag(screen.getByTestId("canvas"), 40, -25);
      expect(offset()).toEqual({ x: 40, y: -25 });

      // When
      press(screen.getByTestId(testId));

      // Then
      expect(screen.getByTestId("building").style.transform).toBe("");
      expect(screen.getByTestId("zoom-value").textContent).toBe("100%");
    });
  });

  describe("zooming with Ctrl or ⌘ and the wheel", () => {
    const CANVAS = { left: 200, top: 100, width: 800, height: 600 };
    const CENTRE = { x: CANVAS.left + CANVAS.width / 2, y: CANVAS.top + CANVAS.height / 2 };
    const zoomValue = () => screen.getByTestId("zoom-value").textContent;
    // The building's offset and scale as its transform states them; at rest it has none, which is 0,0 at scale 1.
    const view = () => {
      const transform = screen.getByTestId("building").style.transform;
      const moved = /translate\(([^,()]+)px, ([^,()]+)px\)/.exec(transform);
      const scaled = /scale\(([^()]+)\)/.exec(transform);
      return { x: moved ? Number(moved[1]) : 0, y: moved ? Number(moved[2]) : 0, s: scaled ? Number(scaled[1]) : 1 };
    };
    // jsdom lays nothing out, so the canvas is given a place on screen as a browser would.
    const placeCanvas = () => {
      const canvas = screen.getByTestId("canvas");
      vi.spyOn(canvas, "getBoundingClientRect").mockReturnValue({
        ...CANVAS,
        x: CANVAS.left,
        y: CANVAS.top,
        right: CANVAS.left + CANVAS.width,
        bottom: CANVAS.top + CANVAS.height,
        toJSON: () => ({}),
      });
      return canvas;
    };
    const wheel = (init: WheelEventInit, times = 1) => {
      for (let i = 0; i < times; i += 1) fireEvent.wheel(screen.getByTestId("canvas"), { clientX: CENTRE.x, clientY: CENTRE.y, ...init });
    };
    const drag = (dx: number, dy: number) => {
      const canvas = screen.getByTestId("canvas");
      fireEvent.mouseDown(canvas, { button: 0, clientX: 100, clientY: 100 });
      fireEvent.mouseMove(window, { clientX: 100 + dx, clientY: 100 + dy });
      fireEvent.mouseUp(window, { clientX: 100 + dx, clientY: 100 + dy });
    };

    beforeEach(() => window.history.replaceState(null, "", "/#overview"));
    afterEach(() => {
      window.history.replaceState(null, "", "/");
      vi.restoreAllMocks();
    });

    it("Given the building at 100% When the canvas gets one Ctrl wheel up Then it reads 110% and the hash is #overview/zoom=110", () => {
      // Given
      mount();

      // When
      wheel({ deltaY: -100, ctrlKey: true });

      // Then
      expect(zoomValue()).toBe("110%");
      expect(window.location.hash).toBe("#overview/zoom=110");
    });

    it("Given the building at 100% When the canvas gets one ⌘ wheel up Then it reads 110% and the hash is #overview/zoom=110", () => {
      // Given
      mount();

      // When
      wheel({ deltaY: -100, metaKey: true });

      // Then
      expect(zoomValue()).toBe("110%");
      expect(window.location.hash).toBe("#overview/zoom=110");
    });

    it("Given the building at 100% When a pinch sends a small wheel down with ctrlKey Then it reads 90% and the hash is #overview/zoom=90", () => {
      // Given
      mount();

      // When
      wheel({ deltaY: 2.5, ctrlKey: true });

      // Then
      expect(zoomValue()).toBe("90%");
      expect(window.location.hash).toBe("#overview/zoom=90");
    });

    it.each(["ctrlKey", "metaKey"])("Given the building at 100% and at rest When a pinch with %s carries no vertical delta Then the zoom, the transform and the hash are unchanged", (key) => {
      // Given
      mount();
      placeCanvas();

      // When
      wheel({ deltaY: 0, deltaX: 3, [key]: true, clientX: CENTRE.x + 100, clientY: CENTRE.y + 50 });

      // Then
      expect(zoomValue()).toBe("100%");
      expect(screen.getByTestId("building").style.transform).toBe("");
      expect(window.location.hash).toBe("#overview");
    });

    it("Given the building at 100% When the canvas gets fifteen Ctrl wheels up Then the zoom stops at 200%", () => {
      // Given
      mount();

      // When
      wheel({ deltaY: -100, ctrlKey: true }, 15);

      // Then
      expect(zoomValue()).toBe("200%");
      expect(window.location.hash).toBe("#overview/zoom=200");
    });

    it("Given the building at 100% When the canvas gets fifteen Ctrl wheels down Then the zoom stops at 50%", () => {
      // Given
      mount();

      // When
      wheel({ deltaY: 100, ctrlKey: true }, 15);

      // Then
      expect(zoomValue()).toBe("50%");
      expect(window.location.hash).toBe("#overview/zoom=50");
    });

    it("Given the building dragged by (40, -25) When a Ctrl wheel up zooms at a pointer 100 px right and 50 px below the canvas centre Then the building point under the pointer stays there", () => {
      // Given
      mount();
      placeCanvas();
      drag(40, -25);
      const before = view();
      const point = { x: (100 - before.x) / before.s, y: (50 - before.y) / before.s };

      // When
      wheel({ deltaY: -100, ctrlKey: true, clientX: CENTRE.x + 100, clientY: CENTRE.y + 50 });

      // Then
      const after = view();
      expect(after.s).toBeCloseTo(1.1, 10);
      expect(Math.abs(after.x + point.x * after.s - 100)).toBeLessThan(1e-6);
      expect(Math.abs(after.y + point.y * after.s - 50)).toBeLessThan(1e-6);
    });

    it("Given the building dragged by (40, -25) When three Ctrl wheels zoom it at a pointer off the centre Then the hash names only the zoom", () => {
      // Given
      mount();
      placeCanvas();
      drag(40, -25);

      // When
      wheel({ deltaY: -100, ctrlKey: true, clientX: CENTRE.x + 100, clientY: CENTRE.y + 50 }, 3);

      // Then
      expect(window.location.hash).toBe("#overview/zoom=130");
    });

    describe("after a drag and a zoom to 140%", () => {
      const BUILD_ONE = [ticket(1, "running", "build")];
      const moveAndZoom = () => {
        placeCanvas();
        drag(40, -25);
        wheel({ deltaY: -100, ctrlKey: true, clientX: CENTRE.x + 100, clientY: CENTRE.y + 50 }, 4);
        expect(zoomValue()).toBe("140%");
      };

      it("Given the building moved and at 140% When the pointer enters floor-core Then core is lifted", () => {
        // Given
        mount();
        moveAndZoom();

        // When
        fireEvent.mouseEnter(screen.getByTestId("floor-core"));

        // Then
        expect(isHighlighted("core")).toBe(true);
      });

      it("Given the building moved and at 140% When the pointer enters core's build target Then build's card shows", () => {
        // Given
        mount({ core: snapshot(STATIONS, BUILD_ONE) });
        moveAndZoom();

        // When
        fireEvent.mouseEnter(stationOf("core", "build"));

        // Then
        expect(screen.queryByTestId("station-card-core-build")).not.toBeNull();
      });

      it("Given the building moved and at 140% with build's card open When the pointer moves from the target onto the card Then the card stays", () => {
        // Given
        mount({ core: snapshot(STATIONS, BUILD_ONE) });
        moveAndZoom();
        fireEvent.mouseEnter(stationOf("core", "build"));
        const card = screen.getByTestId("station-card-core-build");

        // When
        fireEvent.mouseLeave(stationOf("core", "build"), { relatedTarget: card });
        fireEvent.mouseEnter(card);

        // Then
        expect(screen.queryByTestId("station-card-core-build")).not.toBeNull();
      });
    });
  });
});
