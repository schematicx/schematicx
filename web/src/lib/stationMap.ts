import type { FactoryLayout, LineShape } from "../types";
import type { FinalStation, StationEdge, StationInfo } from "../issueTypes";
import { dedupe, elbowLine, pointsOf, type Pt, type Rect } from "./mapLines";

export const CARD_W = 150;
export const CARD_H = 62;
const PITCH_X = 240;
const PITCH_Y = 160;
const ORIGIN_X = 40;
const ORIGIN_Y = 60;
const PER_ROW = 4;

export interface MapCard {
  name: string;
  title: string;
  terminal: boolean;
  role?: StationInfo["role"];
  waitsFor?: string;
  /** True where work starts: the station lists a trigger under starts_on, so the map draws a START marker above it. */
  entry?: boolean;
  col: number;
  row: number;
  x: number;
  y: number;
}

interface MapArrow {
  from: string;
  to: string;
  outcomes: string[];
  label: string | null;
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

function forwardGraph(nodes: string[], edges: StationEdge[]): Map<string, string[]> {
  const all = new Map<string, string[]>(nodes.map((n) => [n, []]));
  for (const e of edges) {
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

function placeAll(nodes: string[], edges: StationEdge[], path: string[]): Map<string, Place> {
  const places = new Map<string, Place>(path.map((name, i) => [name, snake(i)]));
  const taken = new Set([...places.values()].map((p) => `${p.col}:${p.row}`));
  const rest = nodes.filter((n) => !places.has(n));
  let progress = true;
  while (rest.length > 0 && progress) {
    progress = false;
    for (const name of [...rest]) {
      const parent = edges.find((e) => e.to === name && places.has(e.from));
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

interface Route {
  d: string;
  labelX: number;
  labelY: number;
}

interface Bounds {
  bottom: number;
  right: number;
}

// In the gap under a row, off the turns (+44, +49) and bottom ends (+40, +60, +75, +90, +110) of the other lines.
const BACK_LANES = [22, 74];
const BACK_ENTRIES = [20, 130];
// Each band of lanes stays between the cards above, the turns at +44 and +49 and the next row's cards at +98.
const LANE_ROOM = 16;
const ENTRY_ROOM = 45;
const SPREAD = 6;

interface BackSlot {
  lane: number;
  entry: number;
}

const spreadStep = (count: number, room: number) => (count > 1 ? Math.min(SPREAD, room / (count - 1)) : SPREAD);

function backRoute(a: MapCard, b: MapCard, slot: BackSlot): Route {
  const { cx: ax } = at(a);
  const lane = a.y + CARD_H + slot.lane;
  const entry = b.x + slot.entry;
  return { d: `M${ax},${a.y + CARD_H} L${ax},${lane} L${entry},${lane} L${entry},${b.y + CARD_H}`, labelX: Math.round((ax + entry) / 2), labelY: lane };
}

// Overlapping runs get lanes of their own; shorter runs lie nearer the cards so longer ones pass outside them.
function backSlots(lines: { from: MapCard; to: MapCard }[]): Map<string, BackSlot> {
  const entries = new Map<string, number>();
  for (const line of lines) {
    const fromLeft = line.from.x < line.to.x;
    const side = lines.filter((l) => l.to === line.to && l.from.x < l.to.x === fromLeft);
    const gap = (card: MapCard) => Math.abs(card.col - line.to.col);
    const rank = side.filter((l) => gap(l.from) < gap(line.from)).length;
    const step = spreadStep(Math.ceil(side.length / 2), ENTRY_ROOM);
    const spread = step * Math.floor(rank / 2);
    const entry = BACK_ENTRIES[fromLeft ? rank % 2 : 1 - (rank % 2)]! + (fromLeft ? spread : -spread);
    entries.set(pairKey(line.from.name, line.to.name), Math.round(entry));
  }
  const runs = lines.map((line) => {
    const ends = [at(line.from).cx, line.to.x + entries.get(pairKey(line.from.name, line.to.name))!];
    return { key: pairKey(line.from.name, line.to.name), lo: Math.min(...ends), hi: Math.max(...ends) };
  });
  runs.sort((r, s) => r.hi - r.lo - (s.hi - s.lo) || r.lo - s.lo);
  const ranks = new Map<string, number>();
  const placed: { lo: number; hi: number; rank: number }[] = [];
  for (const run of runs) {
    const taken = new Set(placed.filter((p) => p.lo <= run.hi && run.lo <= p.hi).map((p) => p.rank));
    let rank = 0;
    while (taken.has(rank)) rank++;
    placed.push({ ...run, rank });
    ranks.set(run.key, rank);
  }
  const step = spreadStep(Math.floor(Math.max(0, ...ranks.values()) / 2) + 1, LANE_ROOM);
  const slots = new Map<string, BackSlot>();
  for (const [key, rank] of ranks) slots.set(key, { lane: Math.round(BACK_LANES[rank % 2]! + step * Math.floor(rank / 2)), entry: entries.get(key)! });
  return slots;
}

function route(a: MapCard, b: MapCard, order: (name: string) => number, hasReverse: boolean, backSlot: (from: string, to: string) => BackSlot): Route {
  const mid = (p: number, q: number) => Math.round((p + q) / 2);
  const { cx: ax } = at(a);
  const { cx: bx } = at(b);
  if (a.col === b.col) {
    const down = b.row > a.row;
    const x = ax + (hasReverse ? (down ? -15 : 15) : 0);
    const y1 = down ? a.y + CARD_H : a.y;
    const y2 = down ? b.y : b.y + CARD_H;
    return { d: `M${x},${y1} L${x},${y2}`, labelX: x, labelY: mid(y1, y2) };
  }
  if (a.row === b.row) {
    const forward = order(b.name) > order(a.name);
    const adjacent = Math.abs(a.col - b.col) === 1;
    const y = a.y + CARD_H / 2;
    if (forward && adjacent) {
      const right = b.col > a.col;
      const x1 = right ? a.x + CARD_W : a.x;
      const x2 = right ? b.x : b.x + CARD_W;
      return { d: `M${x1},${y} L${x2},${y}`, labelX: mid(x1, x2), labelY: y };
    }
    if (forward) {
      const top = a.y - 40;
      return { d: `M${ax},${a.y} L${ax},${top} L${bx},${top} L${bx},${b.y}`, labelX: mid(ax, bx), labelY: top };
    }
    return backRoute(a, b, backSlot(a.name, b.name));
  }
  if (b.row > a.row) {
    const turn = a.y + CARD_H + 44;
    const enter = b.x + 40;
    return { d: `M${ax},${a.y + CARD_H} L${ax},${turn} L${enter},${turn} L${enter},${b.y}`, labelX: mid(ax, bx), labelY: turn };
  }
  const turn = Math.round(b.y + CARD_H + (a.y - b.y - CARD_H) / 2);
  const enter = b.x + 110;
  return { d: `M${ax},${a.y} L${ax},${turn} L${enter},${turn} L${enter},${b.y + CARD_H}`, labelX: mid(ax, bx), labelY: turn };
}

export interface LiveGraph {
  stations: StationInfo[];
  edges: StationEdge[];
  final: FinalStation;
}

function elbow(a: MapCard, b: MapCard): Route {
  const { cx: ax } = at(a);
  const { cx: bx } = at(b);
  const down = b.y > a.y;
  const y1 = down ? a.y + CARD_H : a.y;
  const y2 = down ? b.y : b.y + CARD_H;
  const turn = a.y === b.y ? a.y - 40 : Math.round((y1 + y2) / 2);
  const end = a.y === b.y ? b.y : y2;
  return { d: `M${ax},${y1} L${ax},${turn} L${bx},${turn} L${bx},${end}`, labelX: Math.round((ax + bx) / 2), labelY: turn };
}

const sameSpot = (card: MapCard, liveCard: MapCard | undefined) => liveCard !== undefined && card.x === liveCard.x && card.y === liveCard.y;

interface ArrowContext {
  byName: Map<string, MapCard>; rects: Rect[]; rectOf: (name: string) => Rect; moved: Set<string>; savedShape: (from: string, to: string) => LineShape | undefined;
  liveArrows: Map<string, MapArrow> | null; liveCards: Map<string, MapCard> | null; grouped: Map<string, unknown>; order: (name: string) => number; backSlot: (from: string, to: string) => BackSlot; openCount: Map<string, number>;
}

function openEndRoute(source: MapCard, index: number): Route {
  const x = source.x + 25 + (index % 4) * 33;
  return { d: `M${x},${source.y + CARD_H} L${x},${source.y + CARD_H + 40}`, labelX: x, labelY: source.y + CARD_H + 50 };
}

const DETOUR = 14;

const crossesRect = (p: Pt, q: Pt, n: Rect) =>
  Math.max(p.x, q.x) > n.x && Math.min(p.x, q.x) < n.x + n.w && Math.max(p.y, q.y) > n.y && Math.min(p.y, q.y) < n.y + n.h;

const swap = (p: Pt): Pt => ({ x: p.y, y: p.x });
const swapRect = (n: Rect): Rect => ({ x: n.y, y: n.x, w: n.h, h: n.w });

/** A vertical run from p to q, jogging sideways around each run of `blockers` it meets; `rects` are the cards the jogs keep clear of. */
function aroundVertical(p: Pt, q: Pt, blockers: Rect[], rects: Rect[]): Pt[] {
  const dir = Math.sign(q.y - p.y);
  const near = (n: Rect) => (dir > 0 ? n.y : n.y + n.h);
  const groups: Rect[] = [];
  for (const n of [...blockers].sort((m, k) => (near(m) - near(k)) * dir)) {
    const last = groups.at(-1);
    const overlaps = last !== undefined && (dir > 0 ? n.y - DETOUR < last.y + last.h + DETOUR : n.y + n.h + DETOUR > last.y - DETOUR);
    if (!overlaps) {
      groups.push({ ...n });
      continue;
    }
    const x0 = Math.min(last.x, n.x);
    const y0 = Math.min(last.y, n.y);
    groups[groups.length - 1] = { x: x0, y: y0, w: Math.max(last.x + last.w, n.x + n.w) - x0, h: Math.max(last.y + last.h, n.y + n.h) - y0 };
  }
  const clampY = (y: number) => Math.min(Math.max(y, Math.min(p.y, q.y)), Math.max(p.y, q.y));
  const pts: Pt[] = [];
  for (const g of groups) {
    const y1 = clampY(dir > 0 ? g.y - DETOUR : g.y + g.h + DETOUR);
    const y2 = clampY(dir > 0 ? g.y + g.h + DETOUR : g.y - DETOUR);
    const sides = [g.x - DETOUR, g.x + g.w + DETOUR].sort((m, k) => Math.abs(m - p.x) - Math.abs(k - p.x));
    const clear = (x: number) => {
      const jog = [{ x: p.x, y: y1 }, { x, y: y1 }, { x, y: y2 }, { x: p.x, y: y2 }];
      return !jog.slice(1).some((b, i) => rects.some((n) => crossesRect(jog[i]!, b, n)));
    };
    const x = sides.find(clear) ?? sides[0]!;
    pts.push({ x: p.x, y: y1 }, { x, y: y1 }, { x, y: y2 }, { x: p.x, y: y2 });
  }
  return pts;
}

/** The points without repeats and without the middle points of a straight run. */
function straight(pts: Pt[]): Pt[] {
  const kept = dedupe(pts);
  return kept.filter((q, i) => {
    const p = kept[i - 1];
    const n = kept[i + 1];
    return !p || !n || !((p.x === q.x && q.x === n.x) || (p.y === q.y && q.y === n.y));
  });
}

const BEND_COST = 40;

// An end stub shorter than DETOUR when a card is nearer, so a line still fits a narrow gap between two cards.
function searchAround(start: Pt, end: Pt, exit: Pt, entry: Pt, rects: Rect[]): Pt[] | null {
  const stub = (from: Pt, d: Pt) => {
    const far = { x: from.x + d.x * DETOUR * 2, y: from.y + d.y * DETOUR * 2 };
    const gaps = rects.filter((n) => crossesRect(from, far, n)).map((n) => (d.x > 0 ? n.x - from.x : d.x < 0 ? from.x - n.x - n.w : d.y > 0 ? n.y - from.y : from.y - n.y - n.h));
    const room = Math.min(DETOUR * 2, ...gaps.filter((g) => g > 0));
    return { x: from.x + d.x * Math.floor(room / 2), y: from.y + d.y * Math.floor(room / 2) };
  };
  const s = stub(start, exit);
  const e = stub(end, { x: -entry.x, y: -entry.y });
  const inside = (p: Pt) => rects.some((n) => p.x > n.x && p.x < n.x + n.w && p.y > n.y && p.y < n.y + n.h);
  if (inside(s) || inside(e)) return null;
  const axis = (v: (p: Pt) => number, lo: (n: Rect) => number, size: (n: Rect) => number) =>
    [...new Set([v(s), v(e), ...rects.flatMap((n) => [lo(n) - DETOUR, lo(n) + size(n) + DETOUR])])].sort((m, k) => m - k);
  const xs = axis((p) => p.x, (n) => n.x, (n) => n.w);
  const ys = axis((p) => p.y, (n) => n.y, (n) => n.h);
  const steps: Pt[] = [{ x: 1, y: 0 }, { x: -1, y: 0 }, { x: 0, y: 1 }, { x: 0, y: -1 }];
  const dirOf = (d: Pt) => steps.findIndex((t) => t.x === d.x && t.y === d.y);
  const key = (i: number, j: number, d: number) => (i * ys.length + j) * 4 + d;
  const cost = new Map<number, number>();
  const prev = new Map<number, number>();
  const open: { i: number; j: number; d: number; c: number }[] = [{ i: xs.indexOf(s.x), j: ys.indexOf(s.y), d: dirOf(exit), c: 0 }];
  cost.set(key(open[0]!.i, open[0]!.j, open[0]!.d), 0);
  const goal = { i: xs.indexOf(e.x), j: ys.indexOf(e.y) };
  let best: { k: number; c: number } | null = null;
  while (open.length > 0) {
    open.sort((m, k) => k.c - m.c);
    const at = open.pop()!;
    const k0 = key(at.i, at.j, at.d);
    if (at.c > cost.get(k0)! || (best && at.c >= best.c)) continue;
    if (at.i === goal.i && at.j === goal.j) {
      const c = at.c + (at.d === dirOf(entry) ? 0 : BEND_COST);
      if (!best || c < best.c) best = { k: k0, c };
    }
    const p = { x: xs[at.i]!, y: ys[at.j]! };
    for (const [d, t] of steps.entries()) {
      const i = at.i + t.x;
      const j = at.j + t.y;
      if (i < 0 || j < 0 || i >= xs.length || j >= ys.length) continue;
      const q = { x: xs[i]!, y: ys[j]! };
      if (rects.some((n) => crossesRect(p, q, n))) continue;
      const c = at.c + Math.abs(q.x - p.x) + Math.abs(q.y - p.y) + (d === at.d ? 0 : BEND_COST);
      const k = key(i, j, d);
      if (c >= (cost.get(k) ?? Infinity)) continue;
      cost.set(k, c);
      prev.set(k, k0);
      open.push({ i, j, d, c });
    }
  }
  if (!best) return null;
  const path: Pt[] = [];
  for (let k: number | undefined = best.k; k !== undefined; k = prev.get(k)) {
    const cell = Math.floor(k / 4);
    path.unshift({ x: xs[Math.floor(cell / ys.length)]!, y: ys[cell % ys.length]! });
  }
  return straight([start, ...path, end]);
}

const unit = (p: Pt, q: Pt): Pt => ({ x: Math.sign(q.x - p.x), y: Math.sign(q.y - p.y) });

/**
 * The route with each straight run that passes behind a card in `others` jogging around it; `rects` are all the cards. When a
 * jog would still cross a card, the line between its first and last runs is searched again around every card.
 */
function clearOf(r: Route, others: Rect[], rects: Rect[]): Route {
  const pts = straight(pointsOf(r.d));
  const blocked = (p: Pt, q: Pt) => others.filter((n) => crossesRect(p, q, n));
  const crosses = (line: Pt[]) => line.slice(1).some((q, i) => blocked(line[i]!, q).length > 0);
  if (!crosses(pts)) return r;
  let out: Pt[] = [pts[0]!];
  for (const [i, q] of pts.slice(1).entries()) {
    const p = pts[i]!;
    const blockers = blocked(p, q);
    if (blockers.length > 0 && p.x === q.x) out.push(...aroundVertical(p, q, blockers, rects));
    else if (blockers.length > 0 && p.y === q.y) out.push(...aroundVertical(swap(p), swap(q), blockers.map(swapRect), rects.map(swapRect)).map(swap));
    out.push(q);
  }
  out = straight(out);
  if (crosses(out)) {
    const searched = searchAround(pts[0]!, pts.at(-1)!, unit(pts[0]!, pts[1]!), unit(pts.at(-2)!, pts.at(-1)!), rects);
    if (searched && !crosses(searched)) out = searched;
  }
  const runs = out.slice(1).map((q, i) => ({ p: out[i]!, q, len: Math.abs(q.x - out[i]!.x) + Math.abs(q.y - out[i]!.y) }));
  const hidden = rects.some((n) => r.labelX > n.x && r.labelX < n.x + n.w && r.labelY > n.y && r.labelY < n.y + n.h);
  const onLine = runs.some(({ p, q }) => r.labelX >= Math.min(p.x, q.x) && r.labelX <= Math.max(p.x, q.x) && r.labelY >= Math.min(p.y, q.y) && r.labelY <= Math.max(p.y, q.y));
  const moveLabel = hidden || !onLine;
  const longest = runs.reduce((m, k) => (k.len > m.len ? k : m));
  return {
    d: `M${out.map((p) => `${p.x},${p.y}`).join(" L")}`,
    labelX: moveLabel ? Math.round((longest.p.x + longest.q.x) / 2) : r.labelX,
    labelY: moveLabel ? Math.round((longest.p.y + longest.q.y) / 2) : r.labelY,
  };
}

function arrowRoute(from: string, to: string, ctx: ArrowContext): Route {
  if (ctx.savedShape(from, to) || !ctx.byName.has(to)) return plainRoute(from, to, ctx);
  const ends = new Set([ctx.rectOf(from), ctx.rectOf(to)]);
  return clearOf(plainRoute(from, to, ctx), ctx.rects.filter((n) => !ends.has(n)), ctx.rects);
}

function plainRoute(from: string, to: string, ctx: ArrowContext): Route {
  const target = ctx.byName.get(to);
  if (!target) {
    const index = ctx.openCount.get(from) ?? 0;
    ctx.openCount.set(from, index + 1);
    return openEndRoute(ctx.byName.get(from)!, index);
  }
  const kept = ctx.liveArrows?.get(pairKey(from, to));
  const shape = ctx.savedShape(from, to);
  const shaped = shape || ctx.moved.has(from) || ctx.moved.has(to);
  if (kept && !shaped && sameSpot(ctx.byName.get(from)!, ctx.liveCards!.get(from)) && sameSpot(target, ctx.liveCards!.get(to))) return { d: kept.d, labelX: kept.labelX, labelY: kept.labelY };
  if (shaped) return elbowLine(from, to, ctx.rectOf(from), ctx.rectOf(to), ctx.rects, shape, ctx.grouped.has(pairKey(to, from)));
  if (ctx.liveArrows) return elbow(ctx.byName.get(from)!, target);
  return route(ctx.byName.get(from)!, target, ctx.order, ctx.grouped.has(pairKey(to, from)), ctx.backSlot);
}

/**
 * The map of a graph. With `live`, an edge that the live graph also has keeps the path the live layout gives it, while both its cards stay where they are live, and
 * any other edge between two cards gets an elbow path, so editing never reroutes the lines that already exist. The one exception is a line without a saved shape
 * that a card it doesn't join now covers: it detours around that card.
 */
export function stationMap(stations: StationInfo[], edges: StationEdge[], final: FinalStation, live?: LiveGraph, layout?: FactoryLayout): StationMap {
  const liveMap = live ? stationMap(live.stations, live.edges, live.final) : null;
  const liveArrows = liveMap ? new Map(liveMap.arrows.map((a) => [pairKey(a.from, a.to), a])) : null;
  const liveCards = liveMap ? new Map(liveMap.cards.map((c) => [c.name, c])) : null;
  const nodes = [...stations.map((s) => s.name), final.name];
  const forward = forwardGraph(nodes, edges);
  const path = longestPath(nodes, forward);
  const places = placeAll(nodes, edges, path);
  const info = new Map<string, StationInfo>(stations.map((s) => [s.name, s]));

  const autoCards: MapCard[] = nodes.map((name) => {
    const { col, row } = places.get(name)!;
    const station = info.get(name);
    return {
      name,
      title: station?.title ?? final.title,
      terminal: !station,
      ...(station?.role ? { role: station.role } : {}),
      ...(station?.waitsFor ? { waitsFor: station.waitsFor } : {}),
      ...(station?.entry ? { entry: true } : {}),
      col,
      row,
      x: ORIGIN_X + col * PITCH_X,
      y: ORIGIN_Y + row * PITCH_Y,
    };
  });
  const boundsOf = (list: MapCard[]): Bounds => ({
    bottom: Math.max(...list.map((c) => c.y + CARD_H)),
    right: Math.max(...list.map((c) => c.x + CARD_W)),
  });
  const saved = layout;
  const moved = new Set<string>();
  const cards = autoCards.map((card) => {
    const p = saved && Object.prototype.hasOwnProperty.call(saved.pos, card.name) ? saved.pos[card.name] : undefined;
    // oxlint-disable-next-line typescript/no-unnecessary-condition -- server JSON: a position may not be a pair
    if (!p || p.length !== 2 || !Number.isFinite(p[0]) || !Number.isFinite(p[1])) return card;
    if (p[0] !== card.x || p[1] !== card.y) moved.add(card.name);
    return { ...card, x: p[0], y: p[1] };
  });
  const byName = new Map(cards.map((c) => [c.name, c]));
  const rects = cards.map((c) => ({ x: c.x, y: c.y, w: CARD_W, h: CARD_H }));
  const savedShape = (from: string, to: string) => {
    const key = `${from}>${to}`;
    return saved && Object.prototype.hasOwnProperty.call(saved.lines, key) ? saved.lines[key] : undefined;
  };

  const pathIndex = new Map(path.map((name, i) => [name, i]));
  const order = (name: string) => pathIndex.get(name) ?? Number.MAX_SAFE_INTEGER;
  const finalBounds = boundsOf(cards);

  const grouped = new Map<string, { from: string; to: string; outcomes: string[] }>();
  for (const e of edges) {
    if (e.from === e.to || !byName.has(e.from)) continue;
    const key = pairKey(e.from, e.to);
    const entry = grouped.get(key) ?? { from: e.from, to: e.to, outcomes: [] };
    if (e.outcome && !entry.outcomes.includes(e.outcome)) entry.outcomes.push(e.outcome);
    grouped.set(key, entry);
  }
  const autoByName = new Map(autoCards.map((c) => [c.name, c]));
  const isBack = (from: string, to: string) => {
    const a = autoByName.get(from);
    const b = autoByName.get(to);
    return a !== undefined && b !== undefined && a.row === b.row && a.col !== b.col && order(to) <= order(from);
  };
  const slots = new Map<string, BackSlot>();
  const backLines = [...grouped.values()].filter((g) => isBack(g.from, g.to)).map((g) => ({ from: autoByName.get(g.from)!, to: autoByName.get(g.to)! }));
  for (const row of new Set(backLines.map((l) => l.from.row))) {
    for (const [key, slot] of backSlots(backLines.filter((l) => l.from.row === row))) slots.set(key, slot);
  }
  const backSlot = (from: string, to: string) => slots.get(pairKey(from, to))!;
  const ctx: ArrowContext = { byName, rects, rectOf: (name) => rects[cards.findIndex((c) => c.name === name)]!, moved, savedShape, liveArrows, liveCards, grouped, order, backSlot, openCount: new Map() };
  const arrows: MapArrow[] = [...grouped.values()].map(({ from, to, outcomes }) => ({ from, to, outcomes, label: outcomes.length > 0 ? outcomes.join(" · ") : null, ...arrowRoute(from, to, ctx) }));

  return { cards, arrows, width: finalBounds.right + 170, height: finalBounds.bottom + 150 };
}
