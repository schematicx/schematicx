import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentResult, Api } from "../api";
import type { RunEntryWire, RunWire } from "../types";
import { chatEventsOf, sendReply, useChatEvents } from "./chatFeed";
import { transcriptOf } from "./chat";
import { clockTime } from "./text";
import { POLL_INTERVAL_MS } from "./useAnswer";

const SESSION = "11111111-2222-3333-4444-555555555555";
const START = "2026-01-01T10:00:00Z";
const LATER = "2026-01-01T10:05:00Z";
const runOf = (entries: RunEntryWire[], extra: Partial<RunWire> = {}): RunWire => ({ startedAt: START, elapsedSeconds: 0, provider: "claude", entries, ...extra });

describe("chatEventsOf", () => {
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
    expect(entries.filter((e) => e.kind === "event").map((e) => e.kind === "event" && e.text)).toEqual([`You merged PR #7 · ${clockTime(Date.parse(LATER))}`, "Merged #12 · Docs"]);
  });

  it.each<[string, RunEntryWire[], string]>([
    ["no ending", [{ kind: "message", text: "Working." }], "working"],
    ["a question", [{ kind: "question", text: "Which one?", at: LATER }], "waiting"],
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
  const getAgent = vi.fn(async () => answers[Math.min(getAgent.mock.calls.length - 1, answers.length - 1)]!);
  return { api: { getAgent } as unknown as Api, getAgent };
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
    await act(async () => undefined);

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
    await act(async () => undefined);

    // When
    await act(() => vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS));

    // Then
    expect(result.current.events.map((e) => e.payload.markdown).filter(Boolean)).toEqual(["Hi", "Again"]);
  });

  it("Given an agent the server does not know When asked Then the thread is not found and has no events", async () => {
    // Given
    const { api } = fakeApi([{ kind: "not-found" }]);

    // When
    const { result } = renderHook(() => useChatEvents(api, "t-1", "build", 9));
    await act(async () => undefined);

    // Then
    expect(result.current.status).toBe("not-found");
    expect(result.current.events).toEqual([]);
  });

  it("Given a thread shown When the server cannot be reached Then the last events stay and it is marked offline", async () => {
    // Given
    const { api } = fakeApi([{ kind: "ok", run: runOf([{ kind: "message", text: "Hi" }]) }, { kind: "offline" }]);
    const { result } = renderHook(() => useChatEvents(api, "t-1", "build", 1));
    await act(async () => undefined);

    // When
    await act(() => vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS));

    // Then
    expect(result.current.offline).toBe(true);
    expect(result.current.events.map((e) => e.type)).toEqual(["run", "text"]);
  });
});

describe("sendReply", () => {
  it("Given a session When replying Then the text is posted to its reply endpoint", async () => {
    // Given
    const fetcher = vi.fn().mockResolvedValue(new Response(null, { status: 202 }));

    // When
    const result = await sendReply(SESSION, "accept all", fetcher as unknown as typeof fetch);

    // Then
    expect(result).toEqual({ ok: true });
    expect(fetcher).toHaveBeenCalledWith(`/api/chat/${SESSION}/reply`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ text: "accept all" }) });
  });

  it("Given a busy agent When replying Then the refusal is explained", async () => {
    // Given
    const fetcher = vi.fn().mockResolvedValue(new Response(null, { status: 409 }));

    // When
    const result = await sendReply(SESSION, "x", fetcher as unknown as typeof fetch);

    // Then
    expect(result).toEqual({ ok: false, message: "The agent is busy or the session has ended." });
  });

  it("Given something that is not a session id When replying Then nothing is sent", async () => {
    // Given
    const fetcher = vi.fn();

    // When
    const result = await sendReply("../../etc", "x", fetcher as unknown as typeof fetch);

    // Then
    expect(result.ok).toBe(false);
    expect(fetcher).not.toHaveBeenCalled();
  });

  it("Given too many running sessions When replying Then the 429 refusal is explained", async () => {
    // Given
    const fetcher = vi.fn().mockResolvedValue(new Response(null, { status: 429 }));

    // When
    const result = await sendReply(SESSION, "x", fetcher as unknown as typeof fetch);

    // Then
    expect(result).toEqual({ ok: false, message: "Too many sessions are running at once. Try again in a moment." });
  });

  it("Given an unexpected status When replying Then the generic failure is reported", async () => {
    // Given
    const fetcher = vi.fn().mockResolvedValue(new Response(null, { status: 500 }));

    // When
    const result = await sendReply(SESSION, "x", fetcher as unknown as typeof fetch);

    // Then
    expect(result).toEqual({ ok: false, message: "Couldn't send. Try again." });
  });

  it("Given a network error When replying Then the generic failure is reported", async () => {
    // Given
    const fetcher = vi.fn().mockRejectedValue(new TypeError("network down"));

    // When
    const result = await sendReply(SESSION, "x", fetcher as unknown as typeof fetch);

    // Then
    expect(result).toEqual({ ok: false, message: "Couldn't send. Try again." });
  });
});
