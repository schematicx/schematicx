import type { MapStationWire } from "../types";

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

export interface BlockView {
  station: string;
  title: string;
  points: string;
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
  const floorView = ({ key, stations }: FloorStations, index: number): FloorView => {
    const z = index * GAP;
    const top = z + TH;
    const agents = stations.filter((s) => s.kind === "agent");
    const step = (W - 40) / Math.max(agents.length, 1);
    const blocks = agents.map((station, j): BlockView => {
      const x0 = 20 + j * step;
      const x1 = x0 + step - 10;
      return {
        station: station.name,
        title: station.title,
        points: pointsOf([project(x0, 42, top), project(x1, 42, top), project(x1, D - 42, top), project(x0, D - 42, top)]),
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
      label: { x: Math.round(lx + 26), y: Math.round(ly) },
    };
  };
  return {
    width: Math.round(ox + 0.866 * W + LABELS),
    height: Math.round(oy + 0.5 * (W + D) + MARGIN),
    floors: floors.map(floorView),
  };
}
