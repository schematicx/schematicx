import { describe, expect, it } from "vitest";
import { build, dedupe, elbowLine, lineHandles, pointsOf, score, type Pt, type Rect } from "./mapLines";

const station: Rect = { x: 100, y: 100, w: 100, h: 60 };
const far: Rect = { x: 1000, y: 1000, w: 100, h: 60 };
const target: Rect = { x: 600, y: 100, w: 100, h: 60 };

function enters(path: Pt[], n: Rect): boolean {
  for (let i = 0; i < path.length - 1; i++) {
    for (let k = 0; k <= 50; k++) {
      const x = path[i]!.x + ((path[i + 1]!.x - path[i]!.x) * k) / 50;
      const y = path[i]!.y + ((path[i + 1]!.y - path[i]!.y) * k) / 50;
      if (x > n.x && x < n.x + n.w && y > n.y && y < n.y + n.h) return true;
    }
  }
  return false;
}

const leavingRight = { side: "r", t: 0.5 } as const;
const leavingBottom = { side: "b", t: 0.5 } as const;
const enteringLeft = { side: "l", t: 0.5 } as const;

describe("build leaving a station sideways", () => {
  it("Given a corner behind the right side and above the station When built Then the line goes out, up and back without entering the station", () => {
    // Given
    const corner: [number, number][] = [[150, 60]];

    // When
    const path = build(station, target, corner, leavingRight, enteringLeft);

    // Then
    expect(path.slice(0, 4)).toEqual([{ x: 200, y: 130 }, { x: 218, y: 130 }, { x: 218, y: 60 }, { x: 150, y: 60 }]);
    expect(enters(path.slice(0, 4), station)).toBe(false);
  });

  it("Given a corner behind the right side within the station's height near its top When built Then the line detours over the top", () => {
    // Given
    const corner: [number, number][] = [[150, 90]];

    // When
    const path = build(station, target, corner, leavingRight, enteringLeft);

    // Then
    expect(path.slice(0, 5)).toEqual([{ x: 200, y: 130 }, { x: 218, y: 130 }, { x: 218, y: 82 }, { x: 150, y: 82 }, { x: 150, y: 90 }]);
    expect(enters(path.slice(0, 5), station)).toBe(false);
  });

  it("Given a corner behind the right side within the station's height near its bottom When built Then the line detours under the bottom", () => {
    // Given
    const corner: [number, number][] = [[150, 170]];

    // When
    const path = build(station, target, corner, leavingRight, enteringLeft);

    // Then
    expect(path.slice(0, 4)).toEqual([{ x: 200, y: 130 }, { x: 218, y: 130 }, { x: 218, y: 178 }, { x: 150, y: 178 }]);
    expect(enters(path.slice(0, 4), station)).toBe(false);
  });

  it("Given a corner ahead of the right side When built Then the line runs straight out and turns at the corner", () => {
    // Given
    const corner: [number, number][] = [[400, 40]];

    // When
    const path = build(station, target, corner, leavingRight, enteringLeft);

    // Then
    expect(path.slice(0, 3)).toEqual([{ x: 200, y: 130 }, { x: 400, y: 130 }, { x: 400, y: 40 }]);
  });

  it("Given a corner behind the bottom side and right of the station When built Then the line goes down, across and back up without entering the station", () => {
    // Given
    const corner: [number, number][] = [[260, 150]];

    // When
    const path = build(station, target, corner, leavingBottom, enteringLeft);

    // Then
    expect(path.slice(0, 4)).toEqual([{ x: 150, y: 160 }, { x: 150, y: 178 }, { x: 260, y: 178 }, { x: 260, y: 150 }]);
    expect(enters(path.slice(0, 3), station)).toBe(false);
  });

  it("Given a corner behind the bottom side and within the station's width near its right When built Then the line detours around the right edge", () => {
    // Given
    const corner: [number, number][] = [[190, 165]];

    // When
    const path = build(station, target, corner, leavingBottom, enteringLeft);

    // Then
    expect(path.slice(0, 5)).toEqual([{ x: 150, y: 160 }, { x: 150, y: 178 }, { x: 218, y: 178 }, { x: 218, y: 165 }, { x: 190, y: 165 }]);
    expect(enters(path.slice(0, 5), station)).toBe(false);
  });

  it("Given a corner behind the bottom side and within the station's width near its left When built Then the line detours around the left edge", () => {
    // Given
    const corner: [number, number][] = [[110, 165]];

    // When
    const path = build(station, target, corner, leavingBottom, enteringLeft);

    // Then
    expect(path.slice(0, 5)).toEqual([{ x: 150, y: 160 }, { x: 150, y: 178 }, { x: 82, y: 178 }, { x: 82, y: 165 }, { x: 110, y: 165 }]);
    expect(enters(path.slice(0, 5), station)).toBe(false);
  });

  it("Given a corner straight below the bottom side When built Then the line runs straight down and turns at the corner", () => {
    // Given
    const corner: [number, number][] = [[300, 300]];

    // When
    const path = build(station, target, corner, leavingBottom, enteringLeft);

    // Then
    expect(path.slice(0, 3)).toEqual([{ x: 150, y: 160 }, { x: 150, y: 300 }, { x: 300, y: 300 }]);
  });

  it("Given a corner straight below the bottom end closer than the stub When built Then the line runs straight down to it", () => {
    // Given
    const corner: [number, number][] = [[150, 172], [650, 172]];

    // When
    const path = build(station, target, corner, leavingBottom, { side: "b", t: 0.5 });

    // Then
    expect(path.slice(0, 3)).toEqual([{ x: 150, y: 160 }, { x: 150, y: 172 }, { x: 650, y: 172 }]);
  });

  it("Given a corner straight right of the right end closer than the stub When built Then the line runs straight out to it", () => {
    // Given
    const corner: [number, number][] = [[210, 130], [210, 300]];

    // When
    const path = build(station, far, corner, leavingRight, enteringLeft);

    // Then
    expect(path.slice(0, 3)).toEqual([{ x: 200, y: 130 }, { x: 210, y: 130 }, { x: 210, y: 300 }]);
  });
});

