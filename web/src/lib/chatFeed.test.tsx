import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createApi, type AgentResult, type Fetcher } from "../api";
import type { StreamFactory } from "./feed";
import type { RunEntryWire, RunWire } from "../types";
import { askedOf, chatEventsOf, sendReply, useChatEvents } from "./chatFeed";
import { transcriptOf } from "./chat";
import { clockTime } from "./text";
import { POLL_INTERVAL_MS } from "./useAnswer";
import { settle } from "../test/settle";

const START = "2026-01-01T10:00:00Z";
const LATER = "2026-01-01T10:05:00Z";
const runOf = (entries: RunEntryWire[], extra: Partial<RunWire> = {}): RunWire => ({ startedAt: START, elapsedSeconds: 0, provider: "claude", entries, ...extra });

describe("chatEventsOf", () => {
  it("Given a sub-issue entry with a Jira key When translating Then the event carries the key", () => {
    // Given
    const run = runOf([{ kind: "subissue", action: "merged", number: 13, key: "ABC-13", title: "Docs", at: LATER }]);

    // When
    const event = chatEventsOf(run, 1).find((e) => e.type === "subissue");

    // Then
    expect(event?.payload).toEqual({ number: 13, state: "merged", title: "Docs", key: "ABC-13" });
  });

  it("Given a run When translating Then it opens with a run event at its start, numbered as the agent", () => {
    // Given
    const run = runOf([], { provider: "codex", model: "gpt-5-codex" });

    // When
    const [first] = chatEventsOf(run, 2);

    // Then
    expect(first).toEqual({ seq: 1, type: "run", payload: { number: 2, startedAt: Date.parse(START), provider: "codex", model: "gpt-5-codex" }, at: Date.parse(START) });
  });

  it("Given every kind of entry When translated Then the transcript shows the handoff, messages, tools, reply, event and sub-issue rows", () => {
    // Given
    const run = runOf([
      { kind: "issue", title: "Persist layouts", body: "", label: "ready", at: START },
      { kind: "handoff", from: "build", at: START, text: "Built it.", outcome: "approved", earlier: ["Spec (1): wrote it"] },
      { kind: "message", text: "Looking." },
      { kind: "tools", tools: [{ name: "Read", arg: "a.ts", detail: "", state: "ok" }, { name: "Edit", arg: "b.ts", detail: "", state: "failed" }] },
      { kind: "report", text: "Halfway." },
      { kind: "question", text: "Which one?", at: LATER },
      { kind: "reply", text: "The first.", at: LATER },
      { kind: "event", event: "merged", pr: 7, at: LATER },
      { kind: "subissue", action: "merged", number: 12, title: "Docs", at: LATER },
    ]);

    // When
    const { entries } = transcriptOf(chatEventsOf(run, 1));

    // Then
    expect(entries.map((e) => e.kind)).toEqual(["run", "handoff", "agent", "tools", "agent", "mine", "event", "event"]);
    const tools = entries.find((e) => e.kind === "tools");
    expect(tools?.kind === "tools" && tools.steps.map((step) => [step.verb, step.target, step.result])).toEqual([
      ["Read", "a.ts", "ok"],
      ["Edit", "b.ts", "failed"],
      ["Report", "Halfway.", undefined],
    ]);
    expect(entries.filter((e) => e.kind === "event").map((e) => e.text)).toEqual([`You merged PR #7 · ${clockTime(Date.parse(LATER))}`, "Merged #12 · Docs"]);
  });

  it("Given a settled event entry marked unreported When translated Then its row says the wait on GitHub timed out", () => {
    // Given
    const run = runOf([{ kind: "event", event: "settled", pr: 5, unreported: true, at: LATER }]);

    // When
    const { entries } = transcriptOf(chatEventsOf(run, 1));

    // Then
    expect(entries.filter((e) => e.kind === "event").map((e) => e.text)).toEqual([`Timed out waiting for GitHub on PR #5 · ${clockTime(Date.parse(LATER))}`]);
  });

  it("Given a comment entry When translated Then it is a tool row naming the PR followed by the comment's markdown", () => {
    // Given
    const run = runOf([{ kind: "comment", pr: 12, text: "## Review\n\nPlease look at `a.ts`.", at: LATER }]);

    // When
    const events = chatEventsOf(run, 1).slice(1);

    // Then
    expect(events.map((e) => [e.type, e.payload, e.at])).toEqual([
      ["tool", { verb: "Commented on PR #12", target: "" }, Date.parse(LATER)],
      ["text", { markdown: "## Review\n\nPlease look at `a.ts`." }, Date.parse(LATER)],
    ]);
  });

  it("Given a run that ends with only its summary When translated Then the summary shows as the agent's last message", () => {
    // Given
    const run = runOf([{ kind: "done", at: LATER, text: "Fixed rounding", next: "end" }]);

    // When
    const { entries } = transcriptOf(chatEventsOf(run, 1));

    // Then
    expect(entries.filter((e) => e.kind === "agent").map((e) => e.markdown)).toEqual(["Fixed rounding"]);
  });

  it("Given a run whose last message is its summary When translated Then the summary shows once", () => {
    // Given
    const run = runOf([{ kind: "message", text: "Fixed rounding" }, { kind: "done", at: LATER, text: "Fixed rounding", next: "end" }]);

    // When
    const { entries } = transcriptOf(chatEventsOf(run, 1));

    // Then
    expect(entries.filter((e) => e.kind === "agent")).toHaveLength(1);
  });

  it.each<[string, RunEntryWire[], string]>([
    ["no ending", [{ kind: "message", text: "Working." }], "working"],
    ["a question", [{ kind: "question", text: "Which one?", at: LATER }], "waiting"],
    ["a question and its ask_person call", [{ kind: "question", text: "Which one?", at: LATER }, { kind: "tools", tools: [{ name: "ask_person", arg: "Which one?", detail: "", state: "running" }] }], "waiting"],
    ["done", [{ kind: "done", at: LATER, text: "Done.", next: "end" }], "waiting"],
    ["failed", [{ kind: "failed", at: LATER, text: "tests failed" }], "failed"],
  ])("Given a run ending in %s When translated Then the transcript's phase is %s", (_name, entries, phase) => {
    // Given
    const run = runOf(entries);

    // When
    const transcript = transcriptOf(chatEventsOf(run, 1));

    // Then
    expect(transcript.phase).toBe(phase);
  });

  it("Given a failed run's command without an answer When translated Then its step says no answer was recorded", () => {
    // Given
    const run = runOf([
      { kind: "tools", tools: [{ name: "Bash", arg: "npm test", detail: "no answer recorded", state: "unanswered" }] },
      { kind: "failed", at: LATER, text: "claude exited with code 143" },
    ]);

    // When
    const { entries } = transcriptOf(chatEventsOf(run, 1));

    // Then
    expect(entries.flatMap((e) => (e.kind === "tools" ? e.steps.map((step) => step.result) : []))).toEqual(["no answer recorded"]);
  });

  it("Given a tool still running When it finishes in a later answer Then the events before it keep their seqs", () => {
    // Given
    const before = chatEventsOf(runOf([{ kind: "tools", tools: [{ name: "Run", arg: "npm test", detail: "", state: "running" }] }]), 1);

    // When
    const after = chatEventsOf(runOf([{ kind: "tools", tools: [{ name: "Run", arg: "npm test", detail: "", state: "ok" }] }, { kind: "message", text: "Green." }]), 1);

    // Then
    expect(after.slice(0, before.length).map((e) => [e.seq, e.type])).toEqual(before.map((e) => [e.seq, e.type]));
    expect(after.at(-1)?.seq).toBeGreaterThan(before.at(-1)?.seq ?? 0);
  });
});

