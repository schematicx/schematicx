import { expect, test } from "vitest";
import type { RunEntryWire, WorkItemDetailResponse, WorkItemEventWire, WorkItemWire } from "../types";
import { applyWorkItemEvent, NO_LIVE_WORK_ITEM, reduceLiveWorkItem, toAgentChat, toWorkItemDetail, toWorkItemSummary } from "./workItems";

const WIRE: WorkItemWire = {
  id: "w-13",
  factory: "full",
  issue: 142,
  title: "Snap guides between frames",
  repo: "acme/layout-studio",
  station: "Build",
  status: "running",
  startedAt: "2026-12-03T13:20:00Z",
  elapsedSeconds: 252,
};

test("Given a UTC start When shown in Stockholm Then it reads as day, month and local 24-hour time", () => {
  // Given
  const wire = WIRE;

  // When
  const summary = toWorkItemSummary(wire, "Europe/Stockholm");

  // Then
  expect(summary.started).toBe("3 Dec 14:20");
});

test("Given a UTC start When shown Then the summary keeps the raw start time for sorting", () => {
  // Given
  const wire = WIRE;

  // When
  const summary = toWorkItemSummary(wire, "Europe/Stockholm");

  // Then
  expect(summary.startedAt).toBe("2026-12-03T13:20:00Z");
});

test("Given a start before ten in the morning When shown Then the hour has two digits", () => {
  // Given
  const wire = { ...WIRE, startedAt: "2026-09-02T09:05:00Z" };

  // When
  const summary = toWorkItemSummary(wire, "UTC");

  // Then
  expect(summary.started).toBe("2 Sep 09:05");
});

test("Given an item waiting for approval of a PR When shown Then the summary keeps what it waits for and the PR's number", () => {
  // Given
  const wire = { ...WIRE, status: "needs-input" as const, waitingOn: "github" as const, waitingFor: "person_approval" as const, waitingPr: 12 };

  // When
  const summary = toWorkItemSummary(wire, "UTC");

  // Then
  expect({ waitingFor: summary.waitingFor, waitingPr: summary.waitingPr }).toEqual({ waitingFor: "person_approval", waitingPr: 12 });
});

test("Given a running item When shown Then elapsed reads as minutes and two-digit seconds", () => {
  // Given
  const wire = { ...WIRE, elapsedSeconds: 65 };

  // When
  const summary = toWorkItemSummary(wire, "UTC");

  // Then
  expect(summary.elapsed).toBe("1m 05s");
});

test("Given a run of over an hour When shown Then elapsed reads as hours and two-digit minutes", () => {
  // Given
  const wire = { ...WIRE, elapsedSeconds: 3 * 3600 + 7 * 60 + 30 };

  // When
  const summary = toWorkItemSummary(wire, "UTC");

  // Then
  expect(summary.elapsed).toBe("3h 07m");
});

test("Given a finished item with elapsed seconds When shown Then it has no elapsed text", () => {
  // Given
  const wire: WorkItemWire = { ...WIRE, status: "done", elapsedSeconds: 400 };

  // When
  const summary = toWorkItemSummary(wire, "UTC");

  // Then
  expect(summary.elapsed).toBeUndefined();
});

const DETAIL: WorkItemDetailResponse = {
  ...WIRE,
  seq: 1,
  run: {
    provider: "claude",
    startedAt: "2026-12-03T13:20:00Z",
    elapsedSeconds: 252,
    entries: [{ kind: "issue", title: WIRE.title, body: "Snap.", label: "ready", at: "2026-12-03T13:20:00Z" }],
  },
  agents: [{ station: "Build", number: 1, status: "running", startedAt: "2026-12-03T13:20:00Z", provider: "claude" }],
  waitingOnSpawns: 0,
};

test("Given a work item with agents When shown Then it lists each agent oldest first with its status, times, outcome and short", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...DETAIL,
    agents: [
      {
        station: "Build", number: 1, status: "done", startedAt: "2026-12-03T12:00:00Z", provider: "claude", endedAt: "2026-12-03T12:10:00Z",
        outcome: "built", short: "built it",
      },
      { station: "Build", number: 2, status: "running", startedAt: "2026-12-03T13:20:00Z", provider: "claude" },
    ],
  };

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect(detail.agents).toEqual([
    {
      station: "Build", number: 1, status: "done", startTime: "12:00", endTime: "12:10", duration: "10m 00s",
      outcome: "built", short: "built it", provider: "claude",
    },
    { station: "Build", number: 2, status: "running", startTime: "13:20", duration: "4m 12s · now", provider: "claude" },
  ]);
});

