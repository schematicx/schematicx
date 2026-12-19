import { describe, expect, it } from "vitest";
import { elbowLine } from "./mapLines";
import { moveEnd, moveSegment, projectOnEdge, shapeFromPath, sideMiddles, snapToMiddle } from "./lineDrag";

const station = { x: 100, y: 50, w: 150, h: 62 };
const merge = { x: 280, y: 220, w: 150, h: 62 };
const build = { x: 760, y: 220, w: 150, h: 62 };
const underneath = "M355,282 L355,470 L835,470 L835,282";

describe("projectOnEdge", () => {
  it("Given a pointer above a station When projected Then it lands on the top side at the same x", () => {
    // Given
    const pointer = { x: 175, y: 20 };

    // When
    const end = projectOnEdge(station, pointer);

    // Then
    expect(end).toEqual({ side: "t", t: 0.5 });
  });

  it("Given a pointer right of a station When projected Then it lands on the right side at the same y", () => {
    // Given
    const pointer = { x: 400, y: 80 };

    // When
    const end = projectOnEdge(station, pointer);

    // Then
    expect(end.side).toBe("r");
    expect(end.t).toBeCloseTo(30 / 62, 3);
  });

  it("Given a pointer past the corner When projected Then t stops short of the corner", () => {
    // Given
    const pointer = { x: 101, y: -20 };

    // When
    const end = projectOnEdge(station, pointer);

    // Then
    expect(end).toEqual({ side: "t", t: 0.06 });
  });
});

describe("snapToMiddle", () => {
  it("Given an end 13px from the middle of a horizontal side When snapped Then it moves to the middle", () => {
    // Given
    const end = { side: "t" as const, t: 0.5 + 13 / 150 };

    // When
    const snapped = snapToMiddle(station, end);

    // Then
    expect(snapped).toEqual({ side: "t", t: 0.5 });
  });

  it("Given an end 14.5px from the middle When snapped Then it stays where it is", () => {
    // Given
    const end = { side: "t" as const, t: 0.5 + 14.5 / 150 };

    // When
    const snapped = snapToMiddle(station, end);

    // Then
    expect(snapped).toEqual(end);
  });

  it("Given an end 13px from the middle of a vertical side When snapped Then the side's height is the measure", () => {
    // Given
    const end = { side: "l" as const, t: 0.5 - 13 / 62 };

    // When
    const snapped = snapToMiddle(station, end);

    // Then
    expect(snapped).toEqual({ side: "l", t: 0.5 });
  });

  it("Given a vertical side and an end 14.5px from the middle When snapped Then it stays where it is", () => {
    // Given
    const end = { side: "r" as const, t: 0.5 + 14.5 / 62 };

    // When
    const snapped = snapToMiddle(station, end);

    // Then
    expect(snapped).toEqual(end);
  });
});

describe("sideMiddles", () => {
  it("Given a station When its side middles are read Then there is one on each side", () => {
    // Given
    const rect = station;

    // When
    const dots = sideMiddles(rect);

    // Then
    expect(dots).toEqual([
      { side: "l", x: 100, y: 81 },
      { side: "r", x: 250, y: 81 },
      { side: "t", x: 175, y: 50 },
      { side: "b", x: 175, y: 112 },
    ]);
  });
});

describe("shapeFromPath", () => {
  it("Given a drawn path When its shape is read Then the corners are the inner points and the ends are the outer ones", () => {
    // Given
    const d = underneath;

    // When
    const shape = shapeFromPath(d, merge, build);

    // Then
    expect(shape).toEqual({ c: [[355, 470], [835, 470]], a0: { side: "b", t: 0.5 }, a1: { side: "b", t: 0.5 } });
  });
});

