import type { LayoutEnd, LayoutSide, LineShape } from "../types";

export interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface Pt {
  x: number;
  y: number;
}

export interface Elbow {
  d: string;
  labelX: number;
  labelY: number;
}

const NORMAL: Record<LayoutSide, [number, number]> = { l: [-1, 0], r: [1, 0], t: [0, -1], b: [0, 1] };
const GAP = 18;
export const PAIR_OFFSET = 11;

export function anchor(n: Rect, a: LayoutEnd): Pt {
  switch (a.side) {
    case "l":
      return { x: n.x, y: n.y + a.t * n.h };
    case "r":
      return { x: n.x + n.w, y: n.y + a.t * n.h };
    case "t":
      return { x: n.x + a.t * n.w, y: n.y };
    case "b":
      return { x: n.x + a.t * n.w, y: n.y + n.h };
  }
}

function hits(p: Pt, q: Pt, n: Rect): boolean {
  for (let i = 1; i < 24; i++) {
    const t = i / 24;
    const x = p.x + (q.x - p.x) * t;
    const y = p.y + (q.y - p.y) * t;
    if (x > n.x - 6 && x < n.x + n.w + 6 && y > n.y - 6 && y < n.y + n.h + 6) return true;
  }
  return false;
}

function crosses(a: Pt, b: Pt, n: Rect): boolean {
  const x0 = Math.min(a.x, b.x);
  const x1 = Math.max(a.x, b.x);
  const y0 = Math.min(a.y, b.y);
  const y1 = Math.max(a.y, b.y);
  return x1 > n.x + 1 && x0 < n.x + n.w - 1 && y1 > n.y + 1 && y0 < n.y + n.h - 1;
}

/** 0 straight on, 1 a bend, 2 a turn back on itself. */
function turn(a: Pt, b: Pt, c: Pt): number {
  const d1 = { x: Math.sign(Math.round(b.x - a.x)), y: Math.sign(Math.round(b.y - a.y)) };
  const d2 = { x: Math.sign(Math.round(c.x - b.x)), y: Math.sign(Math.round(c.y - b.y)) };
  if (!(d1.x || d1.y) || !(d2.x || d2.y)) return 0;
  if (d1.x === -d2.x && d1.y === -d2.y) return 2;
  return d1.x !== d2.x || d1.y !== d2.y ? 1 : 0;
}

export const dedupe = (pts: Pt[]): Pt[] => pts.filter((q, i) => i === 0 || Math.abs(q.x - pts[i - 1]!.x) + Math.abs(q.y - pts[i - 1]!.y) > 0.5);
const asPoint = (c: [number, number]): Pt => ({ x: c[0], y: c[1] });

/** A first guess: straight across, or one bend through the middle. */
function orthogonal(a: Rect, b: Rect, rects: Rect[], off: number): [number, number][] {
  const ac = { x: a.x + a.w / 2, y: a.y + a.h / 2 };
  const bc = { x: b.x + b.w / 2, y: b.y + b.h / 2 };
  const dx = bc.x - ac.x;
  const dy = bc.y - ac.y;
  if (Math.abs(dx) >= Math.abs(dy)) {
    const s = dx > 0 ? 1 : -1;
    const p0 = { x: s > 0 ? a.x + a.w : a.x, y: ac.y + off };
    const p3 = { x: s > 0 ? b.x : b.x + b.w, y: bc.y + off };
    if (!rects.some((n) => n !== a && n !== b && hits(p0, p3, n))) {
      const mx = (p0.x + p3.x) / 2;
      return [[mx, p0.y], [mx, p3.y]];
    }
    const yy = Math.max(a.y + a.h, b.y + b.h) + 50;
    return [[ac.x + off, yy], [bc.x + off, yy]];
  }
  const down = dy > 0;
  const p0 = { x: ac.x + off, y: down ? a.y + a.h : a.y };
  const p3 = { x: bc.x + off, y: down ? b.y : b.y + b.h };
  const my = (p0.y + p3.y) / 2;
  return [[p0.x, my], [p3.x, my]];
}

