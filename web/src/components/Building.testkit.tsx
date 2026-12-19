import { render, screen } from "@testing-library/react";
import { vi } from "vitest";
import type { Point } from "../lib/building";
import type { Factory, Snapshot, StationInfo, WorkItem, WorkItemStatus } from "../issueTypes";
import { Building } from "./Building";

const floor = (key: string): Factory => ({ key, name: key, letter: key.slice(0, 1).toUpperCase(), color: "oklch(0.68 0.12 230)" });
export const agent = (name: string): StationInfo => ({ name, title: name, agent: true });
export const ticket = (number: number, status: WorkItemStatus, currentStation: string): WorkItem => ({
  id: `t${number}`, number, ref: `C-${number}`, links: [], title: `Ticket ${number}`, repo: "o/r", route: [], currentStation, currentTitle: currentStation, status, since: 0, agents: [], pullRequests: [], subIssues: [], stations: {},
});
export const snapshot = (stations: StationInfo[], tickets: WorkItem[] = []): Snapshot => ({ stations, workItems: tickets });

export const FLOORS = [floor("bugs"), floor("core"), floor("minimal")];
export const STATIONS = [agent("triage"), agent("build"), agent("review"), agent("ship")];

export const mount = (snapshots: Record<string, Snapshot> = {}) => {
  const onOpen = vi.fn();
  const onWorkItem = vi.fn();
  render(<Building floors={FLOORS} snapshots={snapshots} onOpen={onOpen} onWorkItem={onWorkItem} />);
  return { onOpen, onWorkItem };
};
export const labelTop = (key: string) => parseFloat(screen.getByTestId(`floor-label-${key}`).style.top);
export const isHighlighted = (key: string) => screen.getByTestId(`floor-${key}`).classList.contains("lift");
export const dotOf = (key: string, station: string) => screen.queryByTestId(`bld-dot-${key}-${station}`)?.getAttribute("class") ?? null;
export const hitOf = (key: string) => screen.getByTestId(`bld-hit-${key}`);
export const stationOf = (key: string, station: string) => screen.getByTestId(`floor-station-${key}-${station}`);
export const isOutlined = (target: Element) => target.classList.contains("on");
export const outlineOf = (key: string): Point[] =>
  (hitOf(key).getAttribute("points") ?? "").split(" ").map((pair): Point => {
    const [x, y] = pair.split(",").map(Number);
    return [x ?? Number.NaN, y ?? Number.NaN];
  });
// Even-odd ray casting: a horizontal ray from the point crosses the outline an odd number of times when inside.
export const inside = (outline: Point[], [x, y]: Point) =>
  outline.reduce((odd, [xi, yi], i) => {
    const [xj, yj] = outline[(i + outline.length - 1) % outline.length]!;
    return yi > y !== yj > y && x < ((xj - xi) * (y - yi)) / (yj - yi) + xi ? !odd : odd;
  }, false);