function fakeApi(answers: AgentResult[]) {
  const getAgent = vi.fn(() => Promise.resolve(answers[Math.min(getAgent.mock.calls.length - 1, answers.length - 1)]!));
  return { api: { ...createApi(vi.fn<Fetcher>()), getAgent }, getAgent };
}

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe("useChatEvents", () => {
  it("Given an agent When mounted Then it asks the agent endpoint for that agent and collects its events", async () => {
    // Given
    const { api, getAgent } = fakeApi([{ kind: "ok", run: runOf([{ kind: "message", text: "Hi" }]) }]);

    // When
    const { result } = renderHook(() => useChatEvents(api, "t-1", "review", 2));
    await settle();

    // Then
    expect(getAgent).toHaveBeenCalledWith("t-1", "review", 2);
    expect(result.current.status).toBe("ok");
    expect(result.current.events.map((e) => e.type)).toEqual(["run", "text"]);
  });

  it("Given an open thread When the endpoint serves a new entry Then the next poll adds its event", async () => {
    // Given
    const { api } = fakeApi([
      { kind: "ok", run: runOf([{ kind: "message", text: "Hi" }]) },
      { kind: "ok", run: runOf([{ kind: "message", text: "Hi" }, { kind: "message", text: "Again" }]) },
    ]);
    const { result } = renderHook(() => useChatEvents(api, "t-1", "build", 1));
    await settle();

    // When
    await act(() => vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS));

    // Then
    expect(result.current.events.map((e) => e.payload['markdown']).filter(Boolean)).toEqual(["Hi", "Again"]);
  });

  it("Given an agent the server does not know When asked Then the thread is not found and has no events", async () => {
    // Given
    const { api } = fakeApi([{ kind: "not-found" }]);

    // When
    const { result } = renderHook(() => useChatEvents(api, "t-1", "build", 9));
    await settle();

    // Then
    expect(result.current.status).toBe("not-found");
    expect(result.current.events).toEqual([]);
  });

  it("Given a thread shown When the server cannot be reached Then the last events stay and it is marked offline", async () => {
    // Given
    const { api } = fakeApi([{ kind: "ok", run: runOf([{ kind: "message", text: "Hi" }]) }, { kind: "offline" }]);
    const { result } = renderHook(() => useChatEvents(api, "t-1", "build", 1));
    await settle();

    // When
    await act(() => vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS));

    // Then
    expect(result.current.offline).toBe(true);
    expect(result.current.events.map((e) => e.type)).toEqual(["run", "text"]);
  });
});