test("Given a codex run with model gpt-5 When shown Then its chat opens with the line Codex · gpt-5", () => {
  // Given
  const wire: WorkItemDetailResponse = { ...DETAIL, run: { ...DETAIL.run, provider: "codex", model: "gpt-5" } };

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect(detail.chat[0]).toEqual({ kind: "provider", text: "Codex · gpt-5" });
});

test("Given a claude run When shown Then its chat opens with the issue, without a provider line", () => {
  // Given
  const wire = DETAIL;

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect(detail.chat.map((entry) => entry.kind)).toEqual(["issue", "thinking"]);
});

test("Given an earlier agent's codex run without a model When shown as a chat Then it opens with the line Codex", () => {
  // Given
  const run = { ...DETAIL.run, provider: "codex" as const };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat[0]).toEqual({ kind: "provider", text: "Codex" });
});

test("Given a codex agent When shown Then its summary names codex as its provider", () => {
  // Given
  const wire: WorkItemDetailResponse = { ...DETAIL, agents: [{ ...DETAIL.agents[0]!, provider: "codex" }] };

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect(detail.agents[0]!.provider).toBe("codex");
});

test("Given a running run When shown Then its duration runs on to now", () => {
  // Given
  const wire = DETAIL;

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect(detail.duration).toBe("4m 12s · now");
});

test("Given a finished run When shown Then its duration is how long it ran", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...DETAIL,
    status: "done",
    run: { ...DETAIL.run, endedAt: "2026-12-03T12:09:00Z", elapsedSeconds: 400 },
  };

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect(detail.duration).toBe("6m 40s");
});

test("Given a run's issue entry When shown Then its label names the issue, the label and the local time", () => {
  // Given
  const wire = DETAIL;

  // When
  const detail = toWorkItemDetail(wire, "Europe/Stockholm");

  // Then
  expect(detail.chat[0]).toEqual({
    kind: "issue",
    label: "Issue #142 · labelled ready · 14:20",
    title: WIRE.title,
    body: "Snap.",
  });
});

test("Given a run's opening entry of a work item without a GitHub issue or label When shown Then its label names neither", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...DETAIL,
    issue: 0,
    repo: "",
    run: { ...DETAIL.run, entries: [{ kind: "issue", title: WIRE.title, body: "Snap.", label: "", at: "2026-12-03T13:20:00Z" }] },
  };

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect(detail.chat[0]).toMatchObject({ kind: "issue", label: "Started · 13:20" });
});

test("Given a running item When a new message arrives Then it goes after the last entry and before Thinking", () => {
  // Given
  const item = toWorkItemDetail(DETAIL, "UTC");

  // When
  const next = applyWorkItemEvent(item, { type: "entry", seq: 2, entry: { kind: "message", text: "Reading drag.ts." } }, "UTC");

  // Then
  expect(next.chat.slice(1)).toEqual([{ kind: "message", text: "Reading drag.ts." }, { kind: "thinking" }]);
});

test("Given a running item When its status changes to done Then it reads done and Thinking is gone", () => {
  // Given
  const item = toWorkItemDetail(DETAIL, "UTC");

  // When
  const next = applyWorkItemEvent(item, { type: "status", seq: 2, status: "done" }, "UTC");

  // Then
  expect(next.status).toBe("done");
  expect(next.chat.map((entry) => entry.kind)).toEqual(["issue"]);
});

const HANDOFF: Extract<RunEntryWire, { kind: "handoff" }> = {
  kind: "handoff",
  from: "Review",
  at: "2026-12-03T13:10:00Z",
  text: "Two tests are missing.",
  outcome: "changes",
  earlier: ["Build (1): built it", "Review (1): asked for tests"],
};

