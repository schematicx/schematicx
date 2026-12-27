import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Fetcher } from "./api";
import { createSnapshotApi } from "./fixtures/workItemsStreams";
import { App } from "./App";
import type { Stream, StreamFactory } from "./lib/feed";
import { strictFetch, type Answer, type RouteTable, type SentRequest } from "./lib/strictFetch";
import type { AgentWire, FactoryWire, RunEntryWire, WorkItemDetailResponse, WorkItemEventWire, WorkItemWire } from "./types";
import { settle as settleAfter } from "./test/settle";
import { POLL_INTERVAL_MS } from "./lib/useAnswer";
import { hidePage, showPage } from "./test/visibility";

const T0 = Date.parse("2026-11-02T11:00:00Z");
const iso = (ms: number) => new Date(ms).toISOString();

const silentStreams: StreamFactory = () => ({ onopen: null, onmessage: null, onerror: null, close: () => {} });

const CORE: FactoryWire = {
  key: "core", name: "core", letter: "C", color: "red",
  stations: ["triage", "spec", "build", "review", "merge"].map((name) => ({ name, kind: "agent" as const })), pendingEdits: [],
};

// An agent as the server knows it, with the entries of its run.
interface Agent {
  station: string;
  number: number;
  status: AgentWire["status"];
  startedAt?: number;
  endedAt?: number;
  entries?: RunEntryWire[];
  parent?: { station: string; number: number };
  title?: string;
  failureReason?: string;
}

interface Item {
  issue: number;
  title?: string;
  status: WorkItemWire["status"];
  station: string;
  agents: Agent[];
  waitingOn?: "github";
  waitingPr?: number;
  waitingOnSpawns?: number;
}

const runOf = (agent: Agent) => ({
  provider: "claude" as const,
  startedAt: iso(agent.startedAt ?? T0),
  ...(agent.endedAt !== undefined && { endedAt: iso(agent.endedAt) }),
  ...(agent.failureReason !== undefined && { failureReason: agent.failureReason }),
  elapsedSeconds: 0,
  entries: agent.entries ?? [],
});

function detailOf(item: Item): WorkItemDetailResponse {
  const id = `C-${item.issue}`;
  const current = item.agents.findLast((a) => a.station === item.station && a.parent === undefined) ?? item.agents.at(-1)!;
  return {
    id, issue: item.issue, title: item.title ?? `Item ${id}`, repo: "acme/billing-api", factory: "core", station: item.station, status: item.status,
    startedAt: iso(current.startedAt ?? T0),
    ...(item.waitingOn !== undefined && { waitingOn: item.waitingOn }),
    ...(item.waitingPr !== undefined && { waitingPr: item.waitingPr }),
    agentNumber: current.number,
    seq: 1,
    waitingOnSpawns: item.waitingOnSpawns ?? 0,
    run: runOf(current),
    agents: item.agents.map((a) => ({
      station: a.station, number: a.number, status: a.status, startedAt: iso(a.startedAt ?? T0), provider: "claude",
      ...(a.endedAt !== undefined && { endedAt: iso(a.endedAt) }),
      ...(a.parent !== undefined && { parent: a.parent }),
      ...(a.title !== undefined && { title: a.title }),
    })),
  };
}

let sent: SentRequest[];
const posts = () => sent.filter((r) => r.method === "POST").map((r) => [r.path, JSON.stringify(r.body)]);
const asked = (path: string) => sent.some((r) => r.method === "GET" && r.path === path);

