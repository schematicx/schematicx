import { createApi, type Api } from "../api";
import type { Stream, StreamFactory } from "../lib/feed";
import { sentBody, strictFetch, type Answer, type RouteTable, type SentRequest } from "../lib/strictFetch";
import type { Route } from "../router";
import type {
  AgentWire,
  EditRequest,
  FactoryLayout,
  FactoryMapResponse,
  LineShape,
  RunEntryWire,
  RunWire,
  UsageResponse,
  WorkItemDetailResponse,
  WorkItemWire,
  WorkItemsResponse,
} from "../types";
import type { ChatEntry, WorkItemDetail, WorkItemSummary } from "../data/types";
import {
  DRAFT_PROBLEMS,
  EARLIER_AGENT_CHATS,
  FACTORIES,
  FACTORY_STATIONS,
  FACTORY_GRAPHS,
  FACTORY_LABEL,
  FACTORY_WORK_ITEMS,
  GITHUB_ERROR,
  JIRA_ERROR,
  GITHUB_WAITS,
  LIST_PULL_REQUESTS,
  MOVED_LAYOUT,
  PENDING_EDIT,
  REPOSITORIES,
  SAVE_PROBLEMS,
  SCHEDULED_ITEM,
  SHAPED_LAYOUT,
  SPAWN_WAITS,
  TRIGGER_LABEL,
  WAITING_ITEM,
  WORK_ITEMS,
  WORK_ITEM_DETAILS,
} from "./sample";
import { sampleUsage, USAGE_FACTORIES } from "./usage";
import { sampleActivity } from "./activity";
import { isOldWorkItemAddress, oldFactories, oldFactoryAnswers, oldWorkItemAnswers, oldWorkItems, type OldScene } from "./oldWorld";
import { oldActivity } from "./oldActivity";
import { snapshotStreams } from "./workItemsStreams";

/** Which work items and factories the server lists: Go's sample, or the old client's fixture world. */
export type World = "go" | "old";

const SIGN_IN_ANSWERS: Record<string, Answer> = {
  wrong: { status: 401 },
  locked: { status: 429, body: { retryAfterMinutes: 12 } },
  offline: "network down",
};

const SAMPLE_YEAR = 2026;
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

// The sample's "3 Dec 14:20" is read as local time, so the page formats it back to the same text in any time zone.
function startedAt(started: string): string {
  const [day, month, time] = started.split(" ");
  const [hour, minute] = (time ?? "").split(":").map(Number);
  return new Date(SAMPLE_YEAR, MONTHS.indexOf(month ?? ""), Number(day), hour, minute).toISOString();
}

function elapsedSeconds(elapsed: string): number {
  const [minutes, seconds] = elapsed.split(" ").map((part) => Number.parseInt(part, 10));
  return (minutes ?? 0) * 60 + (seconds ?? 0);
}

function toWire(item: WorkItemSummary, factory = item.factory): WorkItemWire {
  const { started, elapsed, status, ...rest } = item;
  const wire: WorkItemWire = { ...rest, factory, status: status === "waiting" ? "needs-input" : status, startedAt: startedAt(started) };
  if (elapsed !== undefined) wire.elapsedSeconds = elapsedSeconds(elapsed);
  return wire;
}

// The sample's times of day ("14:20", or "Done · 13:09") on the day the work item started.
function atClock(started: string, label: string): string {
  const [day, month] = started.split(" ");
  const clock = label.slice(-5);
  return startedAt(`${day} ${month} ${clock}`);
}

function toEntryWire(item: WorkItemDetail, entry: ChatEntry): RunEntryWire | null {
  switch (entry.kind) {
    case "issue":
      return { kind: "issue", title: entry.title, body: entry.body, label: item.issueLabel, at: atClock(item.started, entry.label) };
    case "handoff": {
      const { label, kind, ...handoff } = entry;
      return { kind, at: atClock(item.started, label), ...handoff };
    }
    case "done": {
      const { label, kind, next = "end", ...done } = entry;
      return { kind, at: atClock(item.started, label), next, ...done };
    }
    case "failed":
      return { kind: "failed", at: atClock(item.started, entry.label), text: entry.text };
    case "reply":
      return { kind: "reply", text: entry.text, at: atClock(item.started, item.startTime) };
    case "event": {
      const { label, text: _text, ...event } = entry;
      return { ...event, at: atClock(item.started, label) };
    }
    case "subissue": {
      const { label, text: _text, ...subissue } = entry;
      return { ...subissue, at: atClock(item.started, label) };
    }
    case "thinking":
    case "provider":
      return null;
    case "message":
    case "report":
    case "tools":
      return entry;
  }
}

