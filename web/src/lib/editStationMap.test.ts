import { describe, expect, it } from "vitest";
import type { FactoryLayout, LineShape, MapEdgeWire, MapStationWire } from "../types";
import { CARD_H, CARD_W, stationMap, type MapCard, type Point } from "./editStationMap";

type Map = ReturnType<typeof stationMap>;

const station = (name: string, patch: Partial<MapStationWire> = {}): MapStationWire => ({ name, title: name, kind: "agent", spawned: 0, ...patch });
const next = (from: string, to: string, outcome?: string): MapEdgeWire => ({ from, to, kind: "next", ...(outcome ? { outcome } : {}) });
const spawn = (from: string, to: string): MapEdgeWire => ({ from, to, kind: "spawn" });
const namesInRow = (map: Map, row: number) =>
  map.cards.filter((c) => c.row === row).sort((a, b) => a.col - b.col).map((c) => c.name);
const card = (map: Map, name: string) => map.cards.find((c) => c.name === name)!;
const arrow = (map: Map, from: string, to: string) => map.arrows.find((a) => a.from === from && a.to === to)!;
// A point on the outline of a card, where an arrow leaves or enters it.
const onEdge = (c: MapCard, p: Point) => {
  const inside = p.x >= c.x && p.x <= c.x + CARD_W && p.y >= c.y && p.y <= c.y + CARD_H;
  return inside && (p.x === c.x || p.x === c.x + CARD_W || p.y === c.y || p.y === c.y + CARD_H);
};

// The shape of a factory with a spec step: triage sends work by size, review loops through fix, a wait station holds.
const STATIONS: MapStationWire[] = [
  station("triage", { title: "Triage", startsOn: { label: "factory:triage" } }),
  station("spec", { title: "Spec" }),
  station("spec_review", { title: "Spec review", kind: "wait", waitsFor: "spec_pr_approved" }),
  station("plan", { title: "Plan" }),
  station("build", { title: "Build" }),
  station("review", { title: "Review" }),
  station("fix", { title: "Fix" }),
  station("merge", { title: "Merge" }),
];
const EDGES: MapEdgeWire[] = [
  next("triage", "build", "xs"),
  next("triage", "build", "s"),
  next("triage", "plan", "m"),
  next("triage", "spec", "l"),
  next("triage", "spec", "xl"),
  next("spec", "spec_review"),
  next("spec_review", "plan"),
  next("plan", "build"),
  next("build", "review"),
  next("review", "merge", "pass"),
  next("review", "fix", "changes"),
  next("fix", "review"),
  next("merge", "end", "merged"),
  next("merge", "build", "conflict"),
];