// Renders App at `hash` on a server that knows the one work item `item`; `routes` adds to or overrides its answers.
async function open(hash: string, item: Item, routes: RouteTable = {}, streams: StreamFactory = silentStreams) {
  const id = `C-${item.issue}`;
  const table: RouteTable = {
    "GET /api/session": { status: 204 },
    "GET /api/work-items": { status: 200, body: { items: [], repos: ["acme/billing-api"], factoryLabel: "factory:core", triggerLabel: "ready", github: { ok: true } } },
    "GET /api/factories": { status: 200, body: [CORE] },
    "GET /api/factories/core/map": { status: 404 },
    [`GET /api/work-items/${id}`]: { status: 200, body: detailOf(item) },
    [`POST /api/work-items/${id}/retry`]: { status: 204 },
    ...Object.fromEntries(item.agents.map((a) => [`GET /api/work-items/${id}/agents/${a.station}/${a.number}`, { status: 200, body: runOf(a) }])),
    ...Object.fromEntries(item.agents.map((a) => [`POST /api/work-items/${id}/agents/${a.station}/${a.number}/reply`, { status: 202 }])),
    ...routes,
  };
  const answer = strictFetch(table);
  const fetcher: Fetcher = (path, init) => {
    sent.push({ method: (init?.method ?? "GET").toUpperCase(), path, body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined });
    return answer(path, init);
  };
  window.location.hash = hash;
  render(<App api={createSnapshotApi(fetcher, streams)} />);
  await settle();
}

const settle = async () => {
  for (let turn = 0; turn < 5; turn++) await act(() => vi.advanceTimersByTimeAsync(0));
};
const composer = () => screen.getByLabelText<HTMLTextAreaElement>("Reply");
const replyClosed = () =>
  screen.getByLabelText<HTMLTextAreaElement>("Reply").readOnly && screen.getByRole<HTMLButtonElement>("button", { name: "Send" }).disabled;
const type = (text: string) => fireEvent.change(composer(), { target: { value: text } });
const chip = () => document.querySelector(".status-row .chip")!.textContent;
const question = (text: string): RunEntryWire => ({ kind: "question", text, at: iso(T0) });
const say = (text: string): RunEntryWire => ({ kind: "message", text });
const done = (text: string): RunEntryWire => ({ kind: "done", at: iso(T0), text, next: "end" });

beforeEach(() => {
  sent = [];
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date"], shouldAdvanceTime: true });
  vi.setSystemTime(T0);
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  window.location.hash = "";
  showPage();
});

