import type { FactoryLayout, LayoutEnd, LineShape, MapEdgeWire, MapStationWire } from "../types";

export const CARD_W = 150;
export const CARD_H = 78;
const PITCH_X = 240;
const PITCH_Y = 160;
const ORIGIN_X = 40;
// How far a spawn line runs beside a next line between the same two cards, so its dashes stay visible.
const SPAWN_BESIDE = 14;
const ORIGIN_Y = 60;
const PER_ROW = 4;
/** The name a `next` edge gives the end of every route; the End card is drawn only when an edge leads there. */
export const END = "end";

export interface MapCard {
  name: string;
  title: string;
  /** `end` for the End card. */
  kind: MapStationWire["kind"] | "end";
  waitsFor?: string;
  /** True where work starts: the station has a starts_on, so the map draws a START marker above it. */
  entry?: boolean;
  /** The running and queued agents spawned at the station. */
  spawned: number;
  col: number;
  row: number;
  x: number;
  y: number;
}

export interface MapArrow {
  from: string;
  to: string;
  kind: MapEdgeWire["kind"];
  outcomes: string[];
  label: string | null;
  /** The corners of the arrow's path, from its source's edge to its target's. */
  points: Point[];
  /** The SVG path data of `points`. */
  d: string;
  labelX: number;
  labelY: number;
}

export interface StationMap {
  cards: MapCard[];
  arrows: MapArrow[];
  width: number;
  height: number;
}

interface Place {
  col: number;
  row: number;
}

function pairKey(from: string, to: string): string {
  return `${from}\u0000${to}`;
}

function forwardGraph(nodes: string[], edges: MapEdgeWire[]): Map<string, string[]> {
  const all = new Map<string, string[]>(nodes.map((n) => [n, []]));
  for (const e of edges) {
    if (e.kind === "spawn") continue;
    const list = all.get(e.from);
    if (list && all.has(e.to) && !list.includes(e.to)) list.push(e.to);
  }
  const state = new Map<string, "open" | "done">();
  const forward = new Map<string, string[]>(nodes.map((n) => [n, []]));
  const visit = (node: string) => {
    state.set(node, "open");
    for (const next of all.get(node)!) {
      if (state.get(next) === "open") continue;
      forward.get(node)!.push(next);
      if (!state.has(next)) visit(next);
    }
    state.set(node, "done");
  };
  for (const node of nodes) if (!state.has(node)) visit(node);
  return forward;
}

function longestPath(nodes: string[], forward: Map<string, string[]>): string[] {
  const best = new Map<string, string[]>();
  const from = (node: string): string[] => {
    const known = best.get(node);
    if (known) return known;
    let tail: string[] = [];
    for (const next of forward.get(node)!) {
      const candidate = from(next);
      if (candidate.length > tail.length) tail = candidate;
    }
    const path = [node, ...tail];
    best.set(node, path);
    return path;
  };
  let longest: string[] = [];
  for (const node of nodes) {
    const path = from(node);
    if (path.length > longest.length) longest = path;
  }
  return longest;
}

function snake(index: number): Place {
  const row = Math.floor(index / PER_ROW);
  const slot = index % PER_ROW;
  return { row, col: row % 2 === 0 ? slot : PER_ROW - 1 - slot };
}

function placeAll(nodes: string[], edges: MapEdgeWire[], path: string[]): Map<string, Place> {
  const places = new Map<string, Place>(path.map((name, i) => [name, snake(i)]));
  const taken = new Set([...places.values()].map((p) => `${p.col}:${p.row}`));
  const rest = nodes.filter((n) => !places.has(n));
  let progress = true;
  while (rest.length > 0 && progress) {
    progress = false;
    for (const name of rest.slice()) {
      const placedParent = (kind: MapEdgeWire["kind"]) => edges.find((e) => e.kind === kind && e.to === name && places.has(e.from));
      const parent = placedParent("next") ?? placedParent("spawn");
      if (!parent) continue;
      const above = places.get(parent.from)!;
      let row = above.row + 1;
      while (taken.has(`${above.col}:${row}`)) row++;
      places.set(name, { col: above.col, row });
      taken.add(`${above.col}:${row}`);
      rest.splice(rest.indexOf(name), 1);
      progress = true;
    }
  }
  const firstFreeRow = Math.max(-1, ...[...places.values()].map((p) => p.row)) + 1;
  for (const name of rest) {
    let slot = 0;
    while (taken.has(`${slot % PER_ROW}:${firstFreeRow + Math.floor(slot / PER_ROW)}`)) slot += 1;
    const place = { col: slot % PER_ROW, row: firstFreeRow + Math.floor(slot / PER_ROW) };
    places.set(name, place);
    taken.add(`${place.col}:${place.row}`);
  }
  return places;
}

