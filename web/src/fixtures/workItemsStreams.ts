import { createApi, type Api, type Fetcher } from "../api";
import type { EventStream, EventStreamFactory, StreamFactory } from "../lib/feed";

/** A work items stream fed by hand: `emit` sends a named event, `fail` closes the stream as a failed EventSource does. */
export interface FakeEventStream extends EventStream {
  readonly url: string;
  readonly closed: boolean;
  emit(type: string, data: unknown): void;
  fail(): void;
}

export function fakeEventStream(url: string): FakeEventStream {
  const listeners = new Map<string, ((event: { data?: string }) => void)[]>();
  const hear = (type: string, event: { data?: string }) => listeners.get(type)?.forEach((listener) => listener(event));
  const stream = {
    url,
    readyState: 0,
    closed: false,
    addEventListener(type: string, listener: (event: { data?: string }) => void) {
      listeners.set(type, [...(listeners.get(type) ?? []), listener]);
    },
    close() {
      stream.closed = true;
      stream.readyState = 2;
    },
    emit(type: string, data: unknown) {
      if (stream.closed) return;
      stream.readyState = 1;
      hear(type, { data: JSON.stringify(data) });
    },
    fail() {
      if (stream.closed) return;
      stream.readyState = 2;
      hear("error", {});
    },
  };
  return stream;
}

/**
 * Work items streams that open as the server's does: the snapshot GET /api/work-items answers (with the same query),
 * sent once the opener has added its listeners, then quiet. A stream whose snapshot is refused or unanswered fails closed.
 */
export function snapshotStreams(fetcher: Fetcher, opened: FakeEventStream[] = []): EventStreamFactory {
  return (url) => {
    const stream = fakeEventStream(url);
    opened.push(stream);
    const path = url.replace("/api/work-items/stream", "/api/work-items");
    // A promise rather than a timer, so it answers on a page whose clock is paused, as the design compare's is.
    void Promise.resolve()
      .then(() => fetcher(path))
      .then(async (response) => {
        if (!response.ok) {
          stream.fail();
          return;
        }
        stream.emit("work-items", await response.json());
      })
      .catch(() => stream.fail());
    return stream;
  };
}

/** createApi whose work items stream opens with what GET /api/work-items answers, as snapshotStreams does. */
export function createSnapshotApi(fetcher: Fetcher, streams?: StreamFactory, opened?: FakeEventStream[]): Api {
  return createApi(fetcher, streams, snapshotStreams(fetcher, opened));
}
