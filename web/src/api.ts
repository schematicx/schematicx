import type { WorkItemDetail, WorkItemSummary } from "./data/types";
import { deleteLine, fetchFactoryLayout, resetFactoryLayout, saveLine, saveStationPosition } from "./lib/factoryLayout";
import { browserEventStreams, browserStreams, followFactory, openFeed, type EventStreamFactory, type Follow, type StreamFactory } from "./lib/feed";
import { retryItem, type RetryResult as ItemRetryResult } from "./lib/retry";
import { toUsage, type Usage } from "./lib/usage";
import { readJson } from "./lib/wireJson";
import { toWorkItemDetail, toWorkItemSummary } from "./lib/workItems";
import type {
  ActivityResponse,
  AgentResponse,
  EditProblemWire,
  EditRequest,
  EditResponse,
  FactoryLayout,
  LineShape,
  FactoryStationsResponse,
  FactoryMapResponse,
  FactoryWire,
  MapEdgeWire,
  OAuthAnswerRequest,
  OAuthRequestResponse,
  MapStationWire,
  ReplyRequest,
  SignInLocked,
  SignInRequest,
  WorkItemDetailResponse,
  WorkItemEventWire,
  WorkItemWire,
  WorkItemsResponse,
} from "./types";

/** The one way to reach the server: the browser's fetch, or a fake in tests and on the fixtures page. */
export type Fetcher = (path: string, init?: RequestInit) => Promise<Response>;

type SignInResult =
  | { kind: "ok" }
  | { kind: "wrong" }
  | { kind: "locked"; retryAfterMinutes: number }
  | { kind: "offline" };

type SessionStatus = "signed-in" | "signed-out" | "offline";

export interface WorkItemList {
  /** Newest first. */
  items: WorkItemSummary[];
  repositories: string[];
  /** factory:<key> of the factory that triggerLabel starts; an issue needs both labels. */
  factoryLabel: string;
  triggerLabel: string;
  /** Set when GitHub can't be read: the tool that is not signed in and the command that fixes it. */
  githubError: { tool: string; fix: string } | null;
  /** Set when Jira can't be read: the variable or tool at fault and what fixes it. */
  jiraError: { tool: string; fix: string } | null;
  /** Repositories (`owner/repo`) GitHub can't read, so their new issues are not picked up; `[]` when none. */
  unreadableRepos: string[];
  /** The work items as the server sends them, newest first, for pages that read more than a summary row has. */
  wire: WorkItemWire[];
}

export type WorkItemsResult = { kind: "ok"; list: WorkItemList } | { kind: "offline" };

/** `wire` is the server's answer as sent, for pages that read more than `item` has. */
type WorkItemResult = { kind: "ok"; item: WorkItemDetail; seq: number; wire: WorkItemDetailResponse } | { kind: "not-found" } | { kind: "offline" };

export type AgentResult = { kind: "ok"; run: AgentResponse } | { kind: "not-found" } | { kind: "offline" };

/** `refused`: any status but 200; `unreadable`: a 200 whose body is not the usage. */
type UsageResult = { kind: "ok"; usage: Usage } | { kind: "refused" } | { kind: "unreadable" } | { kind: "offline" };

/** `refused`: any status but 200. */
type ActivityResult = { kind: "ok"; activity: ActivityResponse } | { kind: "refused" } | { kind: "offline" };

/** `gone`: the request is unknown, expired or answered already; `signed-out`: the server no longer accepts the session. */
export type OAuthRequestResult = { kind: "ok"; request: OAuthRequestResponse } | { kind: "gone" } | { kind: "signed-out" } | { kind: "offline" };

/** `redirect` is where the browser goes with the answer; `refused` carries the server's reason. */
type OAuthAnswerResult =
  | { kind: "ok"; redirect: string }
  | { kind: "gone" }
  | { kind: "refused"; reason: string }
  | { kind: "signed-out" }
  | { kind: "offline" };