describe("moveSegment", () => {
  it("Given a short-stubbed middle run When it is moved 5px down Then the redrawn line keeps its 3 runs", () => {
    // Given
    const from = { x: 530, y: 220, w: 140, h: 62 };
    const to = { x: 651, y: 372, w: 150, h: 62 };
    const run = { from: 1, to: 2, hz: true };

    // When
    const shape = moveSegment("M606,282 L606,289 L726,289 L726,372", from, to, run, 5);

    // Then
    expect(elbowLine("a", "b", from, to, [from, to], shape, false).d).toBe("M606,282 L606,294 L726,294 L726,372");
  });

  it("Given a middle run When it is moved 30px sideways Then its corners move and the ends stay", () => {
    // Given
    const run = { from: 1, to: 2, hz: true };

    // When
    const shape = moveSegment(underneath, merge, build, run, 30);

    // Then
    expect(shape).toEqual({ c: [[355, 500], [835, 500]], a0: { side: "b", t: 0.5 }, a1: { side: "b", t: 0.5 } });
  });

  it("Given the first run When it is moved 15px Then its end slides along the station's side with it", () => {
    // Given
    const run = { from: 0, to: 1, hz: false };

    // When
    const shape = moveSegment(underneath, merge, build, run, 15);

    // Then
    expect(shape.c).toEqual([[370, 470], [835, 470]]);
    expect(shape.a0.side).toBe("b");
    expect(shape.a0.t).toBeCloseTo(0.6, 6);
    expect(shape.a1).toEqual({ side: "b", t: 0.5 });
  });

  it("Given the last run When it is moved 10px back Then the last end slides along the station's side with it", () => {
    // Given
    const run = { from: 2, to: 3, hz: false };

    // When
    const shape = moveSegment(underneath, merge, build, run, -10);

    // Then
    expect(shape.c).toEqual([[355, 470], [825, 470]]);
    expect(shape.a0).toEqual({ side: "b", t: 0.5 });
    expect(shape.a1.t).toBeCloseTo(0.5 - 10 / 150, 6);
  });

  it("Given the first run When it is dragged far past the side Then the end stops short of the corner and the run with it", () => {
    // Given
    const run = { from: 0, to: 1, hz: false };

    // When
    const shape = moveSegment(underneath, merge, build, run, 1000);

    // Then
    expect(shape.a0.t).toBeCloseTo(0.94, 6);
    expect(shape.c[0]).toEqual([355 + 66, 470]);
  });

  it("Given a straight line between two stations When it is moved Then both ends slide by the same amount", () => {
    // Given
    const below = { x: 280, y: 400, w: 150, h: 62 };
    const run = { from: 0, to: 1, hz: false };

    // When
    const shape = moveSegment("M355,282 L355,400", merge, below, run, 20);

    // Then
    expect(shape.c).toEqual([[375, 341]]);
    expect(shape.a0.t).toBeCloseTo(0.5 + 20 / 150, 6);
    expect(shape.a1).toEqual({ side: "t", t: shape.a0.t });
  });
});

describe("moveEnd", () => {
  it("Given a start end When it is dragged to within 14px of the side's middle Then it snaps to the middle", () => {
    // Given
    const dx = 10;

    // When
    const shape = moveEnd(underneath, merge, build, "a0", dx, 0);

    // Then
    expect(shape).toEqual({ c: [[355, 470], [835, 470]], a0: { side: "b", t: 0.5 }, a1: { side: "b", t: 0.5 } });
  });

  it("Given a start end When it is dragged just beyond 14px from the middle Then it does not snap", () => {
    // Given
    const dx = 15;

    // When
    const shape = moveEnd(underneath, merge, build, "a0", dx, 0);

    // Then
    expect(shape.a0).toEqual({ side: "b", t: 0.6 });
  });

  it("Given an end dragged round to another side When released Then it sits on that side", () => {
    // Given
    const pointerOffsetToRight = { dx: 90, dy: -40 };

    // When
    const shape = moveEnd(underneath, merge, build, "a0", pointerOffsetToRight.dx, pointerOffsetToRight.dy);

    // Then
    expect(shape.a0.side).toBe("r");
    expect(shape.a1).toEqual({ side: "b", t: 0.5 });
  });

  it("Given an end moved so the old corners would double back When dragged Then the corners are redrawn", () => {
    // Given
    const dx = 30;

    // When
    const shape = moveEnd(underneath, merge, build, "a0", dx, 0);

    // Then
    expect(shape.a0).toEqual({ side: "b", t: 0.7 });
    expect(shape.c).not.toEqual([[355, 470], [835, 470]]);
  });

  it("Given the last end When it is dragged Then the first end and the corners are kept", () => {
    // Given
    const dx = 5;

    // When
    const shape = moveEnd(underneath, merge, build, "a1", dx, 0);

    // Then
    expect(shape).toEqual({ c: [[355, 470], [835, 470]], a0: { side: "b", t: 0.5 }, a1: { side: "b", t: 0.5 } });
  });
});
