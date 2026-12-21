import type { Fetcher } from "../api";

/** A route's answer: a status with an optional JSON body, or no answer at all. */
export type Answer = { status: number; body?: unknown } | "network down";

export interface SentRequest {
  method: string;
  path: string;
  body: unknown;
}

/** The request's JSON body as the type the client sends on that route. */
// oxlint-disable-next-line typescript/no-unnecessary-type-parameters -- T is the body type the route expects
export function sentBody<T>(request: SentRequest): T {
  // oxlint-disable-next-line typescript/no-unsafe-type-assertion -- a fake server trusts the client it answers to send T
  return request.body as T;
}

/**
 * Keyed by `"<METHOD> <path>"`, e.g. `"POST /api/session"`; a function may answer later by returning a promise. A path
 * with a query string falls back to the key without it, and a function is handed the path with its query.
 */
export type RouteTable = Record<string, Answer | ((request: SentRequest) => Answer | Promise<Answer>)>;

const NO_BODY_STATUSES = new Set([101, 204, 205, 304]);

function parseBody(body: RequestInit["body"]): unknown {
  if (body === undefined || body === null) return undefined;
  if (typeof body !== "string") throw new TypeError("strictFetch: only string request bodies are supported");
  return JSON.parse(body);
}

/**
 * A fetcher that answers like the browser's fetch from a fixed route table, and rejects with a TypeError for a
 * route the table does not have, so a test fails on a call it did not expect.
 */
export function strictFetch(routes: RouteTable): Fetcher {
  return async (path, init) => {
    const method = (init?.method ?? "GET").toUpperCase();
    const key = `${method} ${path}`;
    const bare = `${method} ${path.split("?")[0]}`;
    const found = [key, bare].find((k) => Object.hasOwn(routes, k));
    const route = found === undefined ? undefined : routes[found];
    if (route === undefined) throw new TypeError(`strictFetch: no route for ${key}`);
    const answer = typeof route === "function" ? await route({ method, path, body: parseBody(init?.body) }) : route;
    if (answer === "network down") throw new TypeError("Failed to fetch");
    if (NO_BODY_STATUSES.has(answer.status) || answer.body === undefined) {
      return new Response(null, { status: answer.status });
    }
    return new Response(JSON.stringify(answer.body), {
      status: answer.status,
      headers: { "Content-Type": "application/json" },
    });
  };
}
