import type { MapStationWire, WorkItemWire } from "../types";

/**
 * The building's geometry in drawing units: slab width, depth and thickness, the spacing between floors, the margin
 * around the drawing and the room kept right of the slabs for the floor labels.
 */
export const BUILDING = { W: 300, D: 130, TH: 12, GAP: 98, MARGIN: 24, LABELS: 240 } as const;

export type Point = [number, number];

/** The points of a polygon as an SVG `points` value. */
export function pointsOf(points: Point[]): string {
  return points.map(([x, y]) => `${x.toFixed(1)},${y.toFixed(1)}`).join(" ");
}

export type DotState = "need" | "fail" | "run" | "idle" | "held";

const isOpen = (workItem: WorkItemWire) => workItem.status !== "done";

const isHeld = (workItem: WorkItemWire) => workItem.waitingOn !== undefined || workItem.waitingFor !== undefined;

const waitsOnPerson = (workItem: WorkItemWire) =>
  workItem.waitingFor === "person_approval" || workItem.waitingFor === "person_reply";

/**
 * The state colour of one open work item: `need` when it waits for the person (asking, or held for an approval or a
 * reply), `fail` when it failed, `held` when it is held on GitHub for anything else, `run` when it runs and `idle` else.
 */
export function workItemDot(workItem: WorkItemWire): DotState {
  if (waitsOnPerson(workItem)) return "need";
  if (workItem.status === "failed") return "fail";
  // A GitHub hold comes with status needs-input, but it waits on GitHub rather than on an answer from the person.
  if (isHeld(workItem)) return "held";
  if (workItem.status === "needs-input") return "need";
  if (workItem.status === "running") return "run";
  return "idle";
}

const DOT_RANK: Record<DotState, number> = { need: 0, fail: 1, run: 2, idle: 3, held: 3 };

/** The open work items at the station: needing the person, then failed, then running, then idle or held, each in list order. */
export function openWorkItemsAt(workItems: WorkItemWire[], station: string): WorkItemWire[] {
  return workItems
    .filter((w) => isOpen(w) && w.station === station)
    .map((w, index) => ({ w, rank: DOT_RANK[workItemDot(w)], index }))
    .sort((a, b) => a.rank - b.rank || a.index - b.index)
    .map(({ w }) => w);
}

export interface FloorStats {
  open: number;
  /** The open work items waiting for the person; a failed one is shown by `failed` instead. */
  needsYou: number;
  failed: boolean;
}

/** The counts a floor's label shows, over every open work item of the factory, at an agent station or not. */
export function floorStats(workItems: WorkItemWire[]): FloorStats {
  const open = workItems.filter(isOpen);
  return {
    open: open.length,
    needsYou: open.filter((w) => workItemDot(w) === "need").length,
    failed: open.some((w) => w.status === "failed"),
  };
}

export interface BlockView {
  station: string;
  title: string;
  points: string;
  /** Every open work item at the station, in `openWorkItemsAt` order. */
  workItems: WorkItemWire[];
  /** The colour of the drawn dot, set by the first work item; null when no work item is open there. */
  dot: DotState | null;
  /** True when one of the station's open work items runs; the dot may still show another state. */
  running: boolean;
  dotX: number;
  dotY: number;
}

export interface FloorView {
  key: string;
  /** 1 for the bottom floor. */
  number: number;
  left: string;
  right: string;
  top: string;
  /** One block per agent station, in definition order. */
  blocks: BlockView[];
  tick: { x1: number; x2: number; y: number };
  stats: FloorStats;
  /** Where the label's left edge and vertical middle sit. */
  label: { x: number; y: number };
}

export interface BuildingView {
  width: number;
  height: number;
  /** Floor 1 first, so a higher floor is drawn over the one below it. */
  floors: FloorView[];
}

export interface FloorStations {
  key: string;
  stations: MapStationWire[];
  /** The factory's work items; done ones are left out of the drawing. */
  workItems?: WorkItemWire[];
}

/**
 * The building of `floors`, one isometric slab per factory in the given order with floor 1 at the bottom; the drawing
 * grows upward with each floor and fits its own width and height.
 */
export function buildingView(floors: FloorStations[]): BuildingView {
  const { W, D, TH, GAP, MARGIN, LABELS } = BUILDING;
  const ox = MARGIN + 0.866 * D;
  const oy = MARGIN + (Math.max(floors.length, 1) - 1) * GAP + TH;
  const project = (x: number, y: number, z: number): Point => [ox + 0.866 * (x - y), oy + 0.5 * (x + y) - z];
  const floorView = ({ key, stations, workItems = [] }: FloorStations, index: number): FloorView => {
    const z = index * GAP;
    const top = z + TH;
    const agents = stations.filter((s) => s.kind === "agent");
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
        workItems: here,
        dot: first ? workItemDot(first) : null,
        running: here.some((w) => workItemDot(w) === "run"),
        dotX,
        dotY,
      };
    });
    const [lx, ly] = project(W, 0, z + TH / 2);
    return {
      key,
      number: index + 1,
      left: pointsOf([project(0, D, top), project(W, D, top), project(W, D, z), project(0, D, z)]),
      right: pointsOf([project(W, 0, top), project(W, D, top), project(W, D, z), project(W, 0, z)]),
      top: pointsOf([project(0, 0, top), project(W, 0, top), project(W, D, top), project(0, D, top)]),
      blocks,
      tick: { x1: Math.round(lx + 4), x2: Math.round(lx + 20), y: Math.round(ly) },
      stats: floorStats(workItems),
      label: { x: Math.round(lx + 26), y: Math.round(ly) },
    };
  };
  return {
    width: Math.round(ox + 0.866 * W + LABELS),
    height: Math.round(oy + 0.5 * (W + D) + MARGIN),
    floors: floors.map(floorView),
  };
}

const GLOW_STAGGER = 0.5;

/**
 * The animation delay in seconds of each block's glow, per floor and block; null for a block without one. The running
 * blocks are counted in drawing order (floor 1 first, then left to right) and each starts half a second further into
 * the pulse, so the glows swell one after another.
 */
export function glowDelays(floors: FloorView[]): (number | null)[][] {
  let count = 0;
  return floors.map((floor) =>
    floor.blocks.map((block) => {
      if (!block.running) return null;
      const delay = count === 0 ? 0 : -count * GLOW_STAGGER;
      count += 1;
      return delay;
    }),
  );
}
