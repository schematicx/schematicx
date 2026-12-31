import { useCallback, useEffect, useMemo, useReducer, useRef, useState, type RefObject } from "react";
import { flushSync } from "react-dom";
import { toWorkItemList, type Api, type FactoriesResult, type WorkItemsResult } from "./api";
import { Gate } from "./Gate";
import { AllowPage } from "./components/AllowPage";
import { FACTORY_NAME, Sidebar, type FactoryPageId } from "./components/Sidebar";
import { SidebarToggle } from "./components/SidebarToggle";
import { WorkItemNotFound } from "./components/WorkItemNotFound";
import { WorkItemHeader } from "./components/WorkItemHeader";
import { Overview } from "./components/Overview";
import { AgentChat } from "./components/AgentChat";
import { ChatView } from "./components/ChatView";
import { MetricsPage } from "./components/MetricsPage";
import { IssuesPage } from "./components/IssuesPage";
import { PullRequestsPage } from "./components/PullRequestsPage";
import { ActivityPage } from "./components/ActivityPage";
import { InboxPage } from "./components/InboxPage";
import { AccountMenu } from "./components/AccountMenu";
import { Breadcrumb } from "./components/Breadcrumb";
import { TopBar } from "./components/TopBar";
import { agentHref, agentName, agentPageHref, isCurrentAgent, chatAgent, otherAgent, stationTitle, stationTitleIn } from "./lib/agents";
import type { BackPage } from "./lib/backRoute";
import { breadcrumb, originCrumbs, otherAgentCrumb, type Crumb } from "./lib/breadcrumb";
import { organisationOf } from "./lib/organisation";
import { originFloor, originHash, originOf, originSegments, type WorkItemOrigin } from "./lib/workItemOrigin";
import { askedOf, sendReply } from "./lib/chatFeed";
import { NO_LIVE_WORK_ITEM, reduceLiveWorkItem, toAgentChat } from "./lib/workItems";
import { toPageWorkItem } from "./lib/workItemPage";
import type { FactoryWire } from "./types";
import type { AgentView, WorkItem as PageItem } from "./issueTypes";
import type { AgentSummary, WorkItemDetail } from "./data/types";
import { METRICS_START, type LoadedUsage, metricsHash, metricsRouteFromHash, useUsage } from "./lib/usage";
import { useRoute, type Route } from "./router";
import { buildingFloors, floorSnapshot, issueFloors, issueWorkItems } from "./lib/issueItems";
import { ISSUES_START, issuesHash, issuesRouteFromHash, type IssuesRoute } from "./lib/issues";
import { POLL_INTERVAL_MS, useAnswer } from "./lib/useAnswer";
import { useFeed } from "./lib/feed";
import { usePageVisible } from "./lib/visibility";
import { buildingHash, overviewHash, overviewRouteFromHash, workItemFromOverviewHash } from "./lib/overviewRoute";
import { PRS_START, prsHash, prsRouteFromHash } from "./lib/pullRequests";
import { ACTIVITY_START, activityHash, activityRouteFromHash, useActivity, type Activity as ActivityHistory } from "./lib/activity";
import { INBOX_START, inboxHash, inboxItems, inboxRouteFromHash } from "./lib/inbox";
import { findFromHash, hashWithFind } from "./lib/search";
import { useNarrowViewport, useSidebarLayout } from "./lib/sidebarLayout";
import { NoFactory } from "./components/NoFactory";
import { PageWaiting, WaitingClock } from "./components/PageWaiting";
import { FactoryOverviewPage } from "./components/FactoryOverviewPage";
import { Building, type Viewport } from "./components/Building";
import "./styles.css";
import "./styles/go-tokens.css";
import "./styles/app.css";
import "./styles/work-item.css";
import "./styles/go-map.css";

export { POLL_INTERVAL_MS } from "./lib/useAnswer";

/** How far `scroll=mid` scrolls the chat's output, in px. */
// Not the 520 the old design asked for: its reference settled at 509 once its fonts swapped in, and states keep that.
const SCROLL_MID = 509;

// Retry for a failed work item; `failed` is set while the last Retry did not reach the server.
function useRetry(api: Api, id: string, after: () => unknown) {
  const [failed, setFailed] = useState(false);
  const retry = useCallback(async () => {
    const result = await api.retryWorkItem(id).catch(() => ({ kind: "offline" }) as const);
    setFailed(result.kind === "offline");
    if (result.kind === "ok") await after();
  }, [api, id, after]);
  return { retry, failed };
}

type Answered<R extends { kind: string }> = { answer?: Exclude<R, { kind: "offline" }> | undefined; offline: boolean };

// The work items and the factories, read once for the sidebar and every page that lists them.
interface Lists {
  workItems: Answered<WorkItemsResult>;
  factories: Answered<FactoriesResult>;
}

// A page without its data yet: still loading, or failed to load (`offline`) and trying again.
const waitingState = (offline: boolean) => (offline ? "failed" : "loading");

const OVERVIEW_BAR = (
  <div className="bar" data-testid="page-bar">
    <h1 className="bar-title">Overview</h1>
  </div>
);

