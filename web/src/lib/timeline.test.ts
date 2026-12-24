import { beforeEach, describe, expect, it } from "vitest";
import { collapsed, durationText, timelineOf, visibleRows } from "./timeline";
import type { AgentView, StationInfo, StationState, WorkItem } from "../issueTypes";

const MIN = 60_000;
const entry = (station: string, number: number, startedAt: number, state: StationState = "done", finishedAt?: number): AgentView => ({
  station, number, session: `s-${station}-${number}`, startedAt, state, ...(finishedAt !== undefined && { finishedAt }),
});
const ROUTE = ["triage", "spec", "plan", "build", "review", "fix", "merge"];
const ticket = (agents: AgentView[], patch: Partial<WorkItem> = {}): WorkItem => ({
  id: "a", number: 1, ref: "C-1", links: [], title: "T", repo: "o/r", route: ROUTE, currentStation: "merge", currentTitle: "Merge", status: "running", since: 0, stations: {}, agents, pullRequests: [], subIssues: [], ...patch,
});
const names = (t: WorkItem, now = 0) => timelineOf(t, now).rows.map((r) => `${r.station}${r.agent}`);

describe("duration text", () => {
  it.each([
    [12_000, "12s"],
    [4 * MIN, "4m"],
    [4 * MIN + 59_000, "4m"],
    [65 * MIN, "1h 05m"],
    [120 * MIN, "2h 00m"],
    [0, "1s"],
    [400, "1s"],
    [12_600, "13s"],
    [59_600, "1m"],
  ])("Given %i ms When formatted Then %s", (ms, text) => {
    expect(durationText(ms)).toBe(text);
  });
});

describe("the timeline rows", () => {
  it("Given a Review, Fix, Review, Fix history listed out of order When ordering Then rows read in start order", () => {
    // Given
    const t = ticket([
      entry("fix", 2, 9), entry("review", 2, 8), entry("review", 1, 6), entry("fix", 1, 7), entry("build", 1, 5), entry("triage", 1, 1),
    ]);

    // Then
    expect(names(t)).toEqual(["triage1", "build1", "review1", "fix1", "review2", "fix2"]);
  });

  it("Given stations named unlike any known factory When ordering Then rows still follow their start times", () => {
    // Given
    const t = ticket([entry("ship", 1, 9), entry("checks", 2, 8), entry("intake", 1, 1), entry("repair", 1, 7), entry("checks", 1, 6)]);

    // Then
    expect(names(t)).toEqual(["intake1", "checks1", "repair1", "checks2", "ship1"]);
  });

  it("Given a waiting and a running row that started early When ordering Then the finished rows come first, waiting then running last", () => {
    // Given
    const t = ticket([entry("review", 1, 2, "running"), entry("spec", 1, 3, "waiting"), entry("merge", 1, 7), entry("build", 1, 5)]);

    // Then
    expect(names(t)).toEqual(["build1", "merge1", "spec1", "review1"]);
  });

  it("Given two runs that started at the same moment When ordering Then the earlier run comes first", () => {
    // Given
    const t = ticket([entry("build", 2, 5), entry("build", 1, 5)]);

    // Then
    expect(names(t)).toEqual(["build1", "build2"]);
  });

  it("Given a work item whose Review ran once When labelling Then its row reads Review with no number", () => {
    // Given
    const t = ticket([entry("review", 1, 5)]);
    const stations = [{ name: "review", title: "Review", agent: true, role: "review" as const }];

    // When
    const rows = timelineOf(t, 0, stations).rows;

    // Then
    expect(rows.map((r) => r.label)).toEqual(["Review"]);
  });

  it("Given Triage ran once and Review twice When labelling Then rows read Triage, Review (1) and Review (2)", () => {
    // Given
    const t = ticket([entry("triage", 1, 1), entry("review", 1, 5), entry("review", 2, 9)]);
    const stations = [{ name: "triage", title: "Triage", agent: true }, { name: "review", title: "Review", agent: true, role: "review" as const }];

    // When
    const rows = timelineOf(t, 0, stations).rows;

    // Then
    expect(rows.map((r) => r.label)).toEqual(["Triage", "Review (1)", "Review (2)"]);
  });

  it("Given a station the factory does not list When labelling Then the row uses the station name", () => {
    // Given
    const t = ticket([entry("intake", 1, 1)]);

    // When
    const rows = timelineOf(t, 0).rows;

    // Then
    expect(rows.map((r) => r.label)).toEqual(["intake"]);
  });

  it("Given a running row When rendering at a later time Then it shows the elapsed time with now, and a waiting row shows now", () => {
    // Given
    const t = ticket([entry("spec", 1, 0, "done", 12_000), entry("build", 1, 20_000, "waiting"), entry("review", 1, 100_000, "running")]);

    // When
    const rows = timelineOf(t, 134_000).rows;

    // Then
    expect(rows.map((r) => r.duration)).toEqual(["12s", "now", "34s · now"]);
  });

  it("Given a failed run When rendering Then it shows its duration as a finished run", () => {
    // Given
    const t = ticket([entry("build", 1, 0, "failed", 4 * MIN)]);

    // When
    const row = timelineOf(t, 9 * MIN).rows[0];

    // Then
    expect(row).toMatchObject({ state: "failed", duration: "4m" });
  });

  const pastFlags = (t: WorkItem) => timelineOf(t, 0).rows.map((r) => `${r.station}${r.agent}:${r.pastFailure}`);

  it("Given a failed latest run that nothing started after on a running ticket When rendering Then it is current", () => {
    // Given
    const t = ticket([entry("spec", 1, 1, "done", 2), entry("build", 1, 5, "failed", 9)]);

    // Then
    expect(pastFlags(t)).toEqual(["spec1:false", "build1:false"]);
  });

  it("Given a failed run followed by a later run of the same station When rendering Then the earlier failure is past", () => {
    // Given
    const t = ticket([entry("build", 1, 5, "failed", 9), entry("build", 2, 10, "running")]);

    // Then
    expect(pastFlags(t)).toEqual(["build1:true", "build2:false"]);
  });

  it("Given a failed run followed by a run of another station When rendering Then the failure is past", () => {
    // Given
    const t = ticket([entry("build", 1, 5, "failed", 9), entry("review", 1, 10, "running")]);

    // Then
    expect(pastFlags(t)).toEqual(["build1:true", "review1:false"]);
  });

  it("Given a failed run on a done ticket When rendering Then it is past", () => {
    // Given
    const t = ticket([entry("build", 1, 5, "failed", 9)], { status: "done" });

    // Then
    expect(pastFlags(t)).toEqual(["build1:true"]);
  });

  it("Given a done run When rendering Then it is not a past failure", () => {
    // Given
    const t = ticket([entry("build", 1, 5, "done", 9), entry("review", 1, 10, "done", 12)]);

    // Then
    expect(pastFlags(t)).toEqual(["build1:false", "review1:false"]);
  });

  it("Given a done ticket When rendering Then a Done row ends the list and the count excludes it", () => {
    // Given
    const t = ticket([entry("build", 1, 0, "done", 1000), entry("merge", 1, 2000, "done", 3000)], { status: "done" });

    // When
    const timeline = timelineOf(t, 0);

    // Then
    expect(timeline.count).toBe(2);
    expect(timeline.done).toBe(true);
    expect(timeline.rows).toHaveLength(2);
  });
});