test("Given a run's handoff entry When shown Then it names the station and local time it came from, with its summary, outcome and earlier agents", () => {
  // Given
  const wire: WorkItemDetailResponse = { ...DETAIL, run: { ...DETAIL.run, entries: [...DETAIL.run.entries, HANDOFF] } };

  // When
  const detail = toWorkItemDetail(wire, "Europe/Stockholm");

  // Then
  expect(detail.chat[1]).toEqual({
    kind: "handoff",
    label: "Handoff from Review · 14:10",
    from: "Review",
    text: "Two tests are missing.",
    outcome: "changes",
    earlier: ["Build (1): built it", "Review (1): asked for tests"],
  });
});

test("Given a handoff from a station with one exit When shown Then it has no outcome", () => {
  // Given
  const { outcome: _outcome, ...single } = HANDOFF;
  const wire: WorkItemDetailResponse = { ...DETAIL, run: { ...DETAIL.run, entries: [single] } };

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect(detail.chat[0]).not.toHaveProperty("outcome");
});

test("Given a run's done entry with an outcome When shown Then it keeps the outcome and the station it leads to", () => {
  // Given
  const done = { kind: "done", at: "2026-12-03T13:30:00Z", text: "Built.", outcome: "built", next: "review" } as const;
  const wire: WorkItemDetailResponse = { ...DETAIL, status: "done", run: { ...DETAIL.run, entries: [done] } };

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect(detail.chat[0]).toEqual({ kind: "done", label: "Done · 13:30", text: "Built.", outcome: "built", next: "review" });
});

test("Given an earlier agent's run When shown as a chat Then its entries map as the work item's do, without Thinking", () => {
  // Given
  const run = { ...DETAIL.run, entries: [...DETAIL.run.entries, HANDOFF] };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat.map((entry) => entry.kind)).toEqual(["issue", "handoff"]);
});

const QUESTION = { kind: "question", text: "Should the owner get a copy?", at: "2026-12-03T13:22:00Z" } as const;
const REPLY = { kind: "reply", text: "Yes, a copy.", at: "2026-12-03T13:23:00Z" } as const;

const WAITING: WorkItemDetailResponse = {
  ...DETAIL,
  status: "needs-input",
  seq: 2,
  run: { ...DETAIL.run, entries: [...DETAIL.run.entries, QUESTION] },
  agents: [{ ...DETAIL.agents[0]!, status: "waiting" }],
};

test("Given an item that needs the person's input When listed Then it shows as waiting", () => {
  // Given
  const wire: WorkItemWire = { ...WIRE, status: "needs-input" };

  // When
  const summary = toWorkItemSummary(wire, "UTC");

  // Then
  expect(summary.status).toBe("waiting");
});

test("Given a run that asked the person When shown Then the question is the agent's message and no Thinking follows", () => {
  // Given
  const wire = WAITING;

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect([detail.status, detail.chat.slice(1)]).toEqual(["waiting", [{ kind: "message", text: "Should the owner get a copy?" }]]);
});

test("Given a run with the person's reply When shown Then the reply is the person's message", () => {
  // Given
  const wire: WorkItemDetailResponse = { ...WAITING, status: "running", run: { ...WAITING.run, entries: [QUESTION, REPLY] } };

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect(detail.chat.slice(0, 2)).toEqual([
    { kind: "message", text: "Should the owner get a copy?" },
    { kind: "reply", text: "Yes, a copy." },
  ]);
});

test("Given a running item When the stream says it waits Then it reads waiting and Thinking is gone", () => {
  // Given
  const item = toWorkItemDetail(DETAIL, "UTC");

  // When
  const next = applyWorkItemEvent(item, { type: "status", seq: 2, status: "waiting" }, "UTC");

  // Then
  expect([next.status, next.chat.map((entry) => entry.kind)]).toEqual(["waiting", ["issue"]]);
});

test("Given a waiting item When the stream sends the reply and running Then the same run goes on without a new answer", () => {
  // Given
  const live = reduceLiveWorkItem(NO_LIVE_WORK_ITEM, { type: "answer", item: toWorkItemDetail(WAITING, "UTC"), seq: 2 });

  // When
  const replied = reduceLiveWorkItem(live, { type: "event", event: { type: "entry", seq: 3, entry: REPLY } });
  const resumed = reduceLiveWorkItem(replied, { type: "event", event: { type: "status", seq: 4, status: "running" } });

  // Then
  expect([resumed.seq, resumed.pending, resumed.item?.status, resumed.item?.chat.map((entry) => entry.kind)]).toEqual([
    4,
    [],
    "running",
    ["issue", "message", "reply", "thinking"],
  ]);
});

