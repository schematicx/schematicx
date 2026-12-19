import { useEffect, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent } from "react";
import { overviewHash, overviewRouteFromHash } from "../lib/overviewRoute";
import { StationPanelStartsOn } from "./StationPanelStartsOn";
import { ZoomControl } from "./ZoomControl";
import { WorkItemNumber } from "./WorkItemNumber";
import { Breadcrumb } from "./Breadcrumb";
import type { Crumb } from "../lib/breadcrumb";
import { clampZoom, ZOOM_STEP } from "../lib/zoom";
import { stationMap, type MapCard } from "../lib/stationMap";
import { cleanText } from "../lib/text";
import { isBackKey, isMenuOpen, isTypingTarget } from "../lib/backKeys";
import { useFactoryLayout, type LayoutApi } from "../lib/useFactoryLayout";
import type { FloorSnapshot, WorkItem } from "../issueTypes";

interface Props {
  snapshot: FloorSnapshot;
  onSelect: (workItemId: string) => void;
  factoryKey: string;
  factoryName?: string;
  /** Reads the floor's stored layout. */
  api: LayoutApi;
  /** Shows the building, the Overview without a floor; the caller writes its hash. */
  onBuilding?: () => void;
}

// The station and zoom a link to this floor opens with.
function bootRoute(): { station: string | null; zoom: number } {
  const route = overviewRouteFromHash(window.location.hash);
  return { station: route?.station ?? null, zoom: route?.zoom ?? 100 };
}

// The hash of Go's factory editor, which edits this floor until the old editor is ported.
const editorHash = (factoryKey: string, station: string | null) => overviewHash(factoryKey, null, station, { raw: false, promptEdit: false });

function metaOf(card: MapCard): string {
  const parts = [card.role, card.waitsFor ? `waits for ${card.waitsFor}` : undefined].filter(Boolean);
  return parts.join(" · ");
}

const STATE_CLASS = { running: "run breathe", failed: "fail", "needs-input": "need" } as const;
const URGENCY = ["running", "failed", "needs-input"] as const;

function stateOf(here: WorkItem[]): (typeof URGENCY)[number] | undefined {
  return URGENCY.find((s) => here.some((t) => t.status === s));
}

const MAP_LEFT = 38;
const MAP_TOP = 151;
const DOT_CLASS = { running: "run", failed: "fail", "needs-input": "need", idle: "idle", held: "held", done: "idle", closed: "idle" } as const;
const finished = (t: WorkItem) => t.status === "done" || t.status === "closed";

