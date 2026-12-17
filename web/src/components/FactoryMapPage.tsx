import { useCallback, useEffect, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent } from "react";
import type { Api, FactoryMap, FactoryMapResult } from "../api";
import type { FactoryWire, PendingEditWire } from "../types";
import { overviewHash, overviewRouteFromHash } from "../lib/overviewRoute";
import { stationMap, type StationMap } from "../lib/stationMap";
import { useAnswer } from "../lib/useAnswer";
import { useFactoryLayout } from "../lib/useFactoryLayout";
import { clampZoom, ZOOM_STEP } from "../lib/zoom";
import { Building, type BuildingFloor } from "./Building";
import { EditFloor, type EditSelection } from "./EditFloor";
import { OfflineBanner } from "./OfflineBanner";
import { StationPanel } from "./StationPanel";
import { MAP_LEFT, StationMapView, type MapView } from "./StationMapView";
import { ZoomControl } from "./ZoomControl";

export interface FactoryMapPageProps {
  api: Api;
  /** The factory to show; null shows the building of every factory when there are two or more, else the only one. */
  factoryKey: string | null;
  /** The zoom in percent the map opens at; null opens it at 100%. */
  zoom?: number | null;
  /** The station whose panel opens with the map; null opens none. */
  station?: string | null;
  /** Opens the map in edit mode, with the station panel's view; null opens the map itself. */
  edit?: EditView | null;
  /** The find text the building opens with. */
  find?: string;
}

/** The note after an edit left edit mode: it was saved into the folder, or opened as a pull request. */
type EditNote = { kind: "saved" } | { kind: "opened"; edit: PendingEditWire };

function PendingNote({ factory, edit }: { factory: string; edit: PendingEditWire }) {
  return (
    <div className="fe-pending" data-testid="fe-pending">
      <span className="nf-dot" />
      <span className="fe-pending-text">
        <b>Pull request opened</b>
        {` with edits to ${factory}. The changes go live once it is merged.`}
      </span>
      <a className="nf-link" data-testid="fe-pr-link" href={edit.url} target="_blank" rel="noopener noreferrer">{`#${edit.pullRequest}`}</a>
    </div>
  );
}

function SavedNote({ withPanel }: { withPanel: boolean }) {
  return (
    <div className={withPanel ? "fe-pending saved with-panel" : "fe-pending saved"} data-testid="fe-saved">
      <span className="nf-dot" />
      <span className="fe-pending-text">
        <b>Saved</b>
        {" to the definition folder. New work items follow it."}
      </span>
    </div>
  );
}

type MapAnswer = Exclude<FactoryMapResult, { kind: "ok" }> | { kind: "ok"; map: FactoryMap; factories: FactoryWire[] } | { kind: "no-factories" }
  | { kind: "building"; floors: BuildingFloor[] };

