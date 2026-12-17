import { useCallback, useMemo } from "react";
import type { Api, FactoryMap, FactoryMapResult } from "../api";
import { stationMap } from "../lib/stationMap";
import { useAnswer } from "../lib/useAnswer";
import { OfflineBanner } from "./OfflineBanner";
import { StationMapView } from "./StationMapView";

export interface FactoryMapPageProps {
  api: Api;
  /** The factory to show; null shows the first one by key. */
  factoryKey: string | null;
}

type MapAnswer = FactoryMapResult | { kind: "no-factories" };

function NoFactory({ title, text, back = false }: { title: string; text: string; back?: boolean }) {
  return (
    <div className="ov-page" data-testid="page-overview">
      <div className="bar" data-testid="page-bar">
        <h1 className="bar-title">Overview</h1>
      </div>
      <div className="empty ov-missing" data-testid="factory-not-found">
        <span className="empty-title">{title}</span>
        <span className="empty-text">{text}</span>
        {back && <a className="empty-action" href="#overview" data-testid="factory-back">Open the first factory</a>}
      </div>
    </div>
  );
}

function MapPage({ factory }: { factory: FactoryMap }) {
  const map = useMemo(() => stationMap(factory.stations, factory.edges), [factory.stations, factory.edges]);
  return (
    <div className="ov-page" data-testid="page-overview">
      <div className="bar" data-testid="page-bar">
        <h1 className="bar-title">{factory.name}</h1>
      </div>
      <div className="canvas" data-testid="canvas">
        <div className="ov-tools">
          <span className="live" data-testid="live-pill">
            <span className="live-dot" />
            {`Live · ${factory.workItems.length} open`}
          </span>
        </div>
        <StationMapView map={map} workItems={factory.workItems} />
      </div>
    </div>
  );
}

/** The map of one factory at `#overview`, asked for again every POLL_INTERVAL_MS while it is open. */
export function FactoryMapPage({ api, factoryKey }: FactoryMapPageProps) {
  const load = useCallback(async (): Promise<MapAnswer> => {
    if (factoryKey !== null) return api.getFactoryMap(factoryKey);
    const list = await api.getFactories();
    if (list.kind === "offline") return list;
    const first = list.factories[0];
    return first === undefined ? { kind: "no-factories" } : api.getFactoryMap(first.key);
  }, [api, factoryKey]);
  const { answer, offline } = useAnswer(load, { poll: true });
  if (!answer) return offline ? <OfflineBanner /> : null;
  if (answer.kind === "no-factories") return <NoFactory title="No factories yet" text="Add a factory to the definition and it shows here." />;
  if (answer.kind === "not-found") return <NoFactory title="No such factory" text="Check the link, or open the first factory." back />;
  return <MapPage factory={answer.map} />;
}