// Without `fixed`, the route is read from the hash on each render. A choice re-renders the page from the hash it wrote
// at once, rather than on the hashchange that fires later, so input that follows at once builds on the new route.
function Issues({ lists, fixed }: { lists: Lists; fixed?: IssuesRoute }) {
  const [, rerender] = useReducer((n: number) => n + 1, 0);
  const fixedQuery = fixed?.q ?? "";
  useEffect(() => {
    if (fixedQuery !== "") window.location.replace(issuesHash({ ...ISSUES_START, q: fixedQuery }));
  }, [fixedQuery]);
  const route = fixed ?? issuesRouteFromHash(window.location.hash) ?? ISSUES_START;
  const { answer, offline } = lists.workItems;
  const factories = lists.factories;
  // Waits for the factories too, so a `floor=` route does not first show as All.
  if (!answer || (!factories.answer && !factories.offline)) return <PageWaiting state={waitingState(offline)} />;
  const known = factories.answer?.factories ?? [];
  const list = answer.list;
  return (
    <IssuesPage
      workItems={issueWorkItems(list.wire, known)}
      floors={issueFloors(known)}
      route={route}
      start={{ repositories: list.repositories, factoryLabel: list.factoryLabel, triggerLabel: list.triggerLabel }}
      githubError={list.githubError}
      jiraError={list.jiraError}
      unreadableRepos={list.unreadableRepos}
      onRoute={(next, write) => {
        const hash = issuesHash(next);
        if (write === "replace") window.location.replace(hash);
        else window.location.hash = hash;
        rerender();
      }}
      onOpen={(_floor, id) => {
        window.location.hash = `#work-item/${encodeURIComponent(id)}${originSegments({ page: "issues", factory: null })}`;
      }}
    />
  );
}

function PullRequests({ lists }: { lists: Lists }) {
  const [, rerender] = useReducer((n: number) => n + 1, 0);
  const { answer, offline } = lists.workItems;
  const factories = lists.factories;
  // Waits for the factories too, so a `floor=` route does not first show as All.
  if (!answer || (!factories.answer && !factories.offline)) return <PageWaiting state={waitingState(offline)} />;
  const known = factories.answer?.factories ?? [];
  const route = prsRouteFromHash(window.location.hash) ?? PRS_START;
  return (
    <PullRequestsPage
      workItems={issueWorkItems(answer.list.wire, known)}
      floors={issueFloors(known)}
      route={route}
      onRoute={(next, write) => {
        const hash = prsHash(next);
        if (write === "replace") window.location.replace(hash);
        else window.location.hash = hash;
        rerender();
      }}
      onSelect={(_floor, id) => {
        window.location.hash = `#work-item/${encodeURIComponent(id)}${originSegments({ page: "prs", factory: null })}`;
      }}
    />
  );
}

function Activity({ activity, lists }: { activity: ActivityHistory; lists: Lists }) {
  const [, rerender] = useReducer((n: number) => n + 1, 0);
  if (activity.state !== "loaded") return <PageWaiting state={activity.state} top={<TopBar title="Activity" />} />;
  const route = activityRouteFromHash(window.location.hash) ?? ACTIVITY_START;
  return (
    <ActivityPage
      events={activity.events}
      floors={lists.factories.answer?.factories ?? []}
      route={route}
      onRoute={(next, write) => {
        const hash = activityHash(next);
        if (write === "replace") window.location.replace(hash);
        else window.location.hash = hash;
        rerender();
      }}
      onOpen={(event) => {
        window.location.hash = `#work-item/${encodeURIComponent(event.workItem)}${originSegments({ page: "activity", factory: null })}`;
      }}
    />
  );
}

// An Inbox row and a sidebar search result are jumps, so the work item's breadcrumb and Esc lead to Work items.
const JUMP_ORIGIN: WorkItemOrigin = { page: "issues", factory: null };

function Inbox({ lists }: { lists: Lists }) {
  const { answer, offline } = lists.workItems;
  if (!answer) return <PageWaiting state={waitingState(offline)} top={<TopBar title="Inbox" />} />;
  const factories = lists.factories.answer?.factories ?? [];
  const route = inboxRouteFromHash(window.location.hash) ?? INBOX_START;
  return (
    <InboxPage
      items={inboxItems(issueWorkItems(answer.list.wire, factories), route.q)}
      floors={factories}
      route={route}
      onRoute={(next) => {
        window.location.hash = inboxHash(next);
      }}
      onOpen={(_factory, id) => {
        window.location.hash = `#work-item/${encodeURIComponent(id)}${originSegments(JUMP_ORIGIN)}`;
      }}
    />
  );
}

const openHash = (hash: string) => () => {
  window.location.hash = hash;
};

// The page a work item was opened from, the floors that name its floor crumb, and the pages as last left that its
// crumbs and Esc go back to.
interface Trail {
  origin: WorkItemOrigin;
  floors: FactoryWire[];
  building: string;
  activity: string;
}

const trailBack = (trail: Trail, ownFloor: string | null) => originHash(trail.origin, { ownFloor, building: trail.building, activity: trail.activity });

// One from an issue is named by its floor ref, `C-42 <title>`, as the old client named it; a scheduled one by its title.
const itemLabel = (item: WorkItemDetail) => (item.scheduledBy ? item.title : `${item.id} ${item.title}`);

const BACK_TEST_IDS: Record<BackPage, string> = {
  issues: "crumb-work-items",
  prs: "crumb-prs",
  activity: "crumb-activity",
  building: "crumb-overview",
  floor: "crumb-factory",
};

