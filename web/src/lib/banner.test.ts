import { describe, expect, it, test } from "vitest";
import type { WorkItemDetailResponse } from "../types";
import { bannerOf, overviewBanner } from "./banner";
import type { AgentState, AgentView, StationInfo, StationState, StationView, WorkItem } from "../issueTypes";

const RUNNING: WorkItemDetailResponse = {
  id: "w-13",
  factory: "full",
  issue: 142,
  title: "Snap guides between frames",
  repo: "acme/layout-studio",
  station: "Build",
  status: "running",
  startedAt: "2026-12-03T13:20:00Z",
  elapsedSeconds: 252,
  seq: 1,
  run: { provider: "claude", startedAt: "2026-12-03T13:20:00Z", elapsedSeconds: 252, entries: [] },
  agents: [{ station: "Build", number: 1, status: "running", startedAt: "2026-12-03T13:20:00Z", provider: "claude" }],
  waitingOnSpawns: 0,
};

test("Given a running run When choosing the banner Then it says the station is running since its start, for how long", () => {
  // Given
  const wire = RUNNING;

  // When
  const banner = bannerOf(wire, "Europe/Stockholm");

  // Then
  expect(banner).toEqual({
    title: "Build is running",
    body: "Started at 14:20, running for 4m 12s. Open its chat to follow along.",
  });
});

test("Given a station visited twice When choosing the banner Then it names the current agent with its number", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...RUNNING,
    agents: [
      { station: "Build", number: 1, status: "done", startedAt: "2026-12-03T12:00:00Z", provider: "claude", endedAt: "2026-12-03T12:10:00Z" },
      { station: "Review", number: 1, status: "done", startedAt: "2026-12-03T12:10:00Z", provider: "claude", endedAt: "2026-12-03T12:20:00Z" },
      { station: "Build", number: 2, status: "running", startedAt: "2026-12-03T13:20:00Z", provider: "claude" },
    ],
  };

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(banner.title).toBe("Build (2) is running");
});

test("Given a finished run When choosing the banner Then it says when it was done and how long it ran", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...RUNNING,
    station: "Docs",
    status: "done",
    run: { ...RUNNING.run, endedAt: "2026-12-03T12:09:00Z", elapsedSeconds: 400 },
    agents: [{ station: "Docs", number: 1, status: "done", startedAt: "2026-12-03T12:02:00Z", provider: "claude", endedAt: "2026-12-03T12:09:00Z" }],
  };

  // When
  const banner = bannerOf(wire, "Europe/Stockholm");

  // Then
  expect(banner).toEqual({
    title: "Docs finished",
    body: "Done at 13:09 after 6m 40s. Its summary is the last message in its chat.",
  });
});

test("Given a failed run When choosing the banner Then it gives the server's reason", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...RUNNING,
    status: "failed",
    run: { ...RUNNING.run, endedAt: "2026-12-03T13:50:00Z", failureReason: "Stopped at the time limit." },
  };

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(banner).toEqual({ title: "Build failed", body: "Stopped at the time limit." });
});

test("Given a work item waiting for the person When choosing the banner Then it says the agent waits and to answer in its chat", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...RUNNING,
    status: "needs-input",
    agents: [{ station: "Build", number: 1, status: "waiting", startedAt: "2026-12-03T13:20:00Z", provider: "claude" }],
  };

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(`${banner.title}. ${banner.body}`).toBe("Build is waiting for you. Open its chat to answer.");
});

test("Given a waiting second visit to a station When choosing the banner Then it names that agent with its number", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...RUNNING,
    status: "needs-input",
    agents: [
      { station: "Build", number: 1, status: "done", startedAt: "2026-12-03T12:00:00Z", provider: "claude", endedAt: "2026-12-03T12:10:00Z" },
      { station: "Build", number: 2, status: "waiting", startedAt: "2026-12-03T13:20:00Z", provider: "claude" },
    ],
  };

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(banner.title).toBe("Build (2) is waiting for you");
});

const HELD_FOR_GITHUB: WorkItemDetailResponse = {
  ...RUNNING,
  station: "merge",
  status: "needs-input",
  waitingOn: "github",
  waitingFor: "person_approval",
  waitingPr: 12,
  pr: { number: 12, url: "https://github.com/acme/layout-studio/pull/12" },
};

