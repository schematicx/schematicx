import type { StationInfo, WorkItem } from "../issueTypes";
import { clampZoom } from "./zoom";
import { waitsForPerson } from "./inbox";

/** The building's geometry in design units: slab width, depth, thickness, floor spacing, origin and canvas size. */
export const BUILDING = { W: 300, D: 130, TH: 12, GAP: 98, OX: 250, OY: 248, width: 880, height: 520 } as const;

export type Point = [number, number];

const FIT_MARGIN = 48;

/**
 * The zoom (a whole percent, at most 100 and at least the zoom minimum) and offset that show the drawing of
 * `floorCount` floors, their labels ending at `labelsEnd`, centred in `canvas` with a 48px margin on every side. The
 * offset moves the building from its centred box; a canvas with no size yet gets 100% with no offset.
 */
export function fitBuilding(canvas: { width: number; height: number }, floorCount: number, labelsEnd: number): { zoom: number; x: number; y: number } {
  if (canvas.width <= 0 || canvas.height <= 0) return { zoom: 100, x: 0, y: 0 };
  const { W, D, TH, GAP, OX, OY, width, height } = BUILDING;
  const left = OX - 0.866 * D;
  const right = Math.max(OX + 0.866 * W, labelsEnd);
  const top = OY - ((Math.max(floorCount, 1) - 1) * GAP + TH);
  const bottom = OY + 0.5 * (W + D);
  const scale = Math.min(1, (canvas.width - 2 * FIT_MARGIN) / (right - left), (canvas.height - 2 * FIT_MARGIN) / (bottom - top));
  const zoom = clampZoom(Math.round(scale * 100));
  const s = zoom / 100;
  return { zoom, x: Math.round(-s * ((left + right) / 2 - width / 2)), y: Math.round(-s * ((top + bottom) / 2 - height / 2)) };
}

/** The isometric screen point of (x, y) on the slab plane at height z; a higher z is drawn further up. */
export function project(x: number, y: number, z: number): Point {
  return [BUILDING.OX + 0.866 * (x - y), BUILDING.OY + 0.5 * (x + y) - z];
}

/** The points of a polygon as an SVG `points` value. */
export function pointsOf(points: Point[]): string {
  return points.map(([x, y]) => `${x.toFixed(1)},${y.toFixed(1)}`).join(" ");
}

/** A station name as a test id part: lower case, with each run of spaces or underscores turned into one `-`. */
export function stationSlug(name: string): string {
  return name.toLowerCase().replace(/[\s_]+/g, "-");
}

export type DotState = "need" | "fail" | "run" | "idle" | "held";

const isOpen = (workItem: WorkItem) => workItem.status !== "done" && workItem.status !== "closed";

// A failed work item also waits for the person, but the building shows it red, so it is kept out of "needs you".
const needsYou = (workItem: WorkItem) => waitsForPerson(workItem) && workItem.status !== "failed";

/**
 * The state colour of one open work item: lime when it needs you (a held one with a reason included), red when it failed,
 * blue when running, solid grey when held and hollow grey otherwise.
 */
export function workItemDot(workItem: WorkItem): DotState {
  if (needsYou(workItem)) return "need";
  if (workItem.status === "failed") return "fail";
  if (workItem.status === "running") return "run";
  if (workItem.status === "held") return "held";
  return "idle";
}

const DOT_RANK: Record<DotState, number> = { need: 0, fail: 1, run: 2, idle: 3, held: 3 };

/** The open work items at the station: needing you, then failed, then running, then idle or held, each in list order. */
export function openWorkItemsAt(workItems: WorkItem[], station: string): WorkItem[] {
  return workItems
    .filter((t) => isOpen(t) && t.currentStation === station)
    .map((t, index) => ({ t, rank: DOT_RANK[workItemDot(t)], index }))
    .sort((a, b) => a.rank - b.rank || a.index - b.index)
    .map(({ t }) => t);
}

export interface FloorStats {
  open: number;
  needsYou: number;
  failed: boolean;
}