// The sample's agents each show the work item's one run; a waiting run's last message is the agent's question.
function toRunWire(item: WorkItemDetail): RunWire {
  const outcome = item.chat.find((entry) => entry.kind === "done" || entry.kind === "failed");
  const entries = item.chat.map((entry) => toEntryWire(item, entry)).filter((entry) => entry !== null);
  const last = entries.at(-1);
  if (item.status === "waiting" && last?.kind === "message") {
    entries[entries.length - 1] = { kind: "question", text: last.text, at: atClock(item.started, item.startTime) };
  }
  const run: RunWire = {
    startedAt: atClock(item.started, item.startTime),
    elapsedSeconds: elapsedSeconds(item.duration),
    provider: item.agents.findLast((agent) => !agent.parent)?.provider ?? "claude",
    entries,
  };
  if (outcome && "label" in outcome) run.endedAt = atClock(item.started, outcome.label);
  if (item.status === "failed") run.failureReason = item.banner.body;
  return run;
}

function toDetailWire(item: WorkItemDetail): WorkItemDetailResponse {
  const { startTime: _startTime, banner: _banner, duration: _duration, chat: _chat, agents, pr, ...summary } = item;
  const run = toRunWire(item);
  const detail: WorkItemDetailResponse = {
    seq: 0,
    ...toWire({ ...summary, status: item.status === "queued" ? "running" : item.status }),
    run,
    waitingOnSpawns: 0,
    agents: agents.map(({ startTime, endTime, duration: _dur, provider = "claude", ...agent }): AgentWire => {
      const wire: AgentWire = { ...agent, provider, startedAt: atClock(item.started, startTime) };
      if (endTime !== undefined) wire.endedAt = atClock(item.started, endTime);
      return wire;
    }),
  };
  if (pr) detail.pr = pr;
  if (Object.hasOwn(SPAWN_WAITS, item.id)) detail.waitingOnSpawns = SPAWN_WAITS[item.id]!;
  const wait = Object.hasOwn(GITHUB_WAITS, item.id) ? GITHUB_WAITS[item.id] : undefined;
  if (wait) {
    detail.waitingOn = "github";
    detail.waitingFor = wait.waitingFor;
    detail.waitingPr = wait.waitingPr;
  }
  return detail;
}

function workItemAnswer(route: Route): Record<string, Answer> {
  const id = route.page === "work-item" ? route.id : undefined;
  if (id === undefined) return {};
  const path = `/api/work-items/${encodeURIComponent(id)}`;
  const item = Object.hasOwn(WORK_ITEM_DETAILS, id) ? WORK_ITEM_DETAILS[id] : undefined;
  if (!item) return { [`GET ${path}`]: { status: 404 }, [`POST ${path}/retry`]: { status: 204 } };
  const run = toRunWire(item);
  const earlier = EARLIER_AGENT_CHATS[id] ?? {};
  const agents = item.agents.map((agent): [string, Answer] => {
    const chat = earlier[`${agent.station}/${agent.number}`];
    const body = chat ? toRunWire({ ...item, chat, startTime: agent.startTime, duration: agent.duration, status: agent.status === "queued" ? "running" : agent.status }) : run;
    return [`GET ${path}/agents/${encodeURIComponent(agent.station)}/${agent.number}`, { status: 200, body }];
  });
  const replies = item.agents.map((agent): [string, Answer] => [
    `POST ${path}/agents/${encodeURIComponent(agent.station)}/${agent.number}/reply`,
    agent.status === "waiting" ? { status: 202 } : { status: 409, body: { error: "not waiting for a reply" } },
  ]);
  return {
    [`GET ${path}`]: { status: 200, body: toDetailWire(item) },
    ...Object.fromEntries(agents),
    ...Object.fromEntries(replies),
    [`POST ${path}/retry`]: { status: 204 },
  };
}

function activityAnswer(world: World): () => Answer {
  return () => ({ status: 200, body: world === "old" ? oldActivity(Date.now()) : sampleActivity(Date.now()) });
}

// A work item opened from an Activity row, whose page and way back the Activity page's server answers.
function openedFromActivity(route: Route): boolean {
  return route.page === "work-item" && route.params['back'] === "activity";
}

