import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentResult, Api } from "../api";
import { POLL_INTERVAL_MS } from "../lib/useAnswer";
import type { StationInfo, StationView, WorkItem } from "../issueTypes";
import type { RunEntryWire, RunWire } from "../types";
import { ChatView } from "./ChatView";

const SESSION = "11111111-2222-3333-4444-555555555555";
const START = "2026-01-01T10:00:00Z";
const ASKED: RunEntryWire = { kind: "question", text: "Which layout?", at: START };

// GET .../agents/{station}/{number} as the server answers it: the run with every entry added so far.
class FakeAgent {
  entries: RunEntryWire[];
  found = true;
  constructor(
    entries: RunEntryWire[],
    private run: Partial<RunWire> = {},
  ) {
    this.entries = [...entries];
  }
  readonly api = {
    getAgent: async (): Promise<AgentResult> =>
      this.found ? { kind: "ok", run: { startedAt: START, elapsedSeconds: 0, provider: "claude", ...this.run, entries: [...this.entries] } } : { kind: "not-found" },
    retryItem: async () => ({ ok: true }),
  } as unknown as Api;
  // Adds the entry and lets the next poll take it.
  async add(...entries: RunEntryWire[]) {
    this.entries.push(...entries);
    await act(() => vi.advanceTimersByTimeAsync(POLL_INTERVAL_MS));
  }
}

const ticket: WorkItem = {
  id: "t1", number: 42, ref: "C-42", links: [], title: "Persist layouts", repo: "acme/layout-studio", route: ["spec"], currentStation: "spec", currentTitle: "Spec",
  open: "spec", status: "needs-input", since: 0, stations: {}, agents: [], pullRequests: [], subIssues: [], waitingOn: "person",
};
const spec: StationInfo = { name: "spec", title: "Spec", agent: true };
const waiting: StationView = { state: "waiting", session: SESSION, runs: 1 };
const running: StationView = { state: "running", session: SESSION, runs: 1 };

// The entries an agent in each state has: a waiting one asked the person, a running one has said nothing yet.
const ENTRIES_BY_STATE: Record<string, RunEntryWire[]> = {
  waiting: [ASKED],
  running: [],
  done: [{ kind: "message", text: "All done." }, { kind: "done", at: START, text: "All done.", next: "end" }],
  failed: [{ kind: "failed", at: START, text: "npm test exited with code 1" }],
};

interface Options {
  draft?: string;
  view?: StationView | undefined;
  fetcher?: typeof fetch;
  ticket?: WorkItem;
  entries?: RunEntryWire[];
  run?: Partial<RunWire>;
}

async function mount(options: Options = {}) {
  const { draft = "", fetcher = vi.fn() as unknown as typeof fetch, ticket: shown = ticket } = options;
  const view = "view" in options ? options.view : waiting;
  const agent = new FakeAgent(options.entries ?? ENTRIES_BY_STATE[view?.state ?? "running"] ?? [], options.run);
  vi.stubGlobal("fetch", fetcher);
  const onDraft = vi.fn();
  function Host() {
    const [text, setText] = useState(draft);
    return (
      <ChatView
        workItem={shown}
        station={spec}
        agent={1}
        view={view}
        stationTitle={(n) => n}
        draft={text}
        onDraft={(next) => {
          onDraft(next);
          setText(next);
        }}
        api={agent.api}
      />
    );
  }
  render(<Host />);
  await act(async () => undefined);
  return { agent, onDraft };
}

const composer = () => screen.getByLabelText("Reply") as HTMLTextAreaElement;
const pressEnter = () => fireEvent.keyDown(composer(), { key: "Enter" });
const clickSend = () => fireEvent.click(screen.getByRole("button", { name: "Send" }));
const error = () => document.querySelector(".chat-error")?.textContent;
const bubbles = () => Array.from(document.querySelectorAll(".chat-user-text")).map((b) => b.textContent);