test.each([
  ["merged", "Merged PR #12"],
  ["approved", "Approved PR #12"],
  ["replied", "Replied on PR #12"],
  ["changes_requested", "Changes requested on PR #12"],
  ["threads_open", "Review threads to answer on PR #12"],
  ["conflict", "Conflicts with its base on PR #12"],
  ["closed", "Closed PR #12"],
] as const)("Given a run's %s event entry When shown as a chat Then it reads as one line naming the PR", (event, text) => {
  // Given
  const run = { ...DETAIL.run, entries: [{ kind: "event", event, pr: 12, at: "2026-12-03T14:30:00Z" } as const] };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat).toEqual([{ kind: "event", event, pr: 12, text, label: "14:30" }]);
});

test("Given a run's changes_requested event entry without a PR When shown as a chat Then it reads as one line on the PR", () => {
  // Given
  const run = { ...DETAIL.run, entries: [{ kind: "event", event: "changes_requested", at: "2026-12-03T14:30:00Z" } as const] };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat).toEqual([
    { kind: "event", event: "changes_requested", text: "Changes requested on the PR", label: "14:30" },
  ]);
});

test("Given a run's issue_updated event entry When shown as a chat Then it reads that the issue text was updated", () => {
  // Given
  const run = { ...DETAIL.run, entries: [{ kind: "event", event: "issue_updated", at: "2026-12-03T14:30:00Z" } as const] };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat).toEqual([
    { kind: "event", event: "issue_updated", text: "Issue text updated from GitHub", label: "14:30" },
  ]);
});

test("Given a run's session_not_resumed event entry When shown as a chat Then it reads that a fresh session started", () => {
  // Given
  const run = {
    ...DETAIL.run,
    entries: [{ kind: "event", event: "session_not_resumed", at: "2026-12-03T14:30:00Z" } as const],
  };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat).toEqual([
    { kind: "event", event: "session_not_resumed", text: "Could not resume the last session; attempting a fresh start", label: "14:30" },
  ]);
});

test("Given a run's branch_updated event entry When shown as a chat Then it reads that a branch update of the PR was requested", () => {
  // Given
  const entry = { kind: "event", event: "branch_updated", pr: 5, head: "abc", at: "2026-12-03T14:30:00Z" } as const;
  const run = { ...DETAIL.run, entries: [entry] };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat).toEqual([
    { kind: "event", event: "branch_updated", pr: 5, head: "abc", text: "Requested a branch update of PR #5 with its base", label: "14:30" },
  ]);
});

test("Given a run's settled event entry marked unreported When shown as a chat Then it reads that the wait ran out of time", () => {
  // Given
  const entry = { kind: "event", event: "settled", pr: 5, unreported: true, at: "2026-12-03T14:30:00Z" } as const;
  const run = { ...DETAIL.run, entries: [entry] };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat).toEqual([
    { kind: "event", event: "settled", pr: 5, unreported: true, text: "Timed out waiting for GitHub on PR #5", label: "14:30" },
  ]);
});

test("Given a run's no_sub_tasks event entry When shown as a chat Then it reads that the tracker cannot create sub-tasks", () => {
  // Given
  const run = {
    ...DETAIL.run,
    entries: [{ kind: "event", event: "no_sub_tasks", at: "2026-12-03T14:30:00Z" } as const],
  };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat).toEqual([{ kind: "event", event: "no_sub_tasks", text: "The tracker cannot create sub-tasks", label: "14:30" }]);
});

test("Given a run's sign_in_needed event entry When shown as a chat Then it reads the command that signs in", () => {
  // Given
  const run = {
    ...DETAIL.run,
    entries: [{ kind: "event", event: "sign_in_needed", server: "sentry", at: "2026-12-03T14:30:00Z" } as const],
  };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat).toEqual([{
    kind: "event", event: "sign_in_needed", server: "sentry",
    text: "Waiting for a sign-in to MCP server sentry: run schematicx mcp connect sentry", label: "14:30",
  }]);
});

