import { expect, test } from "vitest";
import type { AgentWire, FactoryWire, RunEntryWire, WorkItemDetailResponse } from "../types";
import { toPageWorkItem } from "./workItemPage";

const FACTORY: FactoryWire = {
  key: "full",
  name: "Full",
  letter: "C",
  color: "#000",
  stations: [
    { name: "triage", kind: "agent" },
    { name: "build", kind: "agent" },
    { name: "code_review", kind: "agent" },
    { name: "merge_wait", kind: "wait" },
  ],
  pendingEdits: [],
};

const agentWire = (station: string, number: number, status: AgentWire["status"], patch: Partial<AgentWire> = {}): AgentWire => ({
  station,
  number,
  status,
  startedAt: `2026-12-03T14:${String(number * 10).padStart(2, "0")}:00Z`,
  provider: "claude",
  ...patch,
});

function detail(patch: Partial<WorkItemDetailResponse> = {}, entries: RunEntryWire[] = []): WorkItemDetailResponse {
  return {
    id: "C-37",
    issue: 142,
    title: "Snap guides between frames",
    repo: "acme/layout-studio",
    factory: "full",
    station: "build",
    status: "running",
    startedAt: "2026-12-03T14:20:00Z",
    seq: 4,
    run: { startedAt: "2026-12-03T14:20:00Z", elapsedSeconds: 60, provider: "claude", entries },
    agents: [agentWire("triage", 1, "done", { endedAt: "2026-12-03T14:15:00Z" }), agentWire("build", 1, "running")],
    waitingOnSpawns: 0,
    ...patch,
  };
}

test("Given a work item from an issue When mapped Then its ref is its id and its number is the issue", () => {
  // Given
  const wire = detail();

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect([workItem.id, workItem.ref, workItem.number]).toEqual(["C-37", "C-37", 142]);
});

test("Given a scheduled work item When mapped Then it has no issue number and names the station that started it", () => {
  // Given
  const wire = detail({ issue: 0, scheduledBy: "sweep" });

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect([workItem.number, workItem.startedBy]).toEqual([undefined, "Sweep"]);
});

test("Given a work item from an issue When mapped Then it links to that issue on GitHub", () => {
  // Given
  const wire = detail();

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect(workItem.links).toEqual([{ tracker: "github", key: "acme/layout-studio#142", url: "https://github.com/acme/layout-studio/issues/142" }]);
});

test("Given a work item whose issue mkarlsson opened on 10 Nov When mapped Then it says who opened it and when", () => {
  // Given
  const wire = detail({ openedBy: "mkarlsson", openedAt: "2026-11-10T12:00:00Z" });

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect([workItem.openedBy, workItem.openedAt]).toEqual(["mkarlsson", Date.UTC(2026, 10, 10, 12)]);
});

test("Given a scheduled work item When mapped Then it has no links", () => {
  // Given
  const wire = detail({ issue: 0, scheduledBy: "sweep" });

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect(workItem.links).toEqual([]);
});

test("Given a failed work item When mapped Then it is failed at its station with the reason and the time its agent ended", () => {
  // Given
  const endedAt = "2026-12-03T14:31:00Z";
  const wire = detail({
    status: "failed",
    failReason: "Tests failed.",
    agents: [agentWire("triage", 1, "done"), agentWire("build", 1, "failed", { endedAt })],
  });

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect([workItem.status, workItem.failReason, workItem.failedAt, workItem.stations['build']?.state]).toEqual([
    "failed",
    "Tests failed.",
    Date.parse(endedAt),
    "failed",
  ]);
});

test("Given a work item whose agent waits for the person When mapped Then it needs input from the person at that station", () => {
  // Given
  const wire = detail({ status: "needs-input", agents: [agentWire("build", 1, "waiting")] });

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect([workItem.status, workItem.waitingOn, workItem.stations['build']?.state]).toEqual(["needs-input", "person", "waiting"]);
});

