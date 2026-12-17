import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent } from "react";
import type { Api, FactoryMap, FactoryMapResult } from "../api";
import { overviewHash } from "../lib/overviewRoute";
import { stationMap, type StationMap } from "../lib/stationMap";
import { useAnswer } from "../lib/useAnswer";
import { clampZoom, ZOOM_STEP } from "../lib/zoom";
import { OfflineBanner } from "./OfflineBanner";
import { MAP_LEFT, StationMapView, type MapView } from "./StationMapView";
import { ZoomControl } from "./ZoomControl";

export interface FactoryMapPageProps {
  api: Api;
  /** The factory to show; null shows the first one by key. */
  factoryKey: string | null;
  /** The zoom in percent the map opens at; null opens it at 100%. */
  zoom?: number | null;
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

// Pans by dragging the background or by a plain wheel; neither starts on the toolbar or the zoom control.
function usePanZoom(map: StationMap, initialZoom: number, onZoom: (zoom: number) => void) {
  const [view, setView] = useState<MapView>({ zoom: initialZoom, x: 0, y: 0 });
  const canvasRef = useRef<HTMLDivElement>(null);
  const onMap = (target: HTMLElement, canvas: HTMLElement) => target === canvas || target.closest(".map") !== null;
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const onWheel = (e: WheelEvent) => {
      if (e.ctrlKey || e.metaKey || !onMap(e.target as HTMLElement, canvas)) return;
      e.preventDefault();
      setView((v) => ({ ...v, x: v.x - e.deltaX, y: v.y - e.deltaY }));
    };
    canvas.addEventListener("wheel", onWheel, { passive: false });
    return () => canvas.removeEventListener("wheel", onWheel);
  }, []);
  const stopPan = useRef<(() => void) | null>(null);
  useEffect(() => () => stopPan.current?.(), []);
  const startPan = (e: ReactMouseEvent<HTMLDivElement>) => {
    if (e.button !== 0 || !onMap(e.target as HTMLElement, e.currentTarget)) return;
    stopPan.current?.();
    const start = { x: e.clientX, y: e.clientY };
    const origin = { x: view.x, y: view.y };
    const move = (ev: MouseEvent) => setView((v) => ({ ...v, x: origin.x + ev.clientX - start.x, y: origin.y + ev.clientY - start.y }));
    const end = () => {
      window.removeEventListener("mousemove", move);
      window.removeEventListener("mouseup", end);
      stopPan.current = null;
    };
    window.addEventListener("mousemove", move);
    window.addEventListener("mouseup", end);
    stopPan.current = end;
  };
  const zoomTo = (zoom: number, pan?: { x: number; y: number }) => {
    setView((v) => ({ zoom, ...(pan ?? { x: v.x, y: v.y }) }));
    onZoom(zoom);
  };
  // Fitting never enlarges the map past 100%, so a small factory keeps its cards at their real size.
  const fit = () => {
    const width = canvasRef.current?.clientWidth ?? 0;
    const fitted = width <= 0 ? 100 : clampZoom(Math.min(100, Math.floor(((width - MAP_LEFT * 2) / map.width) * 100)));
    zoomTo(fitted, { x: 0, y: 0 });
  };
  const zoom = {
    minus: () => zoomTo(clampZoom(view.zoom - ZOOM_STEP)),
    plus: () => zoomTo(clampZoom(view.zoom + ZOOM_STEP)),
    reset: () => zoomTo(100),
    fit,
  };
  return { view, canvasRef, startPan, zoom };
}

function MapPage({ factory, factoryKey, initialZoom }: { factory: FactoryMap; factoryKey: string | null; initialZoom: number }) {
  const map = useMemo(() => stationMap(factory.stations, factory.edges), [factory.stations, factory.edges]);
  // replaceState, so zooming leaves no trail of history entries for Back to walk through.
  const writeZoom = (zoom: number) => window.history.replaceState(null, "", overviewHash(factoryKey, zoom));
  const { view, canvasRef, startPan, zoom } = usePanZoom(map, initialZoom, writeZoom);
  return (
    <div className="ov-page" data-testid="page-overview">
      <div className="bar" data-testid="page-bar">
        <h1 className="bar-title">{factory.name}</h1>
      </div>
      <div className="canvas" data-testid="canvas" role="presentation" ref={canvasRef} onMouseDown={startPan}>
        <div className="ov-tools">
          <span className="live" data-testid="live-pill">
            <span className="live-dot" />
            {`Live · ${factory.workItems.length} open`}
          </span>
        </div>
        <StationMapView map={map} workItems={factory.workItems} view={view} />
        <ZoomControl zoom={view.zoom} onMinus={zoom.minus} onPlus={zoom.plus} onReset={zoom.reset} onFit={zoom.fit} />
      </div>
    </div>
  );
}

/** The map of one factory at `#overview`, asked for again every POLL_INTERVAL_MS while it is open. */
export function FactoryMapPage({ api, factoryKey, zoom = null }: FactoryMapPageProps) {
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
  return <MapPage factory={answer.map} factoryKey={factoryKey} initialZoom={zoom ?? 100} />;
}
