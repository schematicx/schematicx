import { describe, expect, it } from "vitest";
import { EDGES, FINAL, MINIMAL_EDGES, MINIMAL_STATIONS, STATIONS } from "../fixtures/oldFloors";
import type { StationEdge, StationInfo } from "../issueTypes";
import type { FactoryLayout } from "../types";
import { CARD_H, CARD_W, stationMap } from "./stationMap";

const point = (text: string): [number, number] => {
  const [x, y, ...rest] = text.split(",").map(Number);
  if (x === undefined || y === undefined || rest.length > 0) throw new Error(`not an x,y pair: ${text}`);
  return [x, y];
};

const namesInRow = (map: ReturnType<typeof stationMap>, row: number) =>
  map.cards.filter((c) => c.row === row).sort((a, b) => a.col - b.col).map((c) => c.name);
const station = (name: string, patch: Partial<StationInfo> = {}): StationInfo => ({ name, title: name, agent: true, ...patch });

describe("stationMap", () => {
  it("Given the beltify-factory graph When laid out Then row 1 runs triage to plan, row 2 runs done to build, and fix sits under review", () => {
    // Given
    const stations = STATIONS;

    // When
    const map = stationMap(stations, EDGES, FINAL);

    // Then
    expect(namesInRow(map, 0)).toEqual(["triage", "spec", "spec_review", "plan"]);
    expect(namesInRow(map, 1)).toEqual(["done", "merge", "review", "build"]);
    const review = map.cards.find((c) => c.name === "review")!;
    const fix = map.cards.find((c) => c.name === "fix")!;
    expect(fix.col).toBe(review.col);
    expect(fix.row).toBe(review.row + 1);
  });

  it("Given triage starts work and build does not When laid out Then only the triage card is an entry", () => {
    // Given
    const stations = [station("triage", { entry: true }), station("build")];

    // When
    const map = stationMap(stations, [{ from: "triage", to: "build" }, { from: "build", to: "done" }], { name: "done", title: "Done" });

    // Then
    expect(map.cards.filter((c) => c.entry === true).map((c) => c.name)).toEqual(["triage"]);
  });

  it("Given the beltify-factory graph When laid out Then there is one arrow per source and target pair", () => {
    // Given
    const pairs = new Set(EDGES.map((e) => `${e.from}>${e.to}`));

    // When
    const map = stationMap(STATIONS, EDGES, FINAL);

    // Then
    expect(map.arrows.map((a) => `${a.from}>${a.to}`).sort()).toEqual([...pairs].sort());
  });

  it("Given triage reaches build with outcomes xs and s When laid out Then that arrow is labelled xs · s", () => {
    // Given
    const edges = EDGES;

    // When
    const map = stationMap(STATIONS, edges, FINAL);

    // Then
    expect(map.arrows.find((a) => a.from === "triage" && a.to === "build")!.label).toBe("xs · s");
    expect(map.arrows.find((a) => a.from === "spec" && a.to === "spec_review")!.label).toBeNull();
  });

  it("Given the draft graph equals the live graph When laid out with the live graph Then every arrow path equals the live path", () => {
    // Given
    const live = { stations: STATIONS, edges: EDGES, final: FINAL };
    const plain = stationMap(STATIONS, EDGES, FINAL);

    // When
    const map = stationMap(STATIONS, EDGES, FINAL, live);

    // Then
    expect(map.arrows.map((a) => [a.from, a.to, a.d])).toEqual(plain.arrows.map((a) => [a.from, a.to, a.d]));
  });

  it("Given a new station connected from triage When laid out with the live graph Then the new edge joins triage's bottom to the new card's top and live paths are unchanged", () => {
    // Given
    const live = { stations: STATIONS, edges: EDGES, final: FINAL };
    const plain = stationMap(STATIONS, EDGES, FINAL);
    const edges: StationEdge[] = [...EDGES, { from: "triage", to: "qa" }];

    // When
    const map = stationMap([...STATIONS, station("qa")], edges, FINAL, live);

    // Then
    const added = map.arrows.find((a) => a.from === "triage" && a.to === "qa")!.d.replace(/^M/, "").split(" L").map(point);
    const [triage, qa] = ["triage", "qa"].map((n) => map.cards.find((c) => c.name === n)!);
    expect(added[0]).toEqual([triage!.x + CARD_W / 2, triage!.y + CARD_H]);
    expect(added.at(-1)).toEqual([qa!.x + CARD_W / 2, qa!.y]);
    for (const arrow of plain.arrows) {
      expect(map.arrows.find((a) => a.from === arrow.from && a.to === arrow.to)!.d).toBe(arrow.d);
    }
  });

  it("Given a station on the longest path is deleted When laid out with the live graph Then every arrow with a target joins its two cards", () => {
    // Given
    const live = { stations: STATIONS, edges: EDGES, final: FINAL };
    const stations = STATIONS.filter((s) => s.name !== "build");
    const edges = EDGES.filter((e) => e.from !== "build");

    // When
    const map = stationMap(stations, edges, FINAL, live);

    // Then
    const card = (name: string) => map.cards.find((c) => c.name === name)!;
    const targeted = map.arrows.filter((a) => map.cards.some((c) => c.name === a.to));
    expect(targeted.length).toBeGreaterThan(0);
    for (const arrow of targeted) {
      const [start, end] = [...arrow.d.matchAll(/[ML](\d+),(\d+)/g)].map((m) => ({ x: Number(m[1]), y: Number(m[2]) }));
      const last = [...arrow.d.matchAll(/[ML](\d+),(\d+)/g)].at(-1)!;
      const from = card(arrow.from);
      const to = card(arrow.to);
      expect(start!.x).toBeGreaterThanOrEqual(from.x);
      expect(start!.x).toBeLessThanOrEqual(from.x + CARD_W);
      expect(start!.y).toBeGreaterThanOrEqual(from.y);
      expect(start!.y).toBeLessThanOrEqual(from.y + CARD_H);
      expect(end).toBeDefined();
      const [ex, ey] = [Number(last[1]), Number(last[2])];
      expect(ex).toBeGreaterThanOrEqual(to.x);
      expect(ex).toBeLessThanOrEqual(to.x + CARD_W);
      expect(ey).toBeGreaterThanOrEqual(to.y);
      expect(ey).toBeLessThanOrEqual(to.y + CARD_H);
    }
  });

  it("Given a graph with one more station on the path When laid out Then it draws one more card and its edges", () => {
    // Given
    const base = stationMap(STATIONS, EDGES, FINAL);
    const stations = [...STATIONS, station("qa")];
    const edges: StationEdge[] = [...EDGES.filter((e) => !(e.from === "merge" && e.to === "done")), { from: "merge", to: "qa", outcome: "merged" }, { from: "qa", to: "done" }];

    // When
    const map = stationMap(stations, edges, FINAL);

    // Then
    expect(map.cards.length).toBe(base.cards.length + 1);
    expect(map.arrows.length).toBe(base.arrows.length + 1);
    expect(map.arrows.some((a) => a.from === "qa" && a.to === "done")).toBe(true);
  });

  it("Given a station with a role or waitsFor When laid out Then the card carries them and a plain station carries neither", () => {
    // Given
    const stations = STATIONS;

    // When
    const map = stationMap(stations, EDGES, FINAL);

    // Then
    const card = (name: string) => map.cards.find((c) => c.name === name)!;
    expect(card("spec").role).toBe("spec");
    expect(card("spec_review").waitsFor).toBe("spec_pr_approved");
    expect(card("plan").role).toBeUndefined();
    expect(card("plan").waitsFor).toBeUndefined();
  });

  it("Given a loop-only station branching from the first station When laid out Then it sits right under it", () => {
    // Given
    const stations = [station("a"), station("b"), station("side")];
    const edges: StationEdge[] = [{ from: "a", to: "b" }, { from: "a", to: "side", outcome: "x" }, { from: "side", to: "a" }, { from: "b", to: "end" }];

    // When
    const map = stationMap(stations, edges, { name: "end", title: "End" });

    // Then
    const a = map.cards.find((c) => c.name === "a")!;
    const side = map.cards.find((c) => c.name === "side")!;
    expect([side.col, side.row]).toEqual([a.col, a.row + 1]);
  });
  describe("arrows in a six-station chain wrapping onto a second row", () => {
    const chain = ["a", "b", "c", "d", "e"].map((n) => station(n));
    const end = { name: "end", title: "End" };
    const forwardEdges: StationEdge[] = [
      { from: "a", to: "b" },
      { from: "b", to: "c" },
      { from: "c", to: "d" },
      { from: "d", to: "e" },
      { from: "e", to: "end" },
    ];
    const points = (d: string) => [...d.matchAll(/[ML](-?\d+),(-?\d+)/g)].map((m) => ({ x: Number(m[1]), y: Number(m[2]) }));
    const card = (map: ReturnType<typeof stationMap>, name: string) => map.cards.find((c) => c.name === name)!;
    const arrow = (map: ReturnType<typeof stationMap>, from: string, to: string) => map.arrows.find((a) => a.from === from && a.to === to)!;

    it("Given a return edge between neighbours on the right-to-left row When laid out Then it runs under its row and enters the target's bottom", () => {
      // Given
      const edges = [...forwardEdges, { from: "end", to: "e", outcome: "retry" }];

      // When
      const map = stationMap(chain, edges, end);

      // Then
      const pts = points(arrow(map, "end", "e").d);
      const target = card(map, "e");
      expect(pts.at(-1)!.y).toBe(target.y + CARD_H);
      expect(pts.at(-1)!.x).toBeGreaterThan(target.x);
      expect(pts.at(-1)!.x).toBeLessThan(target.x + CARD_W);
      expect(pts.at(-2)!.y).toBeGreaterThan(target.y + CARD_H);
    });

    it("Given a station off the main path placed on the same row as a path station When it points at that station Then the arrow runs in the gap under the row", () => {
      // Given
      const stations = [...chain, station("side")];
      const edges = [...forwardEdges, { from: "a", to: "side" }, { from: "side", to: "end" }];

      // When
      const map = stationMap(stations, edges, end);

      // Then
      const pts = points(arrow(map, "side", "end").d);
      const rowBottom = card(map, "end").y + CARD_H;
      expect(card(map, "side").row).toBe(card(map, "end").row);
      expect(Math.max(...pts.map((p) => p.y))).toBeGreaterThan(rowBottom);
      expect(Math.max(...pts.map((p) => p.y))).toBeLessThan(rowBottom + 98);
    });

    it("Given an edge from the first row to a station on the next row in another column When laid out Then the arrow leaves the source bottom and enters the target top", () => {
      // Given
      const edges = [...forwardEdges, { from: "a", to: "e", outcome: "skip" }];

      // When
      const map = stationMap(chain, edges, end);

      // Then
      const pts = points(arrow(map, "a", "e").d);
      const source = card(map, "a");
      const target = card(map, "e");
      expect(pts[0]!.y).toBe(source.y + CARD_H);
      expect(pts.at(-1)!.y).toBe(target.y);
    });

    it("Given a return edge pointing left on the same row When laid out Then it ends going up into the target's bottom", () => {
      // Given
      const edges = [...forwardEdges, { from: "c", to: "a", outcome: "redo" }];

      // When
      const map = stationMap(chain, edges, end);

      // Then
      const pts = points(arrow(map, "c", "a").d);
      const target = card(map, "a");
      expect(card(map, "c").row).toBe(target.row);
      expect(pts.at(-1)!.y).toBe(target.y + CARD_H);
      expect(pts.at(-2)!.x).toBe(pts.at(-1)!.x);
      expect(pts.at(-2)!.y).toBeGreaterThan(pts.at(-1)!.y);
      expect(pts.at(-1)!.x).toBeGreaterThan(target.x);
      expect(pts.at(-1)!.x).toBeLessThan(target.x + CARD_W);
    });

    it("Given a return edge from the second row to another column on the first row When laid out Then it leaves the source top and enters the target bottom", () => {
      // Given
      const edges = [...forwardEdges, { from: "end", to: "a", outcome: "restart" }];

      // When
      const map = stationMap(chain, edges, end);

      // Then
      const pts = points(arrow(map, "end", "a").d);
      const source = card(map, "end");
      const target = card(map, "a");
      expect(pts[0]!.y).toBe(source.y);
      expect(pts.at(-1)!.y).toBe(target.y + CARD_H);
    });

    it("Given an edge from a station to itself and an edge to an unknown station When laid out Then the self edge is not drawn and the edge to the unknown station is drawn as an unconnected line", () => {
      // Given
      const edges = [...forwardEdges, { from: "b", to: "b", outcome: "again" }, { from: "c", to: "ghost" }, { from: "ghost", to: "c" }];

      // When
      const map = stationMap(chain, edges, end);

      // Then
      expect(map.arrows.map((a) => `${a.from}>${a.to}`).sort()).toEqual([...forwardEdges.map((e) => `${e.from}>${e.to}`), "c>ghost"].sort());
    });
  });

  describe("backward lines on one row", () => {
    type Pt = { x: number; y: number };
    const points = (d: string): Pt[] => [...d.matchAll(/[ML](-?\d+),(-?\d+)/g)].map((m) => ({ x: Number(m[1]), y: Number(m[2]) }));
    const card = (map: ReturnType<typeof stationMap>, name: string) => map.cards.find((c) => c.name === name)!;
    const backward = (map: ReturnType<typeof stationMap>) =>
      map.arrows.filter((a) => {
        const [from, to] = [card(map, a.from), card(map, a.to)];
        return from.row === to.row && from.col !== to.col && (from.col < to.col) === (from.row % 2 === 1);
      });
    const crossesCard = (p: Pt, q: Pt, c: { x: number; y: number }) =>
      Math.max(p.x, q.x) > c.x && Math.min(p.x, q.x) < c.x + CARD_W && Math.max(p.y, q.y) > c.y && Math.min(p.y, q.y) < c.y + CARD_H;
    const crossed = (map: ReturnType<typeof stationMap>) =>
      map.arrows.flatMap((a) => {
        const pts = points(a.d);
        const others = map.cards.filter((c) => c.name !== a.from && c.name !== a.to);
        return pts.slice(1).flatMap((q, i) => others.filter((c) => crossesCard(pts[i]!, q, c)).map((c) => `${a.from}>${a.to} crosses ${c.name}`));
      });

    it("Given the minimal graph with review and merge sending work back to build When laid out Then each backward line ends going up into build's bottom edge", () => {
      // Given
      const edges = MINIMAL_EDGES;

      // When
      const map = stationMap(MINIMAL_STATIONS, edges, FINAL);

      // Then
      const lines = backward(map);
      expect(lines.map((a) => `${a.from}>${a.to}`).sort()).toEqual(["merge>build", "review>build"]);
      for (const line of lines) {
        const target = card(map, line.to);
        const [before, last] = points(line.d).slice(-2);
        expect(before!.x).toBe(last!.x);
        expect(before!.y).toBeGreaterThan(last!.y);
        expect(last!.y).toBe(target.y + CARD_H);
        expect(last!.x).toBeGreaterThan(target.x);
        expect(last!.x).toBeLessThan(target.x + CARD_W);
      }
    });

    it("Given the minimal graph When laid out Then the two backward lines into build enter at different x on different lanes", () => {
      // Given
      const edges = MINIMAL_EDGES;

      // When
      const map = stationMap(MINIMAL_STATIONS, edges, FINAL);

      // Then
      const [a, b] = backward(map).map((l) => points(l.d));
      expect(a!.at(-1)!.x).not.toBe(b!.at(-1)!.x);
      expect(a!.at(-2)!.y).not.toBe(b!.at(-2)!.y);
    });

    it.each([
      ["minimal", MINIMAL_STATIONS, MINIMAL_EDGES],
      ["core", STATIONS, EDGES],
    ])("Given the %s graph When laid out Then no line crosses a card other than its own two", (_name, stations, edges) => {
      // Given
      const graph = { stations, edges };

      // When
      const map = stationMap(graph.stations, graph.edges, FINAL);

      // Then
      expect(crossed(map)).toEqual([]);
    });

    it("Given a card in a lower row under the target of a backward line When laid out Then the line does not cross it", () => {
      // Given
      const stations = ["a", "b", "c", "under"].map((n) => station(n));
      const edges: StationEdge[] = [
        { from: "a", to: "b" },
        { from: "b", to: "c" },
        { from: "c", to: "end" },
        { from: "a", to: "under" },
        { from: "c", to: "a", outcome: "redo" },
      ];

      // When
      const map = stationMap(stations, edges, { name: "end", title: "End" });

      // Then
      expect(card(map, "under").col).toBe(card(map, "a").col);
      expect(card(map, "under").row).toBe(card(map, "a").row + 1);
      expect(crossed(map)).toEqual([]);
    });

    it("Given fix saved in the lane under merge and build When the core graph is laid out Then merge's line back to build does not cross fix", () => {
      // Given
      const layout: FactoryLayout = { pos: { fix: [500, 294] }, lines: {} };

      // When
      const map = stationMap(STATIONS, EDGES, FINAL, undefined, layout);

      // Then
      expect(crossed(map)).toEqual([]);
    });

    it.each([
      ["18", 300],
      ["12", 294],
    ])("Given fix saved %s px under build, over the bend of merge's line back to build When the core graph is laid out Then that line still enters build's bottom and crosses no other card", (_gap, y) => {
      // Given
      const layout: FactoryLayout = { pos: { fix: [720, y] }, lines: {} };

      // When
      const map = stationMap(STATIONS, EDGES, FINAL, undefined, layout);

      // Then
      const build = card(map, "build");
      const [before, last] = points(map.arrows.find((a) => a.from === "merge" && a.to === "build")!.d).slice(-2);
      expect({ x: before!.x === last!.x, up: before!.y > last!.y, y: last!.y }).toEqual({ x: true, up: true, y: build.y + CARD_H });
      expect(crossed(map)).toEqual([]);
    });

    it("Given a three-row chain whose last station returns to the first When laid out Then the return line does not cross the card between them", () => {
      // Given
      const names = ["a", "b", "c", "d", "e", "f", "g", "h", "i"];
      const edges: StationEdge[] = [...names.map((n, i) => ({ from: n, to: names[i + 1] ?? "end" })), { from: "i", to: "a", outcome: "retry" }];

      // When
      const map = stationMap(names.map((n) => station(n)), edges, { name: "end", title: "End" });

      // Then
      expect(card(map, "h").col).toBe(card(map, "a").col);
      expect(crossed(map)).toEqual([]);
    });

    type Run = { line: string; from: string; p: Pt; q: Pt };
    const runsOf = (lines: ReturnType<typeof stationMap>["arrows"]): Run[] =>
      lines.flatMap((a) => {
        const pts = points(a.d);
        return pts.slice(1).map((q, i) => ({ line: `${a.from}>${a.to}`, from: a.from, p: pts[i]!, q }));
      });
    const sharedStretch = (r: Run, s: Run) => {
      const span = (u: number, v: number) => [Math.min(u, v), Math.max(u, v)] as const;
      if (r.p.y === r.q.y && s.p.y === s.q.y && r.p.y === s.p.y) {
        const [a, b] = [span(r.p.x, r.q.x), span(s.p.x, s.q.x)];
        return Math.min(a[1], b[1]) - Math.max(a[0], b[0]);
      }
      if (r.p.x === r.q.x && s.p.x === s.q.x && r.p.x === s.p.x && r.from !== s.from) {
        const [a, b] = [span(r.p.y, r.q.y), span(s.p.y, s.q.y)];
        return Math.min(a[1], b[1]) - Math.max(a[0], b[0]);
      }
      return 0;
    };
    const overlaps = (map: ReturnType<typeof stationMap>, lines = backward(map)) => {
      const runs = runsOf(lines);
      return runs.flatMap((r, i) => runs.slice(i + 1).filter((s) => s.line !== r.line && sharedStretch(r, s) > 0).map((s) => `${r.line} lies on ${s.line}`));
    };
    const rowOf = (...names: string[]) => names.map((n) => station(n));
    const chain = (names: string[]): StationEdge[] => names.map((n, i) => ({ from: n, to: names[i + 1] ?? "done" }));

    it.each([
      ["review>build and merge>triage", [{ from: "review", to: "build", outcome: "changes" }, { from: "merge", to: "triage", outcome: "again" }]],
      ["merge>build and merge>triage", [{ from: "merge", to: "build", outcome: "conflict" }, { from: "merge", to: "triage", outcome: "again" }]],
    ])("Given a row of triage, build, review and merge with %s When laid out Then the two return lines share no stretch", (_name, back) => {
      // Given
      const names = ["triage", "build", "review", "merge"];
      const edges: StationEdge[] = [...chain(names), ...back];

      // When
      const map = stationMap(rowOf(...names), edges, FINAL);

      // Then
      expect(namesInRow(map, 0)).toEqual(names);
      expect(backward(map)).toHaveLength(2);
      expect(overlaps(map)).toEqual([]);
    });

    it("Given a row of four where every station returns to every earlier one and a second row under it When laid out Then the return lines share no stretch, keep above the second row and end on their targets", () => {
      // Given
      const names = ["a", "b", "c", "d", "e", "f"];
      const back: StationEdge[] = ["b", "c", "d"].flatMap((from, i) => names.slice(0, i + 1).map((to) => ({ from, to, outcome: `${from}${to}` })));
      const edges: StationEdge[] = [...chain(names), ...back];

      // When
      const map = stationMap(rowOf(...names), edges, FINAL);

      // Then
      expect(backward(map)).toHaveLength(6);
      expect(overlaps(map)).toEqual([]);
      const nextRowTop = Math.min(...map.cards.filter((c) => c.row === 1).map((c) => c.y));
      for (const line of backward(map)) {
        const target = card(map, line.to);
        const pts = points(line.d);
        expect(Math.max(...pts.map((p) => p.y))).toBeLessThan(nextRowTop);
        expect(pts.at(-1)!.y).toBe(target.y + CARD_H);
        expect(pts.at(-1)!.x).toBeGreaterThan(target.x);
        expect(pts.at(-1)!.x).toBeLessThan(target.x + CARD_W);
      }
      expect(crossed(map)).toEqual([]);
    });

    it("Given a row of u1, u2, u3 and u4 with u1, u3 and u4 returning to u2 When laid out Then the three return lines share no stretch", () => {
      // Given
      const names = ["a", "b", "c", "u1", "u2", "u3", "u4"];
      const back: StationEdge[] = ["u1", "u3", "u4"].map((from) => ({ from, to: "u2", outcome: from }));
      const edges: StationEdge[] = [...chain(["a", "b", "c"]), ...back];

      // When
      const map = stationMap(rowOf(...names), edges, FINAL);

      // Then
      expect(namesInRow(map, 1)).toEqual(["u1", "u2", "u3", "u4"]);
      const lines = map.arrows.filter((a) => a.to === "u2");
      expect(lines.map((a) => a.from).sort()).toEqual(["u1", "u3", "u4"]);
      expect(overlaps(map, lines)).toEqual([]);
    });

    it.each([
      ["right", "b", ["c", "d"]],
      ["left", "f", ["g", "h"]],
    ])("Given a station with four open ends and two return lines from its %s When laid out Then neither return line runs on or beside an open end's stub", (_side, target, sources) => {
      // Given
      const names = ["a", "b", "c", "d", "e", "f", "g", "h"];
      const opens: StationEdge[] = [1, 2, 3, 4].map((i) => ({ from: target, to: `nowhere${i}`, outcome: `open${i}` }));
      const back: StationEdge[] = sources.map((from) => ({ from, to: target, outcome: `back${from}` }));
      const edges: StationEdge[] = [...chain(names), ...opens, ...back];

      // When
      const map = stationMap(rowOf(...names), edges, FINAL);

      // Then
      expect(sources.map((s) => card(map, s).row)).toEqual([card(map, target).row, card(map, target).row]);
      const stubs = map.arrows.filter((a) => a.from === target && a.to.startsWith("nowhere")).map((a) => points(a.d));
      expect(stubs).toHaveLength(4);
      const near = 4;
      const beside = runsOf(map.arrows.filter((a) => a.to === target && sources.includes(a.from))).flatMap((r) =>
        stubs.filter(([top, bottom]) =>
          r.p.x === r.q.x && Math.abs(r.p.x - top!.x) <= near && Math.min(Math.max(r.p.y, r.q.y), bottom!.y) > Math.max(Math.min(r.p.y, r.q.y), top!.y),
        ).map(([top]) => `${r.line} runs beside the stub at x ${top!.x}`),
      );
      expect(beside).toEqual([]);
    });
  });

  describe("with a saved layout", () => {
    const plain = stationMap(STATIONS, EDGES, FINAL);
    const arrow = (map: ReturnType<typeof stationMap>, from: string, to: string) => map.arrows.find((a) => a.from === from && a.to === to)!;
    const card = (map: ReturnType<typeof stationMap>, name: string) => map.cards.find((c) => c.name === name)!;
    const points = (d: string) => d.replace(/^M/, "").split(" L").map(point);
    const moved: FactoryLayout = { pos: { fix: [640, 372] }, lines: {} };

    it("Given an empty layout When laid out Then cards and arrows equal the map with no layout", () => {
      // Given
      const layout: FactoryLayout = { pos: {}, lines: {} };

      // When
      const map = stationMap(STATIONS, EDGES, FINAL, undefined, layout);

      // Then
      expect(map).toEqual(plain);
    });

    it("Given a position for fix When laid out Then fix sits there and a station without an entry keeps its automatic place", () => {
      // Given
      const layout = moved;

      // When
      const map = stationMap(STATIONS, EDGES, FINAL, undefined, layout);

      // Then
      expect([card(map, "fix").x, card(map, "fix").y]).toEqual([640, 372]);
      expect([card(map, "triage").x, card(map, "triage").y]).toEqual([card(plain, "triage").x, card(plain, "triage").y]);
    });

    it("Given entries naming stations the factory does not have When laid out Then they are ignored", () => {
      // Given
      const layout: FactoryLayout = { pos: { ghost: [5, 5] }, lines: { "ghost>build": { c: [[1, 1]] }, "build>ghost": { c: [[2, 2]] } } };

      // When
      const map = stationMap(STATIONS, EDGES, FINAL, undefined, layout);

      // Then
      expect(map).toEqual(plain);
    });

    it("Given both stations of a line at their automatic places and no saved shape When laid out Then the line keeps its automatic route", () => {
      // Given
      const layout = moved;

      // When
      const map = stationMap(STATIONS, EDGES, FINAL, undefined, layout);

      // Then
      expect(arrow(map, "triage", "spec").d).toBe(arrow(plain, "triage", "spec").d);
      expect(arrow(map, "review", "merge").d).toBe(arrow(plain, "review", "merge").d);
    });

    it("Given a position equal to the automatic one When laid out Then its lines keep their automatic route", () => {
      // Given
      const layout: FactoryLayout = { pos: { fix: [card(plain, "fix").x, card(plain, "fix").y] }, lines: {} };

      // When
      const map = stationMap(STATIONS, EDGES, FINAL, undefined, layout);

      // Then
      expect(map).toEqual(plain);
    });

    it("Given a station moved off its automatic place When laid out Then its lines are elbow lines ending at its card", () => {
      // Given
      const layout = moved;

      // When
      const map = stationMap(STATIONS, EDGES, FINAL, undefined, layout);

      // Then
      const pts = points(arrow(map, "review", "fix").d);
      expect(arrow(map, "review", "fix").d).not.toBe(arrow(plain, "review", "fix").d);
      pts.slice(1).forEach((p, i) => expect(p[0] === pts[i]![0] || p[1] === pts[i]![1]).toBe(true));
      const end = pts.at(-1)!;
      const onFix = end[0] >= 640 && end[0] <= 640 + CARD_W && end[1] >= 372 && end[1] <= 372 + CARD_H;
      expect(onFix).toBe(true);
    });

    it("Given a saved shape for a line between stations at their automatic places When laid out Then the line follows the saved corners", () => {
      // Given
      const layout: FactoryLayout = {
        pos: {},
        lines: { "merge>build": { a0: { side: "b", t: 0.5 }, a1: { side: "b", t: 0.5 }, c: [[355, 470], [835, 470]] } },
      };

      // When
      const map = stationMap(STATIONS, EDGES, FINAL, undefined, layout);

      // Then
      expect(arrow(map, "merge", "build").d).toBe("M355,282 L355,470 L835,470 L835,282");
    });

    it("Given two lines running both ways between a moved station and its neighbour When laid out Then they run 11px either side of one route", () => {
      // Given
      const layout = moved;

      // When
      const map = stationMap(STATIONS, EDGES, FINAL, undefined, layout);

      // Then
      const forward = points(arrow(map, "review", "fix").d);
      const back = points(arrow(map, "fix", "review").d).reverse();
      expect(back.length).toBe(forward.length);
      forward.forEach((p, i) => {
        const dx = Math.abs(p[0] - back[i]![0]);
        const dy = Math.abs(p[1] - back[i]![1]);
        expect(Math.max(dx, dy)).toBe(22);
        expect(Math.min(dx, dy) === 0 || Math.min(dx, dy) === 22).toBe(true);
      });
    });

    it("Given a moved station When laid out Then the map grows to hold it", () => {
      // Given
      const layout: FactoryLayout = { pos: { fix: [1200, 900] }, lines: {} };

      // When
      const map = stationMap(STATIONS, EDGES, FINAL, undefined, layout);

      // Then
      expect(map.width).toBe(1200 + CARD_W + 170);
      expect(map.height).toBe(900 + CARD_H + 150);
    });
  });
});