test("Given a work item held for a PR's approval When mapped Then it waits on GitHub and its station waits for that", () => {
  // Given
  const wire = detail({ status: "needs-input", station: "merge_wait", waitingOn: "github", waitingFor: "person_approval", waitingPr: 12 });

  // When
  const { workItem, stations } = toPageWorkItem(wire, FACTORY);

  // Then
  expect([workItem.waitingOn, workItem.waitingFor, workItem.waitingPr, workItem.stations['merge_wait']?.state, stations.find((s) => s.name === "merge_wait")?.waitsFor]).toEqual([
    "github",
    "person_approval",
    12,
    "waiting",
    "person_approval",
  ]);
});

test("Given a work item held for a sign-in When mapped Then it names the server and no GitHub wait", () => {
  // Given
  const wire = detail({ status: "needs-input", waitingOn: "sign_in", waitingFor: "mcp_sign_in", waitingServer: "sentry" });

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect([workItem.waitingOn, workItem.waitingFor, workItem.waitingServer]).toEqual(["sign_in", undefined, "sentry"]);
});

test("Given agents with a spawn When mapped Then each is an agent of the Timeline with its times, short, parent and title", () => {
  // Given
  const wire = detail({
    agents: [
      agentWire("build", 1, "running"),
      agentWire("code_review", 2, "done", { endedAt: "2026-12-03T14:25:00Z", short: "looks fine", parent: { station: "build", number: 1 }, title: "Check it", provider: "codex" }),
    ],
  });

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect(workItem.agents).toEqual([
    { station: "build", number: 1, session: "build/1", state: "running", startedAt: Date.parse("2026-12-03T14:10:00Z"), provider: "claude" },
    {
      station: "code_review",
      number: 2,
      session: "code_review/2",
      state: "done",
      startedAt: Date.parse("2026-12-03T14:20:00Z"),
      finishedAt: Date.parse("2026-12-03T14:25:00Z"),
      short: "looks fine",
      parent: { station: "build", number: 1 },
      title: "Check it",
      provider: "codex",
    },
  ]);
});

test("Given a running work item whose agent waits on its spawns When mapped Then its agent runs and it waits on the open spawns", () => {
  // Given
  const parent = { station: "build", number: 1 };
  const wire = detail({
    waitingOnSpawns: 2,
    agents: [
      agentWire("build", 1, "waiting"),
      agentWire("code_review", 1, "running", { parent }),
      agentWire("code_review", 2, "queued", { parent }),
      agentWire("triage", 3, "done", { parent }),
    ],
  });

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect([workItem.status, workItem.agents[0]?.state, workItem.stations['build']?.state, workItem.waitingOnSpawns]).toEqual([
    "running",
    "running",
    "running",
    ["code_review", "code_review"],
  ]);
});