// A work item addressed as the old world addresses its own, by issue number or floor ref; Go's sample ids are `w-<n>`.
function oldWorkItemRoute(route: Route): boolean {
  return route.page === "work-item" && route.id !== undefined && isOldWorkItemAddress(route.id);
}

function goSampleWorkItemRoute(route: Route): boolean {
  return route.page === "work-item" && route.id !== undefined && Object.hasOwn(WORK_ITEM_DETAILS, route.id);
}

function oldWorkItemAnswer(route: Route, old: OldWorld): Record<string, Answer> {
  return route.page === "work-item" && route.id !== undefined ? oldWorkItemAnswers([route.id], old.scenes, old.pageStart) : {};
}

// The Activity page's rows open their work items, so its server answers each of them as their own page would.
function activityAnswers(route: Route, world: World, old: OldWorld): Record<string, Answer> {
  if (route.page !== "activity" && !openedFromActivity(route)) return {};
  if (world === "old") return oldWorkItemAnswers(new Set(oldActivity(Date.now()).events.map((event) => event.workItem)), old.scenes, old.pageStart);
  const ids = new Set(sampleActivity(Date.now()).events.map((event) => event.workItem));
  return Object.fromEntries([...ids].flatMap((id) => Object.entries(workItemAnswer({ page: "work-item", id, params: {}, flags: new Set() }))));
}

// A list item with its sample pull request, held for its merge when the sample says it waits.
function toListWire(item: WorkItemSummary): WorkItemWire {
  const wire = toWire(item);
  const pr = Object.hasOwn(LIST_PULL_REQUESTS, item.id) ? LIST_PULL_REQUESTS[item.id] : undefined;
  if (!pr) return wire;
  wire.pr = { number: pr.number, url: pr.url };
  if (pr.merged) wire.pr.merged = true;
  // The status stays as the design's work items list draws it, which has no needs-input row.
  if (pr.waiting) {
    wire.waitingOn = 'github';
    wire.waitingFor = 'pr_merged';
    wire.waitingPr = pr.number;
  }
  return wire;
}

// The Inbox and Issues add the waiting w-15, which the design's work items list has no row for.
function listItems(route: Route): WorkItemSummary[] {
  return [...(route.flags.has("scheduled") ? [SCHEDULED_ITEM] : []), ...(route.page === "inbox" || route.page === "issues" ? [WAITING_ITEM] : []), ...WORK_ITEMS];
}

// On #overview the list names a work item's station by its name, as the server and the map answer do, so a floor places
// it at its station; the list pages keep the titles their samples show.
const byStationName = (wire: WorkItemWire): WorkItemWire => ({ ...wire, station: wire.station.toLowerCase() });

function workItemsAnswer(route: Route, world: World, { scenes }: OldWorld): Answer {
  const goItems = listItems(route).map(toListWire);
  const items = world === "old" ? oldWorkItems(scenes) : route.page === "overview" ? goItems.map(byStationName) : goItems;
  const body: WorkItemsResponse = {
    items: route.flags.has("empty") || scenes.includes("empty") ? [] : items,
    repos: REPOSITORIES,
    factoryLabel: FACTORY_LABEL,
    triggerLabel: TRIGGER_LABEL,
    github: route.flags.has("github-error") ? { ok: false, error: GITHUB_ERROR } : { ok: true },
    jira: route.flags.has("jira-error") ? { ok: false, error: JIRA_ERROR } : { ok: true },
    unreadableRepos: route.flags.has("unreadable-repo") ? ["example/example"] : [],
  };
  return { status: 200, body };
}

// The design's sample merged PRs, ending on the page's own day.
function usageAnswer(): Answer {
  const pullRequests = sampleUsage(Date.now(), REPOSITORIES[0]!).map(({ floor, mergedAt, ...pr }) => ({ ...pr, factory: floor, mergedAt: new Date(mergedAt).toISOString() }));
  const body: UsageResponse = { factories: USAGE_FACTORIES, pullRequests };
  return { status: 200, body };
}

// The map's work items name their station as the server does, by its name rather than the title the sample shows.
function factoryMapAnswers(): Record<string, Answer> {
  return Object.fromEntries(
    FACTORIES.map((factory): [string, Answer] => {
      const graph = FACTORY_GRAPHS[factory.key]!;
      const { items, spawning } = FACTORY_WORK_ITEMS[factory.key]!;
      const live = spawning.flatMap((item) => item.agents).filter((a) => a.parent && (a.status === "running" || a.status === "queued"));
      const body: FactoryMapResponse = {
        ...factory,
        stations: graph.stations.map((station) => ({
          ...station,
          spawned: live.filter((a) => a.station.toLowerCase() === station.name).length,
        })),
        edges: graph.edges,
        workItems: items.map((item) => ({ ...toWire(item, factory.key), station: item.station.toLowerCase() })),
      };
      return [`GET /api/factories/${factory.key}/map`, { status: 200, body }];
    }),
  );
}

