import type { WorkItem } from "../issueTypes";
import type { MapStationWire, WorkItemWire } from "../types";
import { clampZoom } from "./zoom";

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

/** The dot of a held work item of the Issues page: `need` when the hold has a reason for the person, else `held`. */
export function heldDot(workItem: Pick<WorkItem, "heldReason">): DotState {
  return workItem.heldReason !== undefined ? "need" : "held";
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

/** The counts a floor's label shows, over every open work item of the factory. */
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
  /** True for a wait station, which gets a block only while a work item waits there. */
  wait: boolean;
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
  /** The floor's whole outline, which takes the pointer for the floor between its station targets. */
  hit: string;
  /** One block per agent station and per wait station holding an open work item, in definition order. */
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
  const { W, D, TH, GAP } = BUILDING;
  const { ox, oy, width, height } = frameOf(floors.length);
  const project = (x: number, y: number, z: number): Point => [ox + 0.866 * (x - y), oy + 0.5 * (x + y) - z];
  const floorView = ({ key, stations, workItems = [] }: FloorStations, index: number): FloorView => {
    const z = index * GAP;
    const top = z + TH;
    const shown = stations.filter((s) => s.kind === "agent" || openWorkItemsAt(workItems, s.name).length > 0);
    const step = (W - 40) / Math.max(shown.length, 1);
    const blocks = shown.map((station, j): BlockView => {
      const x0 = 20 + j * step;
      const x1 = x0 + step - 10;
      const [dotX, dotY] = project((x0 + x1) / 2, D / 2, top);
      const here = openWorkItemsAt(workItems, station.name);
      const first = here[0];
      return {
        station: station.name,
        title: station.title,
        wait: station.kind === "wait",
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
      hit: pointsOf([project(0, 0, top), project(W, 0, top), project(W, 0, z), project(W, D, z), project(0, D, z), project(0, D, top)]),
      blocks,
      tick: { x1: Math.round(lx + 4), x2: Math.round(lx + 20), y: Math.round(ly) },
      stats: floorStats(workItems),
      label: { x: Math.round(lx + 26), y: Math.round(ly) },
    };
  };
  return { width, height, floors: floors.map(floorView) };
}

// The projection's origin and the drawing's size for `floorCount` floors.
function frameOf(floorCount: number) {
  const { W, D, TH, GAP, MARGIN, LABELS } = BUILDING;
  const ox = MARGIN + 0.866 * D;
  const oy = MARGIN + (Math.max(floorCount, 1) - 1) * GAP + TH;
  return { ox, oy, width: Math.round(ox + 0.866 * W + LABELS), height: Math.round(oy + 0.5 * (W + D) + MARGIN) };
}

const FIT_MARGIN = 48;

/**
 * The zoom (a whole percent, at most 100 and at least the zoom minimum) and offset that show the drawing of
 * `floorCount` floors, its labels ending at `labelsEnd` in drawing units, centred in `canvas` with a 48px margin on
 * every side. The offset moves the building from its centred box; a canvas with no size yet gets 100% with no offset.
 */
export function fitBuilding(canvas: { width: number; height: number }, floorCount: number, labelsEnd: number): { zoom: number; x: number; y: number } {
  if (canvas.width <= 0 || canvas.height <= 0) return { zoom: 100, x: 0, y: 0 };
  const { W, D, MARGIN } = BUILDING;
  const { ox, oy, width, height } = frameOf(floorCount);
  const left = MARGIN;
  const right = Math.max(ox + 0.866 * W, labelsEnd);
  const top = MARGIN;
  const bottom = oy + 0.5 * (W + D);
  const scale = Math.min(1, (canvas.width - 2 * FIT_MARGIN) / (right - left), (canvas.height - 2 * FIT_MARGIN) / (bottom - top));
  const zoom = clampZoom(Math.floor(scale * 100));
  const s = zoom / 100;
  return { zoom, x: Math.round(-s * ((left + right) / 2 - width / 2)) || 0, y: Math.round(-s * ((top + bottom) / 2 - height / 2)) || 0 };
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

/** A station name as a test id part: lower case, with each run of spaces or underscores turned into one `-`. */
export function stationSlug(name: string): string {
  return name.toLowerCase().replace(/[\s_]+/g, "-");
}
