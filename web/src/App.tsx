import { useEffect, useState } from "react";
import type { Api, WorkItemList } from "./api";
import type { WorkItemDetail } from "./data/types";
import { Gate } from "./Gate";
import { Shell } from "./components/Shell";
import { WorkItemsPage } from "./components/WorkItemsPage";
import { WorkItemPage } from "./components/WorkItemPage";
import { useRoute } from "./router";
import "./styles/theme.css";
import "./styles/app.css";
import "./styles/token.css";
import "./styles/work-items.css";
import "./styles/work-item.css";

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

function Pages({ api }: { api: Api }) {
  const route = useRoute();
  if (route.page === "work-item") {
    // The agent chat is not built yet, so every agent= address shows the not-found page.
    if (!route.id || route.params.agent) return <WorkItemPage item={null} />;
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
