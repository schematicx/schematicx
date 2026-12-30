import { useEffect, useRef, useState, type ReactNode } from "react";
import { flushSync } from "react-dom";
import { ActivityPage, type RouteWrite } from "./components/ActivityPage";
import { MetricsPage } from "./components/MetricsPage";
import { Breadcrumb } from "./components/Breadcrumb";
import { Building, type Viewport } from "./components/Building";
import { ChatView } from "./components/ChatView";
import { FactoryOverviewPage } from "./components/FactoryOverviewPage";
import { InboxPage } from "./components/InboxPage";
import { IssuesPage, type IssuesStart } from "./components/IssuesPage";
import { WorkItemNotFound } from "./components/WorkItemNotFound";
import { NewFactoryPage } from "./components/NewFactoryPage";
import { Overview } from "./components/Overview";
import { PullRequestsPage } from "./components/PullRequestsPage";
import { Sidebar, type FactoryPageId } from "./components/Sidebar";
import { SidebarToggle } from "./components/SidebarToggle";
import { WorkItemHeader } from "./components/WorkItemHeader";
import { ACTIVITY_START, activityHash, activityRouteFromHash, useActivity, type ActivityEvent, type ActivityRoute } from "./lib/activity";
import { METRICS_START, metricsHash, metricsRouteFromHash, useUsage, type MetricsRoute } from "./lib/usage";
import { isBackKey, isMenuOpen, isTypingTarget } from "./lib/backKeys";
import { agentKey, agentName, findAgent, otherAgent, stationTitle, type AgentRef } from "./lib/agents";
import { agentHash, agentRouteFromHash, backDefault, backFromHash, namesWorkItem, redirectedHash, withWorkItemSegment, workItemHash, workItemSegment, workItemSegmentFromHash, type BackPage } from "./lib/backRoute";
import { breadcrumb, otherAgentCrumb } from "./lib/breadcrumb";
import { useFactories } from "./lib/factories";
import { browserStream, useFeed, type StreamFactory } from "./lib/feed";
import { inboxItems, waitsForPerson, type FactoryWorkItem } from "./lib/inbox";
import { useFactorySnapshots } from "./lib/inboxFeed";
import { ISSUES_START, issuesHash, issuesRouteFromHash, type IssuesRoute } from "./lib/issues";
import { buildingHash, overviewHash, overviewRouteFromHash } from "./lib/overviewRoute";
import { PRS_START, prsHash, prsRouteFromHash, type PrsRoute } from "./lib/pullRequests";
import { findFromHash, hashWithFind } from "./lib/search";
import { useNarrowViewport, useSidebarLayout } from "./lib/sidebarLayout";
import { cleanText } from "./lib/text";
import type { Snapshot, WorkItem } from "./types";

interface Props {
  stream?: StreamFactory;
  fetcher?: typeof fetch;
  account?: ReactNode;
  /** The GitHub owner shown in the sidebar header. */
  organisation?: string;
  /** The `OWNER/REPO` list a work item started with Run can go to. */
  repos?: readonly string[];
  /** How to start a work item, which the Work items page shows when there are none. */
  issuesStart?: IssuesStart;
  /** GitHub can't be read: the tool and the command that fixes it, shown above the Work items list. */
  githubError?: { tool: string; fix: string } | null;
  /** Repositories (`owner/repo`) GitHub can't read, named above the Work items list. */
  unreadableRepos?: readonly string[];
  /** A page the App does not route itself, shown in the main area in place of its own. */
  routedPage?: ReactNode;
  onSignedOut?: () => void;
}

interface View {
  workItem: string;
  /** The agent whose page is shown; null for the Overview. */
  agent: AgentRef | null;
}

interface Routed {
  floor: string;
  workItem: WorkItem;
}

interface Back {
  page: BackPage;
  /** The hash the page had when the work item was opened from it; null when nothing was remembered, as after a reload. */
  url: string | null;
  /** For the building, its zoom and offset when left; for a floor, the building its own back button returns to. */
  building: Viewport | null;
}

