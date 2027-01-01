import { describe, expect, it } from "vitest";
import type { ChatEvent } from "../issueTypes";
import { doingLabel, formatDuration, toolSummary, transcriptOf, type Entry } from "./chat";
import { clockTime } from "./text";

let seq: number;
const event = (type: string, payload: Record<string, unknown> = {}, at = 1_000): ChatEvent => ({ seq: ++seq, type, payload, at });
const run = (number = 1, startedAt = 5_000) => event("run", { number, station: "build", startedAt });
const say = (markdown: string) => event("text", { markdown });
const tool = (verb: string, target: string, id?: string, at = 1_000) => event("tool", { verb, target, ...(id ? { id } : {}) }, at);
const result = (id: string, patch: Record<string, unknown> = {}, at = 1_000) => event("tool_result", { id, failed: false, lines: 3, text: "x", ...patch }, at);
const kinds = (entries: Entry[]) => entries.map((e) => e.kind);

describe("transcriptOf", () => {
  it("Given two runs When building Then each run has its divider with its number and start time", () => {
    // Given
    seq = 0;
    const events = [run(1, 111), say("one"), event("waiting"), run(2, 222), say("two")];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries.filter((e) => e.kind === "run").map((e) => [e.number, e.at])).toEqual([[1, 111], [2, 222]]);
    expect(kinds(entries)).toEqual(["run", "agent", "run", "agent"]);
  });

  it("Given consecutive tool steps with results When building Then they form one group with each result and the span as its duration", () => {
    // Given
    seq = 0;
    const events = [tool("Read", "a.ts", "t1", 1_000), result("t1", { lines: 142 }, 2_000), tool("Run", "npm test", "t2", 3_000), result("t2", { lines: 0 }, 14_000), say("done")];

    // When
    const { entries } = transcriptOf(events);

    // Then
    const group = entries[0];
    expect(group?.kind === "tools" && group.steps.map((s) => [s.verb, s.result])).toEqual([["Read", "142 lines"], ["Run", "ok"]]);
    expect(group?.kind === "tools" && [group.startedAt, group.endedAt, group.state]).toEqual([1_000, 14_000, "done"]);
  });

  it("Given a group whose turn is still open When building Then it is running and a step without a result is pending", () => {
    // Given
    seq = 0;
    const events = [run(), tool("Read", "a.ts", "t1")];

    // When
    const { entries, phase } = transcriptOf(events);

    // Then
    expect(phase).toBe("working");
    const group = entries[1];
    expect(group?.kind === "tools" && group.state).toBe("running");
    expect(group?.kind === "tools" && group.steps[0]?.result).toBeUndefined();
  });

  it("Given a failed tool result When building Then the step is marked failed", () => {
    // Given
    seq = 0;
    const events = [tool("Run", "npm test", "t1"), result("t1", { failed: true }), say("hm")];

    // When
    const { entries } = transcriptOf(events);

    // Then
    const group = entries[0];
    expect(group?.kind === "tools" && group.steps[0]).toMatchObject({ failed: true, result: "failed" });
  });

  it("Given a run that failed in the middle of a step When building Then the group is stopped with the reason and that step failed", () => {
    // Given
    seq = 0;
    const events = [run(), tool("Run", "npm test", "t1"), event("waiting"), event("failed", { reason: "claude exited with code 1" })];

    // When
    const { entries, phase, failure } = transcriptOf(events);

    // Then
    const group = entries[1];
    expect(group?.kind === "tools" && [group.state, group.reason, group.steps[0]?.failed]).toEqual(["stopped", "claude exited with code 1", true]);
    expect(phase).toBe("failed");
    expect(failure).toBe("claude exited with code 1");
  });

  it("Given a failed run with an agent message after its tools When building Then the group is stopped and the message stays after it", () => {
    // Given
    seq = 0;
    const events = [run(), tool("Edit", "a.ts", "t1"), result("t1"), say("I stopped: 2 tests fail"), event("waiting"), event("failed", { reason: "the agent ended its turn without calling finish" })];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(kinds(entries)).toEqual(["run", "tools", "agent"]);
    expect(entries[1]?.kind === "tools" && entries[1].state).toBe("stopped");
  });

  it("Given a failure after text was streaming When building with the partial Then the cut-short reply is kept before the failure", () => {
    // Given
    seq = 0;
    const events = [run(), event("failed", { reason: "boom" })];

    // When
    const { entries } = transcriptOf(events, { [events[1]!.seq]: "half a sent" });

    // Then
    expect(entries.at(-1)).toMatchObject({ kind: "agent", markdown: "half a sent", partial: true });
  });

  it("Given a retry, a merge and an approval When building Then each is an event line with its time, the retry naming the station by its title", () => {
    // Given
    seq = 0;
    const at = new Date(2026, 10, 2, 11, 23).getTime();
    const events = [
      event("event", { kind: "retried", station: "build" }, at),
      event("event", { kind: "merged", station: "spec", pr: 22 }, at),
      event("event", { kind: "approved", station: "merge", pr: 141 }, at),
      event("event", { kind: "replied", station: "review", pr: 9 }, at),
    ];

    // When
    const { entries } = transcriptOf(events, {}, (name) => name.toUpperCase());

    // Then
    const time = clockTime(at);
    expect(entries.map((e) => (e.kind === "event" ? e.text : ""))).toEqual([
      `You retried BUILD · ${time}`,
      `You merged PR #22 · ${time}`,
      `You approved PR #141 · ${time}`,
      `You replied on PR #9 · ${time}`,
    ]);
  });

  it("Given sub-issue rows When building Then they read as event lines, with titles and reasons as plain text", () => {
    // Given
    seq = 0;
    const events = [
      event("subissue", { number: 5, title: "Add <b>x</b>", state: "planned" }),
      event("subissue", { number: 5, state: "merged", title: "Add x" }),
      event("subissue", { number: 6, state: "failed", reason: "check failed" }),
      event("subissue", { number: 7, state: "skipped", reason: "not needed" }),
      event("subissue", { number: 8, state: "unlinked", title: "Docs" }),
    ];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries.map((e) => (e.kind === "event" ? e.text : ""))).toEqual([
      "Planned #5 · Add <b>x</b>",
      "Merged #5 · Add x",
      "#6 failed: check failed",
      "Skipped #7: not needed",
      "Created #8 · Docs without a parent link",
    ]);
  });

  it("Given a PR opened by the agent When its next message arrives Then the message carries an Open PR button", () => {
    // Given
    seq = 0;
    const events = [say("Writing the spec."), event("event", { kind: "pr_opened", station: "spec", pr: 7, url: "https://github.com/o/r/pull/7" }), say("Spec written. Opened PR #7.")];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries.map((e) => (e.kind === "agent" ? e.actions : null))).toEqual([[], [{ label: "Open PR #7", url: "https://github.com/o/r/pull/7" }]]);
  });

  it("Given a PR event with a link that is not a GitHub pull request When building Then no button is made", () => {
    // Given
    seq = 0;
    const events = [event("event", { kind: "pr_opened", pr: 7, url: "javascript:alert(1)" }), say("Opened.")];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries[0]).toMatchObject({ actions: [] });
  });

  it("Given a reply from the person When building Then the turn is open from that time", () => {
    // Given
    seq = 0;
    const events = [say("Q?"), event("waiting"), event("user", { text: "accept all" }, 9_000)];

    // When
    const { entries, phase, turnStartedAt } = transcriptOf(events);

    // Then
    expect(kinds(entries)).toEqual(["agent", "mine"]);
    expect(phase).toBe("working");
    expect(turnStartedAt).toBe(9_000);
  });

  it("Given events that arrive twice or out of the known types When building Then duplicates and unknown types are skipped", () => {
    // Given
    seq = 0;
    const first = say("one");

    // When
    const { entries, lastSeq } = transcriptOf([first, first, event("mystery"), event("text", { markdown: 5 })]);

    // Then
    expect(entries).toHaveLength(1);
    expect(lastSeq).toBe(1);
  });

  it("Given control characters in a tool target When building Then they are replaced", () => {
    // Given
    seq = 0;
    const events = [tool("Read", "a‮b.ts")];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries[0]?.kind === "tools" && entries[0].steps[0]?.target).toBe("a b.ts");
  });
});