export type FactoriesResult = { kind: "ok"; factories: FactoryWire[] } | { kind: "offline" };

/** A factory's map: its stations, the lines between them and its open work items. */
interface FactoryMap {
  key: string;
  name: string;
  stations: MapStationWire[];
  edges: MapEdgeWire[];
  /** Not done, newest first. */
  workItems: WorkItemSummary[];
  /** The same work items as the server sends them, with what a held one waits for. */
  workItemWires: WorkItemWire[];
}

type FactoryMapResult = { kind: "ok"; map: FactoryMap } | { kind: "not-found" } | { kind: "offline" };

type StationsResult = { kind: "ok"; files: FactoryStationsResponse } | { kind: "not-found" } | { kind: "offline" };

/** The files an edit writes whole and the files it removes, each path relative to the definition folder. */
type Edit = Omit<EditRequest, "dryRun">;

type DryRunResult = { kind: "ok"; problems: EditProblemWire[] } | { kind: "offline" };

/**
 * `saved`: written into the definition folder. `opened`: proposed as a pull request. `problems`: the loader refused
 * the edit and nothing was written. `refused`: the server refused it for another reason, which `message` gives.
 */
type SaveResult =
  | { kind: "saved" }
  | { kind: "opened"; pullRequest: number; url: string }
  | { kind: "problems"; problems: EditProblemWire[] }
  | { kind: "refused"; message: string }
  | { kind: "offline" };

type RetryResult = { kind: "ok" } | { kind: "offline" };

/** `not-waiting`: the agent does not wait for a reply, or one is already on its way to it. */
type ReplyResult = { kind: "ok" } | { kind: "not-waiting" } | { kind: "offline" };

interface WorkItemStreamHandlers {
  onEvent(event: WorkItemEventWire): void;
  /** The stream is live, at first and after each reconnect. */
  onOpen(): void;
  /** The stream dropped; it keeps trying to reconnect. */
  onError(): void;
  /** The work item reached done or failed, after which the server ends the stream; it has been closed, not dropped. */
  onEnd?(): void;
}

export interface Api {
  signIn(token: string): Promise<SignInResult>;
  getSession(): Promise<SessionStatus>;
  getWorkItems(): Promise<WorkItemsResult>;
  getWorkItem(id: string): Promise<WorkItemResult>;
  getFactories(): Promise<FactoriesResult>;
  getFactoryMap(key: string): Promise<FactoryMapResult>;
  getFactoryLayout(key: string): Promise<FactoryLayout | null>;
  saveStationPosition(key: string, station: string, x: number, y: number): Promise<boolean>;
  saveLayoutLine(key: string, edge: string, line: LineShape): Promise<boolean>;
  resetFactoryLayout(key: string): Promise<boolean>;
  deleteLayoutLine(key: string, edge: string): Promise<boolean>;
  getAgent(id: string, station: string, number: number): Promise<AgentResult>;
  getStations(key: string): Promise<StationsResult>;
  checkEdit(key: string, edit: Edit): Promise<DryRunResult>;
  saveEdit(key: string, edit: Edit): Promise<SaveResult>;
  retryWorkItem(id: string): Promise<RetryResult>;
  /** Asks the same as `retryWorkItem`, but resolves to the server's reason when it refuses or cannot be reached. */
  retryItem(id: string): Promise<ItemRetryResult>;
  getUsage(): Promise<UsageResult>;
  /** `since` in epoch ms bounds the events to those at or after it; without it the newest of all are sent. */
  getActivity(since?: number): Promise<ActivityResult>;
  replyToAgent(id: string, station: string, number: number, text: string): Promise<ReplyResult>;
  getOAuthRequest(id: string): Promise<OAuthRequestResult>;
  answerOAuthRequest(id: string, answer: OAuthAnswerRequest): Promise<OAuthAnswerResult>;
  /** Returns the function that stops listening, safe to call after the stream ended on its own. */
  subscribeWorkItem(id: string, handlers: WorkItemStreamHandlers): () => void;
  followWorkItems: Follow;
}