describe("score", () => {
  it("Given a path with a repeated point When scored Then the repeat adds no bend penalty", () => {
    // Given
    const path = [{ x: 0, y: 0 }, { x: 0, y: 0 }, { x: 100, y: 0 }];

    // When
    const result = score(path, far, far);

    // Then
    expect(result).toBe(100);
  });

  it("Given a path that turns back on itself When scored Then it costs its length plus the turn-back penalty", () => {
    // Given
    const path = [{ x: 0, y: 0 }, { x: 100, y: 0 }, { x: 50, y: 0 }];

    // When
    const result = score(path, far, far);

    // Then
    expect(result).toBe(150 + 3000);
  });

  it("Given a path with one right-angle bend When scored Then it costs its length plus the bend penalty", () => {
    // Given
    const path = [{ x: 0, y: 0 }, { x: 100, y: 0 }, { x: 100, y: 100 }];

    // When
    const result = score(path, far, far);

    // Then
    expect(result).toBe(200 + 24);
  });
});

describe("elbowLine with a saved shape lacking its ends", () => {
  const from: Rect = { x: 100, y: 100, w: 100, h: 60 };
  const to: Rect = { x: 400, y: 300, w: 100, h: 60 };

  it("Given two saved corners and no ends When drawn Then each end is picked on the side facing its corner", () => {
    // Given
    const shape = { c: [[300, 130], [300, 330]] as [number, number][] };

    // When
    const elbow = elbowLine("a", "b", from, to, [from, to], shape, false);

    // Then
    expect(pointsOf(elbow.d)).toEqual([{ x: 200, y: 130 }, { x: 300, y: 130 }, { x: 300, y: 330 }, { x: 400, y: 330 }]);
  });

  it("Given one saved corner and no ends When drawn Then the line leaves the first station and reaches the second without entering either", () => {
    // Given
    const shape = { c: [[300, 130]] as [number, number][] };

    // When
    const elbow = elbowLine("a", "b", from, to, [from, to], shape, false);

    // Then
    const path = pointsOf(elbow.d);
    expect(path[0]).toEqual({ x: 200, y: 130 });
    expect(enters(path, from)).toBe(false);
    expect(enters(path, to)).toBe(false);
  });

  it("Given a saved first end only When drawn Then the line leaves from that end", () => {
    // Given
    const shape = { c: [[300, 130], [300, 330]] as [number, number][], a0: { side: "t", t: 0.5 } as const };

    // When
    const elbow = elbowLine("a", "b", from, to, [from, to], shape, false);

    // Then
    expect(pointsOf(elbow.d)[0]).toEqual({ x: 150, y: 100 });
  });
});

