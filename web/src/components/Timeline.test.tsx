import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Timeline } from "./Timeline";
import type { AgentView, StationInfo, StationState, WorkItem } from "../issueTypes";

const T0 = new Date(2026, 10, 2, 14, 0, 0).getTime();
const MIN = 60_000;
const STATIONS: StationInfo[] = ["triage", "build", "review", "fix", "merge"].map((name) => ({ name, title: name.charAt(0).toUpperCase() + name.slice(1), agent: true }));
const entry = (station: string, number: number, minute: number, state: StationState = "done", lengthMs = 4 * MIN): AgentView => ({
  station, number, session: `s-${station}-${number}`, startedAt: T0 + minute * MIN, state, ...(state === "done" || state === "failed" ? { finishedAt: T0 + minute * MIN + lengthMs } : {}),
});
const ticket = (agents: AgentView[], patch: Partial<WorkItem> = {}): WorkItem => ({
  id: "a", number: 1, ref: "C-1", links: [], title: "T", repo: "o/r", route: STATIONS.map((s) => s.name), currentStation: "review", currentTitle: "Review", status: "running", since: 0, stations: {}, agents, pullRequests: [], subIssues: [], ...patch,
});

let opened: string[];
let expanded: number;
const mount = (t: WorkItem, isExpanded = false) =>
  render(<Timeline workItem={t}stations={STATIONS} expanded={isExpanded} onExpand={() => expanded++} onOpenStation={(name) => opened.push(name)} />);
