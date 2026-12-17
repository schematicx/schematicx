import { describe, expect, it } from "vitest";
import type { MapStationWire } from "../types";
import { buildingView } from "./building";

const agent = (name: string): MapStationWire => ({ name, title: name.toUpperCase(), kind: "agent", spawned: 0 });
const wait = (name: string): MapStationWire => ({ name, title: name, kind: "wait", waitsFor: "pr_approved", spawned: 0 });
const firstX = (points: string) => Number(points.split(",")[0]);

describe("buildingView", () => {
  it("Given three factories When the building is laid out Then it has one floor each, numbered 1 to 3 in the given order", () => {
    // Given
    const floors = [
      { key: "bugs", stations: [agent("fix")] },
      { key: "core", stations: [agent("build")] },
      { key: "minimal", stations: [agent("answer")] },
    ];

    // When
    const view = buildingView(floors);

    // Then
    expect(view.floors.map((f) => [f.key, f.number])).toEqual([
      ["bugs", 1],
      ["core", 2],
      ["minimal", 3],
    ]);
  });

  it("Given three factories When the building is laid out Then floor 1 is lowest and each next floor sits higher", () => {
    // Given
    const floors = [
      { key: "bugs", stations: [] },
      { key: "core", stations: [] },
      { key: "minimal", stations: [] },
    ];

    // When
    const view = buildingView(floors);

    // Then
    const labelYs = view.floors.map((f) => f.label.y);
    expect(labelYs[0]).toBeGreaterThan(labelYs[1]!);
    expect(labelYs[1]).toBeGreaterThan(labelYs[2]!);
  });

  it("Given a factory with agent and wait stations When the building is laid out Then its floor has one block per agent station in definition order", () => {
    // Given
    const floors = [{ key: "full", stations: [agent("triage"), wait("sign_off"), agent("build"), agent("merge")] }];

    // When
    const view = buildingView(floors);

    // Then
    const blocks = view.floors[0]!.blocks;
    expect(blocks.map((b) => b.station)).toEqual(["triage", "build", "merge"]);
    const xs = blocks.map((b) => firstX(b.points));
    expect(xs).toEqual([...xs].sort((a, b) => a - b));
  });

  it("Given a factory with only wait stations When the building is laid out Then its floor is drawn with no blocks", () => {
    // Given
    const floors = [
      { key: "full", stations: [agent("build")] },
      { key: "waiting", stations: [wait("approval"), wait("release")] },
    ];

    // When
    const view = buildingView(floors);

    // Then
    expect(view.floors[1]!.blocks).toEqual([]);
    expect(view.floors[1]!.top).not.toBe("");
  });

  it("Given more floors When the building is laid out Then the drawing is taller by one floor spacing each, and its width stays", () => {
    // Given
    const two = [
      { key: "a", stations: [] },
      { key: "b", stations: [] },
    ];
    const three = [...two, { key: "c", stations: [] }];

    // When
    const small = buildingView(two);
    const tall = buildingView(three);

    // Then
    expect(tall.height - small.height).toBe(98);
    expect(tall.width).toBe(small.width);
  });

  it("Given several factories When the building is laid out Then every floor's slab and label lie inside the drawing", () => {
    // Given
    const floors = [
      { key: "a", stations: [agent("x")] },
      { key: "b", stations: [agent("y")] },
      { key: "c", stations: [agent("z")] },
    ];

    // When
    const view = buildingView(floors);

    // Then
    const coords = view.floors.flatMap((f) => [f.left, f.right, f.top].flatMap((p) => p.split(" ").map((pt) => pt.split(",").map(Number))));
    expect(Math.min(...coords.map(([x]) => x!))).toBeGreaterThanOrEqual(0);
    expect(Math.min(...coords.map(([, y]) => y!))).toBeGreaterThanOrEqual(0);
    expect(Math.max(...coords.map(([x]) => x!))).toBeLessThanOrEqual(view.width);
    expect(Math.max(...coords.map(([, y]) => y!))).toBeLessThanOrEqual(view.height);
    expect(Math.max(...view.floors.map((f) => f.label.x))).toBeLessThan(view.width);
  });
});