describe("agent pages", () => {
  // C-57 went Review (1), Build (1), Review (2); the review agent named by `waiting` asked the person.
  const twoReviews = (waiting?: number): Item => ({
    issue: 57, title: "Crash when a ticket title is empty", status: waiting === 2 ? "needs-input" : "running", station: "review",
    agents: [
      { station: "review", number: 1, status: waiting === 1 ? "waiting" : "done", startedAt: T0 - 300_000, endedAt: T0 - 240_000, entries: waiting === 1 ? [question("Keep the rounding?")] : [] },
      { station: "build", number: 1, status: "done", startedAt: T0 - 200_000, endedAt: T0 - 100_000 },
      { station: "review", number: 2, status: waiting === 2 ? "waiting" : "running", startedAt: T0 - 60_000, entries: waiting === 2 ? [question("Go on?")] : [] },
    ],
  });
  const reply = async (text: string) => {
    type(text);
    await settleAfter(() => fireEvent.keyDown(composer(), { key: "Enter" }));
  };

  it("Given #work-item/C-57/agent/review/1 When a reply is sent Then Review (1)'s own thread is shown and the reply goes to its reply endpoint", async () => {
    // Given
    await open("#work-item/C-57/agent/review/1", twoReviews(1));

    // When
    await reply("why the rounding change?");

    // Then
    expect(asked("/api/work-items/C-57/agents/review/1")).toBe(true);
    expect(posts()).toEqual([["/api/work-items/C-57/agents/review/1/reply", JSON.stringify({ text: "why the rounding change?" })]]);
  });

  it("Given #work-item/C-57/agent/review/2 When a reply is sent Then Review (2)'s own thread is shown and the reply goes to its endpoint, not Review (1)'s", async () => {
    // Given
    await open("#work-item/C-57/agent/review/2", twoReviews(2));

    // When
    await reply("go on");

    // Then
    expect(asked("/api/work-items/C-57/agents/review/2")).toBe(true);
    expect(posts()).toEqual([["/api/work-items/C-57/agents/review/2/reply", JSON.stringify({ text: "go on" })]]);
  });

  it("Given Review (1)'s page When it shows Then the crumb ends at Review (1) and the bar links to Review (2)", async () => {
    // Given
    const item = twoReviews();

    // When
    await open("#work-item/C-57/agent/review/1", item);

    // Then
    expect(screen.getByTestId("crumb-current").textContent).toBe("Review (1)");
    expect(screen.getByTestId("agent-other").textContent).toBe("Review (2) ›");
  });

  it("Given #work-item/C-57/agent/review/2 When the page shows Then its head names Review (2) and its state, not the work item's title", async () => {
    // Given
    const item = twoReviews();

    // When
    await open("#work-item/C-57/agent/review/2", item);

    // Then
    const page = screen.getByTestId("page-agent");
    expect(page.querySelector("[data-testid='agent-title']")!.textContent).toBe("Review (2)");
    expect(page.querySelector("[data-testid='agent-sub']")!.textContent).toBe("C-57 · running");
    expect(page.querySelector(".ticket-head-title")).toBeNull();
    expect(screen.queryByTestId("ticket-source")).toBeNull();
    expect(page.querySelector(".ticket-header")!.textContent).not.toContain("Crash when a ticket title is empty");
  });

  it("Given Review (1)'s page opened from a floor When the bar's Review (2) is clicked Then Review (2)'s page opens with the same origin", async () => {
    // Given
    await open("#work-item/C-57/agent/review/1/back=floor", twoReviews());

    // When
    fireEvent.click(screen.getByTestId("agent-other"));
    await settle();

    // Then
    expect(window.location.hash).toBe("#work-item/C-57/agent/review/2/back=floor");
    expect(screen.getByTestId("page-agent").querySelector("[data-testid='agent-title']")!.textContent).toBe("Review (2)");
  });

  it("Given Review (2)'s page When the work item's crumb is clicked Then the work item's overview opens", async () => {
    // Given
    await open("#work-item/C-57/agent/review/2", twoReviews());

    // When
    fireEvent.click(screen.getByTestId("crumb-work-item"));
    await settle();

    // Then
    expect(window.location.hash).toBe("#work-item/C-57");
    expect(screen.getByTestId("page-ticket").querySelector(".ticket-head-title")!.textContent).toBe("C-57 Crash when a ticket title is empty");
  });

  it("Given #57 whose Review (2) failed When Retry Review (2) is pressed in the banner Then the work item is retried", async () => {
    // Given
    const failed = twoReviews();
    await open("#work-item/C-57", { ...failed, status: "failed", agents: failed.agents.map((a) => (a.number === 2 && a.station === "review" ? { ...a, status: "failed" as const } : a)) });

    // When
    await settleAfter(() => fireEvent.click(screen.getByRole("button", { name: "Retry Review (2)" })));

    // Then
    expect(posts()).toEqual([["/api/work-items/C-57/retry", undefined]]);
  });

  it("Given a station with one agent When its page shows Then the crumb ends at the station title Build alone and the bar has no link to another agent", async () => {
    // Given
    const item = twoReviews();

    // When
    await open("#work-item/C-57/agent/build/1", item);

    // Then
    expect(screen.getByTestId("crumb-current").textContent).toBe("Build");
    expect(screen.queryByTestId("agent-other")).toBeNull();
  });

  it("Given #work-item/C-57/agent/review/1/back=floor When the page loads Then Review (1) of C-57 opens and the hash stays", async () => {
    // Given
    const item = twoReviews();

    // When
    await open("#work-item/C-57/agent/review/1/back=floor", item);

    // Then
    expect(asked("/api/work-items/C-57/agents/review/1")).toBe(true);
    expect(window.location.hash).toBe("#work-item/C-57/agent/review/1/back=floor");
  });

  it("Given the address #work-item/C-57/agent/review/1 When the page loads Then Review (1) opens and the hash stays", async () => {
    // Given
    const item = twoReviews();

    // When
    await open("#work-item/C-57/agent/review/1", item);

    // Then
    expect(asked("/api/work-items/C-57/agents/review/1")).toBe(true);
    expect(window.location.hash).toBe("#work-item/C-57/agent/review/1");
  });

  it("Given the address #work-item/C-57 When the page loads Then no history entry is added", async () => {
    // Given
    const entries = window.history.length;

    // When
    await open("#work-item/C-57", twoReviews());

    // Then
    expect(window.location.hash).toBe("#work-item/C-57");
    expect(window.history.length).toBe(entries + 1);
  });

  it("Given a draft typed in Review (1)'s chat When the person goes to Review (2) and back Then the draft is still in Review (1)'s box", async () => {
    // Given
    const both: Item = { ...twoReviews(1), agents: twoReviews(1).agents.map((a) => (a.station === "review" ? { ...a, status: "waiting" as const, entries: [question("Which?")] } : a)) };
    await open("#work-item/C-57/agent/review/1", both);
    type("half a thought");

    // When
    window.location.hash = "#work-item/C-57/agent/review/2";
    await settle();
    expect(composer().value).toBe("");
    window.location.hash = "#work-item/C-57/agent/review/1";
    await settle();

    // Then
    expect(composer().value).toBe("half a thought");
  });

  it("Given Review (1) waiting on the person When its page opens Then the reply box has focus", async () => {
    // Given
    const item = twoReviews(1);

    // When
    await open("#work-item/C-57/agent/review/1", item);

    // Then
    expect(document.activeElement).toBe(composer());
  });

  it("Given Review (1)'s chat with an empty draft When Escape is pressed in the reply box Then the work item's overview opens", async () => {
    // Given
    await open("#work-item/C-57/agent/review/1", twoReviews(1));

    // When
    fireEvent.keyDown(composer(), { key: "Escape" });

    // Then
    expect(window.location.hash).toBe("#work-item/C-57");
  });
});

