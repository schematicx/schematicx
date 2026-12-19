import { describe, expect, it } from "vitest";
import type { StationInfo, WorkItem, WorkItemStatus } from "../issueTypes";
import { fitBuilding, floorStats, floorView, glowDelays, openWorkItemsAt, stationSlug } from "./building";

const ticket = (number: number, status: WorkItemStatus, currentStation = "build", patch: Partial<WorkItem> = {}): WorkItem => ({
  id: `t${number}`, number, ref: `C-${number}`, links: [], title: `Ticket ${number}`, repo: "o/r", route: [], currentStation, currentTitle: currentStation, status, since: 0, agents: [], pullRequests: [], subIssues: [], stations: {}, ...patch,
});
const agent = (name: string): StationInfo => ({ name, title: name, agent: true });
const wait = (name: string): StationInfo => ({ name, title: name, agent: false, waitsFor: "spec_pr_approved" });

describe("floorView", () => {
  it("Given three floors When each is laid out Then they are numbered 1 to 3 and each label sits 98 units above the one before", () => {
    // Given
    const indexes = [0, 1, 2];

    // When
    const views = indexes.map((i) => floorView(i, [], []));

    // Then
    expect(views.map((v) => v.number)).toEqual([1, 2, 3]);
    expect(views.map((v) => v.label.top)).toEqual([380, 282, 184]);
  });

  it("Given floors 1 and 2 When they are laid out Then every corner of floor 2's slab sits 98 px above the same corner of floor 1's", () => {
    // Given
    const corners = (points: string) => points.split(" ").map((pair) => pair.split(",").map(Number));

    // When
    const [first, second] = [floorView(0, [], []), floorView(1, [], [])];

    // Then
    expect(second.top).toBe("250.0,138.0 509.8,288.0 397.2,353.0 137.4,203.0");
    const rises = corners(first.top).map(([x, y], i) => [corners(second.top)[i]?.[0] === x, (y ?? 0) - (corners(second.top)[i]?.[1] ?? 0)]);
    expect(rises).toEqual([[true, 98], [true, 98], [true, 98], [true, 98]]);
  });

  it("Given floor 1 When it is laid out Then its top is the 300 by 130 isometric slab face 12 units above the ground", () => {
    // Given
    const index = 0;

    // When
    const view = floorView(index, [], []);

    // Then
    expect(view.top).toBe("250.0,236.0 509.8,386.0 397.2,451.0 137.4,301.0");
    expect(view.label.left).toBe(534);
    expect(view.tick).toEqual({ x1: 514, x2: 530, y: 392 });
  });

  it("Given floor 1 When it is laid out Then its hit outline is the resting hexagon of top and both sides, as in the reference", () => {
    // Given
    const index = 0;

    // When
    const view = floorView(index, [], []);

    // Then
    expect(view.hit).toBe("250.0,236.0 509.8,386.0 509.8,398.0 397.2,463.0 137.4,313.0 137.4,301.0");
  });

  it("Given two agent stations and a wait station between them When floor 1 is laid out Then it has one block per agent station in station order", () => {
    // Given
    const stations = [agent("triage"), wait("spec_approval"), agent("build")];

    // When
    const view = floorView(0, stations, []);

    // Then
    expect(view.blocks.map((b) => b.station)).toEqual(["triage", "build"]);
    expect(view.blocks[0]?.points).toBe("230.9,267.0 334.9,327.0 295.0,350.0 191.1,290.0");
    expect(view.blocks[0]?.dotX).toBeCloseTo(262.99, 2);
    expect(view.blocks[0]?.dotY).toBeCloseTo(308.5, 2);
  });

  it("Given two agent stations When floor 1 is laid out Then the first block's target is its top face, x 20..140 and y 42..88, grown by 3 plane units on each side", () => {
    // Given
    const stations = [agent("triage"), agent("build")];

    // When
    const view = floorView(0, stations, []);

    // Then
    // The corners of x 17..143 and y 39..91 on the plane 12 units up.
    expect(view.blocks[0]?.target).toBe("230.9,264.0 340.1,327.0 295.0,353.0 185.9,290.0");
  });

  it("Given a done, a running and an idle ticket at build and one at triage When floor 1 is laid out Then build's block lists the running and the idle ticket, the open ones there", () => {
    // Given
    const tickets = [ticket(1, "done"), ticket(2, "running"), ticket(3, "idle"), ticket(4, "running", "triage")];

    // When
    const view = floorView(0, [agent("triage"), agent("build")], tickets);

    // Then
    expect(view.blocks[1]?.workItems.map((t) => t.number)).toEqual([2, 3]);
  });

  it("Given a station whose only ticket is closed When floor 1 is laid out Then its block lists no ticket and has no dot", () => {
    // Given
    const tickets = [ticket(1, "closed")];

    // When
    const view = floorView(0, [agent("build")], tickets);

    // Then
    expect([view.blocks[0]?.workItems, view.blocks[0]?.dot]).toEqual([[], null]);
  });
});