test.each([
  ["pr_merged", "Waiting for you to merge PR #12"],
  ["person_approval", "Waiting for you to approve PR #12"],
  ["person_reply", "Waiting for you to answer on PR #12"],
  ["pr_settled", "Waiting for GitHub to finish the checks on PR #12"],
] as const)(
  "Given a work item held for GitHub's %s When choosing the banner Then it says what to do on the PR and links to it",
  (waitingFor, title) => {
    // Given
    const wire: WorkItemDetailResponse = { ...HELD_FOR_GITHUB, waitingFor };

    // When
    const banner = bannerOf(wire, "UTC");

    // Then
    expect({ title: banner.title, link: banner.link }).toEqual({
      title,
      link: { text: "Open PR #12", url: "https://github.com/acme/layout-studio/pull/12" },
    });
  },
);

test("Given a work item held for GitHub without a PR in its detail When choosing the banner Then it has no link", () => {
  // Given
  const { pr: _pr, ...wire } = HELD_FOR_GITHUB;

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(banner.link).toBeUndefined();
});

test("Given an agent's question with a PR open When choosing the banner Then it still says the agent waits for you", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...RUNNING,
    status: "needs-input",
    pr: { number: 12, url: "https://github.com/acme/layout-studio/pull/12" },
    agents: [{ station: "Build", number: 1, status: "waiting", startedAt: "2026-12-03T13:20:00Z", provider: "claude" }],
  };

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(banner).toEqual({ title: "Build is waiting for you", body: "Open its chat to answer." });
});

test("Given a work item at a GitHub wait without any PR When choosing the banner Then it says it waits for a PR, naming no number", () => {
  // Given
  const { pr: _pr, waitingPr: _waitingPr, ...wire } = HELD_FOR_GITHUB;

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(banner).toEqual({
    title: "Waiting for a PR",
    body: "This work item has no PR yet, so what it waits for cannot happen.",
  });
});

const SPAWNER_WAITING: WorkItemDetailResponse = {
  ...RUNNING,
  agents: [
    { station: "build", number: 1, status: "waiting", startedAt: "2026-12-03T13:20:00Z", provider: "claude" },
    { station: "implement", number: 1, status: "running", startedAt: "2026-12-03T13:22:00Z", provider: "claude", parent: { station: "build", number: 1 }, title: "Part 1" },
    { station: "implement", number: 2, status: "queued", startedAt: "2026-12-03T13:22:00Z", provider: "claude", parent: { station: "build", number: 1 }, title: "Part 2" },
  ],
  station: "build",
  waitingOnSpawns: 2,
};

test("Given a run waiting on two spawns When choosing the banner Then it says the spawner waits on 2 agents", () => {
  // Given
  const wire = SPAWNER_WAITING;

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(banner.title).toBe("Build is waiting on 2 agents");
});

test("Given a run waiting on one spawn When choosing the banner Then it says the spawner waits on 1 agent", () => {
  // Given
  const wire: WorkItemDetailResponse = { ...SPAWNER_WAITING, waitingOnSpawns: 1 };

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(banner.title).toBe("Build is waiting on 1 agent");
});

test("Given a run waiting on spawns while held for GitHub When choosing the banner Then the spawn wait comes first", () => {
  // Given
  const wire: WorkItemDetailResponse = { ...HELD_FOR_GITHUB, agents: SPAWNER_WAITING.agents, station: "build", waitingOnSpawns: 2 };

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(banner.title).toBe("Build is waiting on 2 agents");
});

test("Given a spawner whose spawns all came back When choosing the banner Then it says the spawner is running", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...SPAWNER_WAITING,
    agents: [
      { ...SPAWNER_WAITING.agents[0]!, status: "running" },
      ...SPAWNER_WAITING.agents.slice(1).map((agent) => ({ ...agent, status: "done" as const, endedAt: "2026-12-03T13:30:00Z" })),
    ],
    waitingOnSpawns: 0,
  };

  // When
  const banner = bannerOf(wire, "UTC");

  // Then
  expect(banner.title).toBe("Build is running");
});

const MERGE_HELD: WorkItem = {
  id: "C-140",
  ref: "C-140",
  links: [],
  number: 140,
  title: "Export invoices as CSV",
  repo: "example-org/schematicx",
  route: ["review", "merge"],
  currentStation: "merge",
  currentTitle: "Merge",
  status: "needs-input",
  since: Date.UTC(2026, 10, 2, 13, 46),
  stations: { merge: { state: "waiting", session: "merge/1", startedAt: Date.UTC(2026, 10, 2, 10, 31) } },
  waitingOn: "github",
  waitingFor: "pr_merged",
  waitingPr: 141,
  agents: [],
  pullRequests: [],
  subIssues: [],
};