test("Given a run's signed_in event entry When shown as a chat Then it reads that the server is signed in", () => {
  // Given
  const run = {
    ...DETAIL.run,
    entries: [{ kind: "event", event: "signed_in", server: "sentry", at: "2026-12-03T14:30:00Z" } as const],
  };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat).toEqual([{ kind: "event", event: "signed_in", server: "sentry", text: "Signed in to MCP server sentry", label: "14:30" }]);
});

test.each([
  ["sign_in_needed", "Waiting for a sign-in to an MCP server"],
  ["signed_in", "Signed in to an MCP server"],
] as const)("Given a run's %s event entry without a server When shown as a chat Then it reads %j", (event, text) => {
  // Given
  const run = { ...DETAIL.run, entries: [{ kind: "event", event, at: "2026-12-03T14:30:00Z" } as const] };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat).toEqual([{ kind: "event", event, text, label: "14:30" }]);
});

test("Given a run's skipped event entry When shown as a chat Then it reads that the station was skipped", () => {
  // Given
  const entry = { kind: "event", event: "skipped", station: "review-altair", at: "2026-12-03T14:30:00Z" } as const;
  const run = { ...DETAIL.run, entries: [entry] };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat).toEqual([
    {
      kind: "event", event: "skipped", station: "review-altair", text: "Skipped review-altair: its conditions were met",
      label: "14:30",
    },
  ]);
});

test("Given a run's planned subissue entry When shown as a chat Then it reads as one event line naming the sub-issue", () => {
  // Given
  const entry = { kind: "subissue", action: "planned", number: 12, title: "Add the label", at: "2026-12-03T14:30:00Z" } as const;
  const run = { ...DETAIL.run, entries: [entry] };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat).toEqual([
    { kind: "subissue", action: "planned", number: 12, title: "Add the label", text: "Planned #12 Add the label", label: "14:30" },
  ]);
});

test("Given a planned subissue entry with a Jira key When shown as a chat Then its line names the key", () => {
  // Given
  const entry = { kind: "subissue", action: "planned", number: 13, key: "ABC-13", title: "Add the label", at: "2026-12-03T14:30:00Z" } as const;
  const run = { ...DETAIL.run, entries: [entry] };

  // When
  const chat = toAgentChat(WIRE.issue, run, "UTC");

  // Then
  expect(chat.map((e) => ("text" in e ? e.text : e.kind))).toEqual(["Planned ABC-13 Add the label"]);
});

test("Given a waiting item When the stream sends a merged event Then the chat gains its line", () => {
  // Given
  const item = toWorkItemDetail(WAITING, "UTC");

  // When
  const next = applyWorkItemEvent(
    item,
    { type: "entry", seq: 3, entry: { kind: "event", event: "merged", pr: 12, at: "2026-12-03T14:30:00Z" } },
    "UTC",
  );

  // Then
  expect(next.chat.at(-1)).toMatchObject({ kind: "event", text: "Merged PR #12" });
});

test("Given a detail held on GitHub When shown Then it reads waiting on GitHub", () => {
  // Given
  const wire: WorkItemDetailResponse = { ...WAITING, waitingOn: "github", waitingFor: "pr_merged", waitingPr: 12 };

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect([detail.status, detail.waitingOnGitHub]).toEqual(["waiting", true]);
});

test("Given a running item When the stream sends the done entry and then waiting Then it reads waiting on GitHub", () => {
  // Given
  const item = toWorkItemDetail(DETAIL, "UTC");
  const done = { kind: "done", at: "2026-12-03T13:30:00Z", text: "Built.", next: "review" } as const;

  // When
  const ended = applyWorkItemEvent(item, { type: "entry", seq: 2, entry: done }, "UTC");
  const held = applyWorkItemEvent(ended, { type: "status", seq: 3, status: "waiting" }, "UTC");

  // Then
  expect([held.status, held.waitingOnGitHub]).toEqual(["waiting", true]);
});

test("Given a running item When the stream sends a question and then waiting Then it does not read waiting on GitHub", () => {
  // Given
  const item = toWorkItemDetail(DETAIL, "UTC");
  const question = { kind: "question", at: "2026-12-03T13:30:00Z", text: "Which one?" } as const;

  // When
  const asked = applyWorkItemEvent(item, { type: "entry", seq: 2, entry: question }, "UTC");
  const waiting = applyWorkItemEvent(asked, { type: "status", seq: 3, status: "waiting" }, "UTC");

  // Then
  expect([waiting.status, waiting.waitingOnGitHub]).toEqual(["waiting", undefined]);
});