describe("openWorkItemsAt", () => {
  it("Given running, failed, needs-input, idle and second failed tickets at build When they are ordered Then needs-you comes first, then the failed ones, then the rest, each in list order", () => {
    // Given
    const tickets = [ticket(1, "running"), ticket(2, "failed"), ticket(3, "needs-input"), ticket(4, "idle"), ticket(5, "failed")];

    // When
    const ordered = openWorkItemsAt(tickets, "build");

    // Then
    expect(ordered.map((t) => t.number)).toEqual([3, 2, 5, 1, 4]);
  });

  it("Given held, idle, running, failed, second held and needs-input tickets at build When they are ordered Then needs-you, failed and running come first, then idle and held in list order", () => {
    // Given
    const tickets = [ticket(1, "held"), ticket(2, "idle"), ticket(3, "running"), ticket(4, "failed"), ticket(5, "held"), ticket(6, "needs-input")];

    // When
    const ordered = openWorkItemsAt(tickets, "build");

    // Then
    expect(ordered.map((t) => t.number)).toEqual([6, 4, 3, 1, 2, 5]);
  });

  it("Given a done, a closed and a running ticket at build and a needs-input ticket at review When build's tickets are ordered Then only the running one is listed", () => {
    // Given
    const tickets = [ticket(1, "done"), ticket(2, "closed"), ticket(3, "running"), ticket(4, "needs-input", "review")];

    // When
    const ordered = openWorkItemsAt(tickets, "build");

    // Then
    expect(ordered.map((t) => t.number)).toEqual([3]);
  });
});

describe("floorView ticket order", () => {
  it("Given a running, a failed and a needs-input ticket at build When floor 1 is laid out Then the block lists the needs-input, the failed and the running one in that order", () => {
    // Given
    const tickets = [ticket(1, "running"), ticket(2, "failed"), ticket(3, "needs-input")];

    // When
    const view = floorView(0, [agent("build")], tickets);

    // Then
    expect(view.blocks[0]?.workItems.map((t) => t.number)).toEqual([3, 2, 1]);
  });
});