function deferredFetch() {
  let finish: (response: Response) => void = () => undefined;
  const fetcher = vi.fn(() => new Promise<Response>((resolve) => (finish = resolve))) as unknown as typeof fetch;
  return { fetcher, finish: (status: number) => act(async () => finish(new Response(null, { status }))) };
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"], shouldAdvanceTime: true });
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("ChatView sending a reply", () => {
  it("Given a reply the server refuses and an empty composer When the send fails Then the text is back in the composer, the pending message is gone and the error shows", async () => {
    // Given
    const pending = deferredFetch();
    const { onDraft } = await mount({ draft: "please retry", fetcher: pending.fetcher });
    clickSend();
    await waitFor(() => expect(bubbles()).toEqual(["please retry"]));
    expect(composer().value).toBe("");

    // When
    await pending.finish(409);

    // Then
    await waitFor(() => expect(composer().value).toBe("please retry"));
    expect(onDraft).toHaveBeenLastCalledWith("please retry");
    expect(bubbles()).toEqual([]);
    expect(error()).toBe("The agent is busy or the session has ended.");
  });

  it("Given new text typed while the send was in flight When the send fails Then the new text stays and the old one is not put back", async () => {
    // Given
    const pending = deferredFetch();
    const { onDraft } = await mount({ draft: "first try", fetcher: pending.fetcher });
    clickSend();
    fireEvent.change(composer(), { target: { value: "something else" } });
    onDraft.mockClear();

    // When
    await pending.finish(500);

    // Then
    await waitFor(() => expect(error()).toBe("Couldn't send. Try again."));
    expect(onDraft).not.toHaveBeenCalled();
    expect(composer().value).toBe("something else");
  });

  it("Given a reply the server accepts When it is sent Then the text goes to the session's reply path and the composer is cleared", async () => {
    // Given
    const fetcher = vi.fn(async () => new Response(null, { status: 200 })) as unknown as typeof fetch;
    await mount({ draft: "  looks good  ", fetcher });

    // When
    pressEnter();

    // Then
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(1));
    const [path, init] = vi.mocked(fetcher).mock.calls[0]!;
    expect(path).toBe(`/api/chat/${SESSION}/reply`);
    expect(JSON.parse(init!.body as string)).toEqual({ text: "looks good" });
    expect(composer().value).toBe("");
    expect(error()).toBeUndefined();
  });

  it("Given the page of a finished agent whose work item moved on When the person sends a message Then the composer takes it and it goes to that agent's session", async () => {
    // Given
    const fetcher = vi.fn(async () => new Response(null, { status: 202 })) as unknown as typeof fetch;
    const movedOn: WorkItem = { ...ticket, currentStation: "build", currentTitle: "Build", status: "running", waitingOn: undefined };
    await mount({ draft: "Why did you ask for changes?", fetcher, view: { state: "done", session: SESSION, runs: 1 }, ticket: movedOn });
    expect(composer().disabled).toBe(false);

    // When
    clickSend();

    // Then
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(1));
    expect(vi.mocked(fetcher).mock.calls[0]![0]).toBe(`/api/chat/${SESSION}/reply`);
  });

  it.each([
    ["empty", ""],
    ["whitespace-only", "   \n "],
  ])("Given a %s draft When the person presses Enter or clicks send Then no request goes out and the draft stays", async (_name, draft) => {
    // Given
    const fetcher = vi.fn() as unknown as typeof fetch;
    const { onDraft } = await mount({ draft, fetcher });

    // When
    pressEnter();
    clickSend();

    // Then
    expect(fetcher).not.toHaveBeenCalled();
    expect(onDraft).not.toHaveBeenCalled();
    expect(composer().value).toBe(draft);
  });

  it("Given a running agent and a draft When the person presses Enter Then the reply is sent and the composer is cleared", async () => {
    // Given
    const fetcher = vi.fn(async () => new Response(null, { status: 202 })) as unknown as typeof fetch;
    await mount({ draft: "hello", view: running, fetcher });
    expect(composer().disabled).toBe(false);

    // When
    pressEnter();

    // Then
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(1));
    expect(composer().value).toBe("");
  });

  it("Given a running agent When the person sends a message Then it shows at once as a queued bubble and the status is not Sent", async () => {
    // Given
    const fetcher = vi.fn(async () => new Response(null, { status: 202 })) as unknown as typeof fetch;
    await mount({ draft: "hello", view: running, fetcher });

    // When
    pressEnter();

    // Then
    await waitFor(() => expect(document.querySelector(".chat-queued-text")?.textContent).toBe("hello"));
    expect(document.querySelector(".chat-user-text")).toBeNull();
    expect(document.body.textContent).not.toContain("Sent");
  });

  it("Given a station with no session When a reply is sent Then no request goes out, the error says there is no session and the text comes back", async () => {
    // Given
    const fetcher = vi.fn() as unknown as typeof fetch;
    await mount({ draft: "hello", view: undefined, fetcher });

    // When
    pressEnter();

    // Then
    await waitFor(() => expect(error()).toBe("This item has no session to reply to."));
    expect(fetcher).not.toHaveBeenCalled();
    expect(composer().value).toBe("hello");
  });
});