describe("askedOf", () => {
  it.each([
    ["no question", [{ kind: "message", text: "Working" }], false],
    ["a question followed by a tool call", [{ kind: "question", text: "Which?", at: START }, { kind: "tools", tools: [] }], true],
    ["a question already replied to", [{ kind: "question", text: "Which?", at: START }, { kind: "reply", text: "This", at: LATER }], false],
  ] as [string, RunEntryWire[], boolean][])("Given a run with %s When asked whether it waits for the person Then it says %s", (_name, entries, asked) => {
    // Given
    const run = runOf(entries);

    // When
    const result = askedOf(run);

    // Then
    expect(result).toBe(asked);
  });
});

describe("sendReply", () => {
  const noStreams: StreamFactory = () => ({ onopen: null, onmessage: null, onerror: null, close: () => {} });
  const apiAnswering = (answer: () => Promise<Response>) => {
    const fetcher = vi.fn<Fetcher>(answer);
    return { api: createApi(fetcher, noStreams), fetcher };
  };

  it("Given a waiting agent When replying Then the text is posted to its reply endpoint and the reply is sent", async () => {
    // Given
    const { api, fetcher } = apiAnswering(() => Promise.resolve(new Response(null, { status: 202 })));

    // When
    const result = await sendReply(api, "C-7", "review", 2, "accept all");

    // Then
    expect(result).toEqual({ ok: true });
    const [path, init] = fetcher.mock.calls[0]!;
    expect([init?.method, path, init?.body]).toEqual(["POST", "/api/work-items/C-7/agents/review/2/reply", JSON.stringify({ text: "accept all" })]);
  });

  it.each([
    ["a 409", () => Promise.resolve(new Response(null, { status: 409 })), "Not sent: the agent is not waiting for a reply."],
    ["a network error", async () => Promise.reject(new TypeError("network down")), "Not sent: the server could not be reached. Try again."],
    ["an unexpected status", () => Promise.resolve(new Response(null, { status: 500 })), "Not sent: the server could not take the reply. Try again."],
  ])("Given the server answers %s When replying Then the reply is not sent and why is said", async (_name, answer, message) => {
    // Given
    const { api } = apiAnswering(answer);

    // When
    const result = await sendReply(api, "C-7", "review", 2, "x");

    // Then
    expect(result).toEqual({ ok: false, message });
  });
});