// The old breadcrumb's path from the trail's page to the work item, or to the agent whose page is shown.
function workItemCrumbs(item: WorkItemDetail, trail: Trail, agent: AgentSummary | null = null): Crumb[] {
  const { origin, floors } = trail;
  const back = openHash(trailBack(trail, item.factory));
  const floorKey = originFloor(origin, item.factory);
  const crumbs = breadcrumb({
    origin: origin.page,
    floor: floorKey === null ? null : { key: floorKey, name: floors.find((f) => f.key === floorKey)?.name ?? null },
    workItem: { ref: `#${item.issue}`, title: item.title },
    agent: agent && { label: agentName(item.agents, agent) },
    actions: { building: openHash(trail.building), back, workItem: openHash(`#work-item/${item.id}${originSegments(origin)}`) },
  });
  const itemIndex = crumbs.length - (agent ? 2 : 1);
  return crumbs.map((crumb, index) => {
    if (index === itemIndex) return { ...crumb, label: itemLabel(item), testId: agent ? "crumb-work-item" : "crumb-current" };
    if (index > itemIndex) return { ...crumb, testId: "crumb-current" };
    return { ...crumb, testId: crumb.open === back ? BACK_TEST_IDS[origin.page ?? "issues"] : "crumb-overview" };
  });
}

function otherAgentAside(item: WorkItemDetail, agent: AgentSummary, { origin }: Trail, href = agentHref): Crumb | null {
  const other = otherAgent(item.agents, agent);
  return other ? otherAgentCrumb(agentName(item.agents, other), openHash(href(item, other, originSegments(origin)))) : null;
}

const agentPageHrefOf = (item: WorkItemDetail, agent: AgentSummary, origin = "") => agentPageHref(item.id, agent, origin);

function NotFound() {
  return (
    <>
      <Breadcrumb crumbs={[{ label: "Work items", open: openHash("#issues"), testId: "crumb-work-items" }, { label: "Not found", open: null, testId: "crumb-current" }]} />
      <WorkItemNotFound />
    </>
  );
}

// The breadcrumb of a work item or agent page that has no work item yet to name: the trail's page, then "Work item".
function WorkItemWaiting({ offline, trail }: { offline: boolean; trail: Trail }) {
  const { origin, floors } = trail;
  const back = openHash(trailBack(trail, null));
  const floorKey = originFloor(origin, null);
  const floor = floorKey === null ? null : { key: floorKey, name: floors.find((f) => f.key === floorKey)?.name ?? null };
  const crumbs = originCrumbs(origin.page, floor, { building: openHash(trail.building), back }).map((crumb) => ({
    ...crumb,
    testId: crumb.open === back ? BACK_TEST_IDS[origin.page ?? "issues"] : "crumb-overview",
  }));
  return <PageWaiting state={waitingState(offline)} top={<Breadcrumb crumbs={[...crumbs, { label: "Work item", open: null, testId: "crumb-current" }]} />} />;
}

const isTypingTarget = (target: EventTarget | null) =>
  target instanceof Element && (target.matches("input, textarea, select") || target.closest('[contenteditable]:not([contenteditable="false"])') !== null);

// On window, so a document listener that takes the key first (a menu, the drawer) can mark it handled.
function useEscapeTo(hash: string) {
  useEffect(() => {
    const back = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.isComposing || event.defaultPrevented || isTypingTarget(event.target)) return;
      if (document.querySelector('[role="menu"], [role="listbox"]') !== null) return;
      event.preventDefault();
      window.location.hash = hash;
    };
    window.addEventListener("keydown", back);
    return () => window.removeEventListener("keydown", back);
  }, [hash]);
}

interface WorkItemProps {
  api: Api;
  id: string;
  trail: Trail;
  factories: FactoryWire[];
}

// The old client's work item page, asked for again every POLL_INTERVAL_MS and whenever its stream says it changed.
function WorkItem({ api, id, trail, factories }: WorkItemProps) {
  const { answer, offline, reload } = useAnswer(useCallback(() => api.getWorkItem(id), [api, id]), { poll: true });
  const [timelineExpanded, setTimelineExpanded] = useState(false);
  useEscapeTo(trailBack(trail, answer?.kind === "ok" ? answer.item.factory : null));
  const visible = usePageVisible();
  // The issue entry marks the actual start of a queued visit, which can differ from its move time. A hidden page holds
  // no stream, so background tabs leave the browser's connections to the address free; opening again asks again.
  useEffect(() => {
    if (!visible) return;
    return api.subscribeWorkItem(id, {
      onEvent: (event) =>
        (event.type === "moved" || event.type === "status" || event.entry.kind === "issue") &&
        reload(),
      onOpen: reload,
      onError: () => {},
    });
  }, [api, id, reload, visible]);
  const retry = useCallback(async () => {
    const result = await api.retryItem(id);
    if (result.ok) reload();
    return result;
  }, [api, id, reload]);
  if (!answer) return <WorkItemWaiting offline={offline} trail={trail} />;
  if (answer.kind !== "ok") return <NotFound />;
  const { item, wire } = answer;
  const factory = factories.find((f) => f.key === wire.factory);
  const { workItem, stations } = toPageWorkItem(wire, factory);
  const openAgent = (station: string, number?: number) => {
    const atStation = item.agents.filter((a) => a.station === station);
    const agent = number === undefined ? atStation.at(-1) : atStation.find((a) => a.number === number);
    if (!agent) return;
    window.location.hash = agentPageHref(item.id, agent, originSegments(trail.origin));
  };
  return (
    <div className="ticket-page" data-testid="page-ticket">
      <Breadcrumb crumbs={workItemCrumbs(item, trail)} />
      <WorkItemHeader
        workItem={workItem}
        stations={stations}
        floor={factory && { key: factory.key, name: factory.name }}
        onFloor={(key) => (window.location.hash = overviewHash(key))}
      />
      <Overview
        key={workItem.id}
        workItem={workItem}
        stations={stations}
        onOpenStation={openAgent}
        onMessageStation={openAgent}
        timelineExpanded={timelineExpanded}
        onExpandTimeline={() => setTimelineExpanded(true)}
        onRetry={retry}
      />
    </div>
  );
}