// Picks another factory's map; the new hash drops the zoom and the open station, which belong to the old map.
function FactoryMenu({ name, factories }: { name: string; factories: FactoryWire[] }) {
  const [open, setOpen] = useState(false);
  useEffect(() => {
    if (!open) return;
    const closeOnEscape = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("keydown", closeOnEscape);
    return () => document.removeEventListener("keydown", closeOnEscape);
  }, [open]);
  const choose = (key: string) => {
    setOpen(false);
    window.location.hash = overviewHash(key);
  };
  return (
    <div className="ov-factory">
      <h1 className="bar-title">
        <button
          type="button"
          className="ov-factory-button"
          data-testid="overview-factory"
          aria-haspopup="menu"
          aria-expanded={open}
          onClick={() => setOpen((o) => !o)}
        >
          {name}
        </button>
      </h1>
      {open && (
        <div className="ov-factory-menu" role="menu">
          {factories.map((f) => (
            <button
              type="button"
              role="menuitem"
              key={f.key}
              className="ov-factory-item"
              data-testid={`overview-factory-${f.key}`}
              onClick={() => choose(f.key)}
            >
              {f.name}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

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

// Pans by a background drag or a plain wheel; neither starts on the toolbar, the zoom control or a card.
function usePanZoom(map: StationMap, initialZoom: number, onZoom: (zoom: number) => void) {
  const [view, setView] = useState<MapView>({ zoom: initialZoom, x: 0, y: 0 });
  const canvasRef = useRef<HTMLDivElement | null>(null);
  const onMap = (target: HTMLElement, canvas: HTMLElement) => target === canvas || target.closest(".map") !== null;
  // A ref callback, not an effect: it binds in the commit that adds the canvas, so no wheel lands before the listener.
  const bindCanvas = useCallback((canvas: HTMLDivElement) => {
    canvasRef.current = canvas;
    const onWheel = (e: WheelEvent) => {
      if (e.ctrlKey || e.metaKey || !onMap(e.target as HTMLElement, canvas)) return;
      e.preventDefault();
      setView((v) => ({ ...v, x: v.x - e.deltaX, y: v.y - e.deltaY }));
    };
    canvas.addEventListener("wheel", onWheel, { passive: false });
    return () => {
      canvas.removeEventListener("wheel", onWheel);
      canvasRef.current = null;
    };
  }, []);
  const stopPan = useRef<(() => void) | null>(null);
  useEffect(() => () => stopPan.current?.(), []);
  const startPan = (e: ReactMouseEvent<HTMLDivElement>) => {
    const target = e.target as HTMLElement;
    if (e.button !== 0 || target.closest(".station, .lo-h") || !onMap(target, e.currentTarget)) return;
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
  const reset = useCallback((zoom: number) => setView({ zoom, x: 0, y: 0 }), []);
  return { view, bindCanvas, startPan, zoom, reset };
}

interface MapPageProps {
  api: Api;
  factory: FactoryMap;
  factories: FactoryWire[];
  factoryKey: string | null;
  initialZoom: number | null;
  initialStation: string | null;
  /** The panel view edit mode opens with; null opens the map itself. */
  initialEdit: EditView | null;
  /** Asks for the map again, after an edit changed it. */
  onReload: () => void;
}

interface EditView {
  raw: boolean;
  promptEdit: boolean;
  allTools: boolean;
  connect: boolean;
  /** The selected line as its layout key `<from>><to>`; null when none. */
  line: string | null;
}

function MapPage({ api, factory, factories, factoryKey, initialZoom, initialStation, initialEdit, onReload }: MapPageProps) {
  const [hashZoom, setHashZoom] = useState(initialZoom);
  const [selected, setSelected] = useState(initialStation);
  const [edit, setEdit] = useState(initialEdit);
  const floor = useFactoryLayout(api, factory.key, edit !== null);
  const layout = floor.layout;
  const map = useMemo(() => stationMap(factory.stations, factory.edges, layout), [factory.stations, factory.edges, layout]);
  const [note, setNote] = useState<EditNote | null>(null);
  // replaceState, so zooming and selecting leave no trail of history entries for Back to walk through.
  const writeHash = (zoom: number | null, station: string | null, editView: EditView | null = edit) =>
    window.history.replaceState(null, "", overviewHash(factoryKey, zoom, station, editView));
  const writeZoom = (zoom: number) => {
    setHashZoom(zoom);
    writeHash(zoom, selected);
  };
  const select = (station: string | null) => {
    setSelected(station);
    writeHash(hashZoom, station);
  };
  const selectInEdit = (selection: EditSelection) => {
    const view = { raw: selection.raw, promptEdit: selection.promptEdit, allTools: selection.allTools, connect: selection.connect, line: selection.line };
    setSelected(selection.station);
    setEdit(view);
    writeHash(hashZoom, selection.station, view);
  };
  const leaveEdit = (next: EditNote | null) => {
    setEdit(null);
    setNote(next);
    writeHash(hashZoom, selected, null);
  };
  const { view, bindCanvas, startPan, zoom, reset } = usePanZoom(map, initialZoom ?? 100, writeZoom);
  // Zooming and selecting write the hash without a hashchange, so a hashchange is a navigation the map follows.
  useEffect(() => {
    const follow = () => {
      const route = overviewRouteFromHash(window.location.hash);
      if (route === null) return;
      setSelected(route.station);
      setEdit(route.edit ? { raw: route.raw, promptEdit: route.promptEdit, allTools: route.allTools, connect: route.connect, line: route.line } : null);
      setHashZoom(route.zoom);
      reset(route.zoom ?? 100);
    };
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, [reset]);
  useEffect(() => {
    if (selected === null || edit !== null) return;
    const closeOnEscape = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      setSelected(null);
      window.history.replaceState(null, "", overviewHash(factoryKey, hashZoom, null));
    };
    document.addEventListener("keydown", closeOnEscape);
    return () => document.removeEventListener("keydown", closeOnEscape);
  }, [selected, hashZoom, factoryKey, edit]);
  const zoomControl = (className: string | undefined) => (
    <ZoomControl zoom={view.zoom} className={className} onMinus={zoom.minus} onPlus={zoom.plus} onReset={zoom.reset} onFit={zoom.fit} />
  );
  if (edit !== null) {
    return (
      <EditFloor
        api={api}
        factory={factory}
        layout={floor}
        selection={{ station: selected, ...edit }}
        onSelect={selectInEdit}
        onDone={() => leaveEdit(null)}
        onSaved={(result) => {
          leaveEdit(result.kind === "saved" ? { kind: "saved" } : { kind: "opened", edit: { pullRequest: result.pullRequest, url: result.url } });
          onReload();
        }}
        view={view}
        bindCanvas={bindCanvas}
        onCanvasMouseDown={startPan}
        zoomControl={zoomControl}
      />
    );
  }
  const selectedStation = factory.stations.find((s) => s.name === selected);
  const pending = note?.kind === "opened" ? note.edit : factories.find((f) => f.key === factory.key)?.pendingEdits[0];
  return (
    <div className="ov-page" data-testid="page-overview">
      <div className="bar" data-testid="page-bar">
        {factories.length > 1 ? <FactoryMenu name={factory.name} factories={factories} /> : <h1 className="bar-title">{factory.name}</h1>}
      </div>
      <div className="canvas" data-testid="canvas" role="presentation" ref={bindCanvas} onMouseDown={startPan}>
        <div className="ov-tools">
          <span className="live" data-testid="live-pill">
            <span className="live-dot" />
            {`Live · ${factory.workItems.length} open`}
          </span>
          <a className="ov-btn" data-testid="edit-floor" href={overviewHash(factory.key, null, null, { raw: false, promptEdit: false })}>
            ✎ Edit factory
          </a>
        </div>
        {pending ? <PendingNote factory={factory.name} edit={pending} /> : note?.kind === "saved" && <SavedNote withPanel={selectedStation !== undefined} />}
        <StationMapView map={map} factoryKey={factory.key} workItems={factory.workItems} view={view} selected={selected} onSelectStation={select} />
        {selectedStation && (
          <StationPanel
            title={selectedStation.title}
            factoryKey={factory.key}
            startsOn={selectedStation.startsOn}
            workItems={factory.workItems.filter((item) => item.station === selectedStation.name)}
            editHref={overviewHash(factory.key, null, selectedStation.name, { raw: false, promptEdit: false })}
            onClose={() => select(null)}
          />
        )}
        {zoomControl(selectedStation ? "with-panel" : undefined)}
      </div>
    </div>
  );
}

const listedFactories = (api: Api): Promise<FactoryWire[]> =>
  api.getFactories().then(
    (list) => (list.kind === "ok" ? list.factories : []),
    () => [],
  );

// GET /api/factories names no stations, so each floor's stations come from that factory's map.
async function loadBuilding(api: Api, factories: FactoryWire[]): Promise<MapAnswer> {
  const maps = await Promise.all(factories.map((f) => api.getFactoryMap(f.key)));
  if (maps.some((m) => m.kind === "offline")) return { kind: "offline" };
  // A factory whose map is gone was removed after the list was read; it gets no floor.
  const floors = factories.flatMap((factory, i) => {
    const map = maps[i];
    return map?.kind === "ok" ? [{ factory, stations: map.map.stations, workItems: map.map.workItemWires }] : [];
  });
  return { kind: "building", floors };
}

/**
 * The map of one factory at `#overview`, asked for again every POLL_INTERVAL_MS while it is open. Without a factory or
 * an edit, two or more factories show as the building instead, finding `find`.
 */
export function FactoryMapPage({ api, factoryKey, zoom = null, station = null, edit = null, find = "" }: FactoryMapPageProps) {
  const startsOnBuilding = factoryKey === null && edit === null;
  const load = useCallback(async (): Promise<MapAnswer> => {
    if (factoryKey !== null) {
      // The list only feeds the factory menu, so a list that can't be read leaves the map without one.
      const [map, factories] = await Promise.all([api.getFactoryMap(factoryKey), listedFactories(api)]);
      return map.kind === "ok" ? { ...map, factories } : map;
    }
    const list = await api.getFactories();
    if (list.kind === "offline") return list;
    const first = list.factories[0];
    if (first === undefined) return { kind: "no-factories" };
    if (startsOnBuilding && list.factories.length >= 2) return loadBuilding(api, list.factories);
    const map = await api.getFactoryMap(first.key);
    return map.kind === "ok" ? { ...map, factories: list.factories } : map;
  }, [api, factoryKey, startsOnBuilding]);
  const { answer, offline, reload } = useAnswer(load, { poll: true });
  if (!answer) return offline ? <OfflineBanner /> : null;
  if (answer.kind === "building") return <Building floors={answer.floors} zoom={zoom} find={find} />;
  if (answer.kind === "no-factories") return <NoFactory title="No factories yet" text="Add a factory to the definition and it shows here." />;
  if (answer.kind === "not-found") return <NoFactory title="No such factory" text="Check the link, or open the first factory." back />;
  return (
    <MapPage
      api={api}
      factory={answer.map}
      factories={answer.factories}
      factoryKey={factoryKey}
      initialZoom={zoom}
      initialStation={station}
      initialEdit={edit}
      onReload={reload}
    />
  );
}