// A dry run finds DRAFT_PROBLEMS with `draft=problems` and nothing otherwise. A save is refused with SAVE_PROBLEMS with
// the flag `refusal`; otherwise it is written into the folder, or opened as PENDING_EDIT where saveBy is pull_request.
function definitionAnswers(route: Route): RouteTable {
  return Object.fromEntries(
    FACTORIES.flatMap((factory): [string, RouteTable[string]][] => {
      const files = FACTORY_STATIONS[factory.key]!;
      const edits = (request: SentRequest): Answer => {
        const { dryRun } = sentBody<EditRequest>(request);
        if (dryRun) return { status: 200, body: { key: factory.key, problems: route.params['draft'] === "problems" ? DRAFT_PROBLEMS : [] } };
        if (route.flags.has("refusal")) return { status: 422, body: { key: factory.key, problems: SAVE_PROBLEMS } };
        if (files.saveBy === "folder") return { status: 200, body: { key: factory.key, problems: [] } };
        return { status: 201, body: { key: factory.key, problems: [], ...PENDING_EDIT } };
      };
      return [
        [`GET /api/factories/${factory.key}/stations`, { status: 200, body: files }],
        [`POST /api/factories/${factory.key}/edits`, edits],
      ];
    }),
  );
}

// With the flag `pending`, each factory saved by pull request has PENDING_EDIT open.
function factoriesAnswer(route: Route): Answer {
  const pending = route.flags.has("pending");
  const body = FACTORIES.map((f) => (pending && FACTORY_STATIONS[f.key]?.saveBy === "pull_request" ? { ...f, pendingEdits: [PENDING_EDIT] } : f));
  return { status: 200, body };
}

// Full's stored layout starts as the moved sample with `layout=moved` and the shaped one with `layout=shaped`; otherwise,
// and for every other factory, nothing is stored. A PUT stores its body and a DELETE forgets it, for later GETs; a PUT
// of one station's position or one line's shape sets that entry, and a DELETE of one line forgets that line's shape.
function layoutAnswers(route: Route): RouteTable {
  const samples: Record<string, FactoryLayout> = { moved: MOVED_LAYOUT, shaped: SHAPED_LAYOUT };
  const chosen = route.params['layout'];
  const full = chosen !== undefined && Object.hasOwn(samples, chosen) ? samples[chosen]! : EMPTY_LAYOUT;
  const stored = new Map(FACTORIES.map((factory) => [factory.key, factory.key === "full" ? full : EMPTY_LAYOUT]));
  return Object.fromEntries(
    FACTORIES.flatMap((factory): [string, RouteTable[string]][] => {
      const path = `/api/factories/${factory.key}/layout`;
      return [
        [`GET ${path}`, () => ({ status: 200, body: stored.get(factory.key) })],
        [
          `PUT ${path}`,
          (request) => {
            const body = sentBody<FactoryLayout>(request);
            stored.set(factory.key, body);
            return { status: 200, body };
          },
        ],
        [
          `DELETE ${path}`,
          () => {
            stored.set(factory.key, EMPTY_LAYOUT);
            return { status: 204 };
          },
        ],
        ...FACTORY_GRAPHS[factory.key]!.stations.map(({ name }): [string, RouteTable[string]] => [
          `PUT ${path}/pos/${encodeURIComponent(name)}`,
          (request) => {
            const { pos, lines } = stored.get(factory.key)!;
            const next = { pos: { ...pos, [name]: sentBody<[number, number]>(request) }, lines };
            stored.set(factory.key, next);
            return { status: 200, body: next };
          },
        ]),
        ...FACTORY_GRAPHS[factory.key]!.edges.map(({ from, to }): [string, RouteTable[string]] => [
          `PUT ${path}/lines/${encodeURIComponent(`${from}>${to}`)}`,
          (request) => {
            const { pos, lines } = stored.get(factory.key)!;
            const next = { pos, lines: { ...lines, [`${from}>${to}`]: sentBody<LineShape>(request) } };
            stored.set(factory.key, next);
            return { status: 200, body: next };
          },
        ]),
        ...FACTORY_GRAPHS[factory.key]!.edges.map(({ from, to }): [string, RouteTable[string]] => [
          `DELETE ${path}/lines/${encodeURIComponent(`${from}>${to}`)}`,
          () => {
            const { pos, lines } = stored.get(factory.key)!;
            const rest = { ...lines };
            delete rest[`${from}>${to}`];
            stored.set(factory.key, { pos, lines: rest });
            return { status: 204 };
          },
        ]),
      ];
    }),
  );
}

