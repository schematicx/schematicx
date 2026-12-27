import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, test, vi } from "vitest";
import { followFactory, openFeed, useFeed, type EventStream, type Follow, type Probe, type Stream } from "./feed";
import type { WorkItemsResponse, WorkItemWire } from "../types";
import { settle } from "../test/settle";
import { hidePage, showPage } from "../test/visibility";

function fakeStream() {
  const stream = { onopen: null, onmessage: null, onerror: null, closes: 0, close: () => (stream.closes += 1) };
  return stream as Stream & { closes: number };
}

describe("openFeed", () => {
  test("Given a stopped feed When it is stopped again Then the stream is closed only once", () => {
    // Given
    const stream = fakeStream();
    const stop = openFeed("/events", { onMessage: () => {} }, () => stream);
    stop();

    // When
    stop();

    // Then
    expect(stream.closes).toBe(1);
  });

  test("Given a stopped feed When the stream errors afterwards Then the handlers hear nothing", () => {
    // Given
    const stream = fakeStream();
    const errors: number[] = [];
    const onError = () => errors.push(1);
    openFeed("/events", { onMessage: () => {}, onError }, () => stream)();

    // When
    stream.onerror?.(new Event("error"));

    // Then
    expect(errors).toHaveLength(0);
  });
});

class FakeEventStream implements EventStream {
  readyState = 1;
  closed = false;
  private listeners = new Map<string, ((event: { data?: string }) => void)[]>();
  constructor(readonly url: string) {}
  addEventListener(type: string, listener: (event: { data?: string }) => void) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener]);
  }
  close() {
    this.closed = true;
    this.readyState = 2;
  }
  emit(type: string, data?: unknown) {
    act(() => this.listeners.get(type)?.forEach((l) => l(data === undefined ? {} : { data: JSON.stringify(data) })));
  }
}

const item = (title: string): WorkItemWire => ({
  id: "w-1",
  issue: 1,
  title,
  repo: "o/r",
  factory: "core",
  station: "build",
  status: "running",
  startedAt: "2026-12-01T09:00:00Z",
});
const snapshot = (title: string): WorkItemsResponse => ({ items: [item(title)], repos: ["o/r"], factoryLabel: "factory:core", triggerLabel: "ready", github: { ok: true } });

let streams: FakeEventStream[];
const open = (url: string) => {
  const stream = new FakeEventStream(url);
  streams.push(stream);
  return stream;
};
const respond = (status: number, body?: unknown) => Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }));

// A probe that answers every path with `answer` and records the paths it was asked for.
function probing(answer: (path: string) => Promise<Response>) {
  const served: string[] = [];
  const probe: Probe = (path) => {
    served.push(path);
    return answer(path);
  };
  const follow: Follow = (key, events, hidden, listed) => followFactory(key, open, probe, events, hidden, listed);
  return { follow, served };
}
const unasked = () => probing(() => Promise.reject(new Error("not expected"))).follow;

beforeEach(() => {
  streams = [];
  vi.useFakeTimers();
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  showPage();
});

