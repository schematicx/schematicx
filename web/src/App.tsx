import { useEffect, useState } from "react";
import type { Api, WorkItemList } from "./api";
import { Gate } from "./Gate";
import { Shell } from "./components/Shell";
import { WorkItemsPage } from "./components/WorkItemsPage";
import { useRoute } from "./router";
import "./styles/theme.css";
import "./styles/app.css";
import "./styles/token.css";
import "./styles/work-items.css";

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

function Pages({ api }: { api: Api }) {
  const route = useRoute();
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