interface AgentPageProps {
  api: Api;
  id: string;
  /** The agent's station and its number there. */
  agent: { station: string; number: number };
  trail: Trail;
  factories: FactoryWire[];
  /** The reply typed in this agent's chat, kept while the person looks elsewhere. */
  draft: string;
  onDraft: (text: string) => void;
}

// Go ends the agent that holds a work item on GitHub as done; it is the newest main-line agent at the held station.
function heldOnGithub(workItem: PageItem, view: AgentView): boolean {
  if (workItem.waitingOn !== "github" || view.parent !== undefined) return false;
  return workItem.agents.findLast((a) => a.station === workItem.currentStation && a.parent === undefined) === view;
}

// The old client's agent page: its chat polls the agent's run, the header and breadcrumb the work item.
function AgentPage({ api, id, agent: wanted, trail, factories, draft, onDraft }: AgentPageProps) {
  const { answer, offline } = useAnswer(useCallback(() => api.getWorkItem(id), [api, id]), { poll: true });
  const back = `#work-item/${id}${originSegments(trail.origin)}`;
  useEscapeTo(back);
  if (!answer) return <WorkItemWaiting offline={offline} trail={trail} />;
  if (answer.kind !== "ok") return <NotFound />;
  const { item, wire } = answer;
  const summary = item.agents.find((a) => a.station === wanted.station && a.number === wanted.number);
  const { workItem, stations } = toPageWorkItem(wire, factories.find((f) => f.key === wire.factory));
  const view = workItem.agents.find((a) => a.station === wanted.station && a.number === wanted.number);
  if (!summary || !view) return <NotFound />;
  const station = stations.find((s) => s.name === view.station) ?? { name: view.station, title: stationTitle(view.station), agent: true };
  return (
    <div className="ticket-page" data-testid="page-agent">
      <Breadcrumb crumbs={workItemCrumbs(item, trail, summary)} aside={otherAgentAside(item, summary, trail, agentPageHrefOf)} />
      <WorkItemHeader workItem={workItem} stations={stations} agent={view} />
      <ChatView
        workItem={workItem}
        station={station}
        agent={view.number}
        view={{ state: heldOnGithub(workItem, view) ? "waiting" : view.state, session: view.session, startedAt: view.startedAt }}
        stationTitle={stationTitleIn(stations)}
        draft={draft}
        onDraft={onDraft}
        api={api}
        retryable={isCurrentAgent(item, summary)}
        onEscape={() => (window.location.hash = back)}
      />
    </div>
  );
}

// The work item, kept up to date by its event stream. Each time the stream opens it is asked for once, since changes
// made before the stream was listening are not sent; until that answer comes, while the stream is down, or while an
// event shows a change was missed, it is polled. `offline` is set while the stream is down or no answer can be had.
// The stream ends once the item is done or failed; it is opened again when the item shows running or waiting again.
function useLiveWorkItem(api: Api, id: string) {
  const [live, dispatch] = useReducer(reduceLiveWorkItem, NO_LIVE_WORK_ITEM);
  const [streamDown, setStreamDown] = useState(false);
  const [unreachable, setUnreachable] = useState(false);
  const [owed, setOwed] = useState(false);
  const [ended, setEnded] = useState(false);
  const opens = useRef(0);

  const refresh = useCallback(async () => {
    const asked = opens.current;
    try {
      const result = await api.getWorkItem(id);
      setUnreachable(result.kind === "offline");
      if (result.kind === "offline") return;
      if (result.kind === "ok") dispatch({ type: "answer", item: result.item, seq: result.seq });
      else dispatch({ type: "not-found" });
      // Only an answer asked for after the latest open holds every change made before the stream listened.
      if (asked === opens.current) setOwed(false);
    } catch {
      setUnreachable(true);
    }
  }, [api, id]);

  const visible = usePageVisible();

  // A hidden page holds no stream; showing it again opens one, whose open asks for the item again.
  useEffect(() => {
    if (ended || !visible) return;
    void refresh();
    return api.subscribeWorkItem(id, {
      onEvent: (event) => dispatch({ type: "event", event }),
      onOpen: () => {
        opens.current += 1;
        setStreamDown(false);
        setOwed(true);
        void refresh();
      },
      onError: () => setStreamDown(true),
      onEnd: () => {
        setStreamDown(false);
        // The stream sends every change before its end status, so nothing is owed; a gap still shows as `behind`.
        setOwed(false);
        setEnded(true);
      },
    });
  }, [api, id, refresh, ended, visible]);

  // Another tab may have retried an ended item while this one was hidden, so showing it owes an answer, polled until one
  // comes; an answer that is running or waiting opens the stream again. Like an open, each return starts a new request
  // generation, so an answer asked for on an earlier return cannot clear this one's debt.
  const endedNow = useRef(ended);
  useEffect(() => {
    endedNow.current = ended;
  }, [ended]);
  useEffect(() => {
    if (!visible || !endedNow.current) return;
    opens.current += 1;
    setOwed(true);
    void refresh();
  }, [visible, refresh]);

  // A stream can end on a failure the shown item lacks; a newer change that is still going means a retry came since.
  const going = live.item?.status === "running" || live.item?.status === "waiting";
  useEffect(() => {
    if (going) setEnded(false);
  }, [going, live.seq]);

  const behind = live.item !== undefined && live.pending.length > 0;
  useEffect(() => {
    if (behind) void refresh();
  }, [behind, refresh]);

  const offline = streamDown || (unreachable && live.item === undefined);
  const polling = offline || behind || owed;
  useEffect(() => {
    if (!polling) return;
    const poll = setInterval(() => void refresh(), POLL_INTERVAL_MS);
    return () => clearInterval(poll);
  }, [polling, refresh]);

  return { item: live.item, offline, refresh };
}