const rowTexts = () => [...document.querySelectorAll(".tl-row")].map((r) => r.textContent);

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval", "Date"] });
  vi.setSystemTime(T0 + 60 * MIN);
  localStorage.clear();
  opened = [];
  expanded = 0;
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe("the Timeline section", () => {
  it("Given Build spawned a Fix agent and Review started later When rendered Then the Fix row follows Build, naming its task and Build", () => {
    // Given
    const spawn: AgentView = { ...entry("fix", 1, 12, "running"), state: "queued", parent: { station: "build", number: 1 }, title: "Round credits" };
    const t = ticket([entry("build", 1, 10, "running"), spawn, entry("review", 1, 11)]);

    // When
    mount(t);

    // Then
    const rows = [...document.querySelectorAll(".tl-row")];
    expect(rows.map((r) => r.textContent)).toEqual(["14:11Review4m", "14:10Buildspawned 150m · now", "14:12FixRound credits← Buildqueued"]);
    expect(rows.map((r) => r.classList.contains("spawn"))).toEqual([false, false, true]);
  });

  it("Given Build spawned a Fix agent When rendered Then the task and the spawner are grey parts apart from the station", () => {
    // Given
    const spawn: AgentView = { ...entry("fix", 1, 12, "running"), parent: { station: "build", number: 1 }, title: "Round credits" };

    // When
    mount(ticket([entry("build", 1, 10, "running"), spawn]));

    // Then
    const row = screen.getByTestId("tl-agent-fix-1");
    expect([".tl-station", ".tl-task", ".tl-from"].map((s) => row.querySelector(s)?.textContent)).toEqual(["Fix", "Round credits", "← Build"]);
  });

  it("Given a spawned Fix agent When its row is clicked Then that agent's page opens", () => {
    // Given
    const agents: [string, number][] = [];
    const spawn: AgentView = { ...entry("fix", 2, 12, "running"), parent: { station: "build", number: 1 }, title: "Round credits" };
    const t = ticket([entry("build", 1, 10, "running"), entry("fix", 1, 11), spawn]);
    render(<Timeline workItem={t} stations={STATIONS} expanded={false} onExpand={() => {}} onOpenStation={(name, agent) => agents.push([name, agent])} />);

    // When
    fireEvent.click(screen.getByTestId("tl-agent-fix-2"));

    // Then
    expect(agents).toEqual([["fix", 2]]);
  });

  it("Given Build spawned two Fix agents When rendered Then the count beside the heading leaves them out", () => {
    // Given
    const parent = { station: "build", number: 1 };
    const t = ticket([entry("triage", 1, 0), entry("build", 1, 10, "running"), { ...entry("fix", 1, 11), parent }, { ...entry("fix", 2, 12), parent }]);

    // When
    mount(t);

    // Then
    expect(document.querySelector(".section-count")?.textContent).toBe("2");
  });

  it("Given a spawned agent that failed When rendered Then its duration reads the duration, then failed", () => {
    // Given
    const spawn: AgentView = { ...entry("fix", 1, 12, "failed", 31 * MIN), parent: { station: "build", number: 1 }, title: "Round credits" };

    // When
    mount(ticket([entry("build", 1, 10, "running"), spawn]));

    // Then
    expect(screen.getByTestId("tl-agent-fix-1").querySelector(".tl-dur.failed")?.textContent).toBe("31m · failed");
  });

  it("Given finished, waiting and running runs When rendered Then each row shows start time, station and duration with waiting and running last", () => {
    // Given
    const t = ticket([entry("review", 1, 30, "running"), entry("triage", 1, 0, "done", 12_000), entry("build", 1, 10, "waiting")]);

    // When
    mount(t);

    // Then
    expect(rowTexts()).toEqual(["14:00Triage12s", "14:10Buildnow", "14:30Review30m · now"]);
    expect(screen.getByText("3", { selector: ".section-count" })).toBeTruthy();
  });

  it("Given two Review agents around a Fix When rendered Then the rows read Review (1), Fix and Review (2) in start order", () => {
    // Given
    const t = ticket([entry("review", 2, 30, "done", 65 * MIN), entry("fix", 1, 20), entry("review", 1, 10)]);

    // When
    mount(t);

    // Then
    expect(rowTexts()).toEqual(["14:10Review (1)4m", "14:20Fix4m", "14:30Review (2)1h 05m"]);
  });

  it("Given two Review agents When the Review (1) row is clicked Then the first Review agent is opened", () => {
    // Given
    const agents: [string, number | undefined][] = [];
    const t = ticket([entry("review", 1, 10), entry("review", 2, 30, "running")]);
    render(<Timeline workItem={t} stations={STATIONS} expanded={false} onExpand={() => {}} onOpenStation={(name, agent) => agents.push([name, agent])} />);

    // When
    fireEvent.click(screen.getByTestId("tl-agent-review-1"));

    // Then
    expect(agents).toEqual([["review", 1]]);
  });

  it("Given two Review agents When rendered Then each row is keyed and named by its station and agent number", () => {
    // Given
    const t = ticket([entry("review", 1, 10), entry("review", 2, 30, "running")]);

    // When
    mount(t);

    // Then
    expect(screen.getByTestId("tl-agent-review-1").getAttribute("title")).toBe("Open Review (1)");
    expect(screen.getByTestId("tl-agent-review-2").getAttribute("title")).toBe("Open Review (2)");
  });

  it("Given Triage ran once and Build twice When rendered Then the rows read Triage, Build (1) and Build (2)", () => {
    // Given
    const t = ticket([entry("triage", 1, 0), entry("build", 1, 10), entry("build", 2, 20)]);

    // When
    mount(t);

    // Then
    const names = [...document.querySelectorAll(".tl-row .tl-name")].map((n) => n.textContent);
    expect(names).toEqual(["Triage", "Build (1)", "Build (2)"]);
  });

  it("Given a done ticket When rendered Then a Done row ends the list, is not counted and does not open anything", () => {
    // Given
    const t = ticket([entry("merge", 1, 0)], { status: "done" });

    // When
    mount(t);
    fireEvent.click(screen.getByText("Done", { selector: ".tl-name" }));

    // Then
    expect(rowTexts()).toEqual(["14:00Merge4m", "14:00Done4m total"]);
    expect(screen.getByText("1", { selector: ".section-count" })).toBeTruthy();
    expect(opened).toEqual([]);
  });

  it("Given a done ticket with a merged PR When rendered Then the Done row shows the merge time, PR number and total", () => {
    // Given
    const t = ticket([entry("build", 1, 0), entry("merge", 1, 60, "done", 5 * MIN)], {
      status: "done",
      pullRequests: [
        { number: 7, title: "a", url: "u", merged: true, spec: false },
        { number: 9, title: "spec", url: "u", merged: true, spec: true },
        { number: 8, title: "b", url: "u", merged: true, spec: false },
      ],
    });

    // When
    mount(t);

    // Then
    const done = document.querySelector(".tl-row.final")!;
    expect(done.querySelector(".tl-when")?.textContent).toBe("15:00");
    expect(done.querySelector(".tl-merged")?.textContent).toBe("Merged PR #8");
    expect(done.querySelector(".tl-dur")?.textContent).toBe("1h 05m total");
    expect(done.classList.contains("dimmed")).toBe(false);
  });

  it("Given a done ticket without a merged PR When rendered Then the Done row has no Merged text", () => {
    // When
    mount(ticket([entry("merge", 1, 0)], { status: "done" }));

    // Then
    expect(document.querySelector(".tl-merged")).toBeNull();
  });

  it("Given a done ticket with a past failure When rendered Then every visit row is dimmed", () => {
    // When
    mount(ticket([entry("build", 1, 0, "failed"), entry("merge", 1, 10)], { status: "done" }));

    // Then
    const visits = [...document.querySelectorAll(".tl-row:not(.final)")];
    expect(visits.map((r) => r.classList.contains("dimmed"))).toEqual([true, true]);
  });

  it("Given an unfinished ticket When rendered Then no row is dimmed", () => {
    // When
    mount(ticket([entry("triage", 1, 0), entry("review", 1, 10, "running")]));

    // Then
    expect(document.querySelector(".dimmed")).toBeNull();
  });

  it("Given a past failure When rendered Then it shows a grey cross icon and failed with its duration", () => {
    // Given
    const t = ticket([entry("build", 1, 0, "failed"), entry("build", 2, 10, "running")]);

    // When
    mount(t);

    // Then
    const row = document.querySelectorAll(".tl-row")[0]!;
    expect(row).toBeDefined();
    expect(row.querySelector(".tl-icon.done.pastfail path")?.getAttribute("d")).toBe("M3 3l6 6M9 3l-6 6");
    expect(row.querySelector(".tl-dur.failed")?.textContent).toBe("4m · failed");
  });

  it("Given a past failure When rendered Then its row has the quiet done styling", () => {
    // When
    mount(ticket([entry("build", 1, 0, "failed"), entry("build", 2, 10, "running")]));

    // Then
    expect(document.querySelectorAll(".tl-row")[0]?.classList.contains("done")).toBe(true);
  });

  it("Given a past failure on a finished ticket When rendered Then its row has the quiet done styling", () => {
    // When
    mount(ticket([entry("build", 1, 0, "failed"), entry("build", 2, 10)], { status: "done" }));

    // Then
    expect(document.querySelectorAll(".tl-row")[0]?.classList.contains("done")).toBe(true);
  });

  it("Given a current failure When rendered Then its row does not have the quiet done styling", () => {
    // When
    mount(ticket([entry("build", 1, 0, "failed")]));

    // Then
    expect(document.querySelectorAll(".tl-row")[0]?.classList.contains("done")).toBe(false);
  });

  it("Given a current failure When rendered Then it keeps the red mark and a plain duration", () => {
    // Given
    const t = ticket([entry("build", 1, 0, "failed")]);

    // When
    mount(t);

    // Then
    expect(document.querySelector(".tl-icon.fail")).not.toBeNull();
    expect(document.querySelector(".tl-icon.pastfail")).toBeNull();
    expect(document.querySelector(".tl-dur.failed")).toBeNull();
    expect(rowTexts()).toEqual(["14:00Build4m"]);
  });

  it("Given a done run and a running run When rendered Then only the done row is marked done", () => {
    // Given
    const t = ticket([entry("triage", 1, 0), entry("review", 1, 10, "running")]);

    // When
    mount(t);

    // Then
    const rows = [...document.querySelectorAll(".tl-row")].map((r) => r.classList.contains("done"));
    expect(rows).toEqual([true, false]);
  });

  it("Given a row When clicked Then that station's chat is requested", () => {
    // Given
    mount(ticket([entry("triage", 1, 0), entry("build", 1, 5)]));

    // When
    fireEvent.click(screen.getByTitle("Open Build"));

    // Then
    expect(opened).toEqual(["build"]);
  });

  it("Given a running row When a minute passes Then its elapsed time counts up", () => {
    // Given
    mount(ticket([entry("review", 1, 59, "running")]));
    expect(rowTexts()).toEqual(["14:59Review1m · now"]);

    // When
    act(() => void vi.advanceTimersByTime(MIN));

    // Then
    expect(rowTexts()).toEqual(["14:59Review2m · now"]);
  });

  it("Given a title with markup When rendered Then it shows as text", () => {
    // Given
    const stations = [{ name: "triage", title: "<b>Triage</b>", agent: true }];

    // When
    render(<Timeline workItem={ticket([entry("triage", 1, 0)])} stations={stations} expanded={false} onExpand={() => {}} onOpenStation={() => {}} />);

    // Then
    expect(document.querySelector(".tl-name b")).toBeNull();
    expect(screen.getByText("<b>Triage</b>", { selector: ".tl-station" })).toBeTruthy();
  });
});