test("Given Merge held on GitHub until its PR is merged When the Overview's banner is read Then it asks the person to merge the PR", () => {
  // Given
  const stations: StationInfo[] = [{ name: "merge", title: "Merge", agent: true, waitsFor: "pr_merged" }];

  // When
  const banner = overviewBanner(MERGE_HELD, stations);

  // Then
  expect(banner).toEqual({
    tone: "need",
    title: "Merge is waiting for you",
    body: "Merge is done. Merge PR #141 on GitHub, and the work item moves on.",
    primary: { kind: "pr", label: "Open PR #141", url: "https://github.com/example-org/schematicx/pull/141" },
    secondary: { kind: "open", label: "Open Merge", station: "merge", agent: 1 },
  });
});

test("Given Merge held on GitHub until a person approves its PR When the Overview's banner is read Then it asks the person to approve the PR", () => {
  // Given
  const held: WorkItem = { ...MERGE_HELD, waitingFor: "person_approval" };
  const stations: StationInfo[] = [{ name: "merge", title: "Merge", agent: true, waitsFor: "person_approval" }];

  // When
  const banner = overviewBanner(held, stations);

  // Then
  expect(banner).toEqual({
    tone: "need",
    title: "Merge is waiting for you",
    body: "Review approved PR #141. Approve it on GitHub and Merge will run.",
    primary: { kind: "pr", label: "Open PR #141", url: "https://github.com/example-org/schematicx/pull/141" },
    secondary: { kind: "open", label: "Open Merge", station: "merge", agent: 1 },
  });
});

test("Given Merge held on GitHub for a reply on its PR When the Overview's banner is read Then it asks for a reply on GitHub", () => {
  // Given
  const held: WorkItem = { ...MERGE_HELD, waitingFor: "person_reply" };
  const stations: StationInfo[] = [{ name: "merge", title: "Merge", agent: true, waitsFor: "person_reply" }];

  // When
  const banner = overviewBanner(held, stations);

  // Then
  expect(banner).toEqual({
    tone: "need",
    title: "Merge is waiting for you",
    body: "Reply in a review thread on PR #141 on GitHub, and Merge goes on.",
    primary: { kind: "pr", label: "Open PR #141", url: "https://github.com/example-org/schematicx/pull/141" },
    secondary: { kind: "open", label: "Open Merge", station: "merge", agent: 1 },
  });
});

test("Given a running Build whose Review spawn failed When the Overview's banner is read Then it offers no retry", () => {
  // Given
  const running: WorkItem = {
    ...MERGE_HELD,
    route: ["build", "review"],
    currentStation: "build",
    currentTitle: "Build",
    status: "running",
    stations: {
      build: { state: "running", session: "build/1", startedAt: Date.UTC(2026, 10, 2, 10, 0) },
      review: { state: "failed", session: "review/1", startedAt: Date.UTC(2026, 10, 2, 10, 20) },
    },
    agents: [
      { station: "build", number: 1, state: "running", session: "build/1", startedAt: Date.UTC(2026, 10, 2, 10, 0) },
      { station: "review", number: 1, state: "failed", session: "review/1", startedAt: Date.UTC(2026, 10, 2, 10, 20), parent: { station: "build", number: 1 } },
    ],
  };
  delete running.waitingOn;
  delete running.waitingFor;
  delete running.waitingPr;
  const stations: StationInfo[] = [
    { name: "build", title: "Build", agent: true },
    { name: "review", title: "Review", agent: true },
  ];

  // When
  const banner = overviewBanner(running, stations);

  // Then
  expect([banner.primary?.kind, banner.secondary?.kind]).not.toContain("retry");
});

test("Given a done work item that merged at a station with no role When the Overview's banner is read Then it opens that station", () => {
  // Given
  const done: WorkItem = {
    ...MERGE_HELD,
    status: "done",
    open: "merge",
    pr: 141,
    stations: { merge: { state: "done", session: "merge/1", startedAt: Date.UTC(2026, 10, 2, 10, 31) } },
  };
  const stations: StationInfo[] = [{ name: "merge", title: "Merge", agent: true }];

  // When
  const banner = overviewBanner(done, stations);

  // Then
  expect([banner.body, banner.secondary]).toEqual([
    "Merged PR #141 into main. Every station stays open for questions.",
    { kind: "open", label: "Open Merge", station: "merge", agent: 1 },
  ]);
});