interface OtherAgentChatProps {
  api: Api;
  item: WorkItemDetail;
  agent: AgentSummary;
  offline: boolean;
  trail: Trail;
  onReply?: ((text: string) => Promise<string | null>) | undefined;
}

// An agent other than the current one: an earlier agent, or a spawned agent. Its entries come from the agent endpoint,
// read again whenever an event of the spawned agent gives it a new summary in `item`.
function OtherAgentChat({ api, item, agent, offline, trail, onReply }: OtherAgentChatProps) {
  const { id, issue } = item;
  const { station, number } = agent;
  const { answer, offline: unreachable, reload } = useAnswer(
    useCallback(() => api.getAgent(id, station, number), [api, id, station, number]),
  );
  const first = useRef(agent);
  useEffect(() => {
    if (agent !== first.current) reload();
  }, [agent, reload]);
  if (!answer) return <PageWaiting state={waitingState(unreachable)} top={<Breadcrumb crumbs={workItemCrumbs(item, trail, agent)} />} />;
  if (answer.kind === "not-found") return <NotFound />;
  const chat = toAgentChat(issue, answer.run);
  // A waiting spawned agent asked the person when its latest question has no reply yet; else it waits on its spawns.
  const asked = agent.status === "waiting" && askedOf(answer.run);
  const replyTo = asked ? onReply : undefined;
  return (
    <>
      <Breadcrumb crumbs={workItemCrumbs(item, trail, agent)} aside={otherAgentAside(item, agent, trail)} />
      <AgentChat item={item} agent={agent} chat={chat} offline={offline || unreachable} onReply={replyTo} />
    </>
  );
}

// The current agent's reply: resolves to why it was not sent, or null once the server took it.
function useReply(api: Api, id: string, agent: AgentSummary | undefined) {
  return useCallback(
    async (text: string) => {
      if (!agent) return "There is no agent to reply to.";
      const result = await sendReply(api, id, agent.station, agent.number, text);
      return result.ok ? null : result.message;
    },
    [api, id, agent],
  );
}

interface ChatProps {
  api: Api;
  id: string;
  agent: string;
  trail: Trail;
  scrollTo?: number | undefined;
}

function Chat({ api, id, agent: param, trail, scrollTo }: ChatProps) {
  const { item, offline, refresh } = useLiveWorkItem(api, id);
  const { retry, failed } = useRetry(api, id, refresh);
  const agent = item ? chatAgent(item.agents, param) : undefined;
  const reply = useReply(api, id, agent);
  if (item === undefined) return <WorkItemWaiting offline={offline} trail={trail} />;
  if (!item || !agent) return <NotFound />;
  if (agent !== item.agents.findLast((a) => !a.parent)) {
    const key = `${agent.station}-${agent.number}`;
    const onReply = agent.parent ? reply : undefined;
    return <OtherAgentChat key={key} api={api} item={item} agent={agent} offline={offline} trail={trail} onReply={onReply} />;
  }
  return (
    <>
      <Breadcrumb crumbs={workItemCrumbs(item, trail, agent)} aside={otherAgentAside(item, agent, trail)} />
      <AgentChat item={item} offline={offline} scrollTo={scrollTo} onRetry={() => void retry()} retryFailed={failed} onReply={reply} />
    </>
  );
}

// The page waits for the usage instead of showing "No merged PRs" until it comes. A factory the factories list has not
// named (yet) gets no colour.
function Metrics({ loaded, lists }: { loaded: LoadedUsage; lists: Lists }) {
  if (loaded.state !== "loaded") return <PageWaiting state={loaded.state} top={<TopBar title="Metrics" />} />;
  const { usage } = loaded;
  const route = metricsRouteFromHash(window.location.hash) ?? METRICS_START;
  const listed = lists.factories.answer?.factories ?? [];
  const floors = usage.factories.map((f) => ({
    key: f.key,
    name: f.name,
    letter: f.letter,
    color: listed.find((l) => l.key === f.key)?.color ?? "",
    stations: f.stations.map((name) => ({ name, title: stationTitle(name) })),
  }));
  return (
    <MetricsPage
      prs={usage.pullRequests}
      floors={floors}
      route={route}
      onRoute={(next) => {
        window.location.hash = metricsHash(next);
      }}
      now={Date.now()}
    />
  );
}