describe("the chat thread", () => {
  it("Given a finished Review thread When opened Then it shows as Review with no Run divider and no header of its own", async () => {
    // Given
    const item: Item = { issue: 118, status: "running", station: "review", agents: [{ station: "review", number: 1, status: "running", entries: [say("Looks fine.")] }] };

    // When
    await open("#work-item/C-118/agent/review/1", item);

    // Then
    expect(screen.queryByRole("heading", { name: "Review agent" })).toBeNull();
    expect(document.querySelector(".run-divider")).toBeNull();
    expect(document.querySelector(".chat-col")!.textContent).not.toMatch(/Run \d/);
    expect(document.querySelector(".chat-col")!.textContent).toContain("Looks fine.");
    expect(screen.getByTestId("breadcrumb").textContent).toMatch(/›Review$/);
  });

  it("Given tool steps with results When the group is opened Then it lists verb, target and result", async () => {
    // Given
    const tools: RunEntryWire = { kind: "tools", tools: [{ name: "Read", arg: "src/a.ts", detail: "", state: "ok" }, { name: "Run", arg: "npm test", detail: "", state: "ok" }] };
    await open("#work-item/C-1/agent/review/1", { issue: 1, status: "running", station: "review", agents: [{ station: "review", number: 1, status: "running", entries: [tools, say("All good.")] }] });

    // When
    fireEvent.click(screen.getByText("Read 1 file, ran 1 command"));

    // Then
    expect([...document.querySelectorAll(".tools-line")].map((l) => l.textContent)).toEqual(["Readsrc/a.tsok", "Runnpm testok"]);
  });

  it("Given event lines for a merge and a sub-issue When shown Then they appear inline in the thread", async () => {
    // Given
    const entries: RunEntryWire[] = [{ kind: "subissue", action: "merged", number: 5, title: "Add rotation", at: iso(T0) }];
    const item: Item = { issue: 1, status: "running", station: "review", agents: [{ station: "review", number: 1, status: "running", entries }] };

    // When
    await open("#work-item/C-1/agent/review/1", item);

    // Then
    expect([...document.querySelectorAll(".event-line")].map((l) => l.textContent)).toEqual(["Merged #5 · Add rotation"]);
  });

  it("Given agent text with HTML and a script link When shown Then it is plain text and the link is not made", async () => {
    // Given
    const text = "<script>alert(1)</script> [click](javascript:alert(1)) [ok](https://example.com/x)";
    const item: Item = { issue: 1, status: "running", station: "review", agents: [{ station: "review", number: 1, status: "running", entries: [say(text)] }] };

    // When
    await open("#work-item/C-1/agent/review/1", item);

    // Then
    expect(document.querySelector("script")).toBeNull();
    const links = [...document.querySelectorAll(".md a")].map((a) => a.getAttribute("href"));
    expect(links).toEqual(["https://example.com/x"]);
    expect(document.querySelector(".md a")!.getAttribute("rel")).toBe("noopener noreferrer");
  });
});