describe("collapsing", () => {
  it("Given the header clicked When remounted for another ticket Then the section stays collapsed", () => {
    // Given
    mount(ticket([entry("triage", 1, 0)]));
    fireEvent.click(screen.getByRole("button", { name: /Timeline/ }));
    cleanup();

    // When
    mount(ticket([entry("build", 1, 0)], { id: "b" }));

    // Then
    expect(rowTexts()).toEqual([]);
    expect(screen.getByRole("button", { name: /Timeline/ }).getAttribute("aria-expanded")).toBe("false");
  });

  it("Given a collapsed section When the header is clicked Then the rows show again", () => {
    // Given
    mount(ticket([entry("build", 1, 0)]));
    fireEvent.click(screen.getByRole("button", { name: /Timeline/ }));

    // When
    fireEvent.click(screen.getByRole("button", { name: /Timeline/ }));

    // Then
    expect(rowTexts()).toEqual(["14:00Build4m"]);
  });
});

describe("long timelines", () => {
  const long = (n: number, patch: Partial<WorkItem> = {}) => ticket(Array.from({ length: n }, (_, i) => entry("build", i + 1, i)), patch);

  it("Given 9 rows When not expanded Then the first 3, a pill for 2 more visits and the last 4 show", () => {
    // When
    mount(long(9));

    // Then
    expect(rowTexts()).toHaveLength(7);
    expect(rowTexts()[0]).toContain("14:00");
    expect(rowTexts()[2]).toContain("14:02");
    expect(rowTexts()[3]).toContain("14:05");
    expect(screen.getByRole("button", { name: "2 more visits" })).toBeTruthy();
  });

  // One own Build agent per size, each followed by size − 1 Fix agents it spawned.
  const grouped = (sizes: number[]) => {
    const agents: AgentView[] = [];
    let fixes = 0;
    sizes.forEach((size, g) => {
      agents.push(entry("build", g + 1, g * 10));
      for (let k = 1; k < size; k++) {
        fixes++;
        agents.push({ ...entry("fix", fixes, g * 10 + k), parent: { station: "build", number: g + 1 }, title: `Task ${fixes}` });
      }
    });
    return ticket(agents);
  };

  it("Given two hidden visits that spawned six agents When not expanded Then the pill reads 2 more visits · 6 spawned", () => {
    // Given nine groups whose middle two are Builds that each spawned three Fix agents
    const t = grouped([1, 1, 1, 4, 4, 1, 1, 1, 1]);

    // When
    mount(t);

    // Then
    expect(screen.getByRole("button", { name: "2 more visits · 6 spawned" })).toBeTruthy();
  });

  it("Given one hidden visit with no spawned agents When not expanded Then the pill reads 1 more visit", () => {
    // Given the tail's whole groups leave one visit in the middle
    const t = grouped([1, 1, 1, 1, 2, 3]);

    // When
    mount(t);

    // Then
    expect(screen.getByRole("button", { name: "1 more visit" })).toBeTruthy();
  });

  it("Given 9 rows whose middle holds only agents spawned by an unlisted Build When not expanded Then it folds behind a pill for 2 spawned", () => {
    // Given Plan 1, Build 1 and 2, two Fix agents whose Build 9 isn't listed, and Build 3 to 6
    const orphan = (n: number, minute: number): AgentView => ({ ...entry("fix", n, minute), parent: { station: "build", number: 9 }, title: `Task ${n}` });
    const t = ticket([entry("plan", 1, 0), entry("build", 1, 1), entry("build", 2, 2), orphan(1, 3), orphan(2, 4), ...[3, 4, 5, 6].map((n) => entry("build", n, n + 2))]);

    // When
    mount(t);

    // Then
    expect(rowTexts()).toHaveLength(7);
    expect(screen.getByRole("button", { name: "2 spawned" })).toBeTruthy();
  });

  it("Given more than 8 rows in groups that fill the head and tail When rendered Then every row shows and no pill", () => {
    // Given 9 rows in three groups, the last of five filling the tail
    const t = grouped([2, 2, 5]);

    // When
    mount(t);

    // Then
    expect(rowTexts()).toHaveLength(9);
    expect(screen.queryByText(/more visit/)).toBeNull();
  });

  it("Given 7 runs on a done ticket When rendered Then 8 rows with the Done row show without a pill", () => {
    // When
    mount(long(7, { status: "done" }));

    // Then
    expect(rowTexts()).toHaveLength(8);
    expect(screen.queryByText(/more visits/)).toBeNull();
  });

  it("Given 8 runs on a done ticket When rendered Then the Done row counts toward the limit and the tail ends with it", () => {
    // When
    mount(long(8, { status: "done" }));

    // Then
    expect(screen.getByRole("button", { name: "2 more visits" })).toBeTruthy();
    expect(rowTexts().at(-1)).toBe("Done");
  });

  it("Given 8 runs on a done ticket collapsed When rendered Then the Done row is the last visible row at full opacity", () => {
    // When
    mount(long(8, { status: "done" }));

    // Then
    const rows = [...document.querySelectorAll(".tl-row")];
    expect(rows.at(-1)?.classList.contains("final")).toBe(true);
    expect(rows.at(-1)?.classList.contains("dimmed")).toBe(false);
  });

  it("Given the pill When clicked Then the ticket's expansion is requested", () => {
    // Given
    mount(long(12));

    // When
    fireEvent.click(screen.getByRole("button", { name: "5 more visits" }));

    // Then
    expect(expanded).toBe(1);
  });

  it("Given an expanded ticket When rendered Then every row shows and no pill", () => {
    // When
    mount(long(12), true);

    // Then
    expect(rowTexts()).toHaveLength(12);
    expect(screen.queryByText(/more visits/)).toBeNull();
  });
});