export class UnexpectedResponseError extends Error {
  constructor(
    request: string,
    readonly status: number,
  ) {
    super(`${request}: unexpected status ${status}`);
    this.name = "UnexpectedResponseError";
  }
}

function isLockedBody(body: unknown): body is SignInLocked {
  return typeof body === "object" && body !== null && "retryAfterMinutes" in body && typeof body.retryAfterMinutes === "number";
}

// fetch rejects with a TypeError only when the request never got an answer.
async function send(fetcher: Fetcher, path: string, init?: RequestInit): Promise<Response | "offline"> {
  try {
    return await fetcher(path, init);
  } catch (err) {
    if (err instanceof TypeError) return "offline";
    throw err;
  }
}

function isWorkItemEvent(data: unknown): data is WorkItemEventWire {
  if (typeof data !== "object" || data === null) return false;
  const { type, seq } = data as { type?: unknown; seq?: unknown };
  return (type === "entry" || type === "status" || type === "moved") && typeof seq === "number";
}

function errorMessage(body: unknown): string | null {
  const error = typeof body === "object" && body !== null ? (body as { error?: unknown }).error : undefined;
  return typeof error === "string" && error !== "" ? error : null;
}

function postEdit(fetcher: Fetcher, key: string, edit: Edit, dryRun: boolean) {
  const request: EditRequest = { ...edit, dryRun };
  return send(fetcher, editsPath(key), {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(request),
  });
}

const editsPath = (key: string) => `/api/factories/${encodeURIComponent(key)}/edits`;

function agentPath(id: string, station: string, number: number): string {
  return `/api/work-items/${encodeURIComponent(id)}/agents/${encodeURIComponent(station)}/${number}`;
}

/** GET /api/work-items's body, which the work items stream sends too, as the list the pages read. */
export function toWorkItemList(body: WorkItemsResponse): WorkItemList {
  return {
    items: body.items.map((item) => toWorkItemSummary(item)),
    repositories: body.repos,
    factoryLabel: body.factoryLabel,
    triggerLabel: body.triggerLabel,
    githubError: !body.github.ok && body.github.error ? body.github.error : null,
    jiraError: body.jira && !body.jira.ok && body.jira.error ? body.jira.error : null,
    unreadableRepos: body.unreadableRepos ?? [],
    wire: body.items,
  };
}