describe("handoff", () => {
  const handoff = (payload: Record<string, unknown>) => event("handoff", payload, 9_000);

  it("Given a thread that opens with a handoff from fix When building Then the first entry names Fix with its time, summary, outcome and earlier agents", () => {
    // Given
    seq = 0;
    const events = [handoff({ fromStation: "fix", at: 4_000, summary: "Made both changes.", outcome: "done", earlier: ["Review (1): asked for 2 changes", "Fix (1): made 2 changes"] }), run(1), say("ok")];

    // When
    const { entries } = transcriptOf(events, {}, (name) => (name === "fix" ? "Fix" : name));

    // Then
    expect(entries[0]).toEqual({
      kind: "handoff", key: "1", seq: 1, from: "Fix", at: 4_000, summary: "Made both changes.", outcome: "done",
      earlier: ["Review (1): asked for 2 changes", "Fix (1): made 2 changes"],
    });
  });

  it("Given a handoff with no time, outcome or earlier agents When building Then it takes the event's time and has no outcome", () => {
    // Given
    seq = 0;
    const events = [handoff({ fromStation: "build", summary: "Opened PR #5.", outcome: null, earlier: null })];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries[0]).toEqual({ kind: "handoff", key: "1", seq: 1, from: "build", at: 9_000, summary: "Opened PR #5.", earlier: [] });
  });

  it("Given a handoff without a station When building Then no entry is made", () => {
    // Given
    seq = 0;
    const events = [handoff({ summary: "x" })];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries).toEqual([]);
  });

  it("Given a handoff When building Then no turn is open", () => {
    // Given
    seq = 0;
    const events = [handoff({ fromStation: "fix", summary: "x" })];

    // When
    const { phase } = transcriptOf(events);

    // Then
    expect(phase).toBe("waiting");
  });
});