describe("ChatView composer", () => {
  const BUSY = "Write anytime · the agent reads it after this reply";
  const failed: StationView = { state: "failed", session: SESSION, runs: 1 };
  const finished: StationView = { state: "done", session: SESSION, runs: 1 };

  it.each([
    ["running", running, BUSY],
    ["waiting", waiting, "Message Spec"],
    ["finished", finished, "Message Spec"],
    ["failed", failed, "Message Spec"],
  ])("Given a %s agent When the chat is shown Then the composer is enabled with the matching placeholder", async (_name, view, placeholder) => {
    // Given / When
    await mount({ view });

    // Then
    expect(composer().disabled).toBe(false);
    expect(composer().placeholder).toBe(placeholder);
    expect(screen.queryByPlaceholderText("The agent will hand back when it needs you")).toBeNull();
  });

  it("Given an agent writing its reply When the chat is shown Then the composer is enabled with the write-anytime placeholder", async () => {
    // Given / When
    await mount({ entries: [] });

    // Then
    expect(composer().disabled).toBe(false);
    expect(composer().placeholder).toBe(BUSY);
  });

  it("Given a waiting agent with no queued events When rendered Then no queued styling shows", async () => {
    // Given / When
    await mount({ view: waiting });

    // Then
    expect(document.querySelector(".chat-queued")).toBeNull();
  });
});

describe("ChatView transcript", () => {
  it("Given a finished tool group When it is toggled twice Then it is expanded and then collapsed again", async () => {
    // Given
    await mount({ entries: [{ kind: "tools", tools: [{ name: "Read", arg: "a.ts", detail: "", state: "ok" }] }, ASKED] });
    const head = screen.getByRole("button", { name: /Read 1 file/ });
    expect(head.getAttribute("aria-expanded")).toBe("false");

    // When
    fireEvent.click(head);
    const afterFirst = head.getAttribute("aria-expanded");
    fireEvent.click(head);

    // Then
    expect(afterFirst).toBe("true");
    expect(head.getAttribute("aria-expanded")).toBe("false");
  });

  it("Given a run of two messages When rendered Then no Run divider is drawn and both messages show", async () => {
    // Given / When
    await mount({ entries: [{ kind: "message", text: "First pass" }, { kind: "message", text: "Second pass" }] });

    // Then
    const shown = document.querySelector(".chat-col")?.textContent ?? "";
    expect(document.querySelector(".run-divider")).toBeNull();
    expect(shown).not.toMatch(/Run \d/);
    expect(shown).toContain("First pass");
    expect(shown).toContain("Second pass");
  });

  it("Given a thread whose first event is a handoff from fix When rendered Then it opens with a box headed Handoff from fix and its time", async () => {
    // Given
    const at = new Date(2026, 0, 1, 12, 50).toISOString();

    // When
    await mount({
      entries: [
        { kind: "handoff", from: "fix", at, text: "Made both changes and pushed them.", outcome: "done", earlier: ["Review (1): asked for 2 changes"] },
        { kind: "message", text: "Looking again" },
      ],
    });

    // Then
    const box = screen.getByTestId("handoff-box");
    expect(document.querySelector(".chat-col")?.firstElementChild).toBe(box);
    expect(box.querySelector(".handoff-label")?.textContent).toBe("Handoff from fix · 12:50");
    expect(box.textContent).toContain("Made both changes and pushed them.");
    expect(box.textContent).toContain("Outcome: done");
    expect(box.textContent).toContain("Review (1): asked for 2 changes");
  });

  it("Given a thread with no handoff When rendered Then there is no handoff box", async () => {
    // Given / When
    await mount({ entries: [{ kind: "message", text: "Hello" }] });

    // Then
    expect(screen.queryByTestId("handoff-box")).toBeNull();
  });

  it("Given a chat When a run on codex with a model is shown Then the thread names Codex and the model where the run starts", async () => {
    // Given / When
    await mount({ run: { provider: "codex", model: "gpt-5-codex" } });

    // Then
    expect(screen.getByTestId("chat-run-provider").textContent).toBe("Codex · gpt-5-codex");
  });

  it("Given a chat When a run on claude is shown Then the thread names no provider", async () => {
    // Given / When
    await mount({ run: { provider: "claude", model: "sonnet" } });

    // Then
    expect(screen.queryByTestId("chat-run-provider")).toBeNull();
    expect(screen.queryByText(/Codex/)).toBeNull();
  });

  it("Given a chat When the person's reply arrives Then it shows as the person's own with no Agent label", async () => {
    // Given
    const { agent } = await mount();

    // When
    await agent.add({ kind: "reply", text: "Please retry", at: START });

    // Then
    expect(bubbles()).toEqual(["Please retry"]);
    expect(screen.queryByTestId("chat-service-label")).toBeNull();
  });

  it("Given no text was streamed When the stored text arrives Then it shows at once and the turn is handed over without a hold", async () => {
    // Given
    const { agent } = await mount({ entries: [{ kind: "reply", text: "go", at: START }] });

    // When
    await agent.add({ kind: "question", text: "Rivers carry water down to the sea.", at: START });

    // Then
    expect(document.querySelector(".status-row .chip")?.textContent).toContain("Your turn");
    expect(document.querySelectorAll(".tok.still").length).toBeGreaterThan(0);
    expect(document.querySelectorAll(".tok:not(.still)")).toHaveLength(0);
  });
});