export function createApi(
  fetcher: Fetcher = (path, init) => fetch(path, init),
  streams: StreamFactory = browserStreams,
  eventStreams: EventStreamFactory = browserEventStreams,
): Api {
  return {
    /**
     * POST /api/session `{ token }`.
     * 204 signed in (the server sets the session cookie), 401 wrong token, 429 `{ retryAfterMinutes }` locked out.
     */
    async signIn(token) {
      const request: SignInRequest = { token };
      const res = await send(fetcher, "/api/session", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(request),
      });
      if (res === "offline") return { kind: "offline" };
      if (res.status === 204) return { kind: "ok" };
      if (res.status === 401) return { kind: "wrong" };
      if (res.status === 429) {
        const body: unknown = await res.json();
        if (isLockedBody(body)) return { kind: "locked", retryAfterMinutes: body.retryAfterMinutes };
      }
      throw new UnexpectedResponseError("POST /api/session", res.status);
    },

    /** GET /api/session: 204 signed in, 401 not. */
    async getSession() {
      const res = await send(fetcher, "/api/session");
      if (res === "offline") return "offline";
      if (res.status === 204) return "signed-in";
      if (res.status === 401) return "signed-out";
      throw new UnexpectedResponseError("GET /api/session", res.status);
    },

    /**
     * GET /api/work-items: 200 `{ items, repos, factoryLabel, triggerLabel, github: { ok, error? }, jira: { ok, error? }, unreadableRepos }`,
     * items newest first.
     * Each item is `{ id, issue, title, repo, factory, station, status, startedAt, elapsedSeconds?, pr? }`; see
     * WorkItemWire.
     */
    async getWorkItems() {
      const res = await send(fetcher, "/api/work-items");
      if (res === "offline") return { kind: "offline" };
      if (res.status !== 200) throw new UnexpectedResponseError("GET /api/work-items", res.status);
      return { kind: "ok", list: toWorkItemList(await readJson<WorkItemsResponse>(res)) };
    },

    /**
     * GET /api/factories: 200 every factory ordered by key, each `{ key, name, letter, color, description?, pendingEdits }`.
     */
    async getFactories() {
      const res = await send(fetcher, "/api/factories");
      if (res === "offline") return { kind: "offline" };
      if (res.status !== 200) throw new UnexpectedResponseError("GET /api/factories", res.status);
      return { kind: "ok", factories: await readJson<FactoryWire[]>(res) };
    },

    /**
     * GET /api/factories/{key}/map: 200 `{ key, name, letter, color, stations, edges, workItems }` (see
     * FactoryMapResponse), 404 no factory with that key.
     */
    async getFactoryMap(key) {
      const path = `/api/factories/${encodeURIComponent(key)}/map`;
      const res = await send(fetcher, path);
      if (res === "offline") return { kind: "offline" };
      if (res.status === 404) return { kind: "not-found" };
      if (res.status !== 200) throw new UnexpectedResponseError(`GET ${path}`, res.status);
      const body = await readJson<FactoryMapResponse>(res);
      return {
        kind: "ok",
        map: {
          key: body.key,
          name: body.name,
          stations: body.stations,
          edges: body.edges,
          workItems: body.workItems.map((item) => toWorkItemSummary(item)),
          workItemWires: body.workItems,
        },
      };
    },

    /**
     * GET /api/factories/{key}/layout: 200 `{ pos, lines }`, the stored card positions and line shapes (see
     * FactoryLayout). Nothing stored, any other answer or no answer at all is null.
     */
    getFactoryLayout(key) {
      return fetchFactoryLayout(key, fetcher);
    },

    /**
     * PUT /api/factories/{key}/layout/pos/{station} with `[x, y]`, which sets that station's position and keeps the
     * rest. True on a 2xx; any other answer or no answer at all is false, and the server keeps what it had.
     */
    saveStationPosition(key, station, x, y) {
      return saveStationPosition(key, station, x, y, fetcher);
    },

    /**
     * PUT /api/factories/{key}/layout/lines/{edge}, with `edge` as `<from>><to>` encoded and the body `{ c, a0, a1 }`,
     * which sets that line's shape and keeps the rest. True on a 2xx; any other answer or no answer at all is false.
     */
    saveLayoutLine(key, edge, line) {
      return saveLine(key, edge, line, fetcher);
    },

    /** DELETE /api/factories/{key}/layout: true on a 2xx (204), after which the map draws its computed layout. */
    resetFactoryLayout(key) {
      return resetFactoryLayout(key, fetcher);
    },

    /**
     * DELETE /api/factories/{key}/layout/lines/{edge}, with `edge` as `<from>><to>` encoded: true on a 2xx (204), after
     * which that line is drawn on its computed path.
     */
    deleteLayoutLine(key, edge) {
      return deleteLine(key, edge, fetcher);
    },

    /**
     * GET /api/factories/{key}/stations: 200 `{ stations, broken, saveBy }`, the factory's station files as they are on disk
     * (see FactoryStationsResponse), 404 no factory with that key.
     */
    async getStations(key) {
      const path = `/api/factories/${encodeURIComponent(key)}/stations`;
      const res = await send(fetcher, path);
      if (res === "offline") return { kind: "offline" };
      if (res.status === 404) return { kind: "not-found" };
      if (res.status !== 200) throw new UnexpectedResponseError(`GET ${path}`, res.status);
      return { kind: "ok", files: await readJson<FactoryStationsResponse>(res) };
    },

    /** POST /api/factories/{key}/edits with `dryRun: true`: 200 `{ key, problems }`, the loader's faults; writes nothing. */
    async checkEdit(key, edit) {
      const res = await postEdit(fetcher, key, edit, true);
      if (res === "offline") return { kind: "offline" };
      if (res.status !== 200) throw new UnexpectedResponseError(`POST ${editsPath(key)}`, res.status);
      return { kind: "ok", problems: (await readJson<EditResponse>(res)).problems };
    },

    /**
     * POST /api/factories/{key}/edits: 200 saved into the folder, 201 `{ pullRequest, url }` opened as a pull request,
     * 422 `{ problems }` refused by the loader; any other status with `{ error }` is a refusal for that reason.
     */
    async saveEdit(key, edit) {
      const res = await postEdit(fetcher, key, edit, false);
      if (res === "offline") return { kind: "offline" };
      const body = await readJson<EditResponse | null>(res).catch(() => null);
      if (res.status === 200) return { kind: "saved" };
      if (res.status === 201 && typeof body?.pullRequest === "number" && typeof body.url === "string") {
        return { kind: "opened", pullRequest: body.pullRequest, url: body.url };
      }
      if (res.status === 422 && body !== null) return { kind: "problems", problems: body.problems };
      const message = errorMessage(body);
      if (message !== null) return { kind: "refused", message };
      throw new UnexpectedResponseError(`POST ${editsPath(key)}`, res.status);
    },

    /**
     * GET /api/work-items/{id}: 200 the work item with its run and the run's entries (see WorkItemDetailResponse),
     * 404 no work item with that id.
     */
    async getWorkItem(id) {
      const path = `/api/work-items/${encodeURIComponent(id)}`;
      const res = await send(fetcher, path);
      if (res === "offline") return { kind: "offline" };
      if (res.status === 404) return { kind: "not-found" };
      if (res.status !== 200) throw new UnexpectedResponseError(`GET ${path}`, res.status);
      const body = await readJson<WorkItemDetailResponse>(res);
      return { kind: "ok", item: toWorkItemDetail(body), seq: body.seq, wire: body };
    },

    /**
     * GET /api/work-items/{id}/agents/{station}/{number}: 200 that agent's latest run with its entries (see RunWire),
     * 404 no such work item or agent.
     */
    async getAgent(id, station, number) {
      const path = agentPath(id, station, number);
      const res = await send(fetcher, path);
      if (res === "offline") return { kind: "offline" };
      if (res.status === 404) return { kind: "not-found" };
      if (res.status !== 200) throw new UnexpectedResponseError(`GET ${path}`, res.status);
      return { kind: "ok", run: await readJson<AgentResponse>(res) };
    },

    /**
     * GET /api/usage: 200 `{ factories, pullRequests }`, the factories with their stations in route order and the
     * measured merged PRs oldest first, each `mergedAt` an RFC 3339 time (see UsageResponse).
     */
    async getUsage() {
      const res = await send(fetcher, "/api/usage");
      if (res === "offline") return { kind: "offline" };
      if (res.status !== 200) return { kind: "refused" };
      const usage = toUsage(await res.json().catch(() => null));
      return usage === null ? { kind: "unreadable" } : { kind: "ok", usage };
    },

    /** GET /api/activity[?since=<RFC 3339>]: 200 `{ events, more }`, the newest events across factories, newest first. */
    async getActivity(since) {
      const query = since === undefined ? "" : `?since=${encodeURIComponent(new Date(since).toISOString().replace(/\.\d{3}Z$/, "Z"))}`;
      const res = await send(fetcher, `/api/activity${query}`);
      if (res === "offline") return { kind: "offline" };
      if (res.status !== 200) return { kind: "refused" };
      return { kind: "ok", activity: await readJson<ActivityResponse>(res) };
    },

    /** GET /api/oauth/requests/{id}: 200 the request, which `valid` false marks as no longer answerable; 401 no session; 404 unknown. */
    async getOAuthRequest(id) {
      const path = `/api/oauth/requests/${encodeURIComponent(id)}`;
      const res = await send(fetcher, path);
      if (res === "offline") return { kind: "offline" };
      if (res.status === 401) return { kind: "signed-out" };
      if (res.status === 404 || res.status === 410) return { kind: "gone" };
      if (res.status !== 200) throw new UnexpectedResponseError(`GET ${path}`, res.status);
      const request = await readJson<OAuthRequestResponse>(res);
      return request.valid ? { kind: "ok", request } : { kind: "gone" };
    },

    /**
     * POST /api/oauth/requests/{id} `{ allow: true, name, tools, days }` or `{ allow: false }`: 200 `{ redirect }`,
     * 400 `{ error }` an approval breaking a rule, 401 no session, 404 unknown, 410 expired or answered already.
     */
    async answerOAuthRequest(id, answer) {
      const path = `/api/oauth/requests/${encodeURIComponent(id)}`;
      const res = await send(fetcher, path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(answer) });
      if (res === "offline") return { kind: "offline" };
      if (res.status === 401) return { kind: "signed-out" };
      if (res.status === 404 || res.status === 410) return { kind: "gone" };
      if (res.status === 400) return { kind: "refused", reason: errorMessage(await res.json().catch(() => null)) ?? "The factory refused the answer." };
      if (res.status !== 200) throw new UnexpectedResponseError(`POST ${path}`, res.status);
      return { kind: "ok", redirect: (await readJson<{ redirect: string }>(res)).redirect };
    },

    /** POST /api/work-items/{id}/retry: 204 the work item's failed station runs again. */
    async retryWorkItem(id) {
      const path = `/api/work-items/${encodeURIComponent(id)}/retry`;
      const res = await send(fetcher, path, { method: "POST" });
      if (res === "offline") return { kind: "offline" };
      if (res.status !== 204) throw new UnexpectedResponseError(`POST ${path}`, res.status);
      return { kind: "ok" };
    },

    retryItem(id) {
      return retryItem(id, fetcher);
    },

    /**
     * POST /api/work-items/{id}/agents/{station}/{number}/reply `{ text }`: 202 the waiting agent got the reply and
     * resumes with it, 409 the agent is not waiting for a reply.
     */
    async replyToAgent(id, station, number, text) {
      const path = `${agentPath(id, station, number)}/reply`;
      const request: ReplyRequest = { text };
      const res = await send(fetcher, path, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(request),
      });
      if (res === "offline") return { kind: "offline" };
      if (res.status === 202) return { kind: "ok" };
      if (res.status === 409) return { kind: "not-waiting" };
      throw new UnexpectedResponseError(`POST ${path}`, res.status);
    },

    /**
     * GET /api/work-items/{id}/events: server-sent events, each unnamed with JSON data (see WorkItemEventWire):
     * `{ type: "entry", entry }` a new run entry to append, `{ type: "status", status }` the work item's new status.
     * The server ends the stream after a done or failed status, so the feed closes itself there instead of reconnecting.
     */
    subscribeWorkItem(id, handlers) {
      const stop = openFeed(
        `/api/work-items/${encodeURIComponent(id)}/events`,
        {
          onMessage: (data) => {
            if (!isWorkItemEvent(data)) return;
            handlers.onEvent(data);
            if (data.type === "status" && !data.agent && (data.status === "done" || data.status === "failed")) {
              stop();
              handlers.onEnd?.();
            }
          },
          onOpen: () => handlers.onOpen(),
          onError: () => handlers.onError(),
        },
        streams,
      );
      return stop;
    },

    /**
     * GET /api/work-items/stream[?factory=<key>]: server-sent events named work-items with GET /api/work-items's body,
     * one on connect and one after each change, and pings while quiet; a quiet stream is polled from /api/work-items,
     * and a hidden follow only polls it every half minute. `listed` says the page already holds a list.
     */
    followWorkItems(factoryKey, events, hidden, listed) {
      return followFactory(factoryKey, eventStreams, fetcher, events, hidden, listed);
    },
  };
}