describe("elbowLine for a pair of opposite lines", () => {
  const left: Rect = { x: 100, y: 100, w: 100, h: 60 };
  const right: Rect = { x: 400, y: 100, w: 100, h: 60 };

  it("Given two stations level with each other When both directions are drawn Then they run 22px apart, each on the left of its direction", () => {
    // Given
    const rects = [left, right];

    // When
    const eastbound = elbowLine("a", "b", left, right, rects, undefined, true);
    const westbound = elbowLine("b", "a", right, left, rects, undefined, true);

    // Then
    expect(pointsOf(eastbound.d).every((p) => p.y === 119)).toBe(true);
    expect(pointsOf(westbound.d).every((p) => p.y === 141)).toBe(true);
    expect(eastbound.labelY).toBe(119);
    expect(westbound.labelY).toBe(141);
  });

  it("Given a line with no twin When drawn Then it runs straight through the middle of both stations' sides", () => {
    // Given
    const rects = [left, right];

    // When
    const elbow = elbowLine("a", "b", left, right, rects, undefined, false);

    // Then
    expect(pointsOf(elbow.d).every((p) => p.y === 130)).toBe(true);
    expect(elbow.labelY).toBe(130);
  });
});

describe("dedupe", () => {
  it("Given consecutive points closer than half a pixel When deduped Then only the first stays", () => {
    // Given
    const pts = [{ x: 0, y: 0 }, { x: 0.2, y: 0.1 }, { x: 10, y: 0 }];

    // When
    const result = dedupe(pts);

    // Then
    expect(result).toEqual([{ x: 0, y: 0 }, { x: 10, y: 0 }]);
  });
});

describe("lineHandles", () => {
  const into: Rect = { x: 400, y: 150, w: 100, h: 100 };

  it("Given a path with a single point When handles are placed Then there are none", () => {
    // Given
    const d = "M10,10";

    // When
    const handles = lineHandles(d, into, null);

    // Then
    expect(handles).toEqual([]);
  });

  it("Given a short run at the start When handles are placed Then that run gets no handle but the longer runs do", () => {
    // Given
    const d = "M0,0 L30,0 L30,200 L400,200";

    // When
    const handles = lineHandles(d, into, null);

    // Then
    expect(handles).toEqual([
      { id: "seg-1", kind: "seg", x: 30, y: 100, hz: false, from: 1, to: 2 },
      { id: "seg-2", kind: "seg", x: 215, y: 200, hz: true, from: 2, to: 3 },
      { id: "a0", kind: "a0", x: 0, y: 0, hz: false },
      { id: "a1", kind: "a1", x: 384, y: 200, hz: false },
    ]);
  });

  it("Given a short run at the end When handles are placed Then that run gets no handle", () => {
    // Given
    const d = "M0,200 L370,200 L370,100 L400,100";
    const rightOf: Rect = { x: 400, y: 50, w: 100, h: 100 };

    // When
    const handles = lineHandles(d, rightOf, null).filter((h) => h.kind === "seg");

    // Then
    expect(handles.map((h) => h.id)).toEqual(["seg-0", "seg-1"]);
  });

  it("Given a label sitting on the middle of a run When handles are placed Then the handle moves along the run clear of the label", () => {
    // Given
    const d = "M0,0 L30,0 L30,200 L400,200";
    const label = { x: 30, y: 100 };

    // When
    const handle = lineHandles(d, into, label).find((h) => h.id === "seg-1")!;

    // Then
    expect(handle).toMatchObject({ x: 30, y: 40 });
  });

  it("Given a label covering every spot on a run When handles are placed Then the handle falls back to the run's middle", () => {
    // Given
    const d = "M0,0 L30,0 L30,60 L30,120 L400,120";
    const label = { x: 30, y: 60 };
    const wide: Rect = { x: 400, y: 70, w: 100, h: 100 };

    // When
    const handle = lineHandles(d, wide, label).find((h) => h.kind === "seg" && !h.hz)!;

    // Then
    expect(handle).toMatchObject({ x: 30, y: 60 });
  });

  it("Given consecutive collinear runs When handles are placed Then they merge into one handle spanning both", () => {
    // Given
    const d = "M0,0 L100,0 L200,0 L200,200";
    const below: Rect = { x: 150, y: 200, w: 100, h: 50 };

    // When
    const handles = lineHandles(d, below, null).filter((h) => h.kind === "seg");

    // Then
    expect(handles).toEqual([
      { id: "seg-0", kind: "seg", x: 100, y: 0, hz: true, from: 0, to: 2 },
      { id: "seg-1", kind: "seg", x: 200, y: 100, hz: false, from: 2, to: 3 },
    ]);
  });

  it("Given a path ending on a station's top side When handles are placed Then the end handle sits 16px outside that side", () => {
    // Given
    const d = "M0,0 L200,0 L200,200";
    const below: Rect = { x: 150, y: 200, w: 100, h: 50 };

    // When
    const handles = lineHandles(d, below, null);

    // Then
    expect(handles.find((h) => h.kind === "a1")).toMatchObject({ x: 200, y: 184 });
  });
});