describe("the status row and the message box", () => {
  const one = (agent: Omit<Agent, "station" | "number">, item: Partial<Item> = {}, station = "review"): Item => ({
    issue: 1, status: "running", station, agents: [{ station, number: 1, ...agent }], ...item,
  });
  const spec = "#work-item/C-1/agent/spec/1";
  const review = "#work-item/C-1/agent/review/1";
  const waitingSpec = one({ status: "waiting", entries: [question("**Q1** - Where?")] }, { status: "needs-input" }, "spec");

  it("Given a new run When it starts Then the chip says the agent is thinking", async () => {
    // Given
    const item = one({ status: "running" });

    // When
    await open(review, item);

    // Then
    expect(chip()).toBe("Agent is thinking");
  });

  it("Given an agent running a tool step When shown Then the chip says the agent is working and the reply box is read-only", async () => {
    // Given
    const item = one({ status: "running", entries: [{ kind: "tools", tools: [{ name: "Read", arg: "a.ts", detail: "", state: "running" }] }] });

    // When
    await open(review, item);

    // Then
    expect(chip()).toBe("Agent is working");
    expect(replyClosed()).toBe(true);
  });

  it("Given a running agent When 65 seconds pass Then the status shows the elapsed time", async () => {
    // Given
    await open(review, one({ status: "running", startedAt: T0 }));

    // When
    await act(() => vi.advanceTimersByTimeAsync(65_000));

    // Then
    expect(document.querySelector(".status-meta")!.textContent).toBe("1:05");
  });

  it("Given an agent that asked the person When its turn ended Then the chip says Your turn and the box is open with the agent's name", async () => {
    // Given
    const item: Item = waitingSpec;

    // When
    await open(spec, item);

    // Then
    expect(chip()).toBe("Your turn");
    expect(composer().disabled).toBe(false);
    expect(composer().placeholder).toBe("Message Spec");
  });

  it("Given a work item held on GitHub after its merge agent finished When shown Then the chip says so and the agent's last message has a lime Open PR button that opens a new tab", async () => {
    // Given
    const item = one({ status: "done", entries: [say("I can merge once you approve it on GitHub."), done("I can merge once you approve it on GitHub.")] }, { status: "needs-input", waitingOn: "github", waitingPr: 22 }, "merge");

    // When
    await open("#work-item/C-1/agent/merge/1", item);

    // Then
    expect(chip()).toBe("Waiting for you on GitHub");
    const button = screen.getByRole("link", { name: "Open PR #22" });
    expect(button.getAttribute("href")).toBe("https://github.com/acme/billing-api/pull/22");
    expect(button.getAttribute("target")).toBe("_blank");
    expect(button.getAttribute("rel")).toBe("noopener noreferrer");
    expect(button.className).toContain("need");
  });

  it("Given a failed run When shown Then the chip, the reason and Retry appear and the reply box is read-only, so no reply can be sent", async () => {
    // Given
    const item = one({ status: "failed", entries: [{ kind: "failed", at: iso(T0), text: "I stopped: tests fail" }], failureReason: "I stopped: tests fail" }, { status: "failed" });

    // When
    await open(review, item);

    // Then
    expect(chip()).toBe("The run stopped");
    expect(document.querySelector(".status-meta")!.textContent).toBe("I stopped: tests fail");
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
    expect(replyClosed()).toBe(true);
    expect(posts()).toEqual([]);
  });

  it("Given a failed spawn under a waiting Build When its page shows Then there is no Retry, as only the main line is retried", async () => {
    // Given
    const item: Item = {
      issue: 1, status: "needs-input", station: "build", waitingOnSpawns: 1,
      agents: [
        { station: "build", number: 1, status: "waiting" },
        { station: "review", number: 1, status: "failed", parent: { station: "build", number: 1 }, entries: [{ kind: "failed", at: iso(T0), text: "x" }] },
      ],
    };

    // When
    await open(review, item);

    // Then
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("Given a failed run When pressing Retry Then the work item is retried", async () => {
    // Given
    await open(review, one({ status: "failed", entries: [{ kind: "failed", at: iso(T0), text: "x" }] }, { status: "failed" }));

    // When
    await settleAfter(() => fireEvent.click(screen.getByRole("button", { name: "Retry" })));

    // Then
    expect(posts()).toEqual([["/api/work-items/C-1/retry", undefined]]);
  });

  it("Given a refused Retry When pressed Then the server's reason is shown", async () => {
    // Given
    await open(review, one({ status: "failed", entries: [{ kind: "failed", at: iso(T0), text: "x" }] }, { status: "failed" }), {
      "POST /api/work-items/C-1/retry": { status: 409, body: { error: "all 3 working slots are in use" } },
    });

    // When
    await settleAfter(() => fireEvent.click(screen.getByRole("button", { name: "Retry" })));

    // Then
    expect(screen.getByRole("alert").textContent).toBe("all 3 working slots are in use");
  });

  it("Given a finished agent whose work item moved on When its chat opens Then the chip says Finished and the reply box is read-only", async () => {
    // Given
    const item: Item = { issue: 1, status: "running", station: "merge", agents: [{ station: "review", number: 1, status: "done", endedAt: T0, entries: [done("Approved.")] }, { station: "merge", number: 1, status: "running" }] };

    // When
    await open(review, item);

    // Then
    expect(chip()).toBe("Finished");
    expect(replyClosed()).toBe(true);
  });

  it("Given a done work item When its last agent is open Then the chip says Work item done", async () => {
    // Given
    const item = one({ status: "done", endedAt: T0, entries: [done("Merged.")] }, { status: "done" }, "merge");

    // When
    await open("#work-item/C-1/agent/merge/1", item);

    // Then
    expect(chip()).toBe("Work item done");
  });

  it("Given Enter and Shift+Enter in the box When writing Then only Enter sends, as a POST of the text to the agent's reply endpoint", async () => {
    // Given
    await open(spec, waitingSpec);
    type("line one");

    // When
    fireEvent.keyDown(composer(), { key: "Enter", shiftKey: true });
    expect(posts()).toEqual([]);
    await settleAfter(() => fireEvent.keyDown(composer(), { key: "Enter" }));

    // Then
    expect(posts()).toEqual([["/api/work-items/C-1/agents/spec/1/reply", JSON.stringify({ text: "line one" })]]);
  });

  it("Given a sent reply When the agent's turn has not shown yet Then the chip says Sent and the bubble shows", async () => {
    // Given
    await open(spec, waitingSpec);
    type("accept all");

    // When
    await settleAfter(() => fireEvent.keyDown(composer(), { key: "Enter" }));

    // Then
    expect(chip()).toBe("Sent");
    expect(screen.getByText("accept all", { selector: ".chat-user-text" })).toBeTruthy();
    expect(composer().disabled).toBe(false);
  });

  it("Given a reply the server refuses with 409 When sending Then the text returns to the box with the not-waiting message", async () => {
    // Given
    const refused: Answer = { status: 409 };
    await open(spec, waitingSpec, { "POST /api/work-items/C-1/agents/spec/1/reply": refused });
    type("hello");

    // When
    await settleAfter(() => fireEvent.keyDown(composer(), { key: "Enter" }));

    // Then
    await waitFor(() => expect(composer().value).toBe("hello"));
    expect(screen.getByRole("alert").textContent).toBe("Not sent: the agent is not waiting for a reply.");
  });
});

describe("a chat hidden and shown again", () => {
  beforeEach(() => showPage());

  // The work item streams the chat opens, which a test opens and feeds by hand.
  function itemStreams() {
    const opened: Stream[] = [];
    const factory: StreamFactory = (url) => {
      const stream: Stream = { onopen: null, onmessage: null, onerror: null, close: () => {} };
      if (url.endsWith("/events")) opened.push(stream);
      return stream;
    };
    const latest = () => opened.at(-1)!;
    return {
      factory,
      count: () => opened.length,
      open: () => act(() => latest().onopen?.(new Event("open"))),
      send: (event: WorkItemEventWire) => act(() => latest().onmessage?.(new MessageEvent("message", { data: JSON.stringify(event) }))),
    };
  }
  const messages = () => [...document.querySelectorAll(".ch-msg:not(.ch-msg-person) .ch-text")].map((message) => message.textContent);
  const building = (texts: string[]): Item => ({
    issue: 118, status: "running", station: "build", agents: [{ station: "build", number: 1, status: "running", entries: texts.map(say) }],
  });
  const answerOf = (texts: string[]): Answer => ({ status: 200, body: { ...detailOf(building(texts)), seq: texts.length } });

  it("Given a chat hidden while three entries came in When it is shown and the new stream sends the last again Then each shows once in order", async () => {
    // Given
    const streams = itemStreams();
    let answer = answerOf(["Reading the export."]);
    await open("#work-item/C-118/agent=build-1", building(["Reading the export."]), { "GET /api/work-items/C-118": () => answer }, streams.factory);
    streams.open();
    await settle();
    act(() => hidePage());
    await settle();
    answer = answerOf(["Reading the export.", "Found the rounding.", "Fixed it.", "Tests pass."]);

    // When
    act(() => showPage());
    streams.open();
    await settle();
    streams.send({ type: "entry", seq: 4, entry: say("Tests pass.") });
    await settle();

    // Then
    expect([streams.count(), messages()]).toEqual([2, ["Reading the export.", "Found the rounding.", "Fixed it.", "Tests pass."]]);
  });

  it("Given a chat whose stream ended failed When it is hidden, retried elsewhere and shown Then it shows the retry's entries and streams again", async () => {
    // Given
    const streams = itemStreams();
    const failed: Item = { issue: 118, status: "failed", station: "build", agents: [{ station: "build", number: 1, status: "failed", entries: [say("Reading the export.")] }] };
    let answer = answerOf(["Reading the export."]);
    await open("#work-item/C-118/agent=build-1", building(["Reading the export."]), { "GET /api/work-items/C-118": () => answer }, streams.factory);
    streams.open();
    await settle();
    answer = { status: 200, body: { ...detailOf(failed), seq: 2 } };
    streams.send({ type: "status", seq: 2, status: "failed" });
    await settle();
    act(() => hidePage());
    const retried: Item = { ...failed, status: "needs-input", agents: [{ station: "build", number: 1, status: "waiting", entries: [say("Reading the export."), say("Which rounding?")] }] };
    answer = { status: 200, body: { ...detailOf(retried), seq: 4 } };

    // When
    act(() => showPage());
    await settle();

    // Then
    expect([streams.count(), messages()]).toEqual([2, ["Reading the export.", "Which rounding?"]]);
  });

  it("Given a failed chat hidden and retried elsewhere When the first ask on return gets a 503 and the next poll an answer Then the question shows once and it streams again", async () => {
    // Given
    const streams = itemStreams();
    const failed: Item = { issue: 118, status: "failed", station: "build", agents: [{ station: "build", number: 1, status: "failed", entries: [say("Reading the export.")] }] };
    let answer = answerOf(["Reading the export."]);
    await open("#work-item/C-118/agent=build-1", building(["Reading the export."]), { "GET /api/work-items/C-118": () => answer }, streams.factory);
    streams.open();
    await settle();
    answer = { status: 200, body: { ...detailOf(failed), seq: 2 } };
    streams.send({ type: "status", seq: 2, status: "failed" });
    await settle();
    act(() => hidePage());
    const retried: Item = { ...failed, status: "needs-input", agents: [{ station: "build", number: 1, status: "waiting", entries: [say("Reading the export."), say("Which rounding?")] }] };
    answer = { status: 503 };

    // When
    act(() => showPage());
    await settle();
    answer = { status: 200, body: { ...detailOf(retried), seq: 4 } };
    await act(() => vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS));
    await settle();

    // Then
    expect([streams.count(), messages()]).toEqual([2, ["Reading the export.", "Which rounding?"]]);
  });

  it("Given a failed chat whose ask on an earlier return is held When the next return gets a 503 and the held failed answer comes before the poll Then the question shows once and it streams again", async () => {
    // Given
    const streams = itemStreams();
    const failed: Item = { issue: 118, status: "failed", station: "build", agents: [{ station: "build", number: 1, status: "failed", entries: [say("Reading the export.")] }] };
    let answer: () => Answer | Promise<Answer> = () => answerOf(["Reading the export."]);
    await open("#work-item/C-118/agent=build-1", building(["Reading the export."]), { "GET /api/work-items/C-118": () => answer() }, streams.factory);
    streams.open();
    await settle();
    answer = () => ({ status: 200, body: { ...detailOf(failed), seq: 2 } });
    streams.send({ type: "status", seq: 2, status: "failed" });
    await settle();
    act(() => hidePage());
    let release!: () => void;
    answer = () => new Promise<Answer>((resolve) => (release = () => resolve({ status: 200, body: { ...detailOf(failed), seq: 2 } })));
    act(() => showPage());
    await settle();
    act(() => hidePage());
    const retried: Item = { ...failed, status: "needs-input", agents: [{ station: "build", number: 1, status: "waiting", entries: [say("Reading the export."), say("Which rounding?")] }] };
    const held = release;
    answer = () => ({ status: 503 });

    // When
    act(() => showPage());
    await settle();
    act(() => held());
    await settle();
    answer = () => ({ status: 200, body: { ...detailOf(retried), seq: 4 } });
    await act(() => vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS));
    await settle();

    // Then
    expect([streams.count(), messages()]).toEqual([2, ["Reading the export.", "Which rounding?"]]);
  });

  it("Given a waiting chat whose stream ends on a failure after a missed change When the catch-up answer shows it running again after a retry Then it streams again", async () => {
    // Given
    const streams = itemStreams();
    const waiting: Item = { issue: 118, status: "needs-input", station: "build", agents: [{ station: "build", number: 1, status: "waiting", entries: [say("Which rounding?")] }] };
    let answer: Answer = { status: 200, body: { ...detailOf(waiting), seq: 2 } };
    await open("#work-item/C-118/agent=build-1", waiting, { "GET /api/work-items/C-118": () => answer }, streams.factory);
    streams.open();
    await settle();
    const retried: Item = { ...waiting, status: "running", agents: [{ station: "build", number: 1, status: "running", entries: [say("Which rounding?"), say("Rounding half up.")] }] };
    answer = { status: 200, body: { ...detailOf(retried), seq: 6 } };

    // When
    streams.send({ type: "status", seq: 4, status: "failed" });
    await settle();

    // Then
    expect([streams.count(), messages()]).toEqual([2, ["Which rounding?", "Rounding half up."]]);
  });

  it("Given a chat whose first answer has not come When it is hidden and shown and both streams send entries Then each shows once in order", async () => {
    // Given
    const streams = itemStreams();
    const held: ((answer: Answer) => void)[] = [];
    const texts = ["Reading the export.", "Found the rounding.", "Fixed it."];
    await open("#work-item/C-118/agent=build-1", building(texts), {
      "GET /api/work-items/C-118": () => new Promise<Answer>((resolve) => held.push(resolve)),
    }, streams.factory);
    streams.open();
    streams.send({ type: "entry", seq: 2, entry: say("Found the rounding.") });

    // When
    act(() => hidePage());
    act(() => showPage());
    streams.open();
    streams.send({ type: "entry", seq: 2, entry: say("Found the rounding.") });
    streams.send({ type: "entry", seq: 3, entry: say("Fixed it.") });
    act(() => held.forEach((resolve) => resolve(answerOf(texts.slice(0, 2)))));
    await settle();

    // Then
    expect([streams.count(), messages()]).toEqual([2, texts]);
  });
});
