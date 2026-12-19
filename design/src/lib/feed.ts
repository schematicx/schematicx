import { useEffect, useRef, useState } from "react";
import type { Snapshot } from "../types";

export interface StreamLike {
  addEventListener(type: string, listener: (event: { data?: string }) => void): void;
  close(): void;
  readonly readyState: number;
}
export type StreamFactory = (url: string) => StreamLike;

export interface Feed {
  snapshot: Snapshot | null;
  signedOut: boolean;
}

interface Handlers {
  onSnapshot: (snapshot: Snapshot) => void;
  onSignedOut: () => void;
}

const CLOSED = 2;
const RETRY_MS = 3000;
const QUIET_MS = 6000;
const POLL_MS = 3000;

export const browserStream: StreamFactory = (url) => new EventSource(url);

// Follows /api/work-items/stream of one factory and returns the function that stops it. A closed stream is retried after
// checking that the session cookie still works. A stream that goes quiet (a proxy that buffers or drops it) is covered
// by polling /api/work-items.
export function followFactory(factoryKey: string, open: StreamFactory, probe: typeof fetch, { onSnapshot, onSignedOut }: Handlers): () => void {
  const query = `?factory=${encodeURIComponent(factoryKey)}`;
  let stream: StreamLike | null = null;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;
  let lastEvent = Date.now();
  const heard = () => {
    lastEvent = Date.now();
  };

  const poll = () => {
    if (stopped || Date.now() - lastEvent < QUIET_MS) return;
    probe(`/api/work-items${query}`)
      .then(async (response) => {
        if (stopped) return;
        if (response.status === 401) return onSignedOut();
        if (!response.ok) return;
        onSnapshot((await response.json()) as Snapshot);
      })
      .catch(() => undefined);
  };
  const poller = setInterval(poll, POLL_MS);

  const connect = () => {
    if (stopped) return;
    const current = open(`/api/work-items/stream${query}`);
    stream = current;
    current.addEventListener("work-items", (event) => {
      heard();
      onSnapshot(JSON.parse(event.data ?? "null") as Snapshot);
    });
    current.addEventListener("ping", heard);
    current.addEventListener("error", () => {
      if (current.readyState === CLOSED) {
        current.close();
        retry = setTimeout(reopen, RETRY_MS);
      }
    });
  };

  const reopen = () => {
    probe(`/api/work-items${query}`)
      .then((response) => {
        if (response.status === 401) onSignedOut();
        else connect();
      })
      .catch(() => {
        retry = setTimeout(reopen, RETRY_MS);
      });
  };

  connect();
  return () => {
    stopped = true;
    clearInterval(poller);
    clearTimeout(retry);
    stream?.close();
  };
}

interface Held extends Feed {
  key: string | null;
}

// Follows the feed of one factory. A new factory key reconnects and drops the snapshot of the previous one at once;
// a null key follows nothing.
export function useFeed(factoryKey: string | null, open: StreamFactory = browserStream, fetcher: typeof fetch = fetch): Feed {
  const [held, setHeld] = useState<Held>({ key: null, snapshot: null, signedOut: false });
  const factory = useRef(open);
  const probe = useRef(fetcher);

  useEffect(() => {
    if (factoryKey === null) return;
    return followFactory(factoryKey, factory.current, probe.current, {
      onSnapshot: (snapshot) => setHeld({ key: factoryKey, snapshot, signedOut: false }),
      onSignedOut: () => setHeld((f) => ({ key: factoryKey, snapshot: f.key === factoryKey ? f.snapshot : null, signedOut: true })),
    });
  }, [factoryKey]);

  return held.key === factoryKey && factoryKey !== null ? { snapshot: held.snapshot, signedOut: held.signedOut } : { snapshot: null, signedOut: false };
}