describe("spawned agents in the timeline", () => {
  const STATIONS = [
    { name: "plan", title: "Plan", agent: true },
    { name: "build", title: "Build", agent: true },
    { name: "coder", title: "Coder", agent: true },
    { name: "review", title: "Review", agent: true },
  ];
  const spawned = (station: string, number: number, startedAt: number, title: string, state: AgentView["state"] = "running"): AgentView => ({
    ...entry(station, number, startedAt), state, parent: { station: "build", number: 1 }, title,
  });

  it("Given Build spawned a Coder and a Review started after the spawn When ordering Then the Coder row comes right after Build", () => {
    // Given
    const t = ticket([entry("plan", 1, 1), entry("build", 1, 5, "running"), spawned("coder", 1, 6, "Round credits"), entry("review", 1, 7)]);

    // When
    const rows = timelineOf(t, 0, STATIONS).rows;

    // Then
    expect(rows.map((r) => `${r.station}${r.agent}`)).toEqual(["plan1", "review1", "build1", "coder1"]);
  });

  it("Given Build spawned a Coder When labelling Then the spawn is named Coder with its task, hangs one step in from Build, and Build is not", () => {
    // Given
    const t = ticket([entry("build", 1, 5, "running"), spawned("coder", 1, 6, "Round\u0000 credits")]);

    // When
    const rows = timelineOf(t, 0, STATIONS).rows;

    // Then
    expect(rows.map((r) => [r.name, r.task, r.from?.name, r.depth])).toEqual([
      ["Build", undefined, undefined, 0],
      ["Coder", "Round credits", "Build", 1],
    ]);
  });

  it("Given a Coder spawned by a Coder that Build spawned When ordering Then the inner Coder has depth 2", () => {
    // Given
    const inner: AgentView = { ...entry("coder", 2, 7), state: "running", parent: { station: "coder", number: 1 }, title: "Inner" };
    const t = ticket([entry("build", 1, 5, "running"), spawned("coder", 1, 6, "Outer"), inner]);

    // When
    const rows = timelineOf(t, 0, STATIONS).rows;

    // Then
    expect(rows.map((r) => `${r.station}${r.agent}:${r.depth}`)).toEqual(["build1:0", "coder1:1", "coder2:2"]);
  });

  it("Given Plan spawned one agent and Build spawned two When counting Then each spawner shows its own spawned count", () => {
    // Given
    const fromPlan: AgentView = { ...entry("coder", 1, 2), parent: { station: "plan", number: 1 }, title: "Look" };
    const t = ticket([entry("plan", 1, 1), fromPlan, entry("build", 1, 5, "running"), spawned("coder", 2, 6, "One"), spawned("coder", 3, 7, "Two")]);

    // When
    const rows = timelineOf(t, 0, STATIONS).rows;

    // Then
    expect(rows.map((r) => `${r.station}${r.agent}:${r.spawnedCount}`)).toEqual(["plan1:1", "coder1:0", "build1:2", "coder2:0", "coder3:0"]);
  });

  it("Given Build spawned a running and a queued Coder When counting Then the queued one counts toward Build's spawned count", () => {
    // Given
    const t = ticket([entry("build", 1, 5, "running"), spawned("coder", 1, 6, "Now"), spawned("coder", 2, 7, "Later", "queued")]);

    // When
    const build = timelineOf(t, 0, STATIONS).rows.find((r) => r.station === "build");

    // Then
    expect(build?.spawnedCount).toBe(2);
  });

  it("Given a spawned Coder whose spawner is not listed When ordering Then it is a depth-0 row of its own", () => {
    // Given
    const t = ticket([entry("plan", 1, 1), spawned("coder", 1, 6, "Orphan")]);

    // When
    const rows = timelineOf(t, 0, STATIONS).rows;

    // Then
    expect(rows.map((r) => `${r.station}${r.agent}:${r.depth}`)).toEqual(["plan1:0", "coder1:0"]);
  });

  it("Given a spawned Coder whose spawner is not listed When counting the visits Then only the own agents count", () => {
    // Given
    const t = ticket([entry("plan", 1, 1), spawned("coder", 1, 6, "Orphan")]);

    // When
    const timeline = timelineOf(t, 0, STATIONS);

    // Then
    expect(timeline.count).toBe(1);
  });

  it("Given Build spawned two Coders When counting the visits Then only the own agents count", () => {
    // Given
    const t = ticket([entry("plan", 1, 1), entry("build", 1, 5, "running"), spawned("coder", 1, 6, "One"), spawned("coder", 2, 7, "Two")]);

    // When
    const timeline = timelineOf(t, 0, STATIONS);

    // Then
    expect(timeline.count).toBe(2);
  });

  it("Given two Coder spawns and no own Coder agent When labelling Then neither row carries a number and no label reads Implementer", () => {
    // Given
    const t = ticket([entry("build", 1, 5, "running"), spawned("coder", 1, 6, "One"), spawned("coder", 2, 7, "Two")]);

    // When
    const labels = timelineOf(t, 0, STATIONS).rows.map((r) => r.label);

    // Then
    expect(labels).toEqual(["Build", "Coder · One", "Coder · Two"]);
    expect(labels.join(" ")).not.toContain("Implementer");
  });

  it("Given a queued spawn When rendering Then its row shows queued", () => {
    // Given
    const t = ticket([entry("build", 1, 5, "running"), spawned("coder", 1, 6, "Later", "queued")]);

    // When
    const rows = timelineOf(t, 10, STATIONS).rows;

    // Then
    expect(rows.map((r) => [r.state, r.duration])).toEqual([
      ["running", "1s · now"],
      ["queued", "queued"],
    ]);
  });

  it("Given the fixture work item whose Build spawned at Review and Fix When labelling Then the spawns follow Build titled by their stations, never Implementer", () => {
    // Given
    const stations: StationInfo[] = [
      { name: "triage", title: "Triage", agent: true },
      { name: "plan", title: "Plan", agent: true },
      { name: "build", title: "Build", agent: true },
      { name: "review", title: "Review", agent: true, role: "review" },
      { name: "fix", title: "Fix", agent: true },
    ];
    const parent = { station: "build", number: 1 };
    const spawning = ticket(
      [
        entry("triage", 1, 0, "done", 5 * MIN),
        entry("plan", 1, 10 * MIN, "done", 20 * MIN),
        entry("build", 1, 30 * MIN, "running"),
        { ...entry("review", 1, 34 * MIN, "done", 40 * MIN), parent, title: "Check the rounding helper", provider: "codex" },
        { ...entry("fix", 1, 41 * MIN, "running"), parent, title: "Round credits in one place" },
        { ...entry("fix", 2, 42 * MIN), state: "queued", parent, title: "Drop debug lines from the uploader" },
      ],
      { id: "150", currentStation: "build", currentTitle: "Build", waitingOnSpawns: ["fix", "fix"] },
    );

    // When
    const rows = timelineOf(spawning, 0, stations).rows;

    // Then
    expect(rows.map((r) => (r.from === undefined ? r.label : `${r.label} ← ${r.from.name}`))).toEqual([
      "Triage",
      "Plan",
      "Build",
      "Review · Check the rounding helper ← Build",
      "Fix · Round credits in one place ← Build",
      "Fix · Drop debug lines from the uploader ← Build",
    ]);
    expect(rows.map((r) => r.label).join(" ")).not.toContain("Implementer");
  });
});

