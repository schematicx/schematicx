import { expect, test } from "vitest";
import type { WorkItemDetailResponse } from "../types";
import { bannerOf, overviewBanner } from "./banner";
import type { StationInfo, WorkItem } from "../issueTypes";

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