/** How a line leaves a station's side toward its first corner: straight out, then around the station if needed. */
function exitPoints(n: Rect, a: LayoutEnd, c: Pt): Pt[] {
  const p = anchor(n, a);
  const [nx, ny] = NORMAL[a.side];
  const st = { x: p.x + nx * GAP, y: p.y + ny * GAP };
  const straightAhead = nx ? Math.abs(c.y - p.y) < 0.5 && (c.x - p.x) * nx > 0 : Math.abs(c.x - p.x) < 0.5 && (c.y - p.y) * ny > 0;
  if (straightAhead) return [p];
  if (nx) {
    if ((c.x - st.x) * nx >= 0) return [p, { x: c.x, y: p.y }];
    if (c.y > n.y - GAP && c.y < n.y + n.h + GAP) {
      const yD = Math.abs(c.y - (n.y - GAP)) < Math.abs(c.y - (n.y + n.h + GAP)) ? n.y - GAP : n.y + n.h + GAP;
      return [p, st, { x: st.x, y: yD }, { x: c.x, y: yD }];
    }
    return [p, st, { x: st.x, y: c.y }];
  }
  if ((c.y - st.y) * ny >= 0) return [p, { x: p.x, y: c.y }];
  if (c.x > n.x - GAP && c.x < n.x + n.w + GAP) {
    const xD = Math.abs(c.x - (n.x - GAP)) < Math.abs(c.x - (n.x + n.w + GAP)) ? n.x - GAP : n.x + n.w + GAP;
    return [p, st, { x: xD, y: st.y }, { x: xD, y: c.y }];
  }
  return [p, st, { x: c.x, y: st.y }];
}

/** The side an end uses when nobody chose one: the shortest clean way to the first corner. */
/** Where an automatic line meets station `n` when its nearest bend is `c` and the bend before that `prev`. */
export function autoEnd(n: Rect, c: Pt, prev: Pt | null): LayoutEnd {
  const clamp = (v: number) => Math.max(0.14, Math.min(0.86, v));
  const ty = clamp((c.y - n.y) / n.h);
  const tx = clamp((c.x - n.x) / n.w);
  const candidates: LayoutEnd[] = [{ side: "l", t: ty }, { side: "r", t: ty }, { side: "t", t: tx }, { side: "b", t: tx }];
  let best: { end: LayoutEnd; score: number } | null = null;
  for (const end of candidates) {
    const pts = dedupe([...(prev ? [prev] : []), c, ...exitPoints(n, end, c).reverse()]);
    let score = Math.abs(end.t - 0.5) < 0.01 ? 0 : 4;
    for (let i = 0; i < pts.length - 1; i++) {
      score += Math.abs(pts[i]!.x - pts[i + 1]!.x) + Math.abs(pts[i]!.y - pts[i + 1]!.y);
      if (i < pts.length - 2 && crosses(pts[i]!, pts[i + 1]!, n)) score += 2000;
    }
    for (let j = 0; j < pts.length - 2; j++) if (turn(pts[j]!, pts[j + 1]!, pts[j + 2]!) === 2) score += 3000;
    if (!best || score < best.score) best = { end, score };
  }
  return best!.end;
}

/** Length, plus penalties for diagonals, crossing its own stations, doubling back and bends. */
export function score(pts: Pt[], a: Rect, b: Rect): number {
  let sc = 0;
  for (let i = 0; i < pts.length - 1; i++) {
    const p = pts[i]!;
    const q = pts[i + 1]!;
    sc += Math.abs(p.x - q.x) + Math.abs(p.y - q.y);
    if (Math.abs(p.x - q.x) > 0.5 && Math.abs(p.y - q.y) > 0.5) sc += 5000;
    if (i > 0 && i < pts.length - 2) {
      if (crosses(p, q, a)) sc += 2000;
      if (crosses(p, q, b)) sc += 2000;
    }
  }
  for (let j = 0; j < pts.length - 2; j++) {
    const t = turn(pts[j]!, pts[j + 1]!, pts[j + 2]!);
    sc += t === 2 ? 3000 : t === 1 ? 24 : 0;
  }
  return sc;
}