describe("the Done row data", () => {
  const doneTicket = (agents: AgentView[], patch: Partial<WorkItem> = {}) => ticket(agents, { status: "done", ...patch });

  it("Given a merge visit ending 47 minutes after the first start When summarising Then the total is 47m", () => {
    // Given
    const t = doneTicket([entry("build", 1, 0, "done", MIN), entry("merge", 1, 40 * MIN, "done", 47 * MIN)]);

    // When
    const timeline = timelineOf(t, 0);

    // Then
    expect(timeline.total).toBe("47m");
    expect(timeline.finish).toBe(40 * MIN);
  });

  it("Given a merge visit ending 65 minutes after the first start When summarising Then the total is 1h 05m", () => {
    // Given
    const t = doneTicket([entry("build", 1, 0, "done", MIN), entry("merge", 1, 60 * MIN, "done", 65 * MIN)]);

    // When
    const total = timelineOf(t, 0).total;

    // Then
    expect(total).toBe("1h 05m");
  });

  it("Given a run from 23:50 to 00:20 When summarising Then the total is 30m", () => {
    // Given
    const start = (23 * 60 + 50) * MIN;
    const end = 20 * MIN;
    const t = doneTicket([entry("build", 1, start, "done", MIN), entry("merge", 1, start + MIN, "done", end)]);

    // When
    const total = timelineOf(t, 0).total;

    // Then
    expect(total).toBe("30m");
  });

  it("Given a merge visit without a finish time When summarising Then the total is blank", () => {
    // Given
    const t = doneTicket([entry("build", 1, 0), entry("merge", 1, 5 * MIN, "done")]);

    // When
    const total = timelineOf(t, 0).total;

    // Then
    expect(total).toBe("");
  });

  it("Given no merge visit When summarising Then the finish and total are blank", () => {
    // When
    const timeline = timelineOf(doneTicket([entry("build", 1, 0, "done", MIN)]), 0);

    // Then
    expect(timeline.finish).toBeUndefined();
    expect(timeline.total).toBe("");
  });

  it("Given a station with the merge role under another name When summarising Then its visit ends the total", () => {
    // Given
    const t = doneTicket([entry("build", 1, 0, "done", MIN), entry("ship", 1, 5 * MIN, "done", 10 * MIN)]);
    const stations = [{ name: "ship", title: "Ship", agent: true, role: "merge" as const }];

    // When
    const timeline = timelineOf(t, 0, stations);

    // Then
    expect(timeline.total).toBe("10m");
  });

  it("Given PRs with a spec one and an unmerged one When summarising Then the last merged code PR is named", () => {
    // Given
    const pr = (number: number, merged: boolean, spec: boolean) => ({ number, title: "", url: "", merged, spec });
    const t = doneTicket([entry("merge", 1, 0)], { pullRequests: [pr(3, true, false), pr(4, true, true), pr(5, false, false)] });

    // When
    const timeline = timelineOf(t, 0);

    // Then
    expect(timeline.mergedPr).toBe(3);
  });

  it("Given an unfinished ticket When summarising Then there is no finish or total", () => {
    // When
    const timeline = timelineOf(ticket([entry("merge", 1, 0, "done", MIN)]), 0);

    // Then
    expect(timeline).toMatchObject({ done: false, total: "" });
    expect(timeline.finish).toBeUndefined();
  });
});