describe("floorView dot", () => {
  it("Given a station with a needs-input and a failed ticket When the floor is laid out Then it is lime", () => {
    // Given
    const tickets = [ticket(1, "failed"), ticket(2, "needs-input")];

    // When
    const dot = floorView(0, [agent("build"), agent("review")], tickets).blocks[0]?.dot ?? null;

    // Then
    expect(dot).toBe("need");
  });

  it("Given a station with a held ticket that has a reason When the floor is laid out Then it is lime", () => {
    // Given
    const tickets = [ticket(1, "held", "build", { heldReason: "acme/api#10 (closed as not planned)" })];

    // When
    const dot = floorView(0, [agent("build"), agent("review")], tickets).blocks[0]?.dot ?? null;

    // Then
    expect(dot).toBe("need");
  });

  it("Given a station with a failed and a running ticket When the floor is laid out Then it is red", () => {
    // Given
    const tickets = [ticket(1, "running"), ticket(2, "failed")];

    // When
    const dot = floorView(0, [agent("build"), agent("review")], tickets).blocks[0]?.dot ?? null;

    // Then
    expect(dot).toBe("fail");
  });

  it("Given a station with only a running ticket When the floor is laid out Then it is blue", () => {
    // Given
    const tickets = [ticket(1, "running")];

    // When
    const dot = floorView(0, [agent("build"), agent("review")], tickets).blocks[0]?.dot ?? null;

    // Then
    expect(dot).toBe("run");
  });

  it("Given a station with only idle tickets When the floor is laid out Then it is idle grey and not running", () => {
    // Given
    const tickets = [ticket(1, "idle"), ticket(2, "idle")];

    // When
    const block = floorView(0, [agent("build"), agent("review")], tickets).blocks[0];

    // Then
    expect([block?.dot, block?.running]).toEqual(["idle", false]);
  });

  it("Given a station with only a held ticket without a reason When the floor is laid out Then it is held grey and not running", () => {
    // Given
    const tickets = [ticket(1, "held", "build", { blockers: [12] })];

    // When
    const block = floorView(0, [agent("build"), agent("review")], tickets).blocks[0];

    // Then
    expect([block?.dot, block?.running]).toEqual(["held", false]);
  });

  it("Given a station with a held and a running ticket When the floor is laid out Then it is blue and running", () => {
    // Given
    const tickets = [ticket(1, "held"), ticket(2, "running")];

    // When
    const block = floorView(0, [agent("build"), agent("review")], tickets).blocks[0];

    // Then
    expect([block?.dot, block?.running]).toEqual(["run", true]);
  });

  it("Given a station with a held and a failed ticket When the floor is laid out Then it is red", () => {
    // Given
    const tickets = [ticket(1, "held"), ticket(2, "failed")];

    // When
    const dot = floorView(0, [agent("build"), agent("review")], tickets).blocks[0]?.dot ?? null;

    // Then
    expect(dot).toBe("fail");
  });

  it("Given a station with an idle and a needs-input ticket When the floor is laid out Then it is lime", () => {
    // Given
    const tickets = [ticket(1, "idle"), ticket(2, "needs-input")];

    // When
    const dot = floorView(0, [agent("build"), agent("review")], tickets).blocks[0]?.dot ?? null;

    // Then
    expect(dot).toBe("need");
  });

  it("Given a station with an idle ticket and a held ticket that has a reason When the floor is laid out Then it is lime and not running", () => {
    // Given
    const tickets = [ticket(1, "idle"), ticket(2, "held", "build", { heldReason: "acme/api#10 (closed as not planned)" })];

    // When
    const block = floorView(0, [agent("build"), agent("review")], tickets).blocks[0];

    // Then
    expect([block?.dot, block?.running]).toEqual(["need", false]);
  });

  it("Given a station whose only tickets are done or closed, and another station's open ticket When the floor is laid out Then it has none", () => {
    // Given
    const tickets = [ticket(1, "done"), ticket(2, "closed"), ticket(3, "needs-input", "review")];

    // When
    const dot = floorView(0, [agent("build"), agent("review")], tickets).blocks[0]?.dot ?? null;

    // Then
    expect(dot).toBeNull();
  });
});

describe("floorView running", () => {
  const blockAt = (tickets: WorkItem[]) => floorView(0, [agent("build"), agent("review")], tickets).blocks[0];

  it("Given a station with only running tickets When the floor is laid out Then it is running", () => {
    // Given
    const tickets = [ticket(1, "running"), ticket(2, "running")];

    // When
    const block = blockAt(tickets);

    // Then
    expect(block?.running).toBe(true);
  });

  it("Given a station with a running and a needs-input ticket When the floor is laid out Then it is running and its dot stays lime", () => {
    // Given
    const tickets = [ticket(1, "running"), ticket(2, "needs-input")];

    // When
    const block = blockAt(tickets);

    // Then
    expect([block?.running, block?.dot]).toEqual([true, "need"]);
  });

  it("Given a station with a running and a failed ticket When the floor is laid out Then it is running and its dot stays red", () => {
    // Given
    const tickets = [ticket(1, "running"), ticket(2, "failed")];

    // When
    const block = blockAt(tickets);

    // Then
    expect([block?.running, block?.dot]).toEqual([true, "fail"]);
  });

  it("Given a station with only a needs-input ticket When the floor is laid out Then it is not running", () => {
    // Given
    const tickets = [ticket(1, "needs-input")];

    // When
    const block = blockAt(tickets);

    // Then
    expect(block?.running).toBe(false);
  });

  it("Given a station with only a failed ticket When the floor is laid out Then it is not running", () => {
    // Given
    const tickets = [ticket(1, "failed")];

    // When
    const block = blockAt(tickets);

    // Then
    expect(block?.running).toBe(false);
  });

  it("Given a station whose tickets are done or closed, and a running ticket at another station When the floor is laid out Then it is not running", () => {
    // Given
    const tickets = [ticket(1, "done"), ticket(2, "closed"), ticket(3, "running", "review")];

    // When
    const block = blockAt(tickets);

    // Then
    expect(block?.running).toBe(false);
  });
});