describe("tool labels", () => {
  it("Given steps of every kind When summarising Then the summary names the counts", () => {
    // Given
    const steps = [
      { verb: "Read", target: "a" }, { verb: "Read", target: "b" }, { verb: "Search", target: "c" }, { verb: "Edit", target: "d" },
      { verb: "Run", target: "e" }, { verb: "Run", target: "f" }, { verb: "Merge PR", target: "" },
    ];

    // When
    const text = toolSummary(steps);

    // Then
    expect(text).toBe("Read 2 files, searched the code, changed 1 file, ran 2 commands, used 1 other tool");
  });

  it.each([
    [{ verb: "Read", target: "src/store/index.ts" }, "Reading src/store/index.ts"],
    [{ verb: "Merge PR", target: "" }, "Merge PR"],
  ])("Given the step %j When labelling it as in progress Then it reads %s", (step, expected) => {
    // Given the step from the table

    // When
    const label = doingLabel(step);

    // Then
    expect(label).toBe(expected);
  });

  it.each([
    [14_000, "14s"],
    [125_000, "2m 05s"],
  ])("Given %i ms When formatting the duration Then it reads %s", (ms, expected) => {
    // Given the duration from the table

    // When
    const text = formatDuration(ms);

    // Then
    expect(text).toBe(expected);
  });
});

const lineTexts = (entries: Entry[]) => entries.map((e) => (e.kind === "event" ? e.text : ""));
const eventAt0 = (payload: Record<string, unknown>) => event("event", payload, 0);