interface PageProps {
  api: Api;
  lists: Lists;
  route: Route;
  usage: LoadedUsage;
  /** The Activity page as last shown, with its search, filters and period, where a work item opened from it goes back. */
  activityBack: string;
  /** The building as last shown, at its zoom, where a work item opened from it or a floor goes back. */
  buildingBack: string;
  /** The building's zoom and offset as last shown, which it starts at again when its hash comes back. */
  buildingViewport: RefObject<Viewport | null>;
  activity: ActivityHistory;
}

/** Every page `Page` routes to; a hash naming no other page shows the Work items page. */
export const PAGES = ["metrics", "issues", "prs", "activity", "inbox", "overview", "work-item", "work-items"] as const;

const pageOf = (route: Route): (typeof PAGES)[number] => PAGES.find((page) => page === route.page) ?? "work-items";

function Page({ api, lists, route, usage, activityBack, buildingBack, buildingViewport, activity }: PageProps) {
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const page = pageOf(route);
  if (page === "metrics") return <Metrics loaded={usage} lists={lists} />;
  if (page === "issues") return <Issues lists={lists} />;
  if (page === "prs") return <PullRequests lists={lists} />;
  if (page === "activity") return <Activity activity={activity} lists={lists} />;
  if (page === "inbox") return <Inbox lists={lists} />;
  if (page === "overview") {
    const building = isBuilding(window.location.hash);
    const factory = overviewRouteFromHash(window.location.hash)?.factory ?? null;
    return (
      <WaitingClock key={building ? "building" : factory !== null ? `factory=${factory}` : "edit"}>
        <OverviewPages api={api} lists={lists} building={building} factory={factory} buildingBack={buildingBack} buildingViewport={buildingViewport} />
      </WaitingClock>
    );
  }
  if (page === "work-item") {
    if (!route.id) return <NotFound />;
    const trail = { origin: originOf(route.params), floors: lists.factories.answer?.factories ?? [], building: buildingBack, activity: activityBack };
    const factories = lists.factories.answer?.factories ?? [];
    if (route.agent) {
      const key = `${route.id}/${route.agent.station}/${route.agent.number}`;
      const onDraft = (text: string) => setDrafts((all) => ({ ...all, [key]: text }));
      return <AgentPage key={key} api={api} id={route.id} agent={route.agent} trail={trail} factories={factories} draft={drafts[key] ?? ""} onDraft={onDraft} />;
    }
    const agent = route.params['agent'];
    if (agent) {
      const scrollTo = route.params['scroll'] === "mid" ? SCROLL_MID : undefined;
      return <Chat key={`${route.id}/${agent}`} api={api} id={route.id} agent={agent} trail={trail} scrollTo={scrollTo} />;
    }
    return <WorkItem key={route.id} api={api} id={route.id} trail={trail} factories={factories} />;
  }
  // #work-items and unknown pages show the Issues page, which replaced Go's Work items page. Returning the same element
  // type as the #issues branch keeps the page mounted when its first keystroke moves the hash to #issues.
  return <Issues lists={lists} fixed={{ ...ISSUES_START, q: route.params['q'] ?? "" }} />;
}

interface OverviewPagesProps {
  api: Api;
  lists: Lists;
  building: boolean;
  factory: string | null;
  buildingBack: string;
  buildingViewport: RefObject<Viewport | null>;
}

function OverviewPages({ api, lists, building, factory, buildingBack, buildingViewport }: OverviewPagesProps) {
  if (building) {
    const factories = lists.factories;
    const workItems = lists.workItems;
    if (!factories.answer && !factories.offline) return <PageWaiting state={waitingState(workItems.offline && !workItems.answer)} top={OVERVIEW_BAR} />;
    if ((factories.answer?.factories.length ?? 0) > 0) return <BuildingPage lists={lists} viewport={buildingViewport} />;
  }
  if (factory !== null) return <Floor key={factory} api={api} lists={lists} factoryKey={factory} buildingBack={buildingBack} />;
  // Edit mode without a factory edits the first factory's floor; with no factories, or offline, there is no floor.
  const { answer, offline } = lists.factories;
  const workItemsFailed = lists.workItems.offline && !lists.workItems.answer;
  if (!answer) return <PageWaiting state={waitingState(offline || workItemsFailed)} top={OVERVIEW_BAR} />;
  const first = answer.factories[0];
  if (first === undefined) return <NoFactory title="No factories yet" text="Add a factory to the definition and it shows here." />;
  return <Floor key={first.key} api={api} lists={lists} factoryKey={first.key} buildingBack={buildingBack} />;
}

const openWorkItemFromFloor = (id: string) => {
  window.location.hash = workItemFromOverviewHash(id, "floor");
};

