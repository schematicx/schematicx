import type { StreamFactory, StreamLike } from "../lib/feed";
import { sampleHistory } from "./activity";
import { sampleUsage } from "./usage";
import { createdFactory, editedFactory, MOVED_LAYOUT, openPullRequestRefusal, SHAPED_LAYOUT, stationFiles } from "./definitions";
import type { Snapshot } from "../types";
import { factoriesOf, snapshot, split, StartedWorkItems, threadScript, UnknownFactoryError, wire, type Scene, type Scripted, type StartRequest } from "./world";

type Listener = (event: { data?: string }) => void;

const THREAD = /^\/api\/work-items\/([^/]+)\/agents\/([^/]+)(?:\/(\d+))?\/stream/;

// The `factory` parameter of a snapshot or stream URL; without it the snapshot is the core factory's.
const factoryOf = (url: string) => new URL(url, "http://fixtures.invalid").searchParams.get("factory") ?? undefined;

const withStarted = (world: Snapshot, started: StartedWorkItems, factory = "core"): Snapshot => {
  const added = started.of(factory);
  return added.length === 0 ? world : { ...world, workItems: [...world.workItems, ...added] };
};

/** The one repo the fixture page serves. */
export const FIXTURE_REPOS: readonly string[] = ["example-org/schematicx"];

class FixtureStream implements StreamLike {
  readyState = 1;
  private listeners = new Map<string, Listener[]>();
  private timers: ReturnType<typeof setTimeout>[] = [];
  private closed: (() => void)[] = [];

  constructor(first: () => void) {
    // Listeners are attached right after construction; the first batch goes out once they are.
    queueMicrotask(() => {
      if (this.readyState !== 2) first();
    });
  }

  addEventListener(type: string, listener: Listener) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener]);
  }

  close() {
    this.readyState = 2;
    this.timers.forEach(clearTimeout);
    this.closed.forEach((done) => done());
  }

  onClose(done: () => void) {
    this.closed.push(done);
  }

  emit(type: string, data: unknown) {
    this.listeners.get(type)?.forEach((listener) => listener({ data: JSON.stringify(data) }));
  }

  later(ms: number, send: () => void) {
    this.timers.push(setTimeout(send, ms));
  }
}

/**
 * Serves the fixture world with no backend: the ticket list at once, each agent's stored thread replayed, and
 * the events a thread schedules for later emitted by timer, so a test clock decides what has happened by when.
 * `scenes` vary the world (see `Scene`).
 */
export function fixtureStream(scenes: readonly Scene[] = [], started: StartedWorkItems = new StartedWorkItems()): StreamFactory {
  const startedAt = Date.now();
  return (url): StreamLike => {
    const match = THREAD.exec(url);
    if (!match) {
      const factory = factoryOf(url);
      const send = () => {
        try {
          stream.emit("work-items", withStarted(snapshot(scenes, startedAt, factory), started, factory));
        } catch (e) {
          if (!(e instanceof UnknownFactoryError)) throw e;
          stream.close();
          stream.emit("error", {});
        }
      };
      const stream = new FixtureStream(send);
      const unsubscribe = started.subscribe((key) => {
        if (stream.readyState !== 2 && key === (factory ?? "core")) send();
      });
      stream.onClose(unsubscribe);
      return stream;
    }
    const agent = match[3] === undefined ? null : Number(match[3]);
    const script = threadScript(scenes, decodeURIComponent(match[1] ?? ""), decodeURIComponent(match[2] ?? ""), agent);
    const seqs = new Map<Scripted, number>();
    script.filter((e) => e.type !== "delta").forEach((e, i) => seqs.set(e, i + 1));
    const send = (stream: FixtureStream, event: Scripted) => stream.emit(event.type, wire(event, seqs.get(event) ?? 0, startedAt));
    const stream = new FixtureStream(() => {
      const { due, later } = split(script, Date.now() - startedAt);
      due.forEach((event) => send(stream, event));
      later.forEach((event) => stream.later(event.after - (Date.now() - startedAt), () => send(stream, event)));
    });
    return stream;
  };
}

