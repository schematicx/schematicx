import { describe, expect, it } from "vitest";
import type { MapStationWire, WorkItemWire } from "../types";
import { buildingView, fitBuilding, floorStats, glowDelays, openWorkItemsAt, workItemDot, type DotState } from "./building";
import { ZOOM_MIN } from "./zoom";

const agent = (name: string): MapStationWire => ({ name, title: name.toUpperCase(), kind: "agent", spawned: 0 });
const wait = (name: string): MapStationWire => ({ name, title: name, kind: "wait", waitsFor: "pr_approved", spawned: 0 });
const item = (id: string, station: string, status: WorkItemWire["status"], hold: Partial<WorkItemWire> = {}): WorkItemWire => ({
  id,
  issue: 1,
  title: id,
  repo: "acme/billing",
  factory: "full",
  station,
  status,
  startedAt: "2026-12-03T14:20:00Z",
  ...hold,
});
const firstX = (points: string) => Number(points.split(",")[0]);

describe("buildingView", () => {
  it("Given three factories When the building is laid out Then it has one floor each, numbered 1 to 3 in the given order", () => {
    // Given
    const floors = [
      { key: "bugs", stations: [agent("fix")] },
      { key: "core", stations: [agent("build")] },
      { key: "minimal", stations: [agent("answer")] },
    ];

    // When
    const view = buildingView(floors);

    // Then
    expect(view.floors.map((f) => [f.key, f.number])).toEqual([
      ["bugs", 1],
      ["core", 2],
      ["minimal", 3],
    ]);
  });

  it("Given three factories When the building is laid out Then floor 1 is lowest and each next floor sits higher", () => {
    // Given
    const floors = [
      { key: "bugs", stations: [] },
      { key: "core", stations: [] },
      { key: "minimal", stations: [] },
    ];

    // When
    const view = buildingView(floors);

    // Then
    const labelYs = view.floors.map((f) => f.label.y);
    expect(labelYs[0]).toBeGreaterThan(labelYs[1]!);
    expect(labelYs[1]).toBeGreaterThan(labelYs[2]!);
  });

  it("Given a factory with agent and wait stations When the building is laid out Then its floor has one block per agent station in definition order", () => {
    // Given
    const floors = [{ key: "full", stations: [agent("triage"), wait("sign_off"), agent("build"), agent("merge")] }];

    // When
    const view = buildingView(floors);

    // Then
    const blocks = view.floors[0]!.blocks;
    expect(blocks.map((b) => b.station)).toEqual(["triage", "build", "merge"]);
    const xs = blocks.map((b) => firstX(b.points));
    expect(xs).toEqual([...xs].sort((a, b) => a - b));
  });

  it("Given a factory with only wait stations When the building is laid out Then its floor is drawn with no blocks", () => {
    // Given
    const floors = [
      { key: "full", stations: [agent("build")] },
      { key: "waiting", stations: [wait("approval"), wait("release")] },
    ];

    // When
    const view = buildingView(floors);

    // Then
    expect(view.floors[1]!.blocks).toEqual([]);
    expect(view.floors[1]!.top).not.toBe("");
  });

  it("Given more floors When the building is laid out Then the drawing is taller by one floor spacing each, and its width stays", () => {
    // Given
    const two = [
      { key: "a", stations: [] },
      { key: "b", stations: [] },
    ];
    const three = [...two, { key: "c", stations: [] }];

    // When
    const small = buildingView(two);
    const tall = buildingView(three);

    // Then
    expect(tall.height - small.height).toBe(98);
    expect(tall.width).toBe(small.width);
  });

  it("Given several factories When the building is laid out Then every floor's slab and label lie inside the drawing", () => {
    // Given
    const floors = [
      { key: "a", stations: [agent("x")] },
      { key: "b", stations: [agent("y")] },
      { key: "c", stations: [agent("z")] },
    ];

    // When
    const view = buildingView(floors);

    // Then
    const coords = view.floors.flatMap((f) => [f.left, f.right, f.top].flatMap((p) => p.split(" ").map((pt) => pt.split(",").map(Number))));
    expect(Math.min(...coords.map(([x]) => x!))).toBeGreaterThanOrEqual(0);
    expect(Math.min(...coords.map(([, y]) => y!))).toBeGreaterThanOrEqual(0);
    expect(Math.max(...coords.map(([x]) => x!))).toBeLessThanOrEqual(view.width);
    expect(Math.max(...coords.map(([, y]) => y!))).toBeLessThanOrEqual(view.height);
    expect(Math.max(...view.floors.map((f) => f.label.x))).toBeLessThan(view.width);
  });
});

describe("workItemDot", () => {
  const cases: { name: string; status: WorkItemWire["status"]; hold?: Partial<WorkItemWire>; want: DotState }[] = [
    { name: "needs-input", status: "needs-input", want: "need" },
    { name: "held for a person_approval", status: "needs-input", hold: { waitingOn: "github", waitingFor: "person_approval", waitingPr: 4 }, want: "need" },
    { name: "held for a person_reply", status: "needs-input", hold: { waitingOn: "github", waitingFor: "person_reply", waitingPr: 4 }, want: "need" },
    { name: "failed", status: "failed", want: "fail" },
    { name: "running", status: "running", want: "run" },
    { name: "held for a pr_merged", status: "needs-input", hold: { waitingOn: "github", waitingFor: "pr_merged", waitingPr: 4 }, want: "held" },
  ];
  it.each(cases)("Given a work item $name When its dot is chosen Then it is $want", ({ status, hold, want }) => {
    // Given
    const workItem = item("w-1", "build", status, hold);

    // When
    const dot = workItemDot(workItem);

    // Then
    expect(dot).toBe(want);
  });

  it("Given a done work item at build When the building is laid out Then build has no dot and the floor counts nothing open", () => {
    // Given
    const floors = [{ key: "full", stations: [agent("build")], workItems: [item("w-1", "build", "done")] }];

    // When
    const view = buildingView(floors);

    // Then
    expect(view.floors[0]!.blocks[0]!.dot).toBeNull();
    expect(view.floors[0]!.stats.open).toBe(0);
  });
});