// One floor's map: its stations and lines from GET /api/factories/{key}/map, its work items from the work items stream.
function Floor({ api, lists, factoryKey, buildingBack }: { api: Api; lists: Lists; factoryKey: string; buildingBack: string }) {
  const { answer, offline } = useAnswer(useCallback(() => api.getFactoryMap(factoryKey), [api, factoryKey]), { poll: true });
  const items = lists.workItems.answer?.list.wire;
  const factories = lists.factories.answer?.factories;
  const map = answer?.kind === "ok" ? answer.map : undefined;
  const snapshot = useMemo(() => (map && items ? floorSnapshot(factoryKey, map, items, factories ?? []) : undefined), [factoryKey, map, items, factories]);
  const onBuilding = useCallback(() => {
    window.location.hash = buildingBack;
  }, [buildingBack]);
  if (answer?.kind === "not-found") return <NoFactory title="No such factory" text="Check the link, or open the first factory." back />;
  if (!map || !snapshot) return <PageWaiting state={waitingState(offline || lists.workItems.offline)} top={OVERVIEW_BAR} />;
  return <FactoryOverviewPage snapshot={snapshot} onSelect={openWorkItemFromFloor} factoryKey={factoryKey} factoryName={map.name} api={api} onBuilding={onBuilding} />;
}

const openFloor = (key: string) => {
  window.location.hash = overviewHash(key);
};

const openWorkItemFromBuilding = (_floor: string, id: string) => {
  window.location.hash = workItemFromOverviewHash(id, "building");
};

function BuildingPage({ lists, viewport }: { lists: Lists; viewport: RefObject<Viewport | null> }) {
  const { answer, offline } = lists.workItems;
  const known = lists.factories.answer;
  const { floors, snapshots } = useMemo(() => buildingFloors(known?.factories ?? [], answer?.list.wire ?? []), [known, answer]);
  // Coming back on the hash the building was left at keeps its offset too; any other hash, as the sidebar's, starts afresh.
  const [initial] = useState(() => {
    const left = viewport.current;
    return left !== null && buildingHash(left.fitted ? null : left.zoom) === hashWithFind(window.location.hash, "") ? left : undefined;
  });
  const onViewport = useCallback((next: Viewport) => {
    viewport.current = next;
  }, [viewport]);
  if (!answer) return <PageWaiting state={waitingState(offline)} top={OVERVIEW_BAR} />;
  return <Building floors={floors} snapshots={snapshots} onOpen={openFloor} onWorkItem={openWorkItemFromBuilding} initial={initial} onViewport={onViewport} />;
}

// The pages whose top bar holds their title alone; the others draw their own bar or a breadcrumb.
function pageTitle(route: Route): string | null {
  switch (route.page) {
    case "overview":
    case "work-item":
      return null;
    case "issues":
      return "Issues";
    case "prs":
      return "Pull requests";
    case "activity":
    case "metrics":
    case "inbox":
      return null;
    default:
      return "Work items";
  }
}

const PAGE_HASHES: Record<FactoryPageId, string | null> = {
  overview: "#overview",
  issues: "#issues",
  prs: "#prs",
  activity: "#activity",
  metrics: "#metrics",
  inbox: "#inbox",
  new: null,
};

// The sidebar's Work items row stands for the Go client's Work items and Issues pages; a work item and a floor's map, as
// in the old client, select no row.
function sidebarPage(route: Route): FactoryPageId | null {
  switch (route.page) {
    case "overview":
      return route.params['factory'] === undefined ? "overview" : null;
    case "prs":
    case "activity":
    case "metrics":
    case "inbox":
      return route.page;
    case "work-item":
      return null;
    default:
      return "issues";
  }
}

// Followed on the work items stream, polled while it is quiet; a session the server no longer accepts signs out.
function useWorkItems(api: Api, onSignedOut: () => void): Answered<WorkItemsResult> {
  const { snapshot, signedOut, offline } = useFeed(undefined, api.followWorkItems);
  useEffect(() => {
    if (signedOut) onSignedOut();
  }, [signedOut, onSignedOut]);
  const answer = useMemo(() => (snapshot === null ? undefined : ({ kind: "ok", list: toWorkItemList(snapshot) }) as const), [snapshot]);
  return { answer, offline };
}

function useLists(api: Api, onSignedOut: () => void): Lists {
  const workItems = useWorkItems(api, onSignedOut);
  const factories = useAnswer(useCallback(() => api.getFactories(), [api]));
  return { workItems, factories };
}

const isBuilding = (hash: string) => {
  const overview = overviewRouteFromHash(hash);
  return overview !== null && overview.factory === null && !overview.edit;
};

// The building's hash as last left, its find dropped. Read from the hash a navigation leaves, since the building writes
// its zoom with replaceState, which no render sees.
function useBuildingBack(): string {
  const [hash, setHash] = useState("#overview");
  useEffect(() => {
    const remember = (event: HashChangeEvent) => {
      if (!URL.canParse(event.oldURL)) return;
      const left = new URL(event.oldURL).hash;
      if (isBuilding(left)) setHash(hashWithFind(left, ""));
    };
    window.addEventListener("hashchange", remember);
    return () => window.removeEventListener("hashchange", remember);
  }, []);
  return hash;
}