/** A fetcher for a page with no backend: every call is refused, so the page keeps what the stream gave it. */
export const offline = (() => Promise.resolve(new Response("{}", { status: 503 }))) as typeof fetch;

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

/**
 * A fetcher that answers like the engine for `/api/factories`, `/api/activity` and `/api/usage` (the design's sample
 * history and merged PRs, ending on the day the fetcher was made) and
 * `/api/work-items?factory=<key>` (404 naming the key and the known keys for an unknown one), `POST /api/factories` (refused for a key in `pending`) and
 * `POST /api/factories/{key}/edits` (a pull request in the definition repo), `POST /api/factories/{key}/work-items` (a
 * work item without an issue at that entry station, added to `started`); every other call is refused as `offline` does.
 */
export function fixtureFetcher(scenes: readonly Scene[] = [], pending: readonly string[] = [], started: StartedWorkItems = new StartedWorkItems()): typeof fetch {
  const startedAt = Date.now();
  let opened = 0;
  return ((input: RequestInfo | URL, init?: RequestInit) => {
    const raw = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
    const url = new URL(raw, "http://fixtures.invalid");
    const startIn = /^\/api\/factories\/([^/]+)\/work-items$/.exec(url.pathname);
    if (startIn !== null && init?.method === "POST") {
      const key = decodeURIComponent(startIn[1]!);
      if (!factoriesOf(scenes).some((f) => f.key === key)) return Promise.resolve(json({ status: 404, message: `no factory '${key}'` }, 404));
      const result = started.start(key, JSON.parse(String(init.body)) as StartRequest, FIXTURE_REPOS[0]!, Date.now());
      return Promise.resolve("id" in result ? json(result, 201) : json({ status: 400, message: result.refused }, 400));
    }
    if (url.pathname === "/api/factories" && init?.method === "POST") {
      const { name } = JSON.parse(String(init.body)) as { name: string };
      const refusal = openPullRequestRefusal(name, pending);
      if (refusal !== null) return Promise.resolve(json({ status: 409, message: refusal }, 409));
      return Promise.resolve(json(createdFactory(name, opened++), 201));
    }
    if (/^\/api\/factories\/[^/]+\/edits$/.test(url.pathname) && init?.method === "POST") {
      return Promise.resolve(json(editedFactory(opened++), 201));
    }
    if (url.pathname === "/api/factories") return Promise.resolve(json(factoriesOf(scenes)));
    if (url.pathname === "/api/activity") return Promise.resolve(json(sampleHistory(startedAt)));
    if (url.pathname === "/api/usage") return Promise.resolve(json(sampleUsage(startedAt, FIXTURE_REPOS[0]!)));
    const stationsOf = /^\/api\/factories\/([^/]+)\/stations$/.exec(url.pathname);
    if (stationsOf !== null) {
      const key = decodeURIComponent(stationsOf[1]!);
      const files = stationFiles(key);
      return Promise.resolve(files === null ? json({ status: 404, message: `no factory '${key}' in the definition` }, 404) : json(files));
    }
    if (url.pathname === "/api/factories/core/layout" && scenes.includes("layout")) return Promise.resolve(json(SHAPED_LAYOUT));
    if (url.pathname === "/api/factories/core/layout" && scenes.includes("layout-moved")) return Promise.resolve(json(MOVED_LAYOUT));
    const factory = url.searchParams.get("factory");
    if (url.pathname === "/api/work-items" && factory !== null) {
      try {
        return Promise.resolve(json(withStarted(snapshot(scenes, startedAt, factory), started, factory)));
      } catch (e) {
        if (!(e instanceof UnknownFactoryError)) throw e;
        return Promise.resolve(json({ status: 404, message: e.message }, 404));
      }
    }
    return offline(input);
  }) as typeof fetch;
}