describe("the branches of spawned agents", () => {
  const parent = { station: "build", number: 1 };
  const elbowAt = (testId: string) => screen.getByTestId(testId).querySelector(".tl-elbow") !== null;
  const depthAt = (testId: string) => screen.getByTestId(testId).querySelector<HTMLElement>(".tl-rail")!.style.getPropertyValue("--depth");

  it("Given Build spawned a Fix that spawned a Review When rendered Then each sits one more step in, joined by an elbow", () => {
    // Given
    const fix: AgentView = { ...entry("fix", 1, 11, "running"), parent, title: "Outer" };
    const review: AgentView = { ...entry("review", 1, 12, "running"), parent: { station: "fix", number: 1 }, title: "Inner" };

    // When
    mount(ticket([entry("build", 1, 10, "running"), fix, review]));

    // Then
    expect(["tl-agent-build-1", "tl-agent-fix-1", "tl-agent-review-1"].map((id) => [depthAt(id), elbowAt(id)])).toEqual([
      ["", false],
      ["1", true],
      ["2", true],
    ]);
  });

  it("Given a Review spawned by a Fix with a long task When rendered Then the row's tooltip names the whole spawner", () => {
    // Given
    const fix: AgentView = { ...entry("fix", 1, 11, "running"), parent, title: "Round every credit total to whole cents" };
    const review: AgentView = { ...entry("review", 1, 12, "running"), parent: { station: "fix", number: 1 }, title: "Inner" };

    // When
    mount(ticket([entry("build", 1, 10, "running"), fix, review]));

    // Then
    expect(screen.getByTestId("tl-agent-review-1").title).toBe("Open Review · Inner ← Fix · Round every credit total to whole cents");
  });

  it("Given a Review spawned by a Fix with a task When rendered Then the spawner's task is a part apart from its station", () => {
    // Given
    const fix: AgentView = { ...entry("fix", 1, 11, "running"), parent, title: "Round every credit total to whole cents" };
    const review: AgentView = { ...entry("review", 1, 12, "running"), parent: { station: "fix", number: 1 }, title: "Inner" };

    // When
    mount(ticket([entry("build", 1, 10, "running"), fix, review]));

    // Then
    const row = screen.getByTestId("tl-agent-review-1");
    expect([".tl-task", ".tl-from", ".tl-from-task"].map((s) => row.querySelector(s)?.textContent)).toEqual([
      "Inner",
      "← Fix",
      " · Round every credit total to whole cents",
    ]);
  });

  it("Given a spawned Fix whose spawner is not listed When rendered Then its row has no elbow and is not stepped in", () => {
    // Given
    const orphan: AgentView = { ...entry("fix", 1, 11, "running"), parent, title: "Orphan" };

    // When
    mount(ticket([entry("triage", 1, 0), orphan]));

    // Then
    expect([depthAt("tl-agent-fix-1"), elbowAt("tl-agent-fix-1")]).toEqual(["", false]);
  });

  it("Given Triage and Build each spawned agents When rendered Then each spawner shows its own spawned count", () => {
    // Given
    const t = ticket([
      entry("triage", 1, 0),
      { ...entry("review", 1, 1), parent: { station: "triage", number: 1 } },
      entry("build", 1, 10, "running"),
      { ...entry("fix", 1, 11), parent },
      { ...entry("fix", 2, 12), state: "queued", parent },
    ]);

    // When
    mount(t);

    // Then
    expect([...document.querySelectorAll(".tl-spawned")].map((n) => n.textContent)).toEqual(["spawned 1", "spawned 2"]);
  });
});