describe("openWorkItemsAt", () => {
  it("Given held, running, failed and needing work items at build and others elsewhere or done When build's are listed Then they come need, fail, run, held, each in list order", () => {
    // Given
    const workItems = [
      item("held", "build", "needs-input", { waitingOn: "github", waitingFor: "pr_merged" }),
      item("run-1", "build", "running"),
      item("fail", "build", "failed"),
      item("run-2", "build", "running"),
      item("need", "build", "needs-input"),
      item("other", "review", "needs-input"),
      item("done", "build", "done"),
    ];

    // When
    const listed = openWorkItemsAt(workItems, "build");

    // Then
    expect(listed.map((w) => w.id)).toEqual(["need", "fail", "run-1", "run-2", "held"]);
  });
});

describe("floorStats", () => {
  it("Given a failed and a needs-input work item When the floor is counted Then it has 2 open, needs-you 1 and the failed mark", () => {
    // Given
    const workItems = [item("w-1", "build", "failed"), item("w-2", "build", "needs-input")];

    // When
    const stats = floorStats(workItems);

    // Then
    expect(stats).toEqual({ open: 2, needsYou: 1, failed: true });
  });

  it("Given a work item waiting at one of two wait stations When the building is laid out Then that wait station gets a wait block in definition order", () => {
    // Given
    const held = item("w-1", "approval", "needs-input", { waitingOn: "github", waitingFor: "person_approval" });
    const floors = [{ key: "full", stations: [agent("build"), wait("approval"), wait("release"), agent("merge")], workItems: [held] }];

    // When
    const blocks = buildingView(floors).floors[0]!.blocks;

    // Then
    expect(blocks.map((b) => ({ station: b.station, wait: b.wait, workItems: b.workItems }))).toEqual([
      { station: "build", wait: false, workItems: [] },
      { station: "approval", wait: true, workItems: [held] },
      { station: "merge", wait: false, workItems: [] },
    ]);
  });

  it("Given a work item waiting at a wait station When the building is laid out Then it is counted open on its floor", () => {
    // Given
    const floors = [{ key: "full", stations: [agent("build"), wait("approval")], workItems: [item("w-1", "approval", "needs-input", { waitingOn: "github", waitingFor: "person_approval" })] }];

    // When
    const view = buildingView(floors);

    // Then
    expect(view.floors[0]!.stats).toEqual({ open: 1, needsYou: 1, failed: false });
  });
});

describe("the blocks' dots", () => {
  it("Given a failed and a needs-input work item at build When the building is laid out Then build's dot is need and it does not run", () => {
    // Given
    const floors = [{ key: "full", stations: [agent("build")], workItems: [item("w-1", "build", "failed"), item("w-2", "build", "needs-input")] }];

    // When
    const block = buildingView(floors).floors[0]!.blocks[0]!;

    // Then
    expect([block.dot, block.running]).toEqual(["need", false]);
  });

  it("Given running blocks on two floors with a not running one between When the glows are timed Then they start 0s, -0.5s and -1s in drawing order", () => {
    // Given
    const floors = [
      { key: "bugs", stations: [agent("triage"), agent("build"), agent("review")], workItems: [item("a", "triage", "running"), item("b", "build", "needs-input"), item("c", "review", "running")] },
      { key: "core", stations: [agent("build")], workItems: [item("d", "build", "running")] },
    ];

    // When
    const delays = glowDelays(buildingView(floors).floors);

    // Then
    expect(delays).toEqual([[0, null, -0.5], [-1]]);
  });
});

describe("fitBuilding", () => {
  it("Given a canvas with no size yet When the building is fitted Then it gets 100% with no offset", () => {
    // Given
    const canvas = { width: 0, height: 0 };

    // When
    const fit = fitBuilding(canvas, 3, 500);

    // Then
    expect(fit).toEqual({ zoom: 100, x: 0, y: 0 });
  });

  it("Given a canvas far larger than one floor When the building is fitted Then it stays at 100% and its drawing is centred", () => {
    // Given
    const canvas = { width: 3000, height: 3000 };

    // When
    const fit = fitBuilding(canvas, 1, 612);

    // Then
    expect(fit).toEqual({ zoom: 100, x: 0, y: 0 });
  });

  it("Given a canvas too small for four floors When the building is fitted Then it shrinks to fit inside a 48px margin and centres its drawing", () => {
    // Given a canvas 400 high for a drawing 521 high from its top edge at 24 to its bottom at 545, labels ending at 500
    const canvas = { width: 800, height: 400 };

    // When
    const fit = fitBuilding(canvas, 4, 500);

    // Then the zoom is floor((400 - 96) / 521) and the drawing's middle x of 262 moves to the svg's middle of 318
    expect(fit).toEqual({ zoom: 58, x: 32, y: 0 });
  });

  it("Given a canvas too small for ten floors at the zoom minimum When the building is fitted Then it stops at the minimum", () => {
    // Given
    const canvas = { width: 800, height: 400 };

    // When
    const fit = fitBuilding(canvas, 10, 500);

    // Then
    expect(fit.zoom).toBe(ZOOM_MIN);
  });
});