const AT = new Date(2026, 10, 2, 14, 5).getTime();
const view = (state: StationState, patch: Partial<StationView> = {}): StationView => ({ state, session: "s", runs: 1, startedAt: AT, ...patch });
const ticket = (patch: Partial<WorkItem>): WorkItem => ({
  id: "a", number: 7, ref: "C-7", links: [], title: "T", repo: "acme/api", route: ["spec", "build", "review", "merge"], currentStation: "build", currentTitle: "Build", status: "running", since: AT, stations: {}, agents: [], pullRequests: [], subIssues: [], ...patch,
});
const agent = (station: string, number: number, state: StationState): AgentView => ({ station, number, session: `${station}-${number}`, state, startedAt: AT + number });
const reviewTwice = (state: StationState): AgentView[] => [agent("review", 1, "done"), agent("fix", 1, "done"), agent("review", 2, state)];
const STATIONS: StationInfo[] = [
  { name: "spec", title: "Spec", agent: true, role: "spec" },
  { name: "spec_review", title: "Spec review", agent: false, waitsFor: "spec_pr_merged" },
  { name: "build", title: "Build", agent: true },
  { name: "review", title: "Review", agent: true, role: "review" },
  { name: "fix", title: "Fix", agent: true },
  { name: "merge", title: "Merge", agent: true, role: "merge" },
];