describe("useFeed", () => {
  it("Given the work items stream When a work-items event arrives Then the snapshot is the latest one", () => {
    // Given
    const follow = unasked();
    const { result } = renderHook(() => useFeed("core", follow));

    // When
    streams[0]?.emit("work-items", snapshot("first"));
    streams[0]?.emit("work-items", snapshot("second"));

    // Then
    expect(streams[0]?.url).toBe("/api/work-items/stream?factory=core");
    expect(result.current.snapshot?.items[0]?.title).toBe("second");
  });

  it("Given a stream that goes silent When the poll interval passes Then the work items are read from /api/work-items", async () => {
    // Given
    const { follow, served } = probing(() => respond(200, snapshot("polled")));
    const { result } = renderHook(() => useFeed("core", follow));

    // When
    await settle(() => vi.advanceTimersByTime(9000));

    // Then
    expect(served).toContain("/api/work-items?factory=core");
    expect(result.current.snapshot?.items[0]?.title).toBe("polled");
  });

  it("Given a stream that keeps sending pings When time passes Then /api/work-items is never polled", async () => {
    // Given
    const { follow, served } = probing(() => respond(200, snapshot("polled")));
    renderHook(() => useFeed("core", follow));

    // When
    for (let i = 0; i < 6; i++) {
      streams[0]?.emit("ping", {});
      await settle(() => vi.advanceTimersByTime(3000));
    }

    // Then
    expect(served).toEqual([]);
  });

  it("Given a silent stream and a session that expired When polling Then the page reads as signed out", async () => {
    // Given
    const { follow } = probing(() => respond(401));
    const { result } = renderHook(() => useFeed("core", follow));

    // When
    await settle(() => vi.advanceTimersByTime(9000));

    // Then
    expect(result.current.signedOut).toBe(true);
  });

  it("Given a stream that closed When the retry finds the session still valid Then the stream is opened again", async () => {
    // Given
    const { follow, served } = probing(() => respond(200, snapshot("x")));
    renderHook(() => useFeed("core", follow));
    streams[0]!.readyState = 2;
    streams[0]?.emit("error");

    // When
    await settle(() => vi.advanceTimersByTime(3100));

    // Then
    expect(served).toContain("/api/work-items?factory=core");
    expect(streams).toHaveLength(2);
  });

  it("Given a stream quiet for less than 6 seconds When the first poll tick fires Then /api/work-items is not fetched", async () => {
    // Given
    const { follow, served } = probing(() => respond(200, snapshot("polled")));
    renderHook(() => useFeed("core", follow));

    // When
    await settle(() => vi.advanceTimersByTime(3000));

    // Then
    expect(served).toEqual([]);
  });

  it("Given a stream quiet for 6 seconds When the next poll tick fires Then /api/work-items is fetched", async () => {
    // Given
    const { follow, served } = probing(() => respond(200, snapshot("polled")));
    renderHook(() => useFeed("core", follow));

    // When
    await settle(() => vi.advanceTimersByTime(6000));

    // Then
    expect(served).toEqual(["/api/work-items?factory=core"]);
  });

  it("Given a feed with a snapshot and a quiet stream When the poll returns 401 Then signedOut is true and the snapshot is kept", async () => {
    // Given
    const { follow } = probing(() => respond(401));
    const { result } = renderHook(() => useFeed("core", follow));
    streams[0]?.emit("work-items", snapshot("kept"));

    // When
    await settle(() => vi.advanceTimersByTime(9000));

    // Then
    expect(result.current.signedOut).toBe(true);
    expect(result.current.snapshot?.items[0]?.title).toBe("kept");
  });

  it("Given a feed with a snapshot and a quiet stream When the poll returns 500 Then the feed is unchanged", async () => {
    // Given
    const { follow } = probing(() => respond(500));
    const { result } = renderHook(() => useFeed("core", follow));
    streams[0]?.emit("work-items", snapshot("kept"));

    // When
    await settle(() => vi.advanceTimersByTime(9000));

    // Then
    expect(result.current).toEqual({ snapshot: snapshot("kept"), signedOut: false, offline: false });
  });

  it("Given a list that came before the page was hidden and shown again When the quiet stream's poll returns 500 Then the feed is unchanged", async () => {
    // Given a list from the stream, then the page hidden and shown, which opens a new stream that stays quiet
    const { follow } = probing(() => respond(500));
    const { result } = renderHook(() => useFeed("core", follow));
    streams[0]?.emit("work-items", snapshot("kept"));
    act(() => hidePage());
    act(() => showPage());

    // When the poll is refused
    await settle(() => vi.advanceTimersByTime(9000));

    // Then the list stays and the feed is not offline
    expect(result.current).toEqual({ snapshot: snapshot("kept"), signedOut: false, offline: false });
  });

  it("Given a quiet stream that sent no list When the poll returns 500 Then the feed is offline", async () => {
    // Given a stream that opened but sent no list
    const { follow } = probing(() => respond(500));
    const { result } = renderHook(() => useFeed("core", follow));

    // When the poll is refused
    await settle(() => vi.advanceTimersByTime(6000));

    // Then the feed is offline with no snapshot
    expect(result.current).toEqual({ snapshot: null, signedOut: false, offline: true });
  });

  it("Given an offline feed with no list When a later poll returns a snapshot Then it shows the snapshot and is online", async () => {
    // Given a feed whose first poll was refused
    const answers = [() => respond(500), () => respond(200, snapshot("fresh"))];
    const { follow } = probing(() => (answers.length > 1 ? answers.shift()!() : answers[0]!()));
    const { result } = renderHook(() => useFeed("core", follow));
    await settle(() => vi.advanceTimersByTime(6000));
    expect(result.current.offline).toBe(true);

    // When the next poll answers
    await settle(() => vi.advanceTimersByTime(3000));

    // Then the snapshot shows and the feed is online
    expect(result.current).toEqual({ snapshot: snapshot("fresh"), signedOut: false, offline: false });
  });

  it("Given a signed out feed When a later poll returns a snapshot Then it replaces the snapshot and clears signedOut", async () => {
    // Given
    const answers = [() => respond(401), () => respond(200, snapshot("fresh"))];
    const { follow } = probing(() => (answers.length > 1 ? answers.shift()!() : answers[0]!()));
    const { result } = renderHook(() => useFeed("core", follow));
    streams[0]?.emit("work-items", snapshot("old"));

    // When
    await settle(() => vi.advanceTimersByTime(6000));
    expect(result.current.signedOut).toBe(true);
    await settle(() => vi.advanceTimersByTime(3000));

    // Then
    expect(result.current).toEqual({ snapshot: snapshot("fresh"), signedOut: false, offline: false });
  });

  it("Given a poll in flight When the hook unmounts before it answers Then the feed stays as it was", async () => {
    // Given
    let answer!: (response: Response) => void;
    const { follow, served } = probing(() => new Promise<Response>((resolve) => (answer = resolve)));
    const { result, unmount } = renderHook(() => useFeed("core", follow));
    await settle(() => vi.advanceTimersByTime(6000));
    expect(served).toEqual(["/api/work-items?factory=core"]);

    // When
    unmount();
    await settle(() => answer(new Response(JSON.stringify(snapshot("late")), { status: 200 })));

    // Then
    expect(result.current).toEqual({ snapshot: null, signedOut: false, offline: false });
  });

  it("Given a closed stream When the retry probe returns 401 Then signedOut is true and no new stream is opened", async () => {
    // Given
    const { follow } = probing(() => respond(401));
    const { result } = renderHook(() => useFeed("core", follow));
    streams[0]!.readyState = 2;
    streams[0]?.emit("error");

    // When
    await settle(() => vi.advanceTimersByTime(9000));

    // Then
    expect(result.current.signedOut).toBe(true);
    expect(streams).toHaveLength(1);
  });

  it("Given a closed stream When the retry probe rejects Then another retry opens the stream after 3 seconds", async () => {
    // Given
    let calls = 0;
    const { follow } = probing(() => (calls++ === 0 ? Promise.reject(new Error("offline")) : respond(200, snapshot("x"))));
    renderHook(() => useFeed("core", follow));
    streams[0]!.readyState = 2;
    streams[0]?.emit("error");

    // When
    await settle(() => vi.advanceTimersByTime(3100));
    expect(streams).toHaveLength(1);
    await settle(() => vi.advanceTimersByTime(3000));

    // Then
    expect(streams).toHaveLength(2);
  });

  it("Given a feed of one factory When the key changes Then the old stream closes, the new factory's opens and the old snapshot is dropped", () => {
    // Given
    const follow = unasked();
    const { result, rerender } = renderHook(({ key }) => useFeed(key, follow), { initialProps: { key: "core" } });
    streams[0]?.emit("work-items", snapshot("core ticket"));

    // When
    rerender({ key: "bugs" });

    // Then
    expect(streams[0]?.closed).toBe(true);
    expect(streams[1]?.url).toBe("/api/work-items/stream?factory=bugs");
    expect(result.current.snapshot).toBeNull();
  });

  it("Given a feed of another factory When the quiet stream is polled Then the poll asks for that factory", async () => {
    // Given
    const { follow, served } = probing(() => respond(200, snapshot("polled")));
    const { rerender } = renderHook(({ key }) => useFeed(key, follow), { initialProps: { key: "core" } });
    rerender({ key: "bugs" });

    // When
    await settle(() => vi.advanceTimersByTime(6000));

    // Then
    expect(served).toEqual(["/api/work-items?factory=bugs"]);
  });

  it("Given no factory key When the quiet stream is polled Then the stream and the poll are of every factory", async () => {
    // Given
    const { follow, served } = probing(() => respond(200, snapshot("polled")));
    renderHook(() => useFeed(undefined, follow));

    // When
    await settle(() => vi.advanceTimersByTime(6000));

    // Then
    expect([streams.map((s) => s.url), served]).toEqual([["/api/work-items/stream"], ["/api/work-items"]]);
  });

  it("Given no factory key yet When rendered Then no stream is opened and nothing is polled", async () => {
    // Given
    const { follow, served } = probing(() => respond(200, snapshot("polled")));

    // When
    const { result } = renderHook(() => useFeed(null, follow));
    await settle(() => vi.advanceTimersByTime(9000));

    // Then
    expect([streams, served, result.current]).toEqual([[], [], { snapshot: null, signedOut: false, offline: false }]);
  });

  it("Given a poll in flight When a stream event arrives before the poll answers Then the stream's snapshot is kept", async () => {
    // Given
    let answer!: (response: Response) => void;
    const { follow } = probing(() => new Promise<Response>((resolve) => (answer = resolve)));
    const { result } = renderHook(() => useFeed("core", follow));
    await settle(() => vi.advanceTimersByTime(6000));

    // When
    streams[0]?.emit("work-items", snapshot("from the stream"));
    await settle(() => answer(new Response(JSON.stringify(snapshot("stale poll")), { status: 200 })));

    // Then
    expect(result.current.snapshot?.items[0]?.title).toBe("from the stream");
  });

  it("Given two polls in flight When the later one answers first Then the earlier answer is ignored", async () => {
    // Given
    const answers: ((response: Response) => void)[] = [];
    const { follow } = probing(() => new Promise<Response>((resolve) => answers.push(resolve)));
    const { result } = renderHook(() => useFeed("core", follow));
    await settle(() => vi.advanceTimersByTime(9000));
    expect(answers).toHaveLength(2);

    // When
    await settle(() => answers[1]!(new Response(JSON.stringify(snapshot("later poll")), { status: 200 })));
    await settle(() => answers[0]!(new Response(null, { status: 401 })));

    // Then
    expect(result.current).toEqual({ snapshot: snapshot("later poll"), signedOut: false, offline: false });
  });

  it("Given a silent stream and polls that each take 4 seconds When time passes Then each answer updates the snapshot", async () => {
    // Given
    let served = 0;
    const slow = () => {
      const title = `poll ${++served}`;
      return new Promise<Response>((resolve) => setTimeout(() => resolve(new Response(JSON.stringify(snapshot(title)), { status: 200 })), 4000));
    };
    const { follow } = probing(slow);
    const { result } = renderHook(() => useFeed("core", follow));

    // When
    await act(() => vi.advanceTimersByTimeAsync(10_000));
    const first = result.current.snapshot?.items[0]?.title;
    await act(() => vi.advanceTimersByTimeAsync(3000));

    // Then
    expect([first, result.current.snapshot?.items[0]?.title]).toEqual(["poll 1", "poll 2"]);
  });

  it("Given a stream that closed When the retry probe gets no answer Then the feed reads as offline", () => {
    // Given
    const { follow } = probing(() => Promise.reject(new TypeError("Failed to fetch")));
    const { result } = renderHook(() => useFeed(undefined, follow));
    streams[0]!.readyState = 2;

    // When
    streams[0]?.emit("error");

    // Then
    expect(result.current.offline).toBe(true);
  });

  it("Given a followed feed When the page stays hidden for a minute Then the stream closes, none opens and the list is asked for twice", async () => {
    // Given
    const { follow, served } = probing(() => respond(200, snapshot("polled")));
    renderHook(() => useFeed("core", follow));

    // When
    act(() => hidePage());
    await settle(() => vi.advanceTimersByTime(60_000));

    // Then
    expect(streams.map((stream) => stream.closed)).toEqual([true]);
    expect(served).toEqual(["/api/work-items?factory=core", "/api/work-items?factory=core"]);
  });

  it("Given a hidden page When half a minute passes Then the asked list becomes the snapshot", async () => {
    // Given
    const { follow } = probing(() => respond(200, snapshot("polled while hidden")));
    const { result } = renderHook(() => useFeed("core", follow));
    streams[0]?.emit("work-items", snapshot("before"));
    act(() => hidePage());

    // When
    await settle(() => vi.advanceTimersByTime(30_000));

    // Then
    expect(result.current).toEqual({ snapshot: snapshot("polled while hidden"), signedOut: false, offline: false });
  });

  it("Given a hidden page When its ask is answered 401 Then the feed reads as signed out", async () => {
    // Given
    const { follow } = probing(() => respond(401));
    const { result } = renderHook(() => useFeed("core", follow));
    act(() => hidePage());

    // When
    await settle(() => vi.advanceTimersByTime(30_000));

    // Then
    expect(result.current.signedOut).toBe(true);
  });

  it("Given a hidden page When its ask fails Then the feed does not read as offline", async () => {
    // Given
    const { follow } = probing(() => Promise.reject(new TypeError("Failed to fetch")));
    const { result } = renderHook(() => useFeed("core", follow));
    act(() => hidePage());

    // When
    await settle(() => vi.advanceTimersByTime(30_000));

    // Then
    expect(result.current.offline).toBe(false);
  });

  it("Given a hidden page whose ask gets no answer When ten seconds pass Then the ask is cancelled before the next one starts", async () => {
    // Given
    const signals: (AbortSignal | null | undefined)[] = [];
    const probe: Probe = (_path, init) => {
      signals.push(init?.signal);
      return new Promise<Response>(() => {});
    };
    renderHook(() => useFeed("core", (key, events, hidden) => followFactory(key, open, probe, events, hidden)));
    act(() => hidePage());
    await settle(() => vi.advanceTimersByTime(30_000));

    // When
    await settle(() => vi.advanceTimersByTime(10_000));

    // Then
    expect(signals.map((signal) => signal?.aborted)).toEqual([true]);
  });

  it("Given a hidden page that polls When the page is shown again Then a stream opens and the list is not asked for any more", async () => {
    // Given
    const { follow, served } = probing(() => respond(200, snapshot("polled")));
    renderHook(() => useFeed("core", follow));
    act(() => hidePage());
    await settle(() => vi.advanceTimersByTime(30_000));
    const askedWhileHidden = served.length;

    // When the page is shown and its stream pings for a minute
    act(() => showPage());
    for (let second = 0; second < 60; second += 3) {
      streams[1]?.emit("ping");
      await settle(() => vi.advanceTimersByTime(3000));
    }

    // Then
    expect([askedWhileHidden, served.length, streams.map((stream) => stream.closed)]).toEqual([1, 1, [true, false]]);
  });

  it("Given a hidden ask in flight When the page is shown and the stream's snapshot arrives first Then the stream's snapshot is kept", async () => {
    // Given
    let answer!: (response: Response) => void;
    const { follow } = probing(() => new Promise<Response>((resolve) => (answer = resolve)));
    const { result } = renderHook(() => useFeed("core", follow));
    act(() => hidePage());
    await settle(() => vi.advanceTimersByTime(30_000));

    // When
    act(() => showPage());
    streams[1]?.emit("work-items", snapshot("from the stream"));
    await settle(() => answer(new Response(JSON.stringify(snapshot("stale hidden poll")), { status: 200 })));

    // Then
    expect(result.current.snapshot?.items[0]?.title).toBe("from the stream");
  });

  it("Given a feed whose stream closed When the page is hidden before the retry Then no stream is opened again", async () => {
    // Given
    const { follow } = probing(() => respond(200, snapshot("polled")));
    renderHook(() => useFeed("core", follow));
    streams[0]!.readyState = 2;
    streams[0]?.emit("error");

    // When
    act(() => hidePage());
    await settle(() => vi.advanceTimersByTime(60_000));

    // Then
    expect(streams).toHaveLength(1);
  });

  it("Given a feed hidden after its snapshot When the page is shown again Then the snapshot is kept until the new stream's one replaces it", () => {
    // Given
    const follow = unasked();
    const { result } = renderHook(() => useFeed("core", follow));
    streams[0]?.emit("work-items", snapshot("before"));
    act(() => hidePage());

    // When
    act(() => showPage());
    const kept = result.current.snapshot?.items[0]?.title;
    streams[1]?.emit("work-items", snapshot("after"));

    // Then
    expect([kept, result.current.snapshot?.items[0]?.title]).toEqual(["before", "after"]);
  });
});