describe("stationMap", () => {
  it("Given the spec factory's graph When laid out Then row 1 runs triage to plan, row 2 runs end to build, and fix sits under review", () => {
    // Given
    const stations = STATIONS;

    // When
    const map = stationMap(stations, EDGES);

    // Then
    expect(namesInRow(map, 0)).toEqual(["triage", "spec", "spec_review", "plan"]);
    expect(namesInRow(map, 1)).toEqual(["end", "merge", "review", "build"]);
    expect([card(map, "fix").col, card(map, "fix").row]).toEqual([card(map, "review").col, card(map, "review").row + 1]);
  });

  it("Given triage starts work and build does not When laid out Then only the triage card is an entry", () => {
    // Given
    const stations = [station("triage", { startsOn: { label: "factory:ready" } }), station("build")];

    // When
    const map = stationMap(stations, [next("triage", "build"), next("build", "end")]);

    // Then
    expect(map.cards.filter((c) => c.entry === true).map((c) => c.name)).toEqual(["triage"]);
  });

  it("Given an edge that leads to end When laid out Then an End card named end and titled End is drawn", () => {
    // Given
    const edges = [next("a", "b"), next("b", "end")];

    // When
    const map = stationMap([station("a"), station("b")], edges);

    // Then
    expect(card(map, "end")).toMatchObject({ name: "end", title: "End", kind: "end" });
  });

  it("Given no edge leads to end When laid out Then there is no End card", () => {
    // Given
    const edges = [next("a", "b")];

    // When
    const map = stationMap([station("a"), station("b")], edges);

    // Then
    expect(map.cards.map((c) => c.name)).toEqual(["a", "b"]);
  });

  it("Given the spec factory's graph When laid out Then there is one arrow per source and target pair", () => {
    // Given
    const pairs = new Set(EDGES.map((e) => `${e.from}>${e.to}`));

    // When
    const map = stationMap(STATIONS, EDGES);

    // Then
    expect(map.arrows.map((a) => `${a.from}>${a.to}`).sort()).toEqual([...pairs].sort());
  });

  it("Given triage reaches build with outcomes xs and s When laid out Then that arrow is labelled xs · s and one without outcomes has no label", () => {
    // Given
    const edges = EDGES;

    // When
    const map = stationMap(STATIONS, edges);

    // Then
    expect(arrow(map, "triage", "build").label).toBe("xs · s");
    expect(arrow(map, "spec", "spec_review").label).toBeNull();
  });

  it("Given a graph with one more station on the path When laid out Then it draws one more card and its edges", () => {
    // Given
    const base = stationMap(STATIONS, EDGES);
    const edges = [...EDGES.filter((e) => !(e.from === "merge" && e.to === "end")), next("merge", "qa", "merged"), next("qa", "end")];

    // When
    const map = stationMap([...STATIONS, station("qa")], edges);

    // Then
    expect(map.cards.length).toBe(base.cards.length + 1);
    expect(map.arrows.length).toBe(base.arrows.length + 1);
    expect(map.arrows.some((a) => a.from === "qa" && a.to === "end")).toBe(true);
  });

  it("Given a wait station with waitsFor and a plain station When laid out Then only the first card carries waitsFor", () => {
    // Given
    const stations = STATIONS;

    // When
    const map = stationMap(stations, EDGES);

    // Then
    expect(card(map, "spec_review").waitsFor).toBe("spec_pr_approved");
    expect(card(map, "spec_review").kind).toBe("wait");
    expect(card(map, "plan").waitsFor).toBeUndefined();
  });

  it("Given a station with two spawned agents When laid out Then its card carries the count", () => {
    // Given
    const stations = [station("build"), station("implement", { spawned: 2 })];

    // When
    const map = stationMap(stations, [spawn("build", "implement"), next("build", "end")]);

    // Then
    expect([card(map, "implement").spawned, card(map, "build").spawned]).toEqual([2, 0]);
  });

  it("Given a loop-only station branching from the first station When laid out Then it sits right under it", () => {
    // Given
    const stations = [station("a"), station("b"), station("side")];
    const edges = [next("a", "b"), next("a", "side", "x"), next("side", "a"), next("b", "end")];

    // When
    const map = stationMap(stations, edges);

    // Then
    expect([card(map, "side").col, card(map, "side").row]).toEqual([card(map, "a").col, card(map, "a").row + 1]);
  });

  describe("spawn edges", () => {
    // The full factory: build spawns implement, which only spawn edges reach.
    const stations = ["triage", "build", "implement", "review", "merge"].map((n) => station(n));
    const edges = [
      next("triage", "build"),
      next("build", "review"),
      spawn("build", "implement"),
      next("review", "merge", "pass"),
      next("review", "build", "changes"),
      next("merge", "end", "merged"),
    ];

    it("Given a station only a spawn edge reaches When laid out Then it sits under its spawner and not on the longest path", () => {
      // Given the full factory, where build spawns implement
      const factory = { stations, edges };

      // When laid out
      const map = stationMap(factory.stations, factory.edges);

      // Then
      expect(namesInRow(map, 0)).toEqual(["triage", "build", "review", "merge"]);
      expect([card(map, "implement").col, card(map, "implement").row]).toEqual([card(map, "build").col, card(map, "build").row + 1]);
    });

    it("Given a spawn edge When laid out Then its arrow is a spawn arrow without a label", () => {
      // Given the full factory, where build spawns implement
      const factory = { stations, edges };

      // When laid out
      const map = stationMap(factory.stations, factory.edges);

      // Then
      expect(arrow(map, "build", "implement")).toMatchObject({ kind: "spawn", label: null, outcomes: [] });
      expect(arrow(map, "build", "review").kind).toBe("next");
    });

    it.each([
      ["side by side", [next("build", "fix"), spawn("build", "fix")]],
      ["with fix below build", [next("build", "review"), next("review", "end"), next("build", "fix"), spawn("build", "fix")]],
    ])("Given a next and a spawn edge from build to fix %s When laid out Then their lines share no point and both end on the cards", (_, pair) => {
      // Given
      const both = [station("build"), station("review"), station("fix")];

      // When
      const map = stationMap(both, pair);

      // Then
      const [solid, dashed] = ["next", "spawn"].map((kind) => map.arrows.find((a) => a.from === "build" && a.to === "fix" && a.kind === kind)!.points);
      const [start, end] = [dashed!.at(0)!, dashed!.at(-1)!];
      expect([onEdge(card(map, "build"), start), onEdge(card(map, "fix"), end)]).toEqual([true, true]);
      expect([start, end]).not.toContainEqual(solid!.at(0));
      expect([start, end]).not.toContainEqual(solid!.at(-1));
      const solidPoints = new Set(solid!.map((p) => `${p.x},${p.y}`));
      expect(dashed!.filter((p) => solidPoints.has(`${p.x},${p.y}`))).toEqual([]);
    });

    it("Given a spawn edge that would make a longer chain When laid out Then the longest path still follows next edges only", () => {
      // Given
      const chain = [station("a"), station("b"), station("c"), station("d")];
      const withSpawn = [next("a", "b"), next("b", "end"), spawn("b", "c"), next("c", "d")];

      // When
      const map = stationMap(chain, withSpawn);

      // Then
      expect(namesInRow(map, 0)).toEqual(["a", "b", "end"]);
      expect(card(map, "c").row).toBe(1);
    });
  });

  describe("arrows in a six-card chain wrapping onto a second row", () => {
    const chain = ["a", "b", "c", "d", "e"].map((n) => station(n));
    const forwardEdges = [next("a", "b"), next("b", "c"), next("c", "d"), next("d", "e"), next("e", "end")];

    it("Given a return edge between neighbours on the right-to-left row When laid out Then it loops under the map and enters the target from its right", () => {
      // Given
      const edges = [...forwardEdges, next("end", "e", "retry")];

      // When
      const map = stationMap(chain, edges);

      // Then
      const pts = arrow(map, "end", "e").points;
      const lowest = Math.max(...map.cards.map((c) => c.y + CARD_H));
      expect(Math.max(...pts.map((p) => p.y))).toBeGreaterThan(lowest);
      expect(pts.at(-1)!.x).toBe(card(map, "e").x + CARD_W);
    });

    it("Given a station off the main path placed on the same row as a path station When it points at that station Then the arrow loops under the map", () => {
      // Given
      const stations = [...chain, station("side")];
      const edges = [...forwardEdges, next("a", "side"), next("side", "end")];

      // When
      const map = stationMap(stations, edges);

      // Then
      const pts = arrow(map, "side", "end").points;
      expect(card(map, "side").row).toBe(card(map, "end").row);
      expect(Math.max(...pts.map((p) => p.y))).toBeGreaterThan(Math.max(...map.cards.map((c) => c.y + CARD_H)));
    });

    it("Given an edge from the first row to a station on the next row in another column When laid out Then the arrow leaves the source bottom and enters the target top", () => {
      // Given
      const edges = [...forwardEdges, next("a", "e", "skip")];

      // When
      const map = stationMap(chain, edges);

      // Then
      const pts = arrow(map, "a", "e").points;
      expect(pts[0]!.y).toBe(card(map, "a").y + CARD_H);
      expect(pts.at(-1)!.y).toBe(card(map, "e").y);
    });

    it("Given a return edge pointing left on the same row When laid out Then it loops under the map and enters the target from its left", () => {
      // Given
      const edges = [...forwardEdges, next("c", "a", "redo")];

      // When
      const map = stationMap(chain, edges);

      // Then
      const pts = arrow(map, "c", "a").points;
      const lowest = Math.max(...map.cards.map((c) => c.y + CARD_H));
      const leftmost = Math.min(...map.cards.map((c) => c.x));
      expect(card(map, "c").row).toBe(card(map, "a").row);
      expect(Math.max(...pts.map((p) => p.y))).toBeGreaterThan(lowest);
      expect(pts.map((p) => p.x)).toContain(leftmost - 40);
      expect(pts.at(-1)!.x).toBe(card(map, "a").x);
    });

    it("Given a return edge from the second row to another column on the first row When laid out Then it leaves the source top and enters the target bottom", () => {
      // Given
      const edges = [...forwardEdges, next("end", "a", "restart")];

      // When
      const map = stationMap(chain, edges);

      // Then
      const pts = arrow(map, "end", "a").points;
      expect(pts[0]!.y).toBe(card(map, "end").y);
      expect(pts.at(-1)!.y).toBe(card(map, "a").y + CARD_H);
    });

    it("Given an edge from a station to itself and an edge to an unknown station When laid out Then the self edge is not drawn and the edge to the unknown station is drawn as an unconnected line", () => {
      // Given
      const edges = [...forwardEdges, next("b", "b", "again"), next("c", "ghost"), next("ghost", "c")];

      // When
      const map = stationMap(chain, edges);

      // Then
      expect(map.arrows.map((a) => `${a.from}>${a.to}`).sort()).toEqual([...forwardEdges.map((e) => `${e.from}>${e.to}`), "c>ghost"].sort());
    });
  });

  describe("a stored layout", () => {
    const build0 = () => card(stationMap(STATIONS, EDGES), "build");
    const lines = (key: string, shape: LineShape): FactoryLayout => ({ pos: {}, lines: { [key]: shape } });

    it.each<[string, FactoryLayout, string, { x: number; y: number }]>([
      ["fix at a stored position", { pos: { fix: [700, 410] }, lines: {} }, "fix", { x: 700, y: 410 }],
      ["a position for a station the factory lacks", { pos: { ghost: [700, 410] }, lines: {} }, "fix", { x: 520, y: 380 }],
      ["only a line shape", lines("merge>build", { c: [[355, 500]] }), "fix", { x: 520, y: 380 }],
    ])("Given %s When laid out Then the card is drawn where the layout says, or where it is computed", (_name, layout, name, want) => {
      // Given
      const stored = layout;

      // When
      const map = stationMap(STATIONS, EDGES, stored);

      // Then
      expect({ x: card(map, name).x, y: card(map, name).y }).toEqual(want);
    });

    it.each<[string, LineShape, Point[]]>([
      [
        "corners under the map and both ends chosen",
        { c: [[355, 500], [835, 500]], a0: { side: "b", t: 0.5 }, a1: { side: "r", t: 0.25 } },
        [{ x: 355, y: 298 }, { x: 355, y: 500 }, { x: 835, y: 500 }, { x: 910, y: 239.5 }],
      ],
      [
        "corners under the map and no ends chosen",
        { c: [[355, 500], [835, 500]] },
        [{ x: 355, y: 298 }, { x: 355, y: 500 }, { x: 835, y: 500 }, { x: 835, y: 298 }],
      ],
      ["no corners and no ends chosen", { c: [] }, [{ x: 430, y: 259 }, { x: 760, y: 259 }]],
    ])("Given the merge to build line stored with %s When laid out Then its path runs from end to end through the corners", (_name, shape, want) => {
      // Given
      const layout = lines("merge>build", shape);

      // When
      const map = stationMap(STATIONS, EDGES, layout);

      // Then
      expect(arrow(map, "merge", "build").points).toEqual(want);
    });

    it.each<[string, [number, number]]>([
      ["a little lower", [build0().x, build0().y + 60]],
      ["a little to the right", [build0().x + 37, build0().y]],
      ["between rows and columns", [build0().x - 101, build0().y + 83]],
    ])("Given build moved %s off its grid place When laid out Then each of its lines meets it on its edge at a right angle", (_name, at) => {
      // Given
      const layout: FactoryLayout = { pos: { build: at }, lines: {} };

      // When
      const map = stationMap(STATIONS, EDGES, layout);

      // Then
      const build = card(map, "build");
      for (const a of map.arrows.filter((x) => x.from === "build" || x.to === "build")) {
        const end = a.from === "build" ? a.points[0]! : a.points.at(-1)!;
        expect(onEdge(build, end), `${a.from}>${a.to} ends at ${end.x},${end.y}`).toBe(true);
        const square = a.points.slice(1).every((p, i) => p.x === a.points[i]!.x || p.y === a.points[i]!.y);
        expect(square, `${a.from}>${a.to} is ${a.d}`).toBe(true);
      }
    });

    it("Given a stored line for one edge When laid out Then the other edges keep their computed paths", () => {
      // Given
      const layout = lines("merge>build", { c: [[355, 500], [835, 500]] });

      // When
      const map = stationMap(STATIONS, EDGES, layout);

      // Then
      const computed = stationMap(STATIONS, EDGES);
      const others = (m: Map) => m.arrows.filter((a) => !(a.from === "merge" && a.to === "build")).map((a) => a.d);
      expect(others(map)).toEqual(others(computed));
    });

    it("Given a stored line whose corner lies below every card When laid out Then the map grows to hold it", () => {
      // Given
      const layout = lines("merge>build", { c: [[355, 900], [835, 900]] });

      // When
      const map = stationMap(STATIONS, EDGES, layout);

      // Then
      expect(map.height).toBe(900 + 150);
    });
  });
});