export function floorStats(workItems: WorkItem[]): FloorStats {
  const open = workItems.filter(isOpen);
  return { open: open.length, needsYou: open.filter(needsYou).length, failed: open.some((t) => t.status === "failed") };
}

export interface BlockView {
  station: string;
  title: string;
  points: string;
  /** The block's top face grown by 3 plane units on each side; it takes the pointer for the station. */
  target: string;
  /** Every open work item at the station, in `openWorkItemsAt` order. */
  workItems: WorkItem[];
  /** The colour of the drawn dot, set by the first work item; null when no work item is open there. */
  dot: DotState | null;
  /** True when at least one of the station's open work items has status running; the dot may still be lime or red. */
  running: boolean;
  dotX: number;
  dotY: number;
}

export interface FloorView {
  /** 1 for the bottom floor. */
  number: number;
  left: string;
  right: string;
  top: string;
  /** The resting outline of the top and both visible sides as one shape; it takes the pointer for the whole floor. */
  hit: string;
  /** One block per agent station, in station order. */
  blocks: BlockView[];
  tick: { x1: number; x2: number; y: number };
  label: { left: number; top: number };
  stats: FloorStats;
}

/** The slab of the floor at `index` (0 is floor 1, at the bottom) with its blocks, dots, tick line and label place. */
export function floorView(index: number, stations: StationInfo[], workItems: WorkItem[]): FloorView {
  const { W, D, TH, GAP } = BUILDING;
  const z = index * GAP;
  const top = z + TH;
  const agents = stations.filter((s) => s.agent);
  const step = (W - 40) / Math.max(agents.length, 1);
  const blocks = agents.map((station, j): BlockView => {
    const x0 = 20 + j * step;
    const x1 = x0 + step - 10;
    const [dotX, dotY] = project((x0 + x1) / 2, D / 2, top);
    const here = openWorkItemsAt(workItems, station.name);
    const first = here[0];
    return {
      station: station.name,
      title: station.title,
      points: pointsOf([project(x0, 42, top), project(x1, 42, top), project(x1, D - 42, top), project(x0, D - 42, top)]),
      target: pointsOf([project(x0 - 3, 39, top), project(x1 + 3, 39, top), project(x1 + 3, D - 39, top), project(x0 - 3, D - 39, top)]),
      workItems: here,
      dot: first ? workItemDot(first) : null,
      running: here.some((t) => workItemDot(t) === "run"),
      dotX,
      dotY,
    };
  });
  const [lx, ly] = project(W, 0, z + TH / 2);
  return {
    number: index + 1,
    left: pointsOf([project(0, D, top), project(W, D, top), project(W, D, z), project(0, D, z)]),
    right: pointsOf([project(W, 0, top), project(W, D, top), project(W, D, z), project(W, 0, z)]),
    top: pointsOf([project(0, 0, top), project(W, 0, top), project(W, D, top), project(0, D, top)]),
    hit: pointsOf([project(0, 0, top), project(W, 0, top), project(W, 0, z), project(W, D, z), project(0, D, z), project(0, D, top)]),
    blocks,
    tick: { x1: Math.round(lx + 4), x2: Math.round(lx + 20), y: Math.round(ly) },
    label: { left: Math.round(lx + 24), top: Math.round(ly - 12) },
    stats: floorStats(workItems),
  };
}

const GLOW_STAGGER = 0.5;

/**
 * The animation delay in seconds of each block's glow, per floor and block; null for a block without one. The running
 * blocks are counted in drawing order (floor 1 first, then left to right) and each starts half a second further into
 * the pulse, so the glows swell one after another.
 */
export function glowDelays(views: FloorView[]): (number | null)[][] {
  let count = 0;
  return views.map((view) =>
    view.blocks.map((block) => {
      if (!block.running) return null;
      const delay = count === 0 ? 0 : -count * GLOW_STAGGER;
      count += 1;
      return delay;
    }),
  );
}