test("Given a factory When mapped Then its stations are titled from their names, and wait stations have no chat", () => {
  // Given
  const wire = detail();

  // When
  const { stations, workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect([stations.map((s) => [s.name, s.title, s.agent]), workItem.route, workItem.currentTitle]).toEqual([
    [
      ["triage", "Triage", true],
      ["build", "Build", true],
      ["code_review", "Code review", true],
      ["merge_wait", "Merge wait", false],
    ],
    ["triage", "build", "code_review", "merge_wait"],
    "Build",
  ]);
});

test("Given a work item with a code PR and a spec PR When mapped Then both are its pull requests and the code PR is its PR", () => {
  // Given
  const wire = detail({
    pr: { number: 12, url: "https://github.com/acme/layout-studio/pull/12" },
    pullRequests: [
      { number: 12, url: "https://github.com/acme/layout-studio/pull/12", title: "Snap guides", merged: false, spec: false, additions: 40, deletions: 2 },
      { number: 9, url: "https://github.com/acme/layout-studio/pull/9", title: "Spec", merged: true, spec: true },
    ],
  });

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect([workItem.pr, workItem.pullRequests]).toEqual([
    12,
    [
      { number: 12, title: "Snap guides", url: "https://github.com/acme/layout-studio/pull/12", merged: false, spec: false, additions: 40, deletions: 2 },
      { number: 9, title: "Spec", url: "https://github.com/acme/layout-studio/pull/9", merged: true, spec: true, additions: null, deletions: null },
    ],
  ]);
});

test("Given a run that planned, merged and skipped sub-issues When mapped Then each sub-issue shows once, done when merged or skipped", () => {
  // Given
  const at = "2026-12-03T14:30:00Z";
  const wire = detail({}, [
    { kind: "subissue", action: "planned", number: 201, title: "Snap maths", at },
    { kind: "subissue", action: "planned", number: 202, title: "Guide lines", at },
    { kind: "subissue", action: "planned", number: 203, title: "Docs", at },
    { kind: "subissue", action: "merged", number: 201, title: "Snap maths", at },
    { kind: "subissue", action: "skipped", number: 203, title: "Docs", at },
  ]);

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect(workItem.subIssues).toEqual([
    { number: 201, title: "Snap maths", url: "https://github.com/acme/layout-studio/issues/201", done: true },
    { number: 202, title: "Guide lines", url: "https://github.com/acme/layout-studio/issues/202", done: false },
    { number: 203, title: "Docs", url: "https://github.com/acme/layout-studio/issues/203", done: true },
  ]);
});

test("Given a Jira sub-task with a key and url When mapped Then its sub-issue link has that key and url", () => {
  // Given
  const at = "2026-12-03T14:30:00Z";
  const url = "https://example.atlassian.net/browse/LS-413";
  const wire = detail({}, [{ kind: "subissue", action: "merged", number: 413, key: "LS-413", url, title: "Snap to frame centres", at }]);

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect(workItem.subIssues).toEqual([{ number: 413, key: "LS-413", title: "Snap to frame centres", url, done: true }]);
});

test("Given a sub-issue whose link failed on both filings When mapped Then it is not listed", () => {
  // Given
  const at = "2026-12-03T14:30:00Z";
  const wire = detail({}, [
    { kind: "subissue", action: "planned", number: 201, title: "Snap maths", at },
    { kind: "subissue", action: "unlinked", number: 202, title: "Guide lines", at },
  ]);

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect(workItem.subIssues).toEqual([
    { number: 201, title: "Snap maths", url: "https://github.com/acme/layout-studio/issues/201", done: false },
  ]);
});

test("Given a sub-issue whose link failed and was made when it was filed again When mapped Then it is listed", () => {
  // Given
  const at = "2026-12-03T14:30:00Z";
  const wire = detail({}, [
    { kind: "subissue", action: "unlinked", number: 202, title: "Guide lines", at },
    { kind: "subissue", action: "planned", number: 202, title: "Guide lines", at },
  ]);

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect(workItem.subIssues).toEqual([
    { number: 202, title: "Guide lines", url: "https://github.com/acme/layout-studio/issues/202", done: false },
  ]);
});

test("Given a work item whose factory is not known When mapped Then it still maps with no stations", () => {
  // Given
  const wire = detail();

  // When
  const { stations, workItem } = toPageWorkItem(wire, undefined);

  // Then
  expect([stations, workItem.route, workItem.title]).toEqual([[], [], "Snap guides between frames"]);
});

test("Given a work item held on GitHub whose reviewer was silent through its tries When mapped Then it names the reviewer", () => {
  // Given
  const wire = detail({ status: "needs-input", waitingOn: "github", waitingFor: "person_approval", waitingPr: 12, reviewerSilent: "coderabbitai[bot]" });

  // When
  const { workItem } = toPageWorkItem(wire, FACTORY);

  // Then
  expect(workItem.reviewerSilent).toBe("coderabbitai[bot]");
});