describe("the status banner", () => {
  it("Given a ticket closed as not planned at a failed station When choosing Then it reads Closed on GitHub as not planned and offers no Retry", () => {
    // Given
    const t = ticket({ status: "closed", closedReason: "not_planned", failReason: "Check failed.", failedAt: AT, stations: { build: view("failed") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect([banner.title, [banner.primary?.kind, banner.secondary?.kind].includes("retry")]).toEqual(["Closed on GitHub as not planned", false]);
  });

  it("Given a ticket closed as completed When choosing Then it reads Closed on GitHub in the quiet tone", () => {
    // Given
    const t = ticket({ status: "closed", closedReason: "completed", stations: { build: view("done") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect([banner.tone, banner.title]).toEqual(["idle", "Closed on GitHub"]);
  });

  it("Given the spec waits and its PR is open When choosing Then it asks for the spec PR review with Open PR first and Open Spec second", () => {
    // Given
    const t = ticket({ status: "needs-input", waitingOn: "github", waitingPr: 22, stations: { spec: view("waiting") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({
      tone: "need",
      title: "Spec PR #22 needs your review",
      body: "The spec is written. Review and merge it on GitHub; the factory never merges spec PRs.",
      primary: { kind: "pr", label: "Open PR #22", url: "https://github.com/acme/api/pull/22" },
      secondary: { kind: "open", label: "Open Spec", station: "spec" },
    });
  });

  it("Given the spec review waits for approval and its PR is open When choosing Then it asks for approval and says the factory merges", () => {
    // Given
    const stations = STATIONS.map((s) => (s.name === "spec_review" ? { ...s, waitsFor: "spec_pr_approved" } : s));
    const t = ticket({ status: "needs-input", waitingOn: "github", waitingPr: 22, currentStation: "spec_review", route: ["spec", "spec_review", "build"], stations: { spec_review: view("waiting") } });

    // When
    const banner = overviewBanner(t, stations);

    // Then
    expect(banner).toMatchObject({
      title: "Spec PR #22 needs your review",
      body: "The spec is written. Review and approve it on GitHub; the factory merges it after your approval.",
    });
  });

  it("Given the spec review waits for the merge and its PR is open When choosing Then it keeps the review and merge text", () => {
    // Given
    const t = ticket({ status: "needs-input", waitingOn: "github", waitingPr: 22, currentStation: "spec_review", route: ["spec", "spec_review", "build"], stations: { spec_review: view("waiting") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner.body).toBe("The spec is written. Review and merge it on GitHub; the factory never merges spec PRs.");
  });

  it("Given merge held while its PR's checks run When choosing Then it says GitHub runs them and asks nothing", () => {
    // Given
    const t = ticket({ status: "idle", waitingOn: "github", waitingFor: "pr_settled", waitingPr: 41, currentStation: "merge", stations: { review: view("done"), merge: view("waiting") } });
    const stations = STATIONS.map((s) => (s.name === "merge" ? { ...s, waitsFor: "pr_settled" } : s));

    // When
    const banner = overviewBanner(t, stations);

    // Then
    expect(banner).toMatchObject({
      tone: "run",
      title: "Merge is waiting for GitHub",
      body: "The checks on PR #41 are still running. Merge runs again once they finish; nothing is needed from you.",
      primary: { kind: "pr", label: "Open PR #41" },
    });
  });

  it("Given merge held while its PR's checks run and a spawned Review asking When choosing Then the question comes first", () => {
    // Given
    const asking: AgentView = { ...agent("review", 1, "waiting"), parent: { station: "merge", number: 1 } };
    const t = ticket({ status: "needs-input", waitingOn: "github", waitingFor: "pr_settled", waitingPr: 41, askingStation: "review", currentStation: "merge", stations: { review: view("waiting"), merge: view("waiting") }, agents: [agent("merge", 1, "done"), asking] });
    const stations = STATIONS.map((s) => (s.name === "merge" ? { ...s, waitsFor: "pr_settled" } : s));

    // When
    const banner = overviewBanner(t, stations);

    // Then
    expect(banner).toMatchObject({
      tone: "need",
      title: "Review is waiting for you",
      body: "Review is waiting for your reply. Open its chat to answer.",
      primary: { kind: "open", label: "Open Review", station: "review" },
    });
  });

  it("Given merge held while its PR's checks run, its first spawned Review asking and its second running When choosing Then it opens the first", () => {
    // Given
    const parent = { station: "merge", number: 1 };
    const t = ticket({
      status: "needs-input", waitingOn: "github", waitingFor: "pr_settled", waitingPr: 41, askingStation: "review", currentStation: "merge",
      stations: { review: view("waiting"), merge: view("waiting") },
      agents: [agent("merge", 1, "done"), { ...agent("review", 1, "waiting"), parent, title: "Round 1" }, { ...agent("review", 2, "running"), parent, title: "Round 2" }],
    });
    const stations = STATIONS.map((s) => (s.name === "merge" ? { ...s, waitsFor: "pr_settled" } : s));

    // When
    const banner = overviewBanner(t, stations);

    // Then
    expect(banner).toMatchObject({
      title: "Review · Round 1 is waiting for you",
      primary: { kind: "open", label: "Open Review · Round 1", station: "review", agent: 1 },
    });
  });

  it("Given merge held while its PR's checks run and a spawned Review waiting only on its own spawns When choosing Then it says GitHub runs the checks", () => {
    // Given
    const waitingOnSpawns: AgentView = { ...agent("review", 1, "waiting"), parent: { station: "merge", number: 1 } };
    const t = ticket({ status: "idle", waitingOn: "github", waitingFor: "pr_settled", waitingPr: 41, currentStation: "merge", stations: { review: view("waiting"), merge: view("waiting") }, agents: [agent("merge", 1, "done"), waitingOnSpawns] });
    const stations = STATIONS.map((s) => (s.name === "merge" ? { ...s, waitsFor: "pr_settled" } : s));

    // When
    const banner = overviewBanner(t, stations);

    // Then
    expect(banner).toMatchObject({ tone: "run", title: "Merge is waiting for GitHub" });
  });

  it("Given merge waits When choosing Then it asks for the approval of the waiting PR", () => {
    // Given
    const t = ticket({ status: "needs-input", waitingOn: "github", waitingPr: 41, currentStation: "merge", stations: { review: view("done"), merge: view("waiting") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({
      tone: "need",
      title: "Merge is waiting for you",
      body: "Review approved PR #41. Approve it on GitHub and Merge will run.",
      primary: { kind: "pr", label: "Open PR #41" },
      secondary: { kind: "open", label: "Open Merge", station: "merge" },
    });
  });

  it("Given spec waits for answers When choosing Then Open Spec is the only button", () => {
    // Given
    const t = ticket({ status: "needs-input", waitingOn: "person", currentStation: "spec", stations: { spec: view("waiting") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({ tone: "need", title: "Spec is waiting for you", body: "Spec is waiting for your reply. Open its chat to answer.", primary: { kind: "open", label: "Open Spec", station: "spec" } });
    expect(banner.secondary).toBeUndefined();
  });

  it("Given a failed station with a failure time When choosing Then it offers Retry of that station and Open it", () => {
    // Given
    const t = ticket({ status: "failed", failedAt: AT, stations: { build: view("failed") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({
      tone: "fail",
      title: "Build stopped",
      body: "Build stopped at 14:05. Retry it, or open its chat to tell it how to continue.",
      primary: { kind: "retry", label: "Retry Build", station: "build" },
      secondary: { kind: "open", label: "Open Build", station: "build" },
    });
  });

  it("Given a failed station without a failure time When choosing Then the body leaves out the time", () => {
    // Given
    const t = ticket({ status: "failed", stations: { build: view("failed") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner.body).toBe("Build stopped. Retry it, or open its chat to tell it how to continue.");
  });

  it("Given a failed Fix station with the review limit as reason When choosing Then the banner names Fix, states the reason and offers Retry Fix", () => {
    // Given
    const t = ticket({ status: "failed", failedAt: AT, failReason: "Review limit reached", currentStation: "fix", stations: { build: view("done"), fix: view("failed") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({
      title: "Fix stopped",
      body: "Fix stopped at 14:05: Review limit reached. Retry it, or open its chat to tell it how to continue.",
      primary: { kind: "retry", label: "Retry Fix", station: "fix" },
    });
  });

  it("Given a done ticket When choosing Then it names the merged PR and opens Merge", () => {
    // Given
    const t = ticket({ status: "done", pr: 9, currentStation: "merge", stations: { build: view("done"), merge: view("done") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({ tone: "idle", title: "Done", body: "Merged PR #9 into main. Every station stays open for questions.", secondary: { kind: "open", label: "Open Merge", station: "merge" } });
    expect(banner.primary).toBeUndefined();
  });

  it("Given a running station When choosing Then it says when it started and opens its chat", () => {
    // Given
    const t = ticket({ stations: { build: view("running") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({ tone: "run", title: "Build is running", body: "Started at 14:05. Open its chat to follow along or add context.", secondary: { kind: "open", label: "Open Build", station: "build" } });
    expect(banner.primary).toBeUndefined();
  });

  it("Given nothing running, waiting or failed When choosing Then it says between stations and has no button", () => {
    // Given
    const t = ticket({ status: "idle", stations: { build: view("done") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({ tone: "idle", title: "Between stations", body: "Nothing is running right now. The next station starts shortly." });
    expect(banner.primary).toBeUndefined();
  });

  it("Given a failed station and a running one When choosing Then the failure wins over running", () => {
    // Given
    // A failed station on its main line makes a Go work item failed.
    const t = ticket({ status: "failed", stations: { build: view("failed"), review: view("running") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner.title).toBe("Build stopped");
  });

  it("Given a waiting spec PR and a failed station When choosing Then the wait wins over the failure", () => {
    // Given
    const t = ticket({ waitingOn: "github", waitingPr: 3, stations: { spec: view("waiting"), build: view("failed") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner.title).toBe("Spec PR #3 needs your review");
  });

  it("Given a waiting station with no chat When choosing Then no Open button points at a missing chat", () => {
    // Given
    const t = ticket({ waitingOn: "person", stations: { spec: view("waiting", { session: undefined }) } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner.primary).toBeUndefined();
  });

  it("Given a PR number that cannot make a link When choosing Then no Open PR button is offered", () => {
    // Given
    const t = ticket({ repo: "not a repo", waitingOn: "github", waitingPr: 22, stations: { spec: view("waiting") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner.primary).toMatchObject({ kind: "open", label: "Open Spec" });
  });

  it("Given a station title with control characters When choosing Then the banner shows it cleaned", () => {
    // Given
    const t = ticket({ stations: { build: view("running") } });

    // When
    const banner = overviewBanner(t, [{ name: "build", title: "Bu‮ild", agent: true }]);

    // Then
    expect(banner.title).toBe("Bu ild is running");
  });

  it("Given the ticket waits at the wait station behind the spec When choosing Then the spec-role station is named and opened", () => {
    // Given
    const t = ticket({ status: "needs-input", waitingOn: "github", waitingPr: 22, currentStation: "spec_review", stations: { spec: view("waiting"), spec_review: { state: "waiting" } } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({ title: "Spec PR #22 needs your review", primary: { kind: "pr" }, secondary: { kind: "open", label: "Open Spec", station: "spec" } });
  });

  it("Given the merge-role station runs and no station waits When choosing Then it is the running banner, not the merge one", () => {
    // Given
    const t = ticket({ currentStation: "merge", waitingOn: "github", waitingPr: 41, stations: { review: view("done"), merge: view("running") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({ tone: "run", title: "Merge is running" });
  });

  it("Given the spec-role station waits for the person When choosing Then it is not the spec PR banner", () => {
    // Given
    const t = ticket({ status: "needs-input", waitingOn: "person", currentStation: "spec", stations: { spec: view("waiting") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner.title).toBe("Spec is waiting for you");
  });

  it("Given the spec waits on GitHub with no waiting PR When choosing Then the title has no PR number and Open Spec is the only button", () => {
    // Given
    const t = ticket({ status: "needs-input", waitingOn: "github", stations: { spec: view("waiting") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({ tone: "need", title: "Spec PR needs your review", primary: { kind: "open", label: "Open Spec", station: "spec" } });
    expect(banner.secondary).toBeUndefined();
  });

  it("Given merge waits with no waiting PR When choosing Then the body says the PR and only Open Merge is offered", () => {
    // Given
    const t = ticket({ status: "needs-input", waitingOn: "github", currentStation: "merge", stations: { review: view("done"), merge: view("waiting") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({
      title: "Merge is waiting for you",
      body: "Review approved the PR. Approve it on GitHub and Merge will run.",
      primary: { kind: "open", label: "Open Merge", station: "merge" },
    });
    expect(banner.secondary).toBeUndefined();
  });

  it("Given a non-merge station waits for person approval When choosing Then it gets the approval banner with its PR", () => {
    // Given
    const stations = STATIONS.map((s) => (s.name === "fix" ? { ...s, waitsFor: "person_approval" } : s));
    const t = ticket({ status: "needs-input", waitingOn: "github", waitingPr: 5, currentStation: "fix", stations: { fix: view("waiting") } });

    // When
    const banner = overviewBanner(t, stations);

    // Then
    expect(banner).toMatchObject({
      title: "Merge is waiting for you",
      body: "Review approved PR #5. Approve it on GitHub and Merge will run.",
      primary: { kind: "pr", label: "Open PR #5" },
    });
  });

  it("Given the merge station waits on a person and not for approval When choosing Then it is still the merge banner", () => {
    // Given
    const t = ticket({ status: "needs-input", waitingOn: "person", waitingPr: 8, currentStation: "merge", stations: { merge: view("waiting") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({ title: "Merge is waiting for you", body: "Review approved PR #8. Approve it on GitHub and Merge will run." });
  });

  it("Given a person-waiting station with no chat When choosing Then the banner carries no button at all", () => {
    // Given
    const t = ticket({ waitingOn: "person", stations: { spec: view("waiting", { session: undefined }) } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner.primary).toBeUndefined();
    expect(banner.secondary).toBeUndefined();
  });

  it("Given a done ticket without a PR number When choosing Then the body says merged into main without a number", () => {
    // Given
    const t = ticket({ status: "done", currentStation: "merge", stations: { merge: view("done") } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({ tone: "idle", title: "Done", body: "Merged into main. Every station stays open for questions." });
  });

  it("Given a done ticket of a factory without a merge station When choosing Then the body says finished and carries no button", () => {
    // Given
    const stations: StationInfo[] = [{ name: "scan", title: "Scan", agent: true }, { name: "hunt", title: "Hunt", agent: true }];
    const t = ticket({ status: "done", currentStation: "done", stations: { hunt: view("done") } });

    // When
    const banner = overviewBanner(t, stations);

    // Then
    expect(banner).toMatchObject({ tone: "idle", title: "Done", body: "Finished. Every station stays open for questions." });
    expect(banner.secondary).toBeUndefined();
  });

  it("Given a done ticket whose merge station has no chat When choosing Then the banner carries no button", () => {
    // Given
    const t = ticket({ status: "done", pr: 9, currentStation: "merge", stations: { merge: view("done", { session: undefined }) } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner.primary).toBeUndefined();
    expect(banner.secondary).toBeUndefined();
  });

  it("Given a held ticket with a reason When choosing Then the banner asks the person to remove the dependency and names the blocker", () => {
    // Given
    const t = ticket({ status: "held", waitingOn: "person", heldReason: "acme/api#10 (closed as not planned)", blockers: [10] });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({
      tone: "need",
      title: "Held by a blocker",
      body: "acme/api#10 (closed as not planned). Remove the dependency on GitHub to release it.",
    });
  });

  it("Given a held ticket without a reason When choosing Then the banner is not the held-by-a-blocker one", () => {
    // Given
    const t = ticket({ status: "held", blockers: [10] });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner.title).not.toBe("Held by a blocker");
  });

  it("Given a held ticket with two open blockers and no reason When choosing Then the banner names the open blockers", () => {
    // Given
    const t = ticket({ status: "held", blockers: [12, 14] });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({
      tone: "idle",
      title: "Blocked by #12 and 1 more",
      body: "Held until its blockers are done. The factory starts it then.",
    });
  });

  it("Given a running station without a start time When choosing Then the body leaves out Started at", () => {
    // Given
    const t = ticket({ stations: { build: view("running", { startedAt: undefined }) } });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({ tone: "run", title: "Build is running", body: "Open its chat to follow along or add context." });
  });

  it("Given a work item whose second Review agent runs When choosing Then the title is Review (2) is running and Open opens that agent", () => {
    // Given
    const t = ticket({ currentStation: "review", stations: { review: view("running", { session: "r2" }) }, agents: reviewTwice("running") });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({ title: "Review (2) is running", secondary: { kind: "open", station: "review", agent: 2 } });
  });

  it("Given a work item with a single Review agent running When choosing Then the title is Review is running, without a number", () => {
    // Given
    const t = ticket({ currentStation: "review", stations: { review: view("running", { session: "r1" }) }, agents: [agent("review", 1, "running")] });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner.title).toBe("Review is running");
  });

  it("Given a work item whose second Review agent failed When choosing Then it reads Review (2) stopped, retries that agent and opens it", () => {
    // Given
    const t = ticket({ status: "failed", currentStation: "review", stations: { review: view("failed", { session: "r2" }) }, agents: reviewTwice("failed") });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({
      title: "Review (2) stopped",
      primary: { kind: "retry", label: "Retry Review (2)", station: "review", agent: 2 },
      secondary: { kind: "open", station: "review", agent: 2 },
    });
  });

  it("Given a work item whose second Review agent waits for the person When choosing Then it reads Review (2) is waiting for you", () => {
    // Given
    const t = ticket({ status: "needs-input", waitingOn: "person", currentStation: "review", stations: { review: view("waiting", { session: "r2" }) }, agents: reviewTwice("waiting") });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect([banner.title, banner.body]).toEqual(["Review (2) is waiting for you", "Review (2) is waiting for your reply. Open its chat to answer."]);
  });

  it("Given Build parked on its spawns while the Fix agent it spawned asks the person When choosing Then it reads Fix is waiting for you and opens the Fix chat", () => {
    // Given
    const t = ticket({
      route: ["spec", "build", "review", "fix", "merge"],
      status: "needs-input",
      waitingOn: "person",
      question: "Q1 - Label: Name or Full name?",
      stations: { build: view("running", { session: "build-1" }), fix: view("waiting", { session: "fix-1" }) },
      agents: [agent("build", 1, "running"), agent("fix", 1, "waiting")],
    });

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({ tone: "need", title: "Fix is waiting for you", primary: { kind: "open", label: "Open Fix", station: "fix", agent: 1 } });
  });

  describe("a spawner waiting on its spawns", () => {
    const spawned = (number: number, state: AgentState, title: string): AgentView => ({
      station: "fix", number, session: `fix-${number}`, state, startedAt: AT + number, parent: { station: "build", number: 1 }, title,
    });
    const parked = (spawns: AgentView[], patch: Partial<WorkItem> = {}) =>
      ticket({
        route: ["spec", "build", "review", "fix", "merge"],
        stations: { build: view("running", { session: "build-1" }) },
        agents: [agent("build", 1, "running"), ...spawns],
        waitingOnSpawns: spawns.filter((s) => s.state !== "done" && s.state !== "failed").map((s) => s.station),
        ...patch,
      });

    it("Given Build parked on two running Fix spawns When choosing Then it reads Build is waiting on 2 agents with Message Build first and Open Build second", () => {
      // Given
      const t = parked([spawned(1, "running", "Round credits"), spawned(2, "running", "Drop debug lines")]);

      // When
      const banner = overviewBanner(t, STATIONS);

      // Then
      expect(banner).toEqual({
        tone: "run",
        title: "Build is waiting on 2 agents",
        body: "Waiting on Fix · Round credits, Fix · Drop debug lines. Build keeps its memory and continues when they return. You can message it meanwhile.",
        primary: { kind: "message", label: "Message Build", station: "build", agent: 1 },
        secondary: { kind: "open", label: "Open Build", station: "build", agent: 1 },
      });
    });

    it("Given Build parked on one queued Fix spawn When choosing Then the title reads Build is waiting on 1 agent", () => {
      // Given
      const t = parked([spawned(1, "queued", "Round credits")]);

      // When
      const banner = overviewBanner(t, STATIONS);

      // Then
      expect(banner.title).toBe("Build is waiting on 1 agent");
    });

    it("Given Build with one Fix spawn back and one running When choosing Then the body names the running one and counts 1 back already", () => {
      // Given
      const t = parked([spawned(1, "done", "Round credits"), spawned(2, "running", "Drop debug lines")]);

      // When
      const banner = overviewBanner(t, STATIONS);

      // Then
      expect(banner.body).toBe("Waiting on Fix · Drop debug lines (1 back already). Build keeps its memory and continues when they return. You can message it meanwhile.");
    });

    it("Given Build parked on a Fix spawn that asks the person When choosing Then the person banner opens the Fix chat", () => {
      // Given
      const t = parked([spawned(1, "waiting", "Round credits")], {
        status: "needs-input",
        waitingOn: "person",
        stations: { build: view("running", { session: "build-1" }), fix: view("waiting", { session: "fix-1" }) },
      });

      // When
      const banner = overviewBanner(t, STATIONS);

      // Then
      expect(banner).toMatchObject({ tone: "need", title: "Fix is waiting for you", primary: { kind: "open", label: "Open Fix", station: "fix" } });
    });
  });
});
