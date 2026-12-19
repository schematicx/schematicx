import { describe, expect, it } from "vitest";
import { dragHandle, lineHandles } from "./lineShape";
import type { Point } from "./editStationMap";

const card = (x: number, y: number) => ({ x, y });
const FROM = card(40, 60);
const TO = card(520, 60);
// From the bottom of FROM, down, across and up into the bottom of TO: three segments between its ends.
const ROUTE: Point[] = [
  { x: 115, y: 138 },
  { x: 115, y: 200 },
  { x: 595, y: 200 },
  { x: 595, y: 138 },
];

describe("lineHandles", () => {
  it("Given a line with three segments When its handles are listed Then there are its two ends and one middle handle", () => {
    // Given the route

    // When
    const handles = lineHandles(ROUTE);

    // Then
    expect(handles).toEqual([
      { id: "a0", x: 115, y: 138, className: "lo-h start" },
      { id: "s1", x: 355, y: 200, className: "lo-h seg hz" },
      { id: "a1", x: 595, y: 138, className: "lo-h end" },
    ]);
  });

  it("Given a straight line When its handles are listed Then only its ends have handles", () => {
    // Given
    const straight: Point[] = [
      { x: 190, y: 99 },
      { x: 280, y: 99 },
    ];

    // When
    const ids = lineHandles(straight).map((h) => h.id);

    // Then
    expect(ids).toEqual(["a0", "a1"]);
  });
});

describe("dragHandle", () => {
  it("Given a horizontal middle segment When its handle is dragged 30 down and 5 across Then the segment moves 30 down only", () => {
    // Given the route

    // When
    const shape = dragHandle(ROUTE, "s1", 5, 30, FROM, TO);

    // Then
    expect(shape).toEqual({
      c: [
        [115, 230],
        [595, 230],
      ],
      a0: { side: "b", t: 0.5 },
      a1: { side: "b", t: 0.5 },
    });
  });

  it("Given the end on TO's bottom When it is dragged onto TO's right side Then the end is the middle of that side", () => {
    // Given the route, whose end is at (595, 138)

    // When it moves to (672, 100), just right of TO's right side
    const shape = dragHandle(ROUTE, "a1", 77, -38, FROM, TO);

    // Then
    expect(shape.a1).toEqual({ side: "r", t: 0.5 });
    expect(shape.c).toEqual([
      [115, 200],
      [595, 200],
    ]);
  });

  it("Given the start on FROM's bottom When it is dragged along that side Then it slides there", () => {
    // Given the route, whose start is at (115, 138)

    // When it moves 45 right
    const shape = dragHandle(ROUTE, "a0", 45, 0, FROM, TO);

    // Then
    expect(shape.a0).toEqual({ side: "b", t: 0.8 });
  });
});