describe("glowDelays", () => {
  const STATIONS = [agent("triage"), agent("build"), agent("review")];

  it("Given running triage and review on floor 1 with a needs-input build between them and a running build on floor 2 When the glow delays are counted Then they are 0, -0.5 and -1 s in drawing order and the others get none", () => {
    // Given
    const first = floorView(0, STATIONS, [ticket(1, "running", "triage"), ticket(2, "needs-input", "build"), ticket(3, "running", "review")]);
    const second = floorView(1, STATIONS, [ticket(4, "running", "build")]);

    // When
    const delays = glowDelays([first, second]);

    // Then
    expect(delays).toEqual([
      [0, null, -0.5],
      [null, -1, null],
    ]);
  });
});

describe("stationSlug", () => {
  it("Given a station name with an underscore and a title with a space and capitals When slugged Then both become spec-review", () => {
    // Given
    const names = ["spec_review", "Spec review"];

    // When
    const slugs = names.map(stationSlug);

    // Then
    expect(slugs).toEqual(["spec-review", "spec-review"]);
  });
});

describe("floorStats", () => {
  it("Given two needs-input, one failed and one done ticket When the floor is counted Then two need you and one failed", () => {
    // Given
    const tickets = [ticket(1, "needs-input"), ticket(2, "needs-input", "review"), ticket(3, "failed"), ticket(4, "done")];

    // When
    const stats = floorStats(tickets);

    // Then
    expect(stats).toEqual({ open: 3, needsYou: 2, failed: true });
  });

  it("Given only running tickets When the floor is counted Then none need you and none failed", () => {
    // Given
    const tickets = [ticket(1, "running"), ticket(2, "idle")];

    // When
    const stats = floorStats(tickets);

    // Then
    expect(stats).toEqual({ open: 2, needsYou: 0, failed: false });
  });
});

describe("fitBuilding", () => {
  // Three floors span y 40 to 463; their slabs start at x 137.4 and the labels here end at 662, so the drawing is 524.6 by 423.
  const LABELS_END = 662;

  it("Given a canvas with room to spare When three floors are fitted Then they show at 100% with the drawing's centre on the canvas's", () => {
    // Given
    const canvas = { width: 640, height: 600 };

    // When
    const view = fitBuilding(canvas, 3, LABELS_END);

    // Then
    expect(view).toEqual({ zoom: 100, x: 40, y: 9 });
  });

  it("Given a canvas 516 px wide When three floors are fitted Then the drawing and a 48 px margin each side fill its width at 80%", () => {
    // Given
    const canvas = { width: 516, height: 2000 };

    // When
    const view = fitBuilding(canvas, 3, LABELS_END);

    // Then
    expect(view).toEqual({ zoom: 80, x: 32, y: 7 });
  });

  it("Given a canvas 350 px high When three floors are fitted Then the drawing and a 48 px margin top and bottom fill its height at 60%", () => {
    // Given
    const canvas = { width: 2000, height: 350 };

    // When
    const view = fitBuilding(canvas, 3, LABELS_END);

    // Then
    expect(view).toEqual({ zoom: 60, x: 24, y: 5 });
  });

  it("Given labels ending left of the slabs' right corner When one floor is fitted Then the slabs alone are centred across", () => {
    // Given
    const canvas = { width: 2000, height: 2000 };

    // When
    const view = fitBuilding(canvas, 1, 0);

    // Then
    expect(view.x).toBe(116);
  });

  it("Given a 300 px square canvas When three floors are fitted Then the zoom stops at the 50% minimum", () => {
    // Given
    const canvas = { width: 300, height: 300 };

    // When
    const view = fitBuilding(canvas, 3, LABELS_END);

    // Then
    expect(view.zoom).toBe(50);
  });

  it("Given a canvas with no size yet When three floors are fitted Then the building is at 100% with no offset", () => {
    // Given
    const canvas = { width: 0, height: 0 };

    // When
    const view = fitBuilding(canvas, 3, LABELS_END);

    // Then
    expect(view).toEqual({ zoom: 100, x: 0, y: 0 });
  });
});