test("Given a held item When the stream settles an approval into a wait station Then it still reads waiting on GitHub", () => {
  // Given
  const held = toWorkItemDetail({ ...WAITING, waitingOn: "github", waitingFor: "person_approval", waitingPr: 12 }, "UTC");
  const live = reduceLiveWorkItem(NO_LIVE_WORK_ITEM, { type: "answer", item: held, seq: 2 });
  const approved = { kind: "event", event: "approved", pr: 12, at: "2026-12-03T13:40:00Z" } as const;

  // When
  const events: WorkItemEventWire[] = [
    { type: "entry", seq: 3, entry: approved },
    { type: "moved", seq: 4, station: "merge", number: 0 },
    { type: "status", seq: 5, status: "waiting" },
  ];
  const after = events.reduce((state, event) => reduceLiveWorkItem(state, { type: "event", event }), live);

  // Then
  expect([after.item?.status, after.item?.waitingOnGitHub]).toEqual(["waiting", true]);
});

test("Given a spawner with a queued spawn When shown Then the spawn keeps its parent, title and queued status, and the run's times go to the spawner", () => {
  // Given
  const wire: WorkItemDetailResponse = {
    ...DETAIL,
    agents: [
      { station: "Build", number: 1, status: "waiting", startedAt: "2026-12-03T13:00:00Z", provider: "claude" },
      { station: "Implement", number: 1, status: "queued", startedAt: "2026-12-03T13:22:00Z", provider: "claude", parent: { station: "Build", number: 1 }, title: "Part 1" },
    ],
    waitingOnSpawns: 1,
  };

  // When
  const detail = toWorkItemDetail(wire, "UTC");

  // Then
  expect(detail.agents[1]).toMatchObject({ status: "queued", parent: { station: "Build", number: 1 }, title: "Part 1", startTime: "13:22" });
  expect(detail.agents[0]?.startTime).toBe("13:20");
});

const SPAWNING: WorkItemDetailResponse = {
  ...DETAIL,
  agents: [
    { station: "build", number: 1, status: "running", startedAt: "2026-12-03T13:00:00Z", provider: "claude" },
    { station: "review", number: 1, status: "running", startedAt: "2026-12-03T13:22:00Z", provider: "claude", parent: { station: "build", number: 1 }, title: "Review it" },
  ],
  waitingOnSpawns: 1,
};

test("Given a spawner When the stream sends its spawn's message and done Then the spawner's chat and status stay and the seq goes on", () => {
  // Given
  const live = reduceLiveWorkItem(NO_LIVE_WORK_ITEM, { type: "answer", item: toWorkItemDetail(SPAWNING, "UTC"), seq: 2 });
  const agent = { station: "review", number: 1 };
  const message = { kind: "message", text: "Looks fine.", at: "2026-12-03T13:25:00Z" } as const;

  // When
  const events: WorkItemEventWire[] = [
    { type: "entry", seq: 3, entry: message, agent },
    { type: "status", seq: 4, status: "done", agent },
  ];
  const after = events.reduce((state, event) => reduceLiveWorkItem(state, { type: "event", event }), live);

  // Then
  expect([after.seq, after.item?.status, after.item?.chat, after.item?.agents[1]?.status]).toEqual([
    4,
    live.item?.status,
    live.item?.chat,
    "done",
  ]);
});

const SAY = (text: string) => ({ kind: "message", text }) as const;
const said = (live: { item: { chat: { kind: string; text?: string }[] } | null | undefined }) =>
  live.item?.chat.filter((entry) => entry.kind === "message").map((entry) => entry.text);
const answerOf = (texts: string[]) => ({
  type: "answer" as const,
  item: toWorkItemDetail({ ...DETAIL, seq: 1 + texts.length, run: { ...DETAIL.run, entries: [...DETAIL.run.entries, ...texts.map(SAY)] } }, "UTC"),
  seq: 1 + texts.length,
});
const eventOf = (seq: number, text: string) => ({ type: "event" as const, event: { type: "entry", seq, entry: SAY(text) } as WorkItemEventWire });