const EMPTY_LAYOUT: FactoryLayout = { pos: {}, lines: {} };

function unknownFactoryAnswer(route: Route): Record<string, Answer> {
  const key = route.page === "overview" ? route.params['factory'] : undefined;
  if (key === undefined || FACTORIES.some((f) => f.key === key)) return {};
  return { [`GET /api/factories/${encodeURIComponent(key)}/map`]: { status: 404, body: { error: "no such factory" } } };
}

// Handlers are set after the factory returns, so the stream answers on a later task, as EventSource does.
function quietStreams(failing: boolean): StreamFactory {
  return () => {
    const stream: Stream = { onopen: null, onmessage: null, onerror: null, close: () => clearTimeout(timer) };
    const timer = setTimeout(() => {
      const event = new Event(failing ? "error" : "open");
      if (failing) stream.onerror?.(event);
      else stream.onopen?.(event);
    }, 0);
    return stream;
  };
}

const OLD_WORLD_PAGES = ["issues", "inbox", "prs", "activity"];

/**
 * The server as the fixtures page shows it: signed out on `#token…`, and signing in as `state=` says.
 * On `#issues`, `#inbox`, `#prs` and `#activity` GET /api/work-items and GET /api/factories answer the old client's
 * fixture world (oldWorkItems on the floors oldFactories), and GET /api/activity its sample history (oldActivity), so
 * the Issues, Inbox, Pull requests and Activity pages show the old world's states. On `#activity` each work item
 * of that history answers too, so a row opens its page, and `#work-item/<id>/back=activity` answers the same. A work item
 * addressed by its issue number or floor ref (`#work-item/118`, `#work-item/M-9`) answers from the old world too, its
 * agents, pull requests, sub-issues and fail reason as the old world has them, and 404 for one it lacks. A state
 * opens the page with no route and clicks the Issues link, the Inbox tile, the Pull requests link or the
 * Activity link, and the page builds a new server on every hashchange unless sameServer holds, so the click gets it.
 * The old world's `scenes` vary it there as the old page's do: `agents` puts #118's second Review agent to work, and
 * `prs-only` keeps only #140's and #118's of core's PRs, and `spawns-back` gives #12 Review spawns, one of them still out.
 * `one-floor` lists only core, so the building has a single floor, and `linear-failed` puts the Linear C-135 in the Inbox.
 * With `overviewWorld` "old", `#overview` answers the old world too: the building and each floor's map of its floors
 * (oldFactoryAnswers), so their rows and chips open the old world's work items. The old world's states ask for it.
 * So does a work item page, where one of Go's sample work items (`#work-item/w-13`) still answers from Go's sample.
 * A run the old world starts with the page starts at `pageStart` (UTC RFC 3339), by default the old world's clock.
 * Every other page answers the Go sample, as goSampleApi does.
 */
export function fakeApi(route: Route, scenes: readonly OldScene[] = [], { overviewWorld = "go", pageStart }: FakeApiOptions = {}): Api {
  const oldAsked = overviewWorld === "old" && (route.page === "overview" || route.page === "work-item");
  const old = OLD_WORLD_PAGES.includes(route.page) || openedFromActivity(route) || oldWorkItemRoute(route) || oldAsked;
  return fakeServer(route, old ? "old" : "go", { scenes, pageStart });
}

/**
 * The world the building and floors answer for a fixtures page's query: `?world=old` asks for the old world, as the
 * demo page's state links do, but the `go-floors` scene keeps Go's sample, as the old world has no Full and a different Minimal.
 */
export function overviewWorldOf(search: string): World {
  const query = new URLSearchParams(search);
  const goFloors = (query.get("scene") ?? "").split(",").includes("go-floors");
  return query.get("world") === "old" && !goFloors ? "old" : "go";
}

/** How fakeApi's old world is asked for beyond its scenes. */
export interface FakeApiOptions {
  overviewWorld?: World;
  pageStart?: string;
}