interface RouteSetters {
  setPage: (page: FactoryPageId) => void;
  setActivityRoute: (route: ActivityRoute) => void;
  setMetricsRoute: (route: MetricsRoute) => void;
  setIssuesRoute: (route: IssuesRoute) => void;
  setPrsRoute: (route: PrsRoute) => void;
  setMapFloor: (floor: string | null) => void;
  setFloor: (floor: string) => void;
}

// Shows the page a page route names; an Overview route also names the building or a floor.
function followPageRoute(hash: string, set: RouteSetters) {
  const route = overviewRouteFromHash(hash);
  if (route === null) {
    const named = pageFromHash(hash);
    if (named !== null) set.setPage(named);
    const activity = activityRouteFromHash(hash);
    if (activity !== null) set.setActivityRoute(activity);
    const metrics = metricsRouteFromHash(hash);
    if (metrics !== null) set.setMetricsRoute(metrics);
    const issues = issuesRouteFromHash(hash);
    if (issues !== null) set.setIssuesRoute(issues);
    const prs = prsRouteFromHash(hash);
    if (prs !== null) set.setPrsRoute(prs);
    return;
  }
  set.setPage("overview");
  set.setMapFloor(route.factory);
  if (route.factory !== null) set.setFloor(route.factory);
}

const draftKey = (view: View) => `${view.workItem}/${view.agent === null ? "" : agentKey(view.agent)}`;

// The agent the hash names on this work item; null for its Overview, and for a station or number it does not have.
function routedAgent(workItem: WorkItem, hash: string): AgentRef | null {
  const route = agentRouteFromHash(hash);
  const agent = route === null ? undefined : findAgent(workItem, route.station, route.number);
  return agent === undefined ? null : { station: agent.station, number: agent.number };
}

const waitingOnPerson = (workItems: FactoryWorkItem[]) => workItems.filter((t) => waitsForPerson(t.workItem)).length;

const hashPages: Record<string, FactoryPageId> = { "#issues": "issues", "#overview": "overview", "#prs": "prs", "#activity": "activity", "#metrics": "metrics", "#inbox": "inbox", "#new": "new" };

// Each key of hashPages names a page; only the Overview reads a floor segment, with overviewRouteFromHash.
function pageFromHash(hash: string): FactoryPageId | null {
  return hashPages[hash.split(/[/?]/)[0] ?? ""] ?? null;
}

function hashOfPage(page: FactoryPageId): string | null {
  return Object.keys(hashPages).find((hash) => hashPages[hash] === page) ?? null;
}

// The first floor, in floor order, whose snapshot has the work item a `#work-item/<ref>`, `<n>` or `w<id>` segment
// names (of `repo` when given): undefined while a floor before it has no snapshot yet, null when no floor has it. Any
// factory= segment is ignored, since a work item lives on its own floor.
function routedWorkItem(floors: string[], snapshots: Record<string, Snapshot>, segment: string, repo?: string): Routed | null | undefined {
  for (const floor of floors) {
    const snapshot = snapshots[floor];
    if (!snapshot) return undefined;
    const workItem = snapshot.workItems.find((t) => namesWorkItem(t, segment) && (repo === undefined || t.repo === repo));
    if (workItem) return { floor, workItem };
  }
  return null;
}

// The work item to show first: the oldest that needs the person, else the first.
function firstWorkItem(snapshot: Snapshot): WorkItem | undefined {
  return snapshot.workItems.find(waitsForPerson) ?? snapshot.workItems[0];
}

const floorFromHash = (hash: string) => overviewRouteFromHash(hash)?.factory ?? null;

// Replaced, not pushed, so Back does not return to the old #ticket/ address.
function redirectOldHash() {
  const next = redirectedHash(window.location.hash);
  if (next !== null) window.history.replaceState(window.history.state, "", next);
}