const at = (card: MapCard) => ({ cx: card.x + CARD_W / 2, cy: card.y + CARD_H / 2 });

/** A point of an arrow's path, in map pixels. */
export interface Point {
  x: number;
  y: number;
}

interface Route {
  points: Point[];
  labelX: number;
  labelY: number;
}

interface Bounds {
  bottom: number;
  right: number;
  left: number;
}

function route(a: MapCard, b: MapCard, order: (name: string) => number, hasReverse: boolean, bounds: Bounds): Route {
  const mid = (p: number, q: number) => Math.round((p + q) / 2);
  const { cx: ax } = at(a);
  const { cx: bx } = at(b);
  if (a.col === b.col) {
    const down = b.row > a.row;
    const x = ax + (hasReverse ? (down ? -15 : 15) : 0);
    const y1 = down ? a.y + CARD_H : a.y;
    const y2 = down ? b.y : b.y + CARD_H;
    return { points: [{ x, y: y1 }, { x, y: y2 }], labelX: x, labelY: mid(y1, y2) };
  }
  if (a.row === b.row) {
    const forward = order(b.name) > order(a.name);
    const adjacent = Math.abs(a.col - b.col) === 1;
    const y = a.y + CARD_H / 2;
    if (forward && adjacent) {
      const right = b.col > a.col;
      const x1 = right ? a.x + CARD_W : a.x;
      const x2 = right ? b.x : b.x + CARD_W;
      return { points: [{ x: x1, y }, { x: x2, y }], labelX: mid(x1, x2), labelY: y };
    }
    if (forward) {
      const top = a.y - 40;
      return { points: [{ x: ax, y: a.y }, { x: ax, y: top }, { x: bx, y: top }, { x: bx, y: b.y }], labelX: mid(ax, bx), labelY: top };
    }
    const bottom = bounds.bottom + 28;
    const right = b.col > a.col;
    const side = right ? bounds.right + 40 : bounds.left - 40;
    const entry = right ? b.x + CARD_W : b.x;
    return {
      points: [{ x: ax, y: a.y + CARD_H }, { x: ax, y: bottom }, { x: side, y: bottom }, { x: side, y }, { x: entry, y }],
      labelX: mid(ax, side),
      labelY: bottom,
    };
  }
  if (b.row > a.row) {
    const turn = a.y + CARD_H + 44;
    const enter = b.x + 40;
    return { points: [{ x: ax, y: a.y + CARD_H }, { x: ax, y: turn }, { x: enter, y: turn }, { x: enter, y: b.y }], labelX: mid(ax, bx), labelY: turn };
  }
  const turn = Math.round(b.y + CARD_H + (a.y - b.y - CARD_H) / 2);
  const enter = b.x + 110;
  return { points: [{ x: ax, y: a.y }, { x: ax, y: turn }, { x: enter, y: turn }, { x: enter, y: b.y + CARD_H }], labelX: mid(ax, bx), labelY: turn };
}

const onGrid = (card: MapCard) => card.x === ORIGIN_X + card.col * PITCH_X && card.y === ORIGIN_Y + card.row * PITCH_Y;

// A square route between the facing edges of two cards wherever they are: down or up when one is clear below the
// other, else sideways, bending halfway between them when their centres do not line up.
function freeRoute(a: MapCard, b: MapCard, hasReverse: boolean): Route {
  const mid = (p: number, q: number) => Math.round((p + q) / 2);
  const ca = at(a);
  const cb = at(b);
  const gapY = Math.max(b.y - (a.y + CARD_H), a.y - (b.y + CARD_H));
  const gapX = Math.max(b.x - (a.x + CARD_W), a.x - (b.x + CARD_W));
  const shift = hasReverse ? 15 : 0;
  if (gapY >= 0 && gapY >= gapX) {
    const down = cb.cy > ca.cy;
    const x1 = ca.cx + (down ? -shift : shift);
    const x2 = cb.cx + (down ? -shift : shift);
    const y1 = down ? a.y + CARD_H : a.y;
    const y2 = down ? b.y : b.y + CARD_H;
    if (x1 === x2) return { points: [{ x: x1, y: y1 }, { x: x2, y: y2 }], labelX: x1, labelY: mid(y1, y2) };
    const turn = mid(y1, y2);
    return { points: [{ x: x1, y: y1 }, { x: x1, y: turn }, { x: x2, y: turn }, { x: x2, y: y2 }], labelX: mid(x1, x2), labelY: turn };
  }
  const right = cb.cx > ca.cx;
  const y1 = ca.cy + (right ? -shift : shift);
  const y2 = cb.cy + (right ? -shift : shift);
  const x1 = right ? a.x + CARD_W : a.x;
  const x2 = right ? b.x : b.x + CARD_W;
  if (y1 === y2) return { points: [{ x: x1, y: y1 }, { x: x2, y: y2 }], labelX: mid(x1, x2), labelY: y1 };
  const turn = mid(x1, x2);
  return { points: [{ x: x1, y: y1 }, { x: turn, y: y1 }, { x: turn, y: y2 }, { x: x2, y: y2 }], labelX: turn, labelY: mid(y1, y2) };
}