describe("tool results", () => {
  it.each([
    [{ failed: false, lines: 0 }, "ok"],
    [{ failed: false, lines: 1 }, "1 line"],
    [{ failed: false, lines: 7 }, "7 lines"],
    [{ failed: false }, "ok"],
    [{ failed: false, lines: "many" }, "ok"],
    [{ failed: true, lines: 7 }, "failed"],
  ])("Given a tool result %j When building Then the step shows %s", (patch, expected) => {
    // Given
    seq = 0;
    const events = [tool("Run", "x", "t1"), event("tool_result", { id: "t1", ...patch })];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries[0]?.kind === "tools" && entries[0].steps[0]?.result).toBe(expected);
  });

  it("Given a tool step without an id When a result with an empty id arrives Then the step stays without a result", () => {
    // Given
    seq = 0;
    const events = [tool("Read", "a.ts"), result("")];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries[0]?.kind === "tools" && entries[0].steps[0]).toEqual({ verb: "Read", target: "a.ts" });
  });

  it("Given a result with an unknown id When building Then no step changes", () => {
    // Given
    seq = 0;
    const events = [tool("Read", "a.ts", "t1"), result("other")];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries[0]?.kind === "tools" && entries[0].steps[0]?.result).toBeUndefined();
  });

  it("Given a result that arrives later than the group's last step When building Then the group ends at the result time", () => {
    // Given
    seq = 0;
    const events = [tool("Read", "a.ts", "t1", 1_000), result("t1", {}, 9_000)];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries[0]?.kind === "tools" && entries[0].endedAt).toBe(9_000);
  });

  it("Given a result stamped earlier than the group's end When building Then the group keeps its later end", () => {
    // Given
    seq = 0;
    const events = [tool("Read", "a.ts", "t1", 1_000), tool("Read", "b.ts", "t2", 5_000), result("t1", {}, 2_000)];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries[0]?.kind === "tools" && entries[0].endedAt).toBe(5_000);
  });

  it("Given tool steps missing a verb or a string target When building Then they are skipped and lastSeq stays 0", () => {
    // Given
    seq = 0;
    const events = [event("tool", { target: "a" }), event("tool", { verb: "Read" }), event("tool", { verb: "Read", target: 3 })];

    // When
    const { entries, lastSeq } = transcriptOf(events);

    // Then
    expect(entries).toEqual([]);
    expect(lastSeq).toBe(0);
  });
});

describe("malformed events", () => {
  it.each([
    ["run with a zero number", "run", { number: 0 }],
    ["run with a fractional number", "run", { number: 1.5 }],
    ["run with a string number", "run", { number: "1" }],
    ["text with a non-string markdown", "text", { markdown: 4 }],
    ["user without text", "user", {}],
    ["user with non-string text", "user", { text: 4 }],
    ["event with an unknown kind", "event", { kind: "mystery" }],
    ["event without a kind", "event", {}],
    ["subissue without a number", "subissue", { state: "merged" }],
    ["subissue without a state", "subissue", { number: 3 }],
    ["subissue with an unknown state", "subissue", { number: 3, state: "exploded" }],
    ["subissue with a negative number", "subissue", { number: -3, state: "merged" }],
  ])("Given a %s When building Then no entry is made, the phase stays waiting and lastSeq stays 0", (_name, type, payload) => {
    // Given
    seq = 0;
    const events = [event(type, payload)];

    // When
    const transcript = transcriptOf(events);

    // Then
    expect(transcript).toMatchObject({ entries: [], phase: "waiting", lastSeq: 0 });
  });

  it("Given a valid event followed by a malformed one When building Then lastSeq is the valid event's seq", () => {
    // Given
    seq = 0;
    const events = [say("ok"), event("user", {})];

    // When
    const { lastSeq } = transcriptOf(events);

    // Then
    expect(lastSeq).toBe(1);
  });

  it("Given an event whose seq is not above the last one When building Then it is ignored", () => {
    // Given
    seq = 0;
    const later: ChatEvent = { seq: 5, type: "text", payload: { markdown: "later" }, at: 1 };
    const earlier: ChatEvent = { seq: 3, type: "text", payload: { markdown: "earlier" }, at: 1 };

    // When
    const { entries, lastSeq } = transcriptOf([later, earlier]);

    // Then
    expect(entries.map((e) => (e.kind === "agent" ? e.markdown : ""))).toEqual(["later"]);
    expect(lastSeq).toBe(5);
  });

  it("Given a run without startedAt When building Then the divider uses the event time", () => {
    // Given
    seq = 0;
    const events = [event("run", { number: 2 }, 7_000)];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries[0]).toMatchObject({ kind: "run", number: 2, at: 7_000 });
  });

  it("Given a run event naming provider codex and a model When building Then the run entry carries both", () => {
    // Given
    seq = 0;
    const events = [event("run", { number: 1, provider: "codex", model: "gpt-5-codex" }, 7_000)];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries[0]).toMatchObject({ kind: "run", provider: "codex", model: "gpt-5-codex" });
  });
});