// Replaced, not pushed, so Back does not return to an old `#work-item/<n>` or `#work-item/w<id>` address.
function redirectToRef(workItem: WorkItem) {
  const hash = window.location.hash;
  if (workItemSegmentFromHash(hash) !== workItem.ref) window.history.replaceState(window.history.state, "", withWorkItemSegment(hash, workItem.ref));
}

export function App({ stream = browserStream, fetcher, account, organisation, repos, issuesStart, githubError, unreadableRepos, routedPage, onSignedOut }: Props) {
  // First, so every state below reads the redirected hash.
  useState(redirectOldHash);
  const factories = useFactories(fetcher);
  const { events: activityEvents, reload: reloadActivity } = useActivity(fetcher);
  const floorKeys = factories.factories.map((f) => f.key);
  const isFloor = (key: string | null): key is string => key !== null && floorKeys.includes(key);
  // The floor the view names: the open work item's own floor or the floor whose map shows. Held for this visit only.
  const [floor, setFloor] = useState<string | null>(() => floorFromHash(window.location.hash));
  // The floor whose map the Overview shows; any other value shows the building.
  const [mapFloor, setMapFloor] = useState<string | null>(() => floorFromHash(window.location.hash));
  const shownFloor = isFloor(floor) ? floor : (floorKeys[0] ?? null);
  const feed = useFeed(shownFloor, stream, fetcher);
  const snapshots = useFactorySnapshots(floorKeys, shownFloor, feed.snapshot, stream, fetcher);
  const snapshot = shownFloor === null ? null : (snapshots[shownFloor] ?? null);
  const [view, setView] = useState<View | null>(null);
  // The segment of a #work-item/ route no floor has; it shows only while no other view has been set.
  const [unknownWorkItem, setUnknownWorkItem] = useState<string | null>(null);
  const [page, setPage] = useState<FactoryPageId | null>(() => pageFromHash(window.location.hash));
  const notFound = !page && view === null && unknownWorkItem !== null;
  const [issuesRoute, setIssuesRoute] = useState<IssuesRoute>(() => issuesRouteFromHash(window.location.hash) ?? ISSUES_START);
  const [prsRoute, setPrsRoute] = useState<PrsRoute>(() => prsRouteFromHash(window.location.hash) ?? PRS_START);
  const [inboxQuery, setInboxQuery] = useState("");
  const [activityRoute, setActivityRoute] = useState<ActivityRoute>(() => activityRouteFromHash(window.location.hash) ?? ACTIVITY_START);
  const [metricsRoute, setMetricsRoute] = useState<MetricsRoute>(() => metricsRouteFromHash(window.location.hash) ?? METRICS_START);
  const usagePrs = useUsage(page === "metrics", fetcher);
  const [back, setBack] = useState<Back | null>(null);
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [composeOnOpen, setComposeOnOpen] = useState(false);
  // Bumped only when a chat or tab is closed, so the closed element's focus lands on the selected tab.
  const [closeFocus, setCloseFocus] = useState(0);
  // Bumped on every open of the Overview, so the building starts fitted again even when it was already shown.
  const [buildingVisit, setBuildingVisit] = useState(0);
  const buildingViewport = useRef<Viewport | null>(null);
  // The building as it was when a floor was opened from it; a switch from floor to floor keeps it.
  const [buildingMemory, setBuildingMemory] = useState<Viewport | null>(null);
  const [buildingStart, setBuildingStart] = useState<Viewport | undefined>(undefined);
  const layout = useSidebarLayout();
  const narrow = useNarrowViewport();
  const sidebarHidden = layout.collapsed || narrow;
  const [drawerOpen, setDrawerOpen] = useState(false);
  const drawer = narrow && drawerOpen;
  const expandButton = useRef<HTMLButtonElement>(null);
  const [expandedTimelines, setExpandedTimelines] = useState<ReadonlySet<string>>(new Set());
  const started = useRef(false);
  const workItemRoute = useRef(workItemSegmentFromHash(window.location.hash));
  // A work item just started with Run reaches the snapshots a little later, so its route waits for it.
  const awaitedStart = useRef<string | null>(null);
  // Bumped when a hashchange names a work item, so the routing effect below runs for it.
  const [, setWorkItemRouted] = useState(0);
  const [initialFind] = useState(() => findFromHash(window.location.hash));
  const find = useRef(initialFind);
  const withFind = (hash: string) => (find.current === "" ? hash : hashWithFind(hash, find.current));
  // Replaced, not pushed: typing in the search adds no history entry.
  const writeFind = (text: string) => {
    find.current = text;
    const next = hashWithFind(window.location.hash, text);
    window.history.replaceState(window.history.state, "", next === "" ? window.location.pathname + window.location.search : next);
  };

  // A work item route waits for the floors before its own; otherwise the first view is the oldest one needing the person.
  useEffect(() => {
    const segment = workItemRoute.current;
    // The work item shown keeps its floor and shows the agent its hash names; its own hash writes land here too.
    if (segment !== null && !page && workItem !== undefined && namesWorkItem(workItem, segment)) {
      workItemRoute.current = null;
      redirectToRef(workItem);
      const named = routedAgent(workItem, window.location.hash);
      if (named === null && agentRouteFromHash(window.location.hash) !== null) {
        window.history.replaceState(window.history.state, "", withFind(workItemHash(workItem, backFromHash(window.location.hash))));
      }
      setView({ workItem: workItem.id, agent: named });
    } else if (segment !== null) {
      if (floorKeys.length === 0) return;
      const routed = routedWorkItem(floorKeys, snapshots, segment);
      if (routed === undefined) return;
      if (routed === null && segment === awaitedStart.current) return;
      workItemRoute.current = null;
      awaitedStart.current = null;
      if (routed === null) {
        started.current = true;
        setPage(null);
        setView(null);
        setUnknownWorkItem(segment);
        return;
      }
      redirectToRef(routed.workItem);
      const from = backFromHash(window.location.hash);
      const named = routedAgent(routed.workItem, window.location.hash);
      started.current = true;
      setFloor(routed.floor);
      setPage(null);
      setView({ workItem: routed.workItem.id, agent: named });
      // A page opened before the floors arrived already remembered its hash; a loaded route remembers none.
      setBack((kept) => (from === null ? null : kept?.page === from ? kept : { page: from, url: null, building: null }));
      window.location.hash = withFind(named === null ? workItemHash(routed.workItem, from) : agentHash(routed.workItem, from, named));
      return;
    }
    if (!snapshot || started.current) return;
    const first = firstWorkItem(snapshot);
    if (!first) return;
    started.current = true;
    setView({ workItem: first.id, agent: null });
  });

  // Back, Forward and an edited hash to a page route show that page; to a work item route, that work item.
  useEffect(() => {
    const follow = () => {
      redirectOldHash();
      const segment = workItemSegmentFromHash(window.location.hash);
      if (segment !== null) {
        workItemRoute.current = segment;
        setWorkItemRouted((n) => n + 1);
        return;
      }
      if (workItemRoute.current !== null && workItemRoute.current === awaitedStart.current) workItemRoute.current = null;
      awaitedStart.current = null;
      followPageRoute(window.location.hash, { setPage, setActivityRoute, setMetricsRoute, setIssuesRoute, setPrsRoute, setMapFloor, setFloor });
    };
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, []);

  useEffect(() => {
    if (feed.signedOut) onSignedOut?.();
  }, [feed.signedOut, onSignedOut]);

  useEffect(() => {
    if (page === "activity") reloadActivity();
  }, [page, reloadActivity]);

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

  const workItem = page ? undefined : snapshot?.workItems.find((t) => t.id === view?.workItem);
  const showWorkItem = (key: string, id: string, kept: Back | null) => {
    const chosen = snapshots[key]?.workItems.find((t) => t.id === id);
    if (!chosen) return;
    started.current = true;
    setBack(kept);
    window.location.hash = withFind(workItemHash(chosen, kept?.page ?? null));
    setFloor(key);
    setPage(null);
    setView({ workItem: chosen.id, agent: null });
  };
  // Back never goes from work item to work item: one opened from another keeps the first page as the way back.
  const openWorkItem = (key: string, id: string, from?: BackPage, building: Viewport | null = null) => {
    showWorkItem(key, id, workItem ? back : from === undefined ? null : { page: from, url: window.location.hash, building });
  };
  // A jump (Inbox, sidebar search) does not drill down from the shown page, so its path starts afresh at Work items.
  const jumpToWorkItem = (key: string, id: string) => showWorkItem(key, id, { page: "issues", url: null, building: null });
  // An event whose floor snapshot lacks its work item is found as the #work-item/<ref> route finds it.
  const openActivityEvent = (event: ActivityEvent) => {
    if (snapshots[event.factory]?.workItems.some((t) => t.id === event.workItem)) {
      openWorkItem(event.factory, event.workItem, "activity");
      return;
    }
    const address = { id: event.workItem, ref: event.ref, number: event.number };
    const routed = routedWorkItem(floorKeys, snapshots, workItemSegment(address), event.repo);
    if (routed) {
      openWorkItem(routed.floor, routed.workItem.id, "activity");
    } else if (routed === undefined) {
      workItemRoute.current = workItemSegment(address);
      setBack({ page: "activity", url: window.location.hash, building: null });
      window.location.hash = withFind(workItemHash(address, "activity"));
    }
  };
  // Opened like a floor's chip, once the floor's snapshot has the work item.
  const openStarted = (id: string) => {
    const segment = workItemSegment({ id });
    awaitedStart.current = segment;
    workItemRoute.current = segment;
    setBack({ page: "floor", url: window.location.hash, building: buildingMemory });
    window.location.hash = withFind(workItemHash({ id }, "floor"));
    setWorkItemRouted((n) => n + 1);
  };
  const showRoute = (hash: string) => followPageRoute(hash, { setPage, setActivityRoute, setMetricsRoute, setIssuesRoute, setPrsRoute, setMapFloor, setFloor });
  // Returns to the page's remembered hash, filters included; openPage would start the page afresh.
  const goBack = () => {
    if (back === null) return;
    const hash = back.url ?? withFind(backDefault(back.page, floor));
    setBack(null);
    if (back.page === "building") {
      setBuildingStart(back.building ?? undefined);
      setBuildingVisit((n) => n + 1);
    }
    if (back.page === "floor") setBuildingMemory(back.building);
    window.location.hash = hash;
    showRoute(hash);
  };
  const openFloor = (key: string) => {
    setBack(null);
    setBuildingStart(undefined);
    if (page !== "overview" || !isFloor(mapFloor)) setBuildingMemory(null);
    window.location.hash = withFind(overviewHash(key, null));
    setFloor(key);
    setMapFloor(key);
  };
  const openFloorFromBuilding = (key: string) => {
    openFloor(key);
    setBuildingMemory(buildingViewport.current);
  };
  const openPage = (next: FactoryPageId, issues: IssuesRoute = issuesRoute) => {
    setBack(null);
    setBuildingMemory(null);
    setBuildingStart(undefined);
    if (next === "issues") setIssuesRoute(issues);
    const hash = next === "issues" ? issuesHash(issues) : next === "prs" ? prsHash(prsRoute) : hashOfPage(next);
    if (hash !== null) window.location.hash = withFind(hash);
    if (next === "overview") {
      setMapFloor(null);
      setBuildingVisit((n) => n + 1);
    }
    if (next === "activity") setActivityRoute(ACTIVITY_START);
    if (next === "metrics") setMetricsRoute(METRICS_START);
    setPage(next);
  };
  // The building at the remembered zoom and offset, or fitted when none was remembered.
  const openBuilding = (viewport: Viewport | null) => {
    if (viewport === null) {
      openPage("overview");
      return;
    }
    setBack(null);
    setBuildingMemory(null);
    setBuildingStart(viewport);
    window.location.hash = withFind(buildingHash(viewport.fitted ? null : viewport.zoom));
    setMapFloor(null);
    setBuildingVisit((n) => n + 1);
    setPage("overview");
  };
  // The building as it was when the floor was opened from it, or fitted when the floor was opened from elsewhere.
  const backToBuilding = () => openBuilding(buildingMemory);
  const writeHash = (hash: string, write: RouteWrite) => {
    if (write === "replace") window.history.replaceState(window.history.state, "", withFind(hash));
    else window.location.hash = withFind(hash);
  };
  const changeActivity = (route: ActivityRoute, write: RouteWrite = "push") => {
    setActivityRoute(route);
    writeHash(activityHash(route), write);
  };
  const changeMetrics = (route: MetricsRoute) => {
    setMetricsRoute(route);
    writeHash(metricsHash(route), "push");
  };
  const changeIssues = (route: IssuesRoute, write: RouteWrite = "push") => {
    setIssuesRoute(route);
    writeHash(issuesHash(route), write);
  };
  const changePrs = (route: PrsRoute, write: RouteWrite = "push") => {
    setPrsRoute(route);
    writeHash(prsHash(route), write);
  };

  const everyWorkItem: FactoryWorkItem[] = factories.factories.flatMap((f) => {
    const snapshot = snapshots[f.key];
    return (snapshot?.workItems ?? []).map((item) => ({ factory: f.key, workItem: item, stations: snapshot?.stations }));
  });
  const needing = waitingOnPerson(everyWorkItem);
  const tabName = !page && workItem ? cleanText(workItem.title) : "Factory";
  useEffect(() => {
    document.title = needing > 0 ? `(${needing}) ${tabName}` : tabName;
  }, [needing, tabName]);
  useEffect(
    () => () => {
      document.title = "Factory";
    },
    [],
  );

  const mapSnapshot = isFloor(mapFloor) ? snapshots[mapFloor] : undefined;
  const floorMap = mapFloor !== null && mapSnapshot ? { key: mapFloor, snapshot: mapSnapshot } : null;
  const stations = snapshot?.stations ?? [];
  const agent = workItem && view?.agent ? findAgent(workItem, view.agent.station, view.agent.number) : undefined;
  const station = agent ? stations.find((s) => s.name === agent.station) : undefined;
  const chatKey = workItem && agent && station ? `${workItem.id}/${agentKey(agent)}` : null;
  const floorName = (key: string | null) => {
    const name = factories.factories.find((f) => f.key === key)?.name;
    return name === undefined ? null : cleanText(name);
  };
  const titleOf = stationTitle(stations);

  // Agent `number` of the station, or its newest; a station that never ran on this work item has no agent to open.
  // `compose` focuses the chat's reply box when it opens.
  const openAgent = (t: WorkItem, name: string, number?: number, compose = false) => {
    const found = findAgent(t, name, number ?? null);
    if (found === undefined) return;
    setComposeOnOpen(compose);
    const ref = { station: found.station, number: found.number };
    setView({ workItem: t.id, agent: ref });
    window.location.hash = withFind(agentHash(t, back?.page ?? null, ref));
  };
  // Narrow mode never writes the stored collapsed flag; its toggle opens the in-memory drawer instead.
  const expandSidebar = () => {
    if (narrow) setDrawerOpen(true);
    else layout.setCollapsed(false);
  };
  const closeDrawer = () => setDrawerOpen(false);
  const expand = sidebarHidden ? <SidebarToggle ref={expandButton} collapsed onClick={expandSidebar} /> : null;
  const overview = (t: WorkItem) => {
    setPage(null);
    setView({ workItem: t.id, agent: null });
    window.location.hash = withFind(workItemHash(t, back?.page ?? null));
  };
  const crumbs = workItem
    ? breadcrumb({
        origin: back?.page ?? null,
        floor: shownFloor === null ? null : { key: shownFloor, name: floorName(shownFloor) },
        workItem,
        agent: agent && station ? { label: agentName(workItem, agent.station, station.title, agent.number) } : null,
        actions: {
          building: () => openBuilding(back?.building ?? null),
          back: () => (back ? goBack() : openPage("issues")),
          workItem: () => overview(workItem),
        },
      })
    : [];
  const other = workItem && agent ? otherAgent(workItem, agent) : undefined;
  const otherCrumb = workItem && station && other ? otherAgentCrumb(agentName(workItem, other.station, station.title, other.number), () => openAgent(workItem, other.station, other.number)) : null;

  // On window, so it runs after every document listener: one that handles the key first (a menu, a station) marks it handled.
  useEffect(() => {
    const backOnKey = (event: KeyboardEvent) => {
      if (!isBackKey(event) || event.defaultPrevented || drawer || find.current !== "") return;
      if (isTypingTarget(event.target) || isMenuOpen()) return;
      if (!page && workItem) {
        event.preventDefault();
        if (station) setCloseFocus((n) => n + 1);
        crumbs[crumbs.length - 2]?.open?.();
      } else if (page === "overview" && floorMap && overviewRouteFromHash(window.location.hash)?.edit !== true) {
        event.preventDefault();
        backToBuilding();
      }
    };
    window.addEventListener("keydown", backOnKey);
    return () => window.removeEventListener("keydown", backOnKey);
  });

  return (
    <div className="app">
      <Sidebar
        workItems={everyWorkItem}
        organisation={organisation}
        inboxCount={inboxItems(everyWorkItem).length}
        width={layout.width}
        collapsed={sidebarHidden && !drawer}
        drawer={drawer}
        onResize={layout.resize}
        onResizeEnd={layout.commitWidth}
        onResetWidth={layout.resetWidth}
        page={page === "overview" && floorMap ? null : page}
        onPage={(next) => {
          closeDrawer();
          openPage(next, ISSUES_START);
        }}
        account={account}
        floors={factories.factories}
        onOpenFloor={(key) => {
          closeDrawer();
          openFloor(key);
          setPage("overview");
        }}
        onOpenWorkItem={(key, id) => {
          closeDrawer();
          jumpToWorkItem(key, id);
        }}
        initialFind={initialFind}
        onFind={writeFind}
      />
      {drawer && <div className="sidebar-scrim" data-testid="sidebar-scrim" aria-hidden="true" onClick={closeDrawer} />}
      <main className="main" inert={drawer}>
        {routedPage ?? (
          <>
            {!snapshot && <p className="notice">Connecting…</p>}
            {snapshot && page && (
              <>
                {expand && <header className="ticket-header">{expand}</header>}
                {page === "new" && <NewFactoryPage fetcher={fetcher} existing={floorKeys} />}
                {page === "overview" && floorMap && (
                  <FactoryOverviewPage
                    snapshot={floorMap.snapshot}
                    factoryKey={floorMap.key}
                    factoryName={factories.factories.find((f) => f.key === floorMap.key)?.name}
                    fetcher={fetcher}
                    onBuilding={backToBuilding}
                    onSelect={(id) => openWorkItem(floorMap.key, id, "floor", buildingMemory)}
                    repos={repos}
                    onStarted={openStarted}
                  />
                )}
                {page === "overview" && !floorMap && (
                  <Building
                    key={buildingVisit}
                    floors={factories.factories}
                    snapshots={snapshots}
                    initial={buildingStart}
                    onViewport={(viewport) => {
                      buildingViewport.current = viewport;
                    }}
                    onOpen={openFloorFromBuilding}
                    onWorkItem={(key, id) => openWorkItem(key, id, "building", buildingViewport.current)}
                  />
                )}
                {page === "issues" && (
                  <IssuesPage
                    workItems={everyWorkItem}
                    floors={factories.factories.map((f) => ({ key: f.key, name: f.name, color: f.color, stations: snapshots[f.key]?.stations ?? [] }))}
                    route={issuesRoute}
                    onRoute={changeIssues}
                    onOpen={(key, id) => openWorkItem(key, id, "issues")}
                    start={issuesStart}
                    githubError={githubError}
                    unreadableRepos={unreadableRepos}
                  />
                )}
                {page === "prs" && (
                  <PullRequestsPage workItems={everyWorkItem} floors={factories.factories} route={prsRoute} onRoute={changePrs} onSelect={(key, id) => openWorkItem(key, id, "prs")} />
                )}
                {page === "activity" && (
                  <ActivityPage
                    events={activityEvents}
                    floors={factories.factories}
                    route={activityRoute}
                    onRoute={changeActivity}
                    onOpen={openActivityEvent}
                  />
                )}
                {page === "metrics" && (
                  <MetricsPage
                    prs={usagePrs}
                    floors={factories.factories.map((f) => ({ ...f, stations: snapshots[f.key]?.stations ?? [] }))}
                    route={metricsRoute}
                    onRoute={changeMetrics}
                  />
                )}
                {page === "inbox" && (
                  <InboxPage
                    items={inboxItems(everyWorkItem, inboxQuery)}
                    factories={factories.factories}
                    query={inboxQuery}
                    onQuery={setInboxQuery}
                    onOpen={jumpToWorkItem}
                  />
                )}
              </>
            )}
            {notFound && (
              <>
                {expand && <header className="ticket-header">{expand}</header>}
                <Breadcrumb
                  crumbs={[
                    { label: "Work items", open: () => openPage("issues", ISSUES_START), testId: "crumb-work-items" },
                    { label: "Not found", open: null, testId: "crumb-current" },
                  ]}
                />
                <WorkItemNotFound />
              </>
            )}
            {snapshot && !page && !workItem && !notFound && (
              <>
                {expand && <header className="ticket-header">{expand}</header>}
                <p className="notice">{snapshot.workItems.length === 0 ? "No work items yet." : "Pick a work item."}</p>
              </>
            )}
            {!page && workItem && view && (
              <div className="ticket-page" data-testid={agent && station ? "page-agent" : "page-ticket"}>
                <Breadcrumb crumbs={crumbs} aside={otherCrumb} />
                <WorkItemHeader
                  leading={expand}
                  workItem={workItem}
                  stations={stations}
                  agent={agent && station ? agent : undefined}
                  focusTitle={closeFocus}
                  floor={shownFloor === null ? undefined : { key: shownFloor, name: floorName(shownFloor) ?? shownFloor }}
                  onFloor={(key) => {
                    openFloor(key);
                    setPage("overview");
                  }}
                />
                {agent && station ? (
                  <ChatView
                    key={chatKey}
                    workItem={workItem}
                    station={station}
                    agent={agent.number}
                    view={{ state: agent.state, session: agent.session, startedAt: agent.startedAt }}
                    stationTitle={titleOf}
                    draft={drafts[draftKey(view)] ?? ""}
                    onDraft={(text) => setDrafts((all) => ({ ...all, [draftKey(view)]: text }))}
                    stream={stream}
                    fetcher={fetcher}
                    focusReply={composeOnOpen}
                    onEscape={() => {
                      overview(workItem);
                      setCloseFocus((n) => n + 1);
                    }}
                  />
                ) : (
                  <Overview
                    key={workItem.id}
                    workItem={workItem}
                    stations={stations}
                    onOpenStation={(name, number) => openAgent(workItem, name, number)}
                    onMessageStation={(name, number) => openAgent(workItem, name, number, true)}
                    timelineExpanded={expandedTimelines.has(workItem.id)}
                    onExpandTimeline={() => setExpandedTimelines((all) => new Set(all).add(workItem.id))}
                    fetcher={fetcher}
                  />
                )}
              </div>
            )}
          </>
        )}
      </main>
    </div>
  );
}