// Shifts a route sideways so it runs beside another between the same cards: its ends slide along the card edges they
// touch, and its corners move both ways.
function besideRoute({ points, labelX, labelY }: Route, by: number): Route {
  const last = points.length - 1;
  const moved = points.map((p, i) => {
    if (i !== 0 && i !== last) return { x: p.x + by, y: p.y + by };
    const other = points[i === 0 ? 1 : last - 1]!;
    return p.x === other.x ? { x: p.x + by, y: p.y } : { x: p.x, y: p.y + by };
  });
  return { points: moved, labelX: labelX + by, labelY: labelY + by };
}

const pathOf = (points: Point[]) => points.map((p, i) => `${i === 0 ? "M" : "L"}${p.x},${p.y}`).join(" ");

function openEndRoute(source: MapCard, index: number): Route {
  const x = source.x + 25 + (index % 4) * 33;
  return { points: [{ x, y: source.y + CARD_H }, { x, y: source.y + CARD_H + 40 }], labelX: x, labelY: source.y + CARD_H + 50 };
}

// Where a stored line meets a card: its chosen end, or else the side facing the line's nearest corner.
function endPoint(card: MapCard, end: LayoutEnd | undefined, toward: Point): Point {
  const { side, t } = end ?? autoEnd(card, toward);
  switch (side) {
    case "l":
      return { x: card.x, y: card.y + t * CARD_H };
    case "r":
      return { x: card.x + CARD_W, y: card.y + t * CARD_H };
    case "t":
      return { x: card.x + t * CARD_W, y: card.y };
    case "b":
      return { x: card.x + t * CARD_W, y: card.y + CARD_H };
  }
}

function autoEnd(card: MapCard, toward: Point): LayoutEnd {
  const along = (v: number, from: number, size: number) => Math.min(1, Math.max(0, (v - from) / size));
  if (toward.x >= card.x && toward.x <= card.x + CARD_W) return { side: toward.y < card.y ? "t" : "b", t: along(toward.x, card.x, CARD_W) };
  if (toward.y >= card.y && toward.y <= card.y + CARD_H) return { side: toward.x < card.x ? "l" : "r", t: along(toward.y, card.y, CARD_H) };
  const { cx, cy } = at(card);
  const dx = toward.x - cx;
  const dy = toward.y - cy;
  if (Math.abs(dx) >= Math.abs(dy)) return { side: dx < 0 ? "l" : "r", t: 0.5 };
  return { side: dy < 0 ? "t" : "b", t: 0.5 };
}

function storedRoute(a: MapCard, b: MapCard, shape: LineShape): Route {
  const corners = shape.c.map(([x, y]) => ({ x, y }));
  const { cx, cy } = at(b);
  const start = endPoint(a, shape.a0, corners[0] ?? { x: cx, y: cy });
  const end = endPoint(b, shape.a1, corners.at(-1) ?? start);
  const points = [start, ...corners, end];
  const middle = Math.floor((points.length - 2) / 2);
  const p = points[middle]!;
  const q = points[middle + 1]!;
  return { points, labelX: Math.round((p.x + q.x) / 2), labelY: Math.round((p.y + q.y) / 2) };
}

function toCard(name: string, station: MapStationWire | undefined, { col, row }: Place): MapCard {
  return {
    name,
    title: station?.title ?? "End",
    kind: station?.kind ?? "end",
    ...(station?.waitsFor ? { waitsFor: station.waitsFor } : {}),
    ...(station?.startsOn ? { entry: true } : {}),
    spawned: station?.spawned ?? 0,
    col,
    row,
    x: ORIGIN_X + col * PITCH_X,
    y: ORIGIN_Y + row * PITCH_Y,
  };
}