/** The corners of an automatic line between two chosen ends: the best of a few candidate shapes. */
export function corners(a: Rect, b: Rect, a0: LayoutEnd, a1: LayoutEnd): [number, number][] {
  const p0 = anchor(a, a0);
  const p3 = anchor(b, a1);
  const n0 = NORMAL[a0.side];
  const n3 = NORMAL[a1.side];
  const s0 = { x: p0.x + n0[0] * GAP, y: p0.y + n0[1] * GAP };
  const s3 = { x: p3.x + n3[0] * GAP, y: p3.y + n3[1] * GAP };
  const mx = (s0.x + s3.x) / 2;
  const my = (s0.y + s3.y) / 2;
  const top = Math.min(a.y, b.y) - GAP;
  const bottom = Math.max(a.y + a.h, b.y + b.h) + GAP;
  const left = Math.min(a.x, b.x) - GAP;
  const right = Math.max(a.x + a.w, b.x + b.w) + GAP;
  const candidates: [number, number][][] = [
    [[s0.x, s3.y]],
    [[s3.x, s0.y]],
    [[mx, s0.y], [mx, s3.y]],
    [[s0.x, my], [s3.x, my]],
    [[s0.x, a.y + a.h + GAP], [s3.x, a.y + a.h + GAP]],
    [[s0.x, top], [s3.x, top]],
    [[s0.x, bottom], [s3.x, bottom]],
    [[left, s0.y], [left, s3.y]],
    [[right, s0.y], [right, s3.y]],
  ];
  let best: { c: [number, number][]; score: number } | null = null;
  for (const c of candidates) {
    const sc = Math.round(score(dedupe([p0, s0, ...c.map(asPoint), s3, p3]), a, b));
    if (!best || sc < best.score) best = { c, score: sc };
  }
  return best!.c;
}

/** The drawn points: out of A's end, through the corners, into B's end. */
export function build(a: Rect, b: Rect, c: [number, number][], a0: LayoutEnd, a1: LayoutEnd): Pt[] {
  const first = asPoint(c[0]!);
  const last = asPoint(c[c.length - 1]!);
  return dedupe([...exitPoints(a, a0, first), ...c.map(asPoint), ...exitPoints(b, a1, last).reverse()]);
}

interface Drawn {
  pts: Pt[];
}

/** One line; `shape` is its saved shape, or undefined for an automatic one. */
function line(a: Rect, b: Rect, rects: Rect[], off: number, shape?: LineShape): Drawn {
  const saved = shape && shape.c.length > 0 ? shape.c : null;
  const c = saved ?? orthogonal(a, b, rects, off);
  const first = asPoint(c[0]!);
  const last = asPoint(c[c.length - 1]!);
  const a0 = shape?.a0 ?? autoEnd(a, first, c.length > 1 ? asPoint(c[1]!) : null);
  const a1 = shape?.a1 ?? autoEnd(b, last, c.length > 1 ? asPoint(c[c.length - 2]!) : null);
  const corner = saved ?? corners(a, b, a0, a1);
  return { pts: build(a, b, corner, a0, a1) };
}

/** A line moved sideways by d, to the left of its direction. */
function offset(path: Pt[], d: number): Pt[] {
  const pts = dedupe(path).filter((q, i, all) => i === 0 || i === all.length - 1 || turn(all[i - 1]!, q, all[i + 1]!) !== 0);
  const normal = (a: Pt, b: Pt) => ({ x: Math.sign(b.y - a.y), y: -Math.sign(b.x - a.x) });
  return pts.map((q, i) => {
    const n0 = i > 0 ? normal(pts[i - 1]!, q) : null;
    const n1 = i < pts.length - 1 ? normal(q, pts[i + 1]!) : null;
    let nx = (n0 ? n0.x : 0) + (n1 ? n1.x : 0);
    let ny = (n0 ? n0.y : 0) + (n1 ? n1.y : 0);
    if (n0 && n1 && n0.x === n1.x && n0.y === n1.y) {
      nx = n0.x;
      ny = n0.y;
    }
    return { x: q.x + nx * d, y: q.y + ny * d };
  });
}

const round = (v: number) => Math.round(v * 10) / 10;
const pathOf = (pts: Pt[]) => `M${pts.map((q) => `${round(q.x)},${round(q.y)}`).join(" L")}`;

/** The middle of the longest segment: where the outcome label goes. */
function middle(pts: Pt[]): Pt {
  let best: { len: number; x: number; y: number } | null = null;
  for (let i = 0; i < pts.length - 1; i++) {
    const p = pts[i]!;
    const q = pts[i + 1]!;
    const len = Math.abs(p.x - q.x) + Math.abs(p.y - q.y);
    if (!best || len > best.len) best = { len, x: (p.x + q.x) / 2, y: (p.y + q.y) / 2 };
  }
  return best ? { x: best.x, y: best.y } : pts[0]!;
}

const elbowOf = (pts: Pt[]): Elbow => {
  const mid = middle(pts);
  return { d: pathOf(pts), labelX: round(mid.x), labelY: round(mid.y) };
};