describe("event lines", () => {
  it.each([
    ["merged", "You merged the PR"],
    ["approved", "You approved the PR"],
    ["replied", "You replied on the PR"],
    ["changes_requested", "Changes requested on the PR"],
    ["threads_open", "Review threads to answer on the PR"],
    ["conflict", "The PR has conflicts with its base"],
    ["branch_updated", "Requested a branch update of the PR with its base"],
    ["closed", "The PR was closed"],
  ])("Given a %s event without a valid pr When building Then the line names no PR", (kind, expected) => {
    // Given
    seq = 0;
    const events = [eventAt0({ kind }), eventAt0({ kind, pr: -2 }), eventAt0({ kind, pr: "7" })];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(lineTexts(entries)).toEqual([expected, expected, expected]);
  });

  it.each([
    ["merged", "You merged PR #12"],
    ["approved", "You approved PR #12"],
    ["replied", "You replied on PR #12"],
    ["changes_requested", "Changes requested on PR #12"],
    ["threads_open", "Review threads to answer on PR #12"],
    ["conflict", "PR #12 has conflicts with its base"],
    ["branch_updated", "Requested a branch update of PR #12 with its base"],
    ["closed", "PR #12 was closed"],
  ])("Given a %s event with a valid pr When building Then the line names the PR", (kind, expected) => {
    // Given
    seq = 0;
    const events = [eventAt0({ kind, pr: 12 })];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(lineTexts(entries)).toEqual([expected]);
  });

  it("Given a settled event marked unreported When building Then the line says the wait ran out of time", () => {
    // Given
    seq = 0;
    const events = [eventAt0({ kind: "settled", pr: 12, unreported: true })];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(lineTexts(entries)).toEqual(["Timed out waiting for GitHub on PR #12"]);
  });

  it("Given a retried event without a station When building Then the title lookup gets an empty name", () => {
    // Given
    seq = 0;
    const events = [eventAt0({ kind: "retried" })];

    // When
    const { entries } = transcriptOf(events, {}, (name) => (name === "" ? "the station" : name));

    // Then
    expect(lineTexts(entries)).toEqual(["You retried the station"]);
  });

  it("Given a retried event by service for station merge When building Then the line reads Agent retried Merge", () => {
    // Given
    seq = 0;
    const title = (name: string) => (name === "merge" ? "Merge" : name);

    // When
    const { entries } = transcriptOf([eventAt0({ kind: "retried", station: "merge", by: "service" })], {}, title);

    // Then
    expect(lineTexts(entries)).toEqual(["Agent retried Merge"]);
  });

  it("Given a retried event without by for station merge When building Then the line reads You retried Merge", () => {
    // Given
    seq = 0;
    const title = (name: string) => (name === "merge" ? "Merge" : name);

    // When
    const { entries } = transcriptOf([eventAt0({ kind: "retried", station: "merge" })], {}, title);

    // Then
    expect(lineTexts(entries)).toEqual(["You retried Merge"]);
  });

  it("Given an issue_updated event When building Then it reads that the issue text was updated", () => {
    // Given
    seq = 0;
    const at = new Date(2026, 10, 2, 9, 5).getTime();

    // When
    const { entries } = transcriptOf([event("event", { kind: "issue_updated" }, at)]);

    // Then
    expect(lineTexts(entries)).toEqual([`Issue text updated from GitHub · ${clockTime(at)}`]);
  });

  it("Given a session_not_resumed event When building Then it reads that a fresh session started", () => {
    // Given
    seq = 0;
    const at = new Date(2026, 10, 2, 9, 5).getTime();

    // When
    const { entries } = transcriptOf([event("event", { kind: "session_not_resumed" }, at)]);

    // Then
    expect(lineTexts(entries)).toEqual([`Could not resume the last session; attempting a fresh start · ${clockTime(at)}`]);
  });

  it("Given a no_sub_tasks event When building Then it reads that the tracker cannot create sub-tasks", () => {
    // Given
    seq = 0;
    const at = new Date(2026, 10, 2, 9, 5).getTime();

    // When
    const { entries } = transcriptOf([event("event", { kind: "no_sub_tasks" }, at)]);

    // Then
    expect(lineTexts(entries)).toEqual([`The tracker cannot create sub-tasks · ${clockTime(at)}`]);
  });

  it("Given a skipped event for station review-altair When building Then it reads that the station was skipped", () => {
    // Given
    seq = 0;
    const title = (name: string) => (name === "review-altair" ? "Review Altair" : name);

    // When
    const { entries } = transcriptOf([eventAt0({ kind: "skipped", station: "review-altair" })], {}, title);

    // Then
    expect(lineTexts(entries)).toEqual(["Skipped Review Altair: its conditions were met"]);
  });

  it("Given an event line with a time When building Then the time follows the text", () => {
    // Given
    seq = 0;
    const at = new Date(2026, 10, 2, 9, 5).getTime();

    // When
    const { entries } = transcriptOf([event("event", { kind: "merged", pr: 3 }, at)]);

    // Then
    expect(lineTexts(entries)).toEqual([`You merged PR #3 · ${clockTime(at)}`]);
  });
});