test("Given an answer that holds three entries When the reopened stream sends the last of them again Then it is dropped", () => {
  // Given
  const live = reduceLiveWorkItem(NO_LIVE_WORK_ITEM, answerOf(["one", "two", "three"]));

  // When
  const next = reduceLiveWorkItem(live, eventOf(4, "three"));

  // Then
  expect([next.seq, next.pending, said(next)]).toEqual([4, [], ["one", "two", "three"]]);
});

test("Given events applied up to seq 4 When an answer of seq 3 arrives Then it is ignored", () => {
  // Given
  const answered = reduceLiveWorkItem(NO_LIVE_WORK_ITEM, answerOf(["one"]));
  const live = [eventOf(3, "two"), eventOf(4, "three")].reduce(reduceLiveWorkItem, answered);

  // When
  const next = reduceLiveWorkItem(live, answerOf(["one", "two"]));

  // Then
  expect([next.seq, said(next)]).toEqual([4, ["one", "two", "three"]]);
});

test("Given an answer of seq 2 When an event of seq 4 arrives Then it waits in pending until an answer brings seq 3", () => {
  // Given
  const live = reduceLiveWorkItem(NO_LIVE_WORK_ITEM, answerOf(["one"]));

  // When
  const gapped = reduceLiveWorkItem(live, eventOf(4, "three"));
  const filled = reduceLiveWorkItem(gapped, answerOf(["one", "two"]));

  // Then
  expect([gapped.seq, gapped.pending.map((e) => e.seq), said(gapped), filled.seq, filled.pending, said(filled)]).toEqual([
    2,
    [4],
    ["one"],
    4,
    [],
    ["one", "two", "three"],
  ]);
});

test("Given events from two streams before any answer When the answer covers some of them Then each entry shows once in order", () => {
  // Given
  const live = [eventOf(3, "two"), eventOf(4, "three"), eventOf(3, "two"), eventOf(4, "three")].reduce(reduceLiveWorkItem, NO_LIVE_WORK_ITEM);

  // When
  const next = reduceLiveWorkItem(live, answerOf(["one", "two"]));

  // Then
  expect([next.seq, next.pending, said(next)]).toEqual([4, [], ["one", "two", "three"]]);
});

test("Given a live chat showing a running command When its tools entry comes again failed Then the chat shows it failed in its place", () => {
  // Given
  const running = { name: "Bash", arg: "go test ./...", detail: "", state: "running" } as const;
  const live = reduceLiveWorkItem(NO_LIVE_WORK_ITEM, { type: "answer", item: toWorkItemDetail(DETAIL, "UTC"), seq: 1 });
  const started = reduceLiveWorkItem(live, { type: "event", event: { type: "entry", seq: 2, entry: { kind: "tools", seq: 2, tools: [running] } } });

  // When
  const failed = { ...running, detail: "FAIL internal/a", state: "failed" } as const;
  const after = reduceLiveWorkItem(started, { type: "event", event: { type: "entry", seq: 3, entry: { kind: "tools", seq: 2, tools: [failed] } } });

  // Then
  const tools = after.item?.chat.filter((entry) => entry.kind === "tools").map((entry) => entry.tools);
  expect(tools).toEqual([[failed]]);
});

const callIn = (live: ReturnType<typeof reduceLiveWorkItem>) =>
  live.item?.chat.flatMap((entry) => (entry.kind === "tools" ? entry.tools.map((tool) => [tool.state, tool.detail]) : []));

const liveWithRunningCommand = () => {
  const live = reduceLiveWorkItem(NO_LIVE_WORK_ITEM, { type: "answer", item: toWorkItemDetail(DETAIL, "UTC"), seq: 1 });
  const running = { name: "Bash", arg: "go test ./...", detail: "", state: "running" } as const;
  return reduceLiveWorkItem(live, { type: "event", event: { type: "entry", seq: 2, entry: { kind: "tools", seq: 2, tools: [running] } } });
};

