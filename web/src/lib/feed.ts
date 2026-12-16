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
