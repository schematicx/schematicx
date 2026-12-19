import type { LayoutEnd, LayoutSide, LineShape } from "../types";
import { CARD_H, CARD_W, type Point } from "./editStationMap";

/** A handle of a selected line: its ends, `a0` and `a1`, and one `s<n>` on each segment between its first and last. */
export interface LineHandle {
  id: string;
  x: number;
  y: number;
  className: string;
}

/** The top left corner of a card a line meets. */
export interface CardAt {
  x: number;
  y: number;
}

// An end dragged this close to the middle of a side, as a share of the side, snaps to the middle.
const SNAP = 0.1;

/** The handles of a line drawn through `points`, where segment n runs from point n to point n + 1. */
export function lineHandles(points: Point[]): LineHandle[] {
  const last = points.length - 1;
  const segments = points.slice(1, last - 1).map((p, i): LineHandle => {
    const q = points[i + 2]!;
    return { id: `s${i + 1}`, x: (p.x + q.x) / 2, y: (p.y + q.y) / 2, className: `lo-h seg ${p.y === q.y ? "hz" : "vt"}` };
  });
  return [{ id: "a0", ...points[0]!, className: "lo-h start" }, ...segments, { id: "a1", ...points[last]!, className: "lo-h end" }];
}

function endOn(card: CardAt, p: Point): LayoutEnd {
  const sides: { side: LayoutSide; off: number; t: number }[] = [
    { side: "l", off: Math.abs(p.x - card.x), t: (p.y - card.y) / CARD_H },
    { side: "r", off: Math.abs(p.x - card.x - CARD_W), t: (p.y - card.y) / CARD_H },
    { side: "t", off: Math.abs(p.y - card.y), t: (p.x - card.x) / CARD_W },
    { side: "b", off: Math.abs(p.y - card.y - CARD_H), t: (p.x - card.x) / CARD_W },
  ];
  const nearest = sides.reduce((best, s) => (s.off < best.off ? s : best));
  const t = Math.min(1, Math.max(0, nearest.t));
  return { side: nearest.side, t: Math.abs(t - 0.5) < SNAP ? 0.5 : Math.round(t * 100) / 100 };
}

/**
 * The shape of the line through `points`, from card `from` to card `to`, after handle `id` moved by (dx, dy) map
 * pixels. A segment moves across its own direction only, so the line keeps its right angles; an end slides to the
 * nearest point on its card's edge.
 */
export function dragHandle(points: Point[], id: string, dx: number, dy: number, from: CardAt, to: CardAt): LineShape {
  const last = points.length - 1;
  const moved = points.map((p) => ({ ...p }));
  if (id === "a0" || id === "a1") {
    const i = id === "a0" ? 0 : last;
    moved[i] = { x: points[i]!.x + dx, y: points[i]!.y + dy };
  } else {
    const n = Number(id.slice(1));
    const p = points[n]!;
    const q = points[n + 1]!;
    const horizontal = p.y === q.y;
    for (const i of [n, n + 1]) moved[i] = horizontal ? { x: points[i]!.x, y: points[i]!.y + dy } : { x: points[i]!.x + dx, y: points[i]!.y };
  }
  return {
    c: moved.slice(1, last).map((p): [number, number] => [Math.round(p.x), Math.round(p.y)]),
    a0: endOn(from, moved[0]!),
    a1: endOn(to, moved[last]!),
  };
}
