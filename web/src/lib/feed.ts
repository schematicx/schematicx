import { useEffect, useRef, useState } from "react";
import type { WorkItemsResponse } from "../types";
import { usePageVisible } from "./visibility";
import { parseJson, readJson } from "./wireJson";

/** The part of the browser's EventSource a feed uses. */
export interface Stream {
  onopen: ((event: Event) => void) | null;
  onmessage: ((event: MessageEvent<string>) => void) | null;
  onerror: ((event: Event) => void) | null;
  close(): void;
}

/** Opens a server-sent event stream: the browser's EventSource, or a fake in tests and on the fixtures page. */
export type StreamFactory = (url: string) => Stream;

export const browserStreams: StreamFactory = (url) => new EventSource(url);

export interface FeedHandlers {
  /** The JSON `data` of each unnamed event. */
  onMessage(data: unknown): void;
  /** The stream is connected, at first and after each reconnect. */
  onOpen?(): void;
  /** The stream dropped; EventSource keeps trying to reconnect. */
  onError?(): void;
}

/** Listens to a server-sent event stream until the returned function is called; calling it again does nothing. */
export function openFeed(url: string, handlers: FeedHandlers, streams: StreamFactory = browserStreams): () => void {
  const stream = streams(url);
  stream.onopen = () => handlers.onOpen?.();
  stream.onerror = () => handlers.onError?.();
  stream.onmessage = (event) => {
    let data: unknown;
    try {
      data = JSON.parse(event.data);
    } catch {
      return;
    }
    handlers.onMessage(data);
  };
  let stopped = false;
  return () => {
    if (stopped) return;
    stopped = true;
    stream.onopen = null;
    stream.onmessage = null;
    stream.onerror = null;
    stream.close();
  };
}

/** The part of the browser's EventSource that a stream of named events uses. */
export interface EventStream {
  addEventListener(type: string, listener: (event: { data?: string }) => void): void;
  close(): void;
  readonly readyState: number;
}

/** Opens a stream of named server-sent events: the browser's EventSource, or a fake in tests and on the fixtures page. */
export type EventStreamFactory = (url: string) => EventStream;

export const browserEventStreams: EventStreamFactory = (url) => new EventSource(url);

/** Asks the server once; the browser's fetch or a fake. */
export type Probe = (path: string, init?: RequestInit) => Promise<Response>;

export interface FeedEvents {
  onSnapshot: (snapshot: WorkItemsResponse) => void;
  onSignedOut: () => void;
  /** The stream closed, or a poll of the quiet stream got no answer. */
  onOffline: () => void;
}

/**
 * Follows the work items of one factory, or of every factory without a key, until the returned function is called. A
 * hidden follow holds no stream and only asks for the list every half minute.
 */
export type Follow = (factoryKey: string | undefined, events: FeedEvents, hidden: boolean, listed: boolean) => () => void;

const CLOSED = 2;
const RETRY_MS = 3000;
const QUIET_MS = 6000;
const POLL_MS = 3000;
const HIDDEN_POLL_MS = 30_000;
const HIDDEN_ASK_MS = 10_000;

interface Ask {
  /** Whether the answer may still count; checked again after the body is read. */
  current: () => boolean;
  onSnapshot: (snapshot: WorkItemsResponse) => void;
  onSignedOut: () => void;
  onFailed: () => void;
  /** The server answered, but not with the list. */
  onRefused: () => void;
  signal?: AbortSignal;
}

function askList(probe: Probe, path: string, { current, onSnapshot, onSignedOut, onFailed, onRefused, signal }: Ask) {
  probe(path, signal ? { signal } : undefined)
    .then(async (response) => {
      if (!current()) return;
      if (response.status === 401) {
        onSignedOut();
        return;
      }
      if (!response.ok) {
        onRefused();
        return;
      }
      const snapshot = await readJson<WorkItemsResponse>(response);
      if (current()) onSnapshot(snapshot);
    })
    .catch(() => {
      if (current()) onFailed();
    });
}

const listQuery = (factoryKey: string | undefined) => (factoryKey === undefined ? "" : `?factory=${encodeURIComponent(factoryKey)}`);

// A hidden tab still shows the inbox count in its title, so it keeps that current without holding a connection open.
// A failed ask is not reported as offline: the next one, or the stream once the page is shown, settles it. An ask is
// cancelled before the next starts, so a slow answer never makes a hidden tab hold more than one connection.
function pollWhileHidden(query: string, probe: Probe, { onSnapshot, onSignedOut }: FeedEvents): () => void {
  let poller: ReturnType<typeof setTimeout> | undefined;
  let limit: ReturnType<typeof setTimeout> | undefined;
  let asking: AbortController | undefined;
  let stopped = false;
  let issued = 0;
  let applied = 0;
  const poll = () => {
    poller = setTimeout(poll, HIDDEN_POLL_MS);
    const mine = ++issued;
    const ask = new AbortController();
    asking = ask;
    limit = setTimeout(() => ask.abort(), HIDDEN_ASK_MS);
    askList(probe, `/api/work-items${query}`, {
      signal: ask.signal,
      current: () => !stopped && mine > applied,
      onSnapshot: (snapshot) => {
        applied = mine;
        onSnapshot(snapshot);
      },
      onSignedOut,
      onFailed: () => {},
      onRefused: () => {},
    });
  };
  poller = setTimeout(poll, HIDDEN_POLL_MS);
  return () => {
    stopped = true;
    clearTimeout(poller);
    clearTimeout(limit);
    asking?.abort();
  };
}