/**
 * The server with Go's sample on every page, `#issues`, `#inbox` and `#prs` included.
 * The flag `empty` empties the work items list (on `#issues` and `#inbox` too); `github-error` makes GitHub unreadable; `jira-error` makes Jira unreadable; `unreadable-repo`
 * names example/example as a repository GitHub can't read; `scheduled`
 * adds a scheduled work item at the top of the list. On `#issues` and `#inbox` the list also holds WAITING_ITEM, so every
 * status has a row.
 * `#work-item/<id>` answers from the sample's work item details, 404 for any other id, and each agent with the
 * work item's run, or with its own from EARLIER_AGENT_CHATS; Retry answers 204, and a reply 202 to a waiting agent,
 * 409 to any other. A work item in SPAWN_WAITS waits on that many of its spawned agents.
 * `/api/usage` answers the design's sample merged PRs, the last of them today, and the factories bugs, core and minimal.
 * `/api/activity` answers the sample events of both factories over the last days, the newest today; on `#activity` each
 * of their work items answers too, so a row opens its page.
 * A work item's event stream opens and stays quiet; with the flag `offline` it fails at once, so the chat polls.
 * The work items stream sends what GET /api/work-items answers on open, then stays quiet.
 * GET /api/factories lists FACTORIES, and each one's map answers from FACTORY_GRAPHS and FACTORY_WORK_ITEMS; any other
 * key answers 404. Each factory's station files answer from FACTORY_STATIONS, and its edits as definitionAnswers says.
 * Each factory's stored layout answers as layoutAnswers says.
 */
export function goSampleApi(route: Route): Api {
  return fakeServer(route, "go");
}

// The old world's scenes, and when a run that began with the page started; undefined is the old world's clock.
interface OldWorld {
  scenes: readonly OldScene[];
  pageStart?: string | undefined;
}

function fakeServer(route: Route, world: World, old: OldWorld = { scenes: [] }): Api {
  const state = route.params['state'];
  const fetcher = strictFetch({
      "GET /api/session": { status: route.page === "token" ? 401 : 204 },
      "POST /api/session": (state !== undefined && Object.hasOwn(SIGN_IN_ANSWERS, state) && SIGN_IN_ANSWERS[state]) || {
        status: 204,
      },
      "GET /api/work-items": workItemsAnswer(route, world, old),
      "GET /api/usage": () => usageAnswer(),
      "GET /api/activity": activityAnswer(world),
      "GET /api/factories": world === "old" ? { status: 200, body: oldFactories(old.scenes) } : factoriesAnswer(route),
      ...(world === "old" ? oldFactoryAnswers(old.scenes) : { ...factoryMapAnswers(), ...definitionAnswers(route), ...layoutAnswers(route), ...unknownFactoryAnswer(route) }),
      ...(world === "old" && !goSampleWorkItemRoute(route) ? oldWorkItemAnswer(route, old) : workItemAnswer(route)),
      ...activityAnswers(route, world, old),
  });
  return createApi(fetcher, quietStreams(route.flags.has("offline")), snapshotStreams(fetcher));
}

// The flags that change what fakeApi answers on #issues and #prs; the pages' filters, sort and open menu do not.
const LIST_SERVER_FLAGS = ["empty", "github-error", "jira-error", "unreadable-repo", "offline"];
const LIST_PAGES = ["issues", "prs", "activity"];

// A floor writes its own hashes as it opens a station, zooms, or enters and leaves edit mode; they drop the segments that
// set up the server (`draft=`, `layout=`, `refusal`), so the server a state loaded with stays.
const floorOf = (route: Route) => (route.page === "overview" ? route.params['factory'] : undefined);

/**
 * Whether fakeApi answers `next` as it does `shown`: for two routes on the same one of #issues, #prs and #activity, and
 * between #activity and a work item opened from it, with the same server flags; and for two routes on the same floor.
 */
export function sameServer(shown: Route, next: Route): boolean {
  const floor = floorOf(shown);
  if (floor !== undefined && floorOf(next) === floor) return shown.flags.has("offline") === next.flags.has("offline");
  const page = (route: Route) => (openedFromActivity(route) ? "activity" : route.page);
  return (
    LIST_PAGES.includes(page(shown)) &&
    page(next) === page(shown) &&
    LIST_SERVER_FLAGS.every((flag) => shown.flags.has(flag) === next.flags.has(flag))
  );
}

/** The states in which the fixtures page pastes the sample token and presses Continue. */
export const SIGN_IN_STATES = Object.keys(SIGN_IN_ANSWERS);