function Pages({ api, onSignedOut }: { api: Api; onSignedOut: () => void }) {
  const route = useRoute();
  // Held above the page so a reopened Metrics page keeps the last usage when its reload is refused.
  const usage = useUsage(route.page === "metrics", api);
  const lists = useLists(api, onSignedOut);
  // Held above the page and reloaded on each return to it, so a refused reload keeps the events last shown.
  const activity = useActivity(route.page === "activity", api);
  const { reload: reloadActivity } = activity;
  const onActivity = useRef(route.page === "activity");
  useEffect(() => {
    if (route.page !== "activity") onActivity.current = false;
    else if (!onActivity.current) {
      onActivity.current = true;
      reloadActivity();
    }
  }, [route.page, reloadActivity]);
  const list = lists.workItems.answer?.list;
  const inboxCount = list ? inboxItems(issueWorkItems(list.wire, lists.factories.answer?.factories ?? [])).length : 0;
  useEffect(() => {
    document.title = inboxCount > 0 ? `(${inboxCount}) ${FACTORY_NAME}` : FACTORY_NAME;
  }, [inboxCount]);
  // The Inbox reopens with the search and picks it was left with, without its open menu.
  const inboxBack = useRef(inboxHash(INBOX_START));
  const inboxRoute = inboxRouteFromHash(window.location.hash);
  if (route.page === "inbox" && inboxRoute !== null) inboxBack.current = inboxHash({ ...inboxRoute, menu: null });
  // Without its open menu, so going back does not reopen one.
  const activityBack = useRef(activityHash(ACTIVITY_START));
  const activityRoute = activityRouteFromHash(window.location.hash);
  if (route.page === "activity" && activityRoute !== null) activityBack.current = activityHash({ ...activityRoute, menu: null });
  const buildingBack = useBuildingBack();
  const buildingViewport = useRef<Viewport | null>(null);
  const layout = useSidebarLayout();
  const narrow = useNarrowViewport();
  const sidebarHidden = layout.collapsed || narrow;
  const title = pageTitle(route);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const drawer = narrow && drawerOpen;
  const expandButton = useRef<HTMLButtonElement>(null);
  const [initialFind] = useState(() => findFromHash(window.location.hash));
  const find = useRef(initialFind);
  const withFind = (hash: string) => (find.current === "" ? hash : hashWithFind(hash, find.current));
  // Replaced, not pushed: typing in the search adds no history entry.
  const writeFind = (text: string) => {
    find.current = text;
    const next = hashWithFind(window.location.hash, text);
    window.history.replaceState(window.history.state, "", next === "" ? window.location.pathname + window.location.search : next);
  };

  // Leaving narrow mode drops the drawer, so narrowing again starts with it closed.
  useEffect(() => {
    if (!narrow) setDrawerOpen(false);
  }, [narrow]);

  // On the document, so Escape also closes the drawer from the search field, whose own handler only clears and blurs it.
  useEffect(() => {
    if (!drawer) return;
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      // The Expand button sits in <main>, which is inert until the drawer has closed, so close it before focusing.
      flushSync(() => setDrawerOpen(false));
      expandButton.current?.focus();
    };
    document.addEventListener("keydown", closeOnEscape);
    return () => document.removeEventListener("keydown", closeOnEscape);
  }, [drawer]);

  // Narrow mode never writes the stored collapsed flag; its toggle opens the in-memory drawer instead.
  const expandSidebar = () => {
    if (narrow) setDrawerOpen(true);
    else layout.setCollapsed(false);
  };
  const closeDrawer = () => setDrawerOpen(false);
  const go = (hash: string) => {
    closeDrawer();
    window.location.hash = withFind(hash);
  };

  return (
    <div className="app">
      <Sidebar
        workItems={list ? issueWorkItems(list.wire, lists.factories.answer?.factories ?? []) : []}
        inboxCount={inboxCount}
        width={layout.width}
        collapsed={sidebarHidden && !drawer}
        drawer={drawer}
        onResize={layout.resize}
        onResizeEnd={layout.commitWidth}
        onResetWidth={layout.resetWidth}
        page={sidebarPage(route)}
        onPage={(next) => {
          const hash = next === "inbox" ? inboxBack.current : PAGE_HASHES[next];
          if (hash !== null) go(hash);
        }}
        floors={lists.factories.answer?.factories ?? []}
        onOpenFloor={(key) => go(overviewHash(key))}
        onOpenWorkItem={(_key, id) => go(`#work-item/${encodeURIComponent(id)}${originSegments(JUMP_ORIGIN)}`)}
        initialFind={initialFind}
        onFind={writeFind}
        organisation={list && organisationOf(list.repositories)}
        account={<AccountMenu />}
      />
      {drawer && <div className="sidebar-scrim" data-testid="sidebar-scrim" aria-hidden="true" onClick={closeDrawer} />}
      <main className="app-main" data-testid="main" inert={drawer}>
        {sidebarHidden && (
          <header className="ticket-header">
            <SidebarToggle ref={expandButton} collapsed onClick={expandSidebar} />
          </header>
        )}
        {title !== null && <TopBar title={title} />}
        <Page api={api} lists={lists} route={route} usage={usage} activityBack={activityBack.current} buildingBack={buildingBack} buildingViewport={buildingViewport} activity={activity} />
      </main>
    </div>
  );
}

const assignLocation = (url: string) => window.location.assign(url);

/** `redirect` sends the browser away from the app, to an OAuth client's redirect URL. */
export function App({ api, redirect = assignLocation }: { api: Api; redirect?: (url: string) => void }) {
  const route = useRoute();
  if (route.page === "allow") {
    return (
      <Gate api={api}>
        {(signOut) => <AllowPage key={route.params["request"] ?? ""} api={api} request={route.params["request"]} redirect={redirect} onSignedOut={signOut} />}
      </Gate>
    );
  }
  return (
    <Gate api={api}>{(signOut) => <Pages api={api} onSignedOut={signOut} />}</Gate>
  );
}