describe("message authors", () => {
  it("Given a user event from service When building Then the message is marked as from service", () => {
    // Given
    seq = 0;
    const events = [event("user", { text: "go on", from: "service" })];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries).toEqual([{ kind: "mine", key: "1", seq: 1, text: "go on", from: "service" }]);
  });

  it.each([
    ["without from", {}],
    ["from an unknown author", { from: "someone" }],
    ["with a non-string from", { from: 3 }],
  ])("Given a user event %s When building Then the message is the person's own", (_name, extra) => {
    // Given
    seq = 0;
    const events = [event("user", { text: "go on", ...extra })];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(entries).toEqual([{ kind: "mine", key: "1", seq: 1, text: "go on" }]);
  });
});

describe("sub-issue lines", () => {
  it.each([
    [{ number: 4, state: "planned" }, "Planned #4"],
    [{ number: 4, state: "planned", title: "Add x" }, "Planned #4 · Add x"],
    [{ number: 4, state: "started" }, "Started #4"],
    [{ number: 4, state: "started", title: "Add x" }, "Started #4 · Add x"],
    [{ number: 4, state: "merged" }, "Merged #4"],
    [{ number: 4, state: "merged", title: "Add x" }, "Merged #4 · Add x"],
    [{ number: 4, state: "failed" }, "#4 failed"],
    [{ number: 4, state: "failed", reason: "check failed" }, "#4 failed: check failed"],
    [{ number: 4, state: "skipped" }, "Skipped #4"],
    [{ number: 4, state: "skipped", reason: "not needed" }, "Skipped #4: not needed"],
    [{ number: 4, state: "planned", title: 9 }, "Planned #4"],
    [{ number: 4, state: "failed", reason: 9 }, "#4 failed"],
    [{ number: 13, key: "ABC-13", state: "merged", title: "Add x" }, "Merged ABC-13 · Add x"],
    [{ number: 13, key: "ABC-13", state: "skipped" }, "Skipped ABC-13"],
  ])("Given the sub-issue row %j When building Then the line reads %s", (payload, expected) => {
    // Given
    seq = 0;
    const events = [event("subissue", payload)];

    // When
    const { entries } = transcriptOf(events);

    // Then
    expect(lineTexts(entries)).toEqual([expected]);
  });
});