export interface LineHandle {
  id: string;
  kind: "seg" | "a0" | "a1";
  x: number;
  y: number;
  hz: boolean;
  /** For a segment handle: the first and last point of its run in the drawn path. */
  from?: number;
  to?: number;
}

const END_HANDLE_OFFSET = 16;
const MIN_END_RUN = 44;

export const pointsOf = (d: string): Pt[] =>
  d
    .replace(/^M/, "")
    .split(" L")
    .map((s) => {
      const [x, y] = s.split(",");
      return { x: Number(x), y: Number(y) };
    });

export function sideOf(n: Rect, p: Pt): LayoutSide {
  const dist: [LayoutSide, number][] = [
    ["l", Math.abs(p.x - n.x)],
    ["r", Math.abs(p.x - n.x - n.w)],
    ["t", Math.abs(p.y - n.y)],
    ["b", Math.abs(p.y - n.y - n.h)],
  ];
  return dist.reduce((best, cur) => (cur[1] < best[1] ? cur : best))[0];
}

interface Run {
  hz: boolean;
  a: Pt;
  b: Pt;
  len: number;
  first: number;
  last: number;
}

/** The handles of a drawn line: one on each straight run clear of the ends and the label, and one on each end. */
export function lineHandles(d: string, to: Rect, label: { x: number; y: number } | null): LineHandle[] {
  const pts = dedupe(pointsOf(d));
  if (pts.length < 2) return [];
  const start = pts[0]!;
  const end = pts[pts.length - 1]!;
  const [nx, ny] = NORMAL[sideOf(to, end)];
  const endHandle = { x: end.x + nx * END_HANDLE_OFFSET, y: end.y + ny * END_HANDLE_OFFSET };
  const runs: Run[] = [];
  for (let i = 0; i < pts.length - 1; i++) {
    const a = pts[i]!;
    const b = pts[i + 1]!;
    const len = Math.abs(a.x - b.x) + Math.abs(a.y - b.y);
    const hz = Math.abs(a.y - b.y) < 0.5;
    const prev = runs[runs.length - 1];
    if (prev && prev.hz === hz && (hz ? Math.abs(prev.a.y - a.y) : Math.abs(prev.a.x - a.x)) < 0.5) {
      prev.b = b;
      prev.len += len;
      prev.last = i;
    } else runs.push({ hz, a, b, len, first: i, last: i });
  }
  const handles: LineHandle[] = [];
  runs.forEach((run, i) => {
    const touchesEnd = run.first === 0 || run.last === pts.length - 2;
    if (touchesEnd && run.len < MIN_END_RUN) return;
    const spot = [0.5, 0.35, 0.65, 0.2, 0.8]
      .map((f) => ({ x: run.a.x + (run.b.x - run.a.x) * f, y: run.a.y + (run.b.y - run.a.y) * f }))
      .find(
        (c) =>
          Math.hypot(start.x - c.x, start.y - c.y) >= 20 &&
          Math.hypot(endHandle.x - c.x, endHandle.y - c.y) >= 20 &&
          !(label && Math.hypot(label.x - c.x, label.y - c.y) < 44),
      ) ?? { x: (run.a.x + run.b.x) / 2, y: (run.a.y + run.b.y) / 2 };
    handles.push({ id: `seg-${i}`, kind: "seg", x: round(spot.x), y: round(spot.y), hz: run.hz, from: run.first, to: run.last + 1 });
  });
  handles.push({ id: "a0", kind: "a0", x: round(start.x), y: round(start.y), hz: false });
  handles.push({ id: "a1", kind: "a1", x: round(endHandle.x), y: round(endHandle.y), hz: false });
  return handles;
}

/**
 * An elbow line from `a` to `b`. With `shape` it follows the saved corners; without, it is routed automatically. With `reverse` set
 * (a line also runs the other way between the two) an automatic line shares one route with its twin and runs 11px to its own left of it.
 */
export function elbowLine(
  from: string,
  to: string,
  a: Rect,
  b: Rect,
  rects: Rect[],
  shape: LineShape | undefined,
  hasReverse: boolean,
): Elbow {
  if (shape || !hasReverse) return elbowOf(line(a, b, rects, 0, shape).pts);
  const lower = from < to;
  const base = lower ? line(a, b, rects, 0).pts : line(b, a, rects, 0).pts;
  return elbowOf(offset(lower ? base : base.slice().reverse(), PAIR_OFFSET));
}