describe("long timelines", () => {
  const rowsFor = (n: number, done: boolean) => timelineOf(ticket(Array.from({ length: n }, (_, i) => entry("build", i + 1, i * 10, "done", i * 10 + 5)), { status: done ? "done" : "running" }), 0);

  it("Given 8 rows including the Done row When windowing Then all show", () => {
    // When
    const shown = visibleRows(rowsFor(7, true), false);

    // Then
    expect(shown).toMatchObject({ head: 8, hidden: 0 });
  });

  it("Given 9 rows including the Done row When not expanded Then first 3 and last 4 show with 2 hidden", () => {
    // When
    const shown = visibleRows(rowsFor(8, true), false);

    // Then
    expect(shown).toEqual({ head: 3, hidden: 2, hiddenSpawned: 0, tail: 4 });
  });

  it("Given a spawned agent whose spawner is not listed in the folded middle When not expanded Then it is hidden as spawned", () => {
    // Given nine own Build agents and, between Build 5 and Build 6, a Fix spawned by a Build that is not listed
    const builds = Array.from({ length: 9 }, (_, i) => entry("build", i + 1, i * 10, "done", i * 10 + 5));
    const orphan: AgentView = { ...entry("fix", 1, 45, "done", 48), parent: { station: "build", number: 99 }, title: "Orphan" };
    const timeline = timelineOf(ticket([...builds, orphan]), 0);

    // When
    const shown = visibleRows(timeline, false);

    // Then
    expect(shown).toEqual({ head: 3, hidden: 2, hiddenSpawned: 1, tail: 4 });
  });

  // One own Build agent per size, each followed by size − 1 Fix agents it spawned.
  const groupsOf = (sizes: number[]) => {
    const agents: AgentView[] = [];
    let fixes = 0;
    sizes.forEach((size, g) => {
      agents.push(entry("build", g + 1, g * 100, "done", g * 100 + 5));
      for (let k = 1; k < size; k++) {
        fixes++;
        agents.push({ ...entry("fix", fixes, g * 100 + k * 10, "done", g * 100 + k * 10 + 5), parent: { station: "build", number: g + 1 }, title: `Task ${fixes}` });
      }
    });
    return timelineOf(ticket(agents), 0);
  };

  it("Given a spawner whose group straddles the fold When not expanded Then its spawned agents show on its side", () => {
    // Given Build 2 and its two Fix agents fill rows 2 to 4, across the third row
    const timeline = groupsOf([1, 3, 1, 1, 1, 1, 1]);

    // When
    const shown = visibleRows(timeline, false);

    // Then
    const head = timeline.rows.slice(0, shown.head).map((r) => `${r.station}${r.agent}`);
    expect(head).toEqual(["build1", "build2", "fix1", "fix2"]);
    expect(shown).toEqual({ head: 4, hidden: 1, hiddenSpawned: 0, tail: 4 });
  });

  it("Given a first group bigger than the head When not expanded Then the head holds the whole group", () => {
    // Given Build 1 spawned four Fix agents
    const timeline = groupsOf([5, 1, 1, 1, 1, 1, 1]);

    // When
    const shown = visibleRows(timeline, false);

    // Then
    expect(shown).toEqual({ head: 5, hidden: 2, hiddenSpawned: 0, tail: 4 });
  });

  it("Given whole groups leave nothing for the middle When not expanded Then nothing folds", () => {
    // Given nine rows in three groups
    const timeline = groupsOf([2, 2, 5]);

    // When
    const shown = visibleRows(timeline, false);

    // Then
    expect(shown).toEqual({ head: 9, hidden: 0, hiddenSpawned: 0, tail: 0 });
  });

  it("Given spawned agents in the middle When not expanded Then they are counted apart from the visits", () => {
    // Given
    const timeline = groupsOf([1, 1, 1, 4, 4, 1, 1, 1, 1]);

    // When
    const shown = visibleRows(timeline, false);

    // Then
    expect(shown).toEqual({ head: 3, hidden: 2, hiddenSpawned: 6, tail: 4 });
  });

  it("Given a long timeline When expanded Then nothing is hidden", () => {
    // When
    const shown = visibleRows(rowsFor(12, false), true);

    // Then
    expect(shown.hidden).toBe(0);
  });
});

describe("the collapse flag", () => {
  beforeEach(() => localStorage.clear());

  it("Given no stored value When read Then the section is open", () => {
    // When
    const value = collapsed.read();

    // Then
    expect(value).toBe(false);
  });

  it("Given the flag is written collapsed When read again Then it comes back collapsed", () => {
    // Given
    collapsed.write(true);

    // When
    const value = collapsed.read();

    // Then
    expect(value).toBe(true);
  });

  it("Given the flag was collapsed and is written open When read Then it is open", () => {
    // Given
    collapsed.write(true);
    collapsed.write(false);

    // When
    const value = collapsed.read();

    // Then
    expect(value).toBe(false);
  });
});