describe("the rail joining the status icons", () => {
  const visits = (n: number) => Array.from({ length: n }, (_, i) => entry("build", i + 1, i * 10));
  // One "top/bottom/-" string per rail, in row order; the divider row has no rail.
  const segments = () =>
    [...document.querySelectorAll(".tl-row")].map((row) => {
      const top = row.querySelector(".tl-rail .tl-seg.top") ? "top" : "";
      const bottom = row.querySelector(".tl-rail .tl-seg.bottom") ? "bottom" : "";
      return [top, bottom].filter(Boolean).join("+") || "-";
    });

  it("Given three visits When rendered Then the first row has only a bottom half, the middle both and the last only a top half", () => {
    // Given
    const t = ticket(visits(3));

    // When
    mount(t);

    // Then
    expect(segments()).toEqual(["bottom", "top+bottom", "top"]);
  });

  it("Given a single visit When rendered Then its row has no rail segments", () => {
    // Given
    const t = ticket(visits(1));

    // When
    mount(t);

    // Then
    expect(segments()).toEqual(["-"]);
  });

  it("Given a done ticket When rendered Then the Done row is the last and has only a top half while the last visit has both", () => {
    // Given
    const t = ticket(visits(2), { status: "done" });

    // When
    mount(t);

    // Then
    expect(segments()).toEqual(["bottom", "top+bottom", "top"]);
  });

  it("Given a done ticket with one visit When rendered Then the visit has a bottom half and Done a top half", () => {
    // Given
    const t = ticket(visits(1), { status: "done" });

    // When
    mount(t);

    // Then
    expect(segments()).toEqual(["bottom", "top"]);
  });

  it("Given 9 visits collapsed When rendered Then the rail breaks at the divider row and stays joined elsewhere", () => {
    // Given
    const t = ticket(visits(9));

    // When
    mount(t, false);

    // Then
    expect(segments()).toEqual([
      "bottom", "top+bottom", "top", // first three: no bottom half on the third
      "bottom", "top+bottom", "top+bottom", "top", // last four: no top half on the first
    ]);
    expect(document.querySelectorAll(".tl-gap .tl-rail")).toHaveLength(0);
  });

  it("Given 9 visits expanded When rendered Then the rail runs through every row", () => {
    // Given
    const t = ticket(visits(9));

    // When
    mount(t, true);

    // Then
    expect(segments()).toEqual(["bottom", ...Array.from({ length: 7 }, () => "top+bottom"), "top"]);
  });

  it("Given a visit row When rendered Then the rail is hidden from assistive tech and the row is still one button", () => {
    // Given
    const t = ticket(visits(2));

    // When
    mount(t);

    // Then
    const rail = document.querySelector(".tl-rail")!;
    expect(rail.getAttribute("aria-hidden")).toBe("true");
    expect(rail.querySelectorAll("button, a, [tabindex]")).toHaveLength(0);
    expect(screen.getAllByRole("button", { name: /Build/ })).toHaveLength(2);
  });
});