// A closed stream is retried after checking that the session cookie still works. A stream that goes quiet (a proxy
// that buffers or drops it) is covered by polling /api/work-items. `listed` says the page already holds a list.
export function followFactory(factoryKey: string | undefined, open: EventStreamFactory, probe: Probe, events: FeedEvents, hidden = false, listed = false): () => void {
  const query = listQuery(factoryKey);
  if (hidden) return pollWhileHidden(query, probe, events);
  const { onSnapshot, onSignedOut, onOffline } = events;
  let stream: EventStream | null = null;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let poller: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;
  let lastEvent = Date.now();
  // Polls are numbered as they start; an answer counts only when no later poll and no stream snapshot has counted yet.
  let issued = 0;
  let applied = 0;
  const heard = () => {
    lastEvent = Date.now();
  };

  // A chain of timeouts rather than an interval, so it runs on the same clock as the retry.
  const poll = () => {
    poller = setTimeout(poll, POLL_MS);
    if (Date.now() - lastEvent < QUIET_MS) return;
    const mine = ++issued;
    askList(probe, `/api/work-items${query}`, {
      current: () => !stopped && mine > applied,
      onSnapshot: (snapshot) => {
        applied = mine;
        listed = true;
        onSnapshot(snapshot);
      },
      onSignedOut,
      onFailed: onOffline,
      // A refusal after a list keeps the list as it is; before one, the page has nothing to show and says so.
      onRefused: () => {
        if (!listed) onOffline();
      },
    });
  };
  poller = setTimeout(poll, POLL_MS);

  const connect = () => {
    if (stopped) return;
    const current = open(`/api/work-items/stream${query}`);
    stream = current;
    current.addEventListener("work-items", (event) => {
      heard();
      applied = issued;
      listed = true;
      onSnapshot(parseJson<WorkItemsResponse>(event.data ?? "null"));
    });
    current.addEventListener("ping", heard);
    current.addEventListener("error", () => {
      if (current.readyState !== CLOSED) return;
      current.close();
      onOffline();
      retry = setTimeout(reopen, RETRY_MS);
    });
  };

  const reopen = () => {
    probe(`/api/work-items${query}`)
      .then((response) => {
        if (stopped) return;
        if (response.status === 401) onSignedOut();
        else connect();
      })
      .catch(() => {
        if (!stopped) retry = setTimeout(reopen, RETRY_MS);
      });
  };

  connect();
  return () => {
    stopped = true;
    clearTimeout(poller);
    clearTimeout(retry);
    stream?.close();
  };
}

export interface Feed {
  snapshot: WorkItemsResponse | null;
  signedOut: boolean;
  offline: boolean;
}

const NO_FEED: Feed = { snapshot: null, signedOut: false, offline: false };

interface Held extends Feed {
  key: string | null | undefined;
}

// A new factory key reconnects and drops the snapshot of the previous one at once; a null key follows nothing, while
// an undefined one follows every factory. A hidden page follows hidden, keeping its snapshot, so that background tabs
// hold no connection (a browser allows six per address over HTTP/1.1); the stream's first event catches up on return.
export function useFeed(factoryKey: string | null | undefined, follow: Follow): Feed {
  const [held, setHeld] = useState<Held>({ key: factoryKey, ...NO_FEED });
  const visible = usePageVisible();
  // The key whose list came, so that following it again after the page was hidden keeps treating it as listed.
  const listedFor = useRef<{ key: string | undefined } | null>(null);

  useEffect(() => {
    if (factoryKey === null) return;
    const kept = (f: Held) => (f.key === factoryKey ? f : { key: factoryKey, ...NO_FEED });
    return follow(factoryKey, {
      onSnapshot: (snapshot) => {
        listedFor.current = { key: factoryKey };
        setHeld({ key: factoryKey, snapshot, signedOut: false, offline: false });
      },
      onSignedOut: () => setHeld((f) => ({ ...kept(f), signedOut: true })),
      onOffline: () => setHeld((f) => ({ ...kept(f), offline: true })),
    }, !visible, listedFor.current !== null && listedFor.current.key === factoryKey);
  }, [factoryKey, follow, visible]);

  return held.key === factoryKey && factoryKey !== null ? { snapshot: held.snapshot, signedOut: held.signedOut, offline: held.offline } : NO_FEED;
}