/** One floor's map, read only: its stations and lines, the open work items at each station and a station's panel. */
export function FactoryOverviewPage({ snapshot, onSelect, factoryKey, factoryName, api, onBuilding }: Props) {
  const { stations, edges, final, workItems } = snapshot;
  const floorName = factoryName ?? factoryKey;
  const [boot] = useState(bootRoute);
  const [selected, setSelected] = useState<string | null>(boot.station);
  const [view, setView] = useState({ zoom: boot.zoom, x: 0, y: 0 });
  const zoom = view.zoom;
  // replaceState, so zooming and opening and closing panels leave no trail of history entries for Back to walk through.
  const writeHash = (z: number, station: string | null) =>
    window.history.replaceState(window.history.state, "", overviewHash(factoryKey, z === 100 ? null : z, station));
  const select = (station: string | null) => {
    setSelected(station);
    writeHash(zoom, station);
  };
  const setZoom = (next: number, pan: { x: number; y: number } = view) => {
    setView({ zoom: next, x: pan.x, y: pan.y });
    writeHash(next, selected);
  };
  // Zooming and selecting write the hash without a hashchange, so a hashchange is a navigation the floor follows.
  useEffect(() => {
    const follow = () => {
      const route = overviewRouteFromHash(window.location.hash);
      if (route === null || route.factory !== factoryKey) return;
      setSelected(route.station);
      setView({ zoom: route.zoom ?? 100, x: 0, y: 0 });
    };
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, [factoryKey]);
  const liveNames = useMemo(() => new Set([...stations.map((s) => s.name), final.name]), [stations, final]);
  const { shownLayout } = useFactoryLayout(factoryKey, api, liveNames, false);

  // Marks a back key handled so the floor stays: Esc only clears the station, ⌘[ / Ctrl+[ do nothing.
  useEffect(() => {
    if (selected === null) return;
    const clearOnEscape = (event: KeyboardEvent) => {
      if (!isBackKey(event) || event.defaultPrevented || isTypingTarget(event.target) || isMenuOpen()) return;
      event.preventDefault();
      if (event.key === "Escape") select(null);
    };
    document.addEventListener("keydown", clearOnEscape);
    return () => document.removeEventListener("keydown", clearOnEscape);
  });
  const canvasRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const onWheel = (e: WheelEvent) => {
      if (e.ctrlKey || e.metaKey) return;
      // A plain wheel or trackpad scroll over the map pans it; over a toolbar or the station panel it scrolls that as usual.
      const target = e.target as HTMLElement;
      if (target !== canvas && !target.closest(".map")) return;
      e.preventDefault();
      setView((v) => ({ ...v, x: v.x - e.deltaX, y: v.y - e.deltaY }));
    };
    canvas.addEventListener("wheel", onWheel, { passive: false });
    return () => canvas.removeEventListener("wheel", onWheel);
  }, []);
  const stopPan = useRef<(() => void) | null>(null);
  useEffect(() => () => stopPan.current?.(), []);
  const startPan = (e: ReactMouseEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    const target = e.target as HTMLElement;
    if (target.closest(".station")) return;
    if (target !== e.currentTarget && !target.closest(".map")) return;
    stopPan.current?.();
    const start = { x: e.clientX, y: e.clientY };
    const origin = { x: view.x, y: view.y };
    const move = (ev: MouseEvent) =>
      setView((v) => ({ ...v, x: origin.x + ev.clientX - start.x, y: origin.y + ev.clientY - start.y }));
    const end = () => {
      window.removeEventListener("mousemove", move);
      window.removeEventListener("mouseup", end);
      stopPan.current = null;
    };
    window.addEventListener("mousemove", move);
    window.addEventListener("mouseup", end);
    stopPan.current = end;
  };
  const map = useMemo(() => stationMap(stations, edges, final, undefined, shownLayout ?? undefined), [stations, edges, final, shownLayout]);
  const openAt = useMemo(() => {
    const byStation = new Map<string, WorkItem[]>();
    for (const t of workItems) {
      if (finished(t)) continue;
      byStation.set(t.currentStation, [...(byStation.get(t.currentStation) ?? []), t]);
    }
    return byStation;
  }, [workItems]);
  const open = workItems.filter((t) => !finished(t)).length;
  const selectedCard = map.cards.find((c) => c.name === selected);
  const selectedInfo = stations.find((s) => s.name === selected);
  const selectedWorkItems = selectedCard ? (openAt.get(selectedCard.name) ?? []) : [];
  const crumbs: Crumb[] = [
    { label: "Factory Overview", open: onBuilding ?? null, testId: "crumb-overview" },
    { label: `${floorName} floor`, open: null, testId: "crumb-floor" },
  ];
  const fit = () => {
    const width = canvasRef.current?.clientWidth ?? 0;
    const fitted = width <= 0 ? 100 : clampZoom(Math.min(100, Math.floor(((width - MAP_LEFT * 2) / map.width) * 100)));
    setZoom(fitted, { x: 0, y: 0 });
  };
  return (
    <div className="page" data-testid="page-overview">
      <Breadcrumb crumbs={crumbs} />
      <div className="canvas" data-testid="canvas" role="presentation" ref={canvasRef} onMouseDown={startPan}>
        <div className="ov-tools">
          <span className="live" data-testid="live-pill">
            <span className="live-dot" />
            {`Live · ${open} open`}
          </span>
          <a className="ov-btn" data-testid="edit-floor" href={editorHash(factoryKey, null)}>
            ✎ Edit floor
          </a>
        </div>
        <div className="map" data-testid="fe-map" style={{ left: MAP_LEFT, top: MAP_TOP, width: map.width, height: map.height, transform: zoom === 100 && view.x === 0 && view.y === 0 ? undefined : `translate(${view.x}px, ${view.y}px) scale(${zoom / 100})` }}>
          <svg className="edges" width={map.width} height={map.height} aria-hidden="true">
            <defs>
              <marker id="map-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                <path d="M0,0 L10,5 L0,10 z" fill="var(--done-fill)" />
              </marker>
            </defs>
            {map.arrows.map((a) => (
              <path
                key={`${a.from}>${a.to}`}
                data-edge={`${a.from}>${a.to}`}
                d={a.d}
                fill="none"
                stroke="var(--done-fill)"
                strokeWidth="1.5"
                markerEnd="url(#map-arrow)"
              />
            ))}
          </svg>
          {map.arrows.map(
            (a) =>
              a.label && (
                <span key={`${a.from}>${a.to}`} className="edge-label" data-testid={`edge-label-${a.outcomes.join("-")}`} style={{ left: a.labelX, top: a.labelY }}>
                  {a.label}
                </span>
              ),
          )}
          {map.cards
            .filter((card) => card.entry === true)
            .map((card) => (
              <span key={`start-${card.name}`} className="start-mark" data-testid={`start-${card.name}`} style={{ left: card.x - 2, top: card.y - 18 }}>
                START
              </span>
            ))}
          {map.cards.map((card) => {
            const meta = metaOf(card);
            const here = openAt.get(card.name) ?? [];
            const state = stateOf(here);
            const className = ["station", card.terminal && "terminal", state && STATE_CLASS[state], here.length > 0 && "has-chips", selected === card.name && "on"]
              .filter(Boolean)
              .join(" ");
            return (
              <div
                key={card.name}
                className={className}
                data-testid={`station-${card.name}`}
                style={{ left: card.x, top: card.y }}
                role="button"
                tabIndex={0}
                onClick={() => select(card.name)}
                onKeyDown={(e) => {
                  if (e.target !== e.currentTarget) return;
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault();
                    select(card.name);
                  } else if (e.key === "Escape" && selected !== null) {
                    e.preventDefault();
                    select(null);
                  }
                }}
              >
                <span className="station-name">
                  <span className="station-glyph" aria-hidden="true">{card.terminal ? "■" : "◆"}</span>
                  <span className="station-label">{cleanText(card.title)}</span>
                </span>
                {meta && <span className="station-meta">{meta}</span>}
                {here.length > 0 && (
                  <span className="station-chips">
                    {here.slice(0, 2).map((t) => (
                      <button
                        key={t.id}
                        type="button"
                        className="chip"
                        data-testid={`chip-${t.id}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          onSelect(t.id);
                        }}
                      >
                        <i className={t.status} />
                        {t.ref}
                      </button>
                    ))}
                    {here.length > 2 && (
                      <span className="chip" data-testid={`chip-more-${card.name}`}>
                        {`+${here.length - 2}`}
                      </span>
                    )}
                  </span>
                )}
              </div>
            );
          })}
        </div>
        {selectedCard && (
          <div className="panel" data-testid="station-panel">
            <div className="panel-head">
              <span className="panel-name">{cleanText(selectedCard.title)}</span>
              <span className="panel-count">{`${selectedWorkItems.length} ${selectedWorkItems.length === 1 ? "work item" : "work items"}`}</span>
              <button type="button" className="panel-close" data-testid="station-panel-close" aria-label="Close panel" onClick={() => select(null)}>
                ✕
              </button>
            </div>
            <StationPanelStartsOn triggers={selectedInfo?.triggers ?? []} />
            <div className="panel-list">
              {selectedWorkItems.length === 0 && <div className="panel-empty" data-testid="station-panel-empty">No open work items at this station</div>}
              {selectedWorkItems.map((t) => (
                <button key={t.id} type="button" className="panel-row" data-testid={`station-panel-row-${t.id}`} onClick={() => onSelect(t.id)}>
                  <span className={`panel-dot ${DOT_CLASS[t.status]}`} />
                  <WorkItemNumber workItemRef={t.ref} className="pid" />
                  <span className="ptitle">{cleanText(t.title)}</span>
                </button>
              ))}
            </div>
            <div className="panel-foot">
              <a className="panel-edit" data-testid="station-panel-edit" href={editorHash(factoryKey, selectedCard.name)}>
                ✎ Edit this station
              </a>
            </div>
          </div>
        )}
        <ZoomControl
          zoom={zoom}
          className={selectedCard ? "with-panel" : undefined}
          onMinus={() => setZoom(clampZoom(zoom - ZOOM_STEP))}
          onReset={() => setZoom(100)}
          onPlus={() => setZoom(clampZoom(zoom + ZOOM_STEP))}
          onFit={fit}
        />
      </div>
    </div>
  );
}
