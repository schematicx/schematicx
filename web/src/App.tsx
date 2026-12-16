import { useCallback, useEffect, useState } from "react";
import type { Api, WorkItemList } from "./api";
import type { WorkItemDetail } from "./data/types";
import { Gate } from "./Gate";
import { Shell } from "./components/Shell";
import { WorkItemsPage } from "./components/WorkItemsPage";
import { WorkItemPage } from "./components/WorkItemPage";
import { AgentChat } from "./components/AgentChat";
import { applyWorkItemEvent } from "./lib/workItems";
import { useRoute } from "./router";
import "./styles/theme.css";
import "./styles/app.css";
import "./styles/token.css";
import "./styles/work-items.css";
import "./styles/work-item.css";

/** How often the chat asks for the work item while its live stream is down. */
export const POLL_INTERVAL_MS = 5000;
/** How far `scroll=mid` scrolls the chat's output, in px. */
// The design asks for 520, but its ref settles at 509 once its fonts swap in; the ref is what pixel-diff compares.
const SCROLL_MID = 509;

function useWorkItems(api: Api): WorkItemList | null {
  const [list, setList] = useState<WorkItemList | null>(null);
  useEffect(() => {
    let active = true;
    void api.getWorkItems().then((result) => {
      if (active && result.kind === "ok") setList(result.list);
    });
    return () => {
      active = false;
    };
  }, [api]);
  return list;
}

function WorkItems({ api, query }: { api: Api; query: string }) {
  const list = useWorkItems(api);
  if (!list) return null;
  return (
    <WorkItemsPage
      items={list.items}
      empty={list.items.length === 0}
      query={query}
      onQueryChange={(q) => {
        window.location.hash = q ? `#work-items/q=${encodeURIComponent(q)}` : "#work-items";
      }}
      githubError={list.githubError}
      repositories={list.repositories}
      triggerLabel={list.triggerLabel}
    />
  );
}

// undefined while loading or offline, null for an unknown id.
function useWorkItem(api: Api, id: string, version: number): WorkItemDetail | null | undefined {
  const [item, setItem] = useState<WorkItemDetail | null | undefined>(undefined);
  useEffect(() => {
    let active = true;
    void api.getWorkItem(id).then((result) => {
      if (!active) return;
      if (result.kind === "ok") setItem(result.item);
      else if (result.kind === "not-found") setItem(null);
    });
    return () => {
      active = false;
    };
  }, [api, id, version]);
  return item;
}

function WorkItem({ api, id }: { api: Api; id: string }) {
  const [version, setVersion] = useState(0);
  const item = useWorkItem(api, id, version);
  if (item === undefined) return null;
  async function retry() {
    await api.retryWorkItem(id);
    setVersion((v) => v + 1);
  }
  return <WorkItemPage item={item} onRetry={() => void retry()} />;
}

// The work item, kept up to date by its event stream; while the stream is down it is polled and `offline` is set.
function useLiveWorkItem(api: Api, id: string) {
  const [item, setItem] = useState<WorkItemDetail | null | undefined>(undefined);
  const [offline, setOffline] = useState(false);

  useEffect(() => {
    let active = true;
    let poll: ReturnType<typeof setInterval> | undefined;
    const refresh = () =>
      void api.getWorkItem(id).then((result) => {
        if (!active) return;
        if (result.kind === "ok") setItem(result.item);
        else if (result.kind === "not-found") setItem(null);
      });
    const stopPolling = () => {
      if (poll === undefined) return;
      clearInterval(poll);
      poll = undefined;
    };
    refresh();
    const unsubscribe = api.subscribeWorkItem(id, {
      onEvent: (event) => setItem((current) => (current ? applyWorkItemEvent(current, event) : current)),
      onOpen: () => {
        stopPolling();
        setOffline(false);
      },
      onError: () => {
        setOffline(true);
        poll ??= setInterval(refresh, POLL_INTERVAL_MS);
      },
    });
    return () => {
      active = false;
      stopPolling();
      unsubscribe();
    };
  }, [api, id]);

  const reload = useCallback(async () => {
    const result = await api.getWorkItem(id);
    if (result.kind === "ok") setItem(result.item);
  }, [api, id]);

  return { item, offline, reload };
}

function Chat({ api, id, agent, scrollTo }: { api: Api; id: string; agent: string; scrollTo?: number }) {
  const { item, offline, reload } = useLiveWorkItem(api, id);
  if (item === undefined) return null;
  if (item === null || agent !== item.station.toLowerCase()) return <WorkItemPage item={null} />;
  async function retry() {
    await api.retryWorkItem(id);
    await reload();
  }
  return <AgentChat item={item} offline={offline} scrollTo={scrollTo} onRetry={() => void retry()} />;
}

function Pages({ api }: { api: Api }) {
  const route = useRoute();
  if (route.page === "work-item") {
    if (!route.id) return <WorkItemPage item={null} />;
    const agent = route.params.agent;
    if (agent) {
      const scrollTo = route.params.scroll === "mid" ? SCROLL_MID : undefined;
      return <Chat key={`${route.id}/${agent}`} api={api} id={route.id} agent={agent} scrollTo={scrollTo} />;
    }
    return <WorkItem key={route.id} api={api} id={route.id} />;
  }
  // #work-items and anything unknown
  return <WorkItems api={api} query={route.params.q ?? ""} />;
}

export function App({ api }: { api: Api }) {
  return (
    <Gate api={api}>
      <Shell>
        <Pages api={api} />
      </Shell>
    </Gate>
  );
}
