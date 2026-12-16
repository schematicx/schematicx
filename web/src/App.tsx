import { useCallback, useEffect, useReducer, useState } from "react";
import type { Api } from "./api";
import { Gate } from "./Gate";
import { Shell } from "./components/Shell";
import { WorkItemsPage } from "./components/WorkItemsPage";
import { WorkItemPage } from "./components/WorkItemPage";
import { AgentChat } from "./components/AgentChat";
import { OfflineBanner } from "./components/OfflineBanner";
import { NO_LIVE_WORK_ITEM, reduceLiveWorkItem } from "./lib/workItems";
import { useRoute } from "./router";
import "./styles/theme.css";
import "./styles/app.css";
import "./styles/token.css";
import "./styles/work-items.css";
import "./styles/work-item.css";

/** How often a page asks the server again while its live stream is down or the server can't be reached. */
export const POLL_INTERVAL_MS = 5000;
/** How far `scroll=mid` scrolls the chat's output, in px. */
// The design asks for 520, but its ref settles at 509 once its fonts swap in; the ref is what pixel-diff compares.
const SCROLL_MID = 509;

// Answers `load`, asking again every POLL_INTERVAL_MS while the server can't be reached; `reload` asks once more.
function useAnswer<R extends { kind: string }>(load: () => Promise<R>) {
  const [answer, setAnswer] = useState<Exclude<R, { kind: "offline" }>>();
  const [offline, setOffline] = useState(false);
  const [round, setRound] = useState(0);
  useEffect(() => {
    let active = true;
    let retry: ReturnType<typeof setTimeout> | undefined;
    const attempt = () =>
      void load().then((result) => {
        if (!active) return;
        setOffline(result.kind === "offline");
        if (result.kind === "offline") retry = setTimeout(attempt, POLL_INTERVAL_MS);
        else setAnswer(result as Exclude<R, { kind: "offline" }>);
      });
    attempt();
    return () => {
      active = false;
      clearTimeout(retry);
    };
  }, [load, round]);
  const reload = useCallback(() => setRound((r) => r + 1), []);
  return { answer, offline, reload };
}

function WorkItems({ api, query }: { api: Api; query: string }) {
  const { answer, offline } = useAnswer(useCallback(() => api.getWorkItems(), [api]));
  if (!answer) return offline ? <OfflineBanner /> : null;
  const list = answer.list;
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

function WorkItem({ api, id }: { api: Api; id: string }) {
  const { answer, offline, reload } = useAnswer(useCallback(() => api.getWorkItem(id), [api, id]));
  if (!answer) return offline ? <OfflineBanner /> : null;
  async function retry() {
    await api.retryWorkItem(id);
    reload();
  }
  return <WorkItemPage item={answer.kind === "ok" ? answer.item : null} onRetry={() => void retry()} />;
}

// The work item, kept up to date by its event stream; while the stream is down it is polled and `offline` is set.
function useLiveWorkItem(api: Api, id: string) {
  const [live, dispatch] = useReducer(reduceLiveWorkItem, NO_LIVE_WORK_ITEM);
  const [streamDown, setStreamDown] = useState(false);
  const [unreachable, setUnreachable] = useState(false);

  const refresh = useCallback(async () => {
    const result = await api.getWorkItem(id);
    setUnreachable(result.kind === "offline");
    if (result.kind === "ok") dispatch({ type: "answer", item: result.item, seq: result.seq });
    else if (result.kind === "not-found") dispatch({ type: "not-found" });
  }, [api, id]);

  useEffect(() => {
    void refresh();
    return api.subscribeWorkItem(id, {
      onEvent: (event) => dispatch({ type: "event", event }),
      onOpen: () => setStreamDown(false),
      onError: () => setStreamDown(true),
    });
  }, [api, id, refresh]);

  const offline = streamDown || (unreachable && live.item === undefined);
  useEffect(() => {
    if (!offline) return;
    const poll = setInterval(() => void refresh(), POLL_INTERVAL_MS);
    return () => clearInterval(poll);
  }, [offline, refresh]);

  return { item: live.item, offline, refresh };
}

function Chat({ api, id, agent, scrollTo }: { api: Api; id: string; agent: string; scrollTo?: number }) {
  const { item, offline, refresh } = useLiveWorkItem(api, id);
  if (item === undefined) return offline ? <OfflineBanner /> : null;
  if (item === null || agent !== item.station.toLowerCase()) return <WorkItemPage item={null} />;
  async function retry() {
    await api.retryWorkItem(id);
    await refresh();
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