test.each(["waiting", "done", "failed"] as const)(
  "Given a live chat showing a running command When the stream says its run is %s Then the command shows no answer was recorded",
  (status) => {
    // Given
    const live = liveWithRunningCommand();

    // When
    const after = reduceLiveWorkItem(live, { type: "event", event: { type: "status", seq: 3, status } });

    // Then
    expect(callIn(after)).toEqual([["unanswered", "no answer recorded"]]);
  },
);

const sendTo = (live: ReturnType<typeof reduceLiveWorkItem>, ...events: WorkItemEventWire[]) =>
  events.reduce((state, event) => reduceLiveWorkItem(state, { type: "event", event }), live);

test("Given a waiting run's command without an answer When the run goes on Then the command shows as running, as a new answer would", () => {
  // Given
  const waiting = sendTo(
    liveWithRunningCommand(),
    { type: "entry", seq: 3, entry: QUESTION },
    { type: "status", seq: 4, status: "waiting" },
  );

  // When
  const resumed = sendTo(waiting, { type: "entry", seq: 5, entry: REPLY }, { type: "status", seq: 6, status: "running" });

  // Then
  expect(callIn(resumed)).toEqual([["running", ""]]);
});

test("Given a live chat showing a running command When the work item moves on Then the command shows no answer was recorded", () => {
  // Given
  const live = liveWithRunningCommand();

  // When
  const moved = sendTo(live, { type: "moved", seq: 3, station: "Review", number: 1 });

  // Then
  expect(callIn(moved)).toEqual([["unanswered", "no answer recorded"]]);
});

test("Given a hold on GitHub over a run with an unanswered command When the hold ends in a new run Then the command stays unanswered until an answer brings the new run", () => {
  // Given
  const held = sendTo(
    liveWithRunningCommand(),
    { type: "entry", seq: 3, entry: { kind: "done", text: "Built.", next: "review", at: "2026-12-03T13:30:00Z" } },
    { type: "status", seq: 4, status: "waiting" },
  );

  // When
  const resumed = sendTo(
    held,
    { type: "entry", seq: 5, entry: { kind: "event", event: "replied", pr: 12, at: "2026-12-03T13:40:00Z" } },
    { type: "status", seq: 6, status: "running" },
  );

  // Then
  expect([callIn(resumed), resumed.pending.map((event) => event.seq)]).toEqual([[["unanswered", "no answer recorded"]], [6]]);
});

test("Given a parent waiting for its spawned agents after a tool call When they finish Then its run goes on in place without an answer", () => {
  // Given
  const waiting = sendTo(liveWithRunningCommand(), { type: "status", seq: 3, status: "waiting" });

  // When
  const resumed = sendTo(waiting, { type: "status", seq: 4, status: "running" }, { type: "entry", seq: 5, entry: SAY("Merging.") });

  // Then
  expect([resumed.item?.status, said(resumed), resumed.pending]).toEqual(["running", ["Merging."], []]);
});

const queuedAt = (seq: number): WorkItemEventWire => ({ type: "status", seq, status: "queued" });

test("Given a run held for a sign-in with an unanswered command When the run starts again Then an answer shows the command running", () => {
  // Given
  const signedIn = sendTo(
    liveWithRunningCommand(),
    queuedAt(3),
    { type: "entry", seq: 4, entry: { kind: "event", event: "signed_in", server: "sentry", at: "2026-12-03T13:40:00Z" } },
    queuedAt(5),
  );
  const opening = { kind: "issue", title: WIRE.title, body: "Snap.", label: "ready", at: "2026-12-03T13:41:00Z" } as const;
  const running: RunEntryWire = {
    kind: "tools",
    seq: 2,
    tools: [{ name: "Bash", arg: "go test ./...", detail: "", state: "running" }],
  };
  const restarted: WorkItemDetailResponse = {
    ...DETAIL,
    run: { ...DETAIL.run, entries: [...DETAIL.run.entries, running, opening] },
  };

  // When
  const started = sendTo(signedIn, { type: "entry", seq: 6, entry: opening });
  const answered = reduceLiveWorkItem(started, { type: "answer", item: toWorkItemDetail(restarted, "UTC"), seq: 6 });

  // Then
  expect(started.pending.map((event) => event.seq)).toEqual([6]);
  expect([callIn(signedIn), callIn(answered), answered.pending]).toEqual([
    [["unanswered", "no answer recorded"]],
    [["running", ""]],
    [],
  ]);
});