describe("ChatView polling", () => {
  it("Given an open chat When the agent endpoint serves a new entry Then it shows in the chat without a reload", async () => {
    // Given
    const { agent } = await mount({ view: running, entries: [{ kind: "message", text: "Reading the spec." }] });

    // When
    await agent.add({ kind: "message", text: "Found the layout store." });

    // Then
    const shown = document.querySelector(".chat-col")?.textContent ?? "";
    expect(shown).toContain("Reading the spec.");
    expect(shown).toContain("Found the layout store.");
  });

  it("Given an agent the server does not know When the chat opens Then the not-found state shows instead of an empty chat", async () => {
    // Given
    const agent = new FakeAgent([]);
    agent.found = false;

    // When
    render(<ChatView workItem={ticket} station={spec} agent={3} view={undefined} stationTitle={(n) => n} draft="" onDraft={() => undefined} api={agent.api} />);
    await act(async () => undefined);

    // Then
    expect(screen.getByTestId("work-item-not-found")).toBeTruthy();
    expect(screen.queryByRole("log")).toBeNull();
  });
});

describe("ChatView waiting pull request", () => {
  const github: WorkItem = { ...ticket, waitingOn: "github", waitingPr: 7 };
  const agentSays = (agent: FakeAgent) => agent.add({ kind: "message", text: "I opened it." });
  const prLink = () => screen.queryByRole("link", { name: "Open PR #7" });

  it("Given a ticket waiting on a PR When the agent has spoken Then its last message has an Open PR button to that pull request", async () => {
    // Given
    const { agent } = await mount({ ticket: github, entries: [] });

    // When
    await agentSays(agent);

    // Then
    expect(prLink()?.getAttribute("href")).toBe("https://github.com/acme/layout-studio/pull/7");
  });

  it("Given a ticket waiting on a PR in a repo with no valid address When the agent has spoken Then no Open PR button is shown", async () => {
    // Given
    const { agent } = await mount({ ticket: { ...github, repo: "not a repo" }, entries: [] });

    // When
    await agentSays(agent);

    // Then
    expect(document.querySelector(".chat-agent")).not.toBeNull();
    expect(prLink()).toBeNull();
  });
});

describe("ChatView jump pill", () => {
  const pill = () => screen.getByRole("button", { name: "Jump to latest ↓" });

  async function scrolledAway() {
    const { agent } = await mount();
    const box = screen.getByRole("log");
    Object.defineProperty(box, "scrollHeight", { configurable: true, value: 1000 });
    Object.defineProperty(box, "clientHeight", { configurable: true, value: 100 });
    box.scrollTop = 0;
    fireEvent.wheel(box, { deltaY: -50 });
    return { agent, box };
  }

  it("Given the transcript at the latest entry When it is shown Then the jump pill is hidden and not focusable", async () => {
    // Given / When
    await mount();

    // Then
    expect(pill().classList.contains("show")).toBe(false);
    expect(pill().tabIndex).toBe(-1);
  });

  it("Given the reader scrolled away from the latest entry When new content arrives Then the jump pill is shown and focusable", async () => {
    // Given
    const { agent } = await scrolledAway();

    // When
    await agent.add({ kind: "message", text: "More news." });

    // Then
    expect(pill().classList.contains("show")).toBe(true);
    expect(pill().tabIndex).toBe(0);
  });

  it("Given the jump pill is shown When it is clicked Then the transcript scrolls to the latest entry and the pill hides", async () => {
    // Given
    const { agent, box } = await scrolledAway();
    await agent.add({ kind: "message", text: "More news." });

    // When
    fireEvent.click(pill());

    // Then
    expect(pill().classList.contains("show")).toBe(false);
    expect(pill().tabIndex).toBe(-1);
    await waitFor(() => expect(box.scrollTop).toBe(900), { timeout: 5000 });
  });
});