// A card at a stored position takes the grid place nearest it; its lines route by that place only while it sits on it.
function movedTo(card: MapCard, [x, y]: [number, number]): MapCard {
  return { ...card, x, y, col: Math.round((x - ORIGIN_X) / PITCH_X), row: Math.round((y - ORIGIN_Y) / PITCH_Y) };
}

/**
 * The map of a factory: one card per station, plus the End card when an edge leads to `end`, laid out along the longest
 * route of `next` edges, and one arrow per source, target and kind. A station only `spawn` edges reach sits under the
 * station that spawns it. An edge to a station the factory does not have is drawn as a short unconnected line.
 * A stored `layout` puts a card at its stored position and draws a line between two cards through its stored corners;
 * cards and lines it has nothing for keep the computed layout.
 */
export function stationMap(stations: MapStationWire[], edges: MapEdgeWire[], layout: FactoryLayout | null = null): StationMap {
  const info = new Map(stations.map((s) => [s.name, s]));
  const reachesEnd = !info.has(END) && edges.some((e) => e.to === END);
  const nodes = [...stations.map((s) => s.name), ...(reachesEnd ? [END] : [])];
  const path = longestPath(nodes, forwardGraph(nodes, edges));
  const places = placeAll(nodes, edges, path);
  const cards = nodes.map((name) => {
    const card = toCard(name, info.get(name), places.get(name)!);
    const stored = layout !== null && Object.hasOwn(layout.pos, name) ? layout.pos[name] : undefined;
    return stored ? movedTo(card, stored) : card;
  });
  const byName = new Map(cards.map((c) => [c.name, c]));
  const bounds: Bounds = {
    bottom: Math.max(...cards.map((c) => c.y + CARD_H)),
    right: Math.max(...cards.map((c) => c.x + CARD_W)),
    left: Math.min(...cards.map((c) => c.x)),
  };
  const pathIndex = new Map(path.map((name, i) => [name, i]));
  const order = (name: string) => pathIndex.get(name) ?? Number.MAX_SAFE_INTEGER;

  const grouped = new Map<string, { from: string; to: string; kind: MapEdgeWire["kind"]; outcomes: string[] }>();
  for (const e of edges) {
    if (e.from === e.to || !byName.has(e.from)) continue;
    const key = `${pairKey(e.from, e.to)}\u0000${e.kind}`;
    const entry = grouped.get(key) ?? { from: e.from, to: e.to, kind: e.kind, outcomes: [] };
    if (e.outcome && !entry.outcomes.includes(e.outcome)) entry.outcomes.push(e.outcome);
    grouped.set(key, entry);
  }
  const reversed = new Set([...grouped.values()].map((g) => pairKey(g.to, g.from)));
  const openCount = new Map<string, number>();
  const storedCorners: Point[] = [];
  const arrowRoute = (from: string, to: string): Route => {
    const source = byName.get(from)!;
    const target = byName.get(to);
    const key = `${from}>${to}`;
    const shape = layout !== null && Object.hasOwn(layout.lines, key) ? layout.lines[key] : undefined;
    if (target && shape) {
      const stored = storedRoute(source, target, shape);
      storedCorners.push(...stored.points);
      return stored;
    }
    if (target && onGrid(source) && onGrid(target)) return route(source, target, order, reversed.has(pairKey(from, to)), bounds);
    if (target) return freeRoute(source, target, reversed.has(pairKey(from, to)));
    const index = openCount.get(from) ?? 0;
    openCount.set(from, index + 1);
    return openEndRoute(source, index);
  };
  const nextPairs = new Set([...grouped.values()].filter((g) => g.kind === "next").map((g) => `${g.from}\u0000${g.to}`));
  const arrows: MapArrow[] = [...grouped.values()].map(({ from, to, kind, outcomes }) => {
    const plain = arrowRoute(from, to);
    const shared = kind === "spawn" && nextPairs.has(`${from}\u0000${to}`);
    const { points, labelX, labelY } = shared ? besideRoute(plain, SPAWN_BESIDE) : plain;
    return {
      from,
      to,
      kind,
      outcomes,
      label: outcomes.length > 0 ? outcomes.join(" · ") : null,
      points,
      d: pathOf(points),
      labelX,
      labelY,
    };
  });

  const right = Math.max(bounds.right, ...storedCorners.map((p) => p.x));
  const bottom = Math.max(bounds.bottom, ...storedCorners.map((p) => p.y));
  return { cards, arrows, width: right + 170, height: bottom + 150 };
}