describe("failure", () => {
  it("Given a failure without a reason When building Then the reason is that the run failed", () => {
    // Given
    seq = 0;
    const events = [run(), event("failed", {})];

    // When
    const { failure, phase } = transcriptOf(events);

    // Then
    expect(failure).toBe("the run failed");
    expect(phase).toBe("failed");
  });

  it("Given a failure with a non-string reason When building Then the reason is that the run failed", () => {
    // Given
    seq = 0;
    const events = [run(), event("failed", { reason: 42 })];

    // When
    const { failure } = transcriptOf(events);

    // Then
    expect(failure).toBe("the run failed");
  });

  it("Given a failure When a new turn starts Then the failure text is cleared", () => {
    // Given
    seq = 0;
    const events = [run(), event("failed", { reason: "boom" }), event("user", { text: "retry" })];

    // When
    const { failure, phase } = transcriptOf(events);

    // Then
    expect(failure).toBe("");
    expect(phase).toBe("working");
  });

  it("Given a failure with a partial reply and an open tool group When building Then the partial comes after the stopped group", () => {
    // Given
    seq = 0;
    const events = [run(), tool("Run", "npm test", "t1"), event("failed", { reason: "boom" })];

    // When
    const { entries } = transcriptOf(events, { [events[2]!.seq]: "half" });

    // Then
    expect(kinds(entries)).toEqual(["run", "tools", "agent"]);
    expect(entries[1]?.kind === "tools" && entries[1].state).toBe("stopped");
  });

  it("Given a failure with an empty partial When building Then no partial entry is made", () => {
    // Given
    seq = 0;
    const events = [run(), event("failed", { reason: "boom" })];

    // When
    const { entries } = transcriptOf(events, { [events[1]!.seq]: "" });

    // Then
    expect(kinds(entries)).toEqual(["run"]);
  });

  it("Given a stopped group with a finished and an open step When building Then only the open step is failed", () => {
    // Given
    seq = 0;
    const events = [run(), tool("Read", "a.ts", "t1"), result("t1"), tool("Run", "npm test", "t2"), event("failed", { reason: "boom" })];

    // When
    const { entries } = transcriptOf(events);

    // Then
    const group = entries[1];
    expect(group?.kind === "tools" && group.steps.map((s) => [s.result, s.failed])).toEqual([["3 lines", undefined], ["failed", true]]);
  });

  it("Given a stopped group whose steps all have results When building Then no step is marked failed", () => {
    // Given
    seq = 0;
    const events = [run(), tool("Read", "a.ts", "t1"), result("t1"), event("failed", { reason: "boom" })];

    // When
    const { entries } = transcriptOf(events);

    // Then
    const group = entries[1];
    expect(group?.kind === "tools" && [group.state, group.steps[0]?.failed]).toEqual(["stopped", undefined]);
  });

  it("Given a step without an id still open When the run fails Then the group stops but that step is not marked failed", () => {
    // Given
    seq = 0;
    const events = [run(), tool("Read", "a.ts"), event("failed", { reason: "boom" })];

    // When
    const { entries } = transcriptOf(events);

    // Then
    const group = entries[1];
    expect(group?.kind === "tools" && [group.state, group.steps[0]?.failed]).toEqual(["stopped", undefined]);
  });

  it("Given a tool group from an earlier run When a later run fails before any tools Then the earlier group is unchanged", () => {
    // Given
    seq = 0;
    const events = [run(1), tool("Run", "npm test", "t1"), event("waiting"), run(2), event("failed", { reason: "boom" })];

    // When
    const { entries } = transcriptOf(events);

    // Then
    const group = entries[1];
    expect(group?.kind === "tools" && [group.state, group.reason, group.steps[0]?.failed]).toEqual(["done", undefined, undefined]);
  });
});

describe("tool summary and labels", () => {
  it.each([
    [[{ verb: "Report", target: "" }], "Posted 1 update"],
    [[{ verb: "Report", target: "" }, { verb: "Report", target: "" }], "Posted 2 updates"],
    [[{ verb: "Merge PR", target: "" }, { verb: "Ask", target: "" }], "Used 2 other tools"],
    [[{ verb: "Read", target: "a" }], "Read 1 file"],
    [[{ verb: "Write", target: "a" }, { verb: "Create", target: "b" }], "Changed 2 files"],
    [[{ verb: "Ran", target: "a" }], "Ran 1 command"],
    [[{ verb: "Read", target: "a" }, { verb: "Report", target: "" }, { verb: "Ask", target: "" }], "Read 1 file, posted 1 update, used 1 other tool"],
    [[], ""],
  ])("Given the steps %j When summarising Then it reads %j", (steps, expected) => {
    // Given the steps from the table

    // When
    const text = toolSummary(steps);

    // Then
    expect(text).toBe(expected);
  });

  it.each([
    [{ verb: "Ran", target: "npm test" }, "Running npm test"],
    [{ verb: "Write", target: "a.ts" }, "Writing a.ts"],
    [{ verb: "Ponder", target: "it" }, "Ponder it"],
  ])("Given the step %j When labelling it Then it reads %s", (step, expected) => {
    // Given the step from the table

    // When
    const label = doingLabel(step);

    // Then
    expect(label).toBe(expected);
  });
});
