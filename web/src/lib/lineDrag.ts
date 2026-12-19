import type { LayoutEnd, LayoutSide, LineShape } from "../types";
import { anchor, autoEnd, build, corners, dedupe, pointsOf, score, sideOf, type Pt, type Rect } from "./mapLines";

/** A line with both ends chosen: what the server stores for a shaped line. */
export interface FullShape {
  c: [number, number][];
  a0: LayoutEnd;
  a1: LayoutEnd;
}

/** A straight run of a drawn path: the indices of its first and last point, and whether it runs horizontally. */
export interface SegmentRun {
  from: number;
  to: number;
  hz: boolean;
}

const EDGE_MARGIN = 0.06;
const MIDDLE_SNAP = 14;
const BLOCKED = 2000;

const lengthOf = (r: Rect, side: LayoutSide) => (side === "t" || side === "b" ? r.w : r.h);
const clampT = (t: number) => Math.min(1 - EDGE_MARGIN, Math.max(EDGE_MARGIN, t));
const thousandth = (v: number) => Math.round(v * 1000) / 1000;
const tenth = (v: number) => Math.round(v * 10) / 10;

/** The nearest point of the station's edge to `p`, as a side and a position along it. */
export function projectOnEdge(r: Rect, p: Pt): LayoutEnd {
  let best: { end: LayoutEnd; dist: number } | null = null;
  for (const side of ["l", "r", "t", "b"] as const) {
    const t = clampT(side === "t" || side === "b" ? (p.x - r.x) / r.w : (p.y - r.y) / r.h);
    const q = anchor(r, { side, t });
    const dist = Math.hypot(q.x - p.x, q.y - p.y);
    if (!best || dist < best.dist) best = { end: { side, t }, dist };
  }
  return { side: best!.end.side, t: thousandth(best!.end.t) };
}

/** The end moved to the middle of its side when it is within 14px of it. */
export function snapToMiddle(r: Rect, end: LayoutEnd): LayoutEnd {
  return Math.abs(end.t - 0.5) * lengthOf(r, end.side) < MIDDLE_SNAP ? { side: end.side, t: 0.5 } : end;
}

/** The middle of each side of a station. */
export function sideMiddles(r: Rect): { side: LayoutSide; x: number; y: number }[] {
  return (["l", "r", "t", "b"] as const).map((side) => ({ side, ...anchor(r, { side, t: 0.5 }) }));
}

function endAt(r: Rect, p: Pt): LayoutEnd {
  const side = sideOf(r, p);
  const t = side === "t" || side === "b" ? (p.x - r.x) / r.w : (p.y - r.y) / r.h;
  return { side, t: thousandth(Math.min(1, Math.max(0, t))) };
}

/** The drawn points; a straight two-point path gets a corner in its middle so it has something to move. */
function pathPoints(d: string): { pts: Pt[]; inserted: boolean } {
  const pts = dedupe(pointsOf(d));
  if (pts.length !== 2) return { pts, inserted: false };
  pts.splice(1, 0, { x: (pts[0]!.x + pts[1]!.x) / 2, y: (pts[0]!.y + pts[1]!.y) / 2 });
  return { pts, inserted: true };
}

const cornersOf = (pts: Pt[]): [number, number][] => pts.slice(1, -1).map((p): [number, number] => [p.x, p.y]);

/** The shape that draws the path `d` between the stations `a` and `b`. */
export function shapeFromPath(d: string, a: Rect, b: Rect): FullShape {
  const { pts } = pathPoints(d);
  return { c: cornersOf(pts), a0: endAt(a, pts[0]!), a1: endAt(b, pts[pts.length - 1]!) };
}

function reach(r: Rect, end: LayoutEnd, by: number): number {
  const len = lengthOf(r, end.side);
  return tenth((clampT(end.t + by / len) - end.t) * len);
}

const slide = (r: Rect, end: LayoutEnd, by: number): LayoutEnd => ({ side: end.side, t: end.t + by / lengthOf(r, end.side) });

/**
 * The path `d` with one straight run moved sideways by `delta`. A run that touches the first or last point slides that end along
 * the station's side instead of leaving it, and stops where the end reaches the side's limit.
 */
export function moveSegment(d: string, a: Rect, b: Rect, run: SegmentRun, delta: number): FullShape {
  const { pts, inserted } = pathPoints(d);
  const last = pts.length - 1;
  const to = inserted ? last : run.to;
  const shape = { c: cornersOf(pts), a0: endAt(a, pts[0]!), a1: endAt(b, pts[last]!) };
  const atStart = run.from === 0;
  const atEnd = to === last;
  const along = (end: LayoutEnd) => (end.side === "l" || end.side === "r") === run.hz;
  if ((atStart && !along(shape.a0)) || (atEnd && !along(shape.a1))) return shape;
  let move = delta;
  if (atStart) move = reach(a, shape.a0, move);
  if (atEnd) move = reach(b, shape.a1, move);
  const shifted = (p: Pt): [number, number] => (run.hz ? [p.x, p.y + move] : [p.x + move, p.y]);
  return {
    c: pts.slice(1, -1).map((p, i): [number, number] => (i + 1 >= run.from && i + 1 <= to ? shifted(p) : [p.x, p.y])),
    a0: atStart ? slide(a, shape.a0, move) : shape.a0,
    a1: atEnd ? slide(b, shape.a1, move) : shape.a1,
  };
}

/**
 * The path `d` with one end moved to where the pointer is: the end is its point plus (`dx`, `dy`), projected onto the station's
 * edge and snapped to the middle of a side. When that makes the line cross a station or double back, its corners are redrawn.
 */
export function moveEnd(d: string, a: Rect, b: Rect, which: "a0" | "a1", dx: number, dy: number): FullShape {
  const { pts } = pathPoints(d);
  const shape = shapeFromPath(d, a, b);
  const rect = which === "a0" ? a : b;
  const from = which === "a0" ? pts[0]! : pts[pts.length - 1]!;
  const end = snapToMiddle(rect, projectOnEdge(rect, { x: from.x + dx, y: from.y + dy }));
  const moved: FullShape = which === "a0" ? { ...shape, a0: end } : { ...shape, a1: end };
  if (score(build(a, b, moved.c, moved.a0, moved.a1), a, b) < BLOCKED) return moved;
  return { ...moved, c: corners(a, b, moved.a0, moved.a1) };
}

/**
 * The line drawn as `d` with its `which` end back where an automatic line meets the station, keeping its bends and other end.
 * A missing other end is filled the same way, as a stored line has both ends.
 */
export function resetEnd(d: string, a: Rect, b: Rect, shape: LineShape, which: "a0" | "a1"): FullShape {
  const bends = shape.c.length > 0 ? shape.c.map(([x, y]) => ({ x, y })) : pathPoints(d).pts.slice(1, -1);
  const start = autoEnd(a, bends[0]!, bends[1] ?? null);
  const end = autoEnd(b, bends[bends.length - 1]!, bends[bends.length - 2] ?? null);
  return {
    c: shape.c,
    a0: which === "a0" || !shape.a0 ? start : shape.a0,
    a1: which === "a1" || !shape.a1 ? end : shape.a1,
  };
}
