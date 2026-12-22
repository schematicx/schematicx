import { Fragment, useEffect, useLayoutEffect, useRef, useState, type MouseEvent, type RefObject } from "react";
import type { Factory, Snapshot } from "../issueTypes";
import { BUILDING, type BlockView, type DotState, fitBuilding, floorView, glowDelays, stationSlug, workItemDot } from "../lib/building";
import { issueCounts } from "../lib/issues";
import { buildingHash, overviewRouteFromHash } from "../lib/overviewRoute";
import { findFromHash, hashWithFind } from "../lib/search";
import { cleanText } from "../lib/text";
import { testKey } from "../lib/workItemLabel";
import { clampZoom, DRAG_THRESHOLD, ZOOM_STEP } from "../lib/zoom";
import { FACTORY_NAME } from "./Sidebar";
import { ZoomControl } from "./ZoomControl";
import { WorkItemNumber } from "./WorkItemNumber";
import { TrackerLinks } from "./TrackerLinks";

interface Props {
  /** The floors in floor order: floor 1 first. */
  floors: Factory[];
  /** The latest snapshot of each floor by key; a floor without one counts no work items yet. */
  snapshots: Record<string, Snapshot>;
  onOpen: (key: string) => void;
  /** Opens a work item's page by its floor key and work item id. */
  onWorkItem: (floorKey: string, workItemId: string) => void;
  /** The zoom and offset the building starts at, in place of the hash's zoom at rest. */
  initial?: Viewport | undefined;
  /** Hears the zoom and offset at mount and after every change. */
  onViewport?: (viewport: Viewport) => void;
}

export interface Viewport {
  zoom: number;
  x: number;
  y: number;
  /** Set while the building follows the canvas, fitted and centred, until the user pans or zooms. */
  fitted?: boolean;
}

interface PointedStation {
  floorIndex: number;
  blockIndex: number;
}

// A zoom= segment belongs to the building only; next to factory= the hash names a floor's map.
function initialZoom(hash: string): number | null {
  const route = overviewRouteFromHash(hash);
  return route !== null && route.factory === null ? route.zoom : null;
}

// The building's labels are measured: their width depends on the floor names, the counts and the loaded font.
function fittedView(canvas: HTMLElement, floorCount: number): Viewport {
  const labels = [...canvas.querySelectorAll<HTMLElement>(".bld-label")];
  const labelsEnd = Math.max(0, ...labels.map((label) => label.offsetLeft + label.offsetWidth));
  return { ...fitBuilding({ width: canvas.clientWidth, height: canvas.clientHeight }, floorCount, labelsEnd), fitted: true };
}

// The hash names a zoom only when the user chose one; a fitted building is plain #overview.
function startView(hash: string): Viewport {
  const zoom = initialZoom(hash);
  return zoom === null ? { zoom: 100, x: 0, y: 0, fitted: true } : { zoom, x: 0, y: 0 };
}

const toFitted = (v: Viewport): Viewport => (v.fitted ? v : { ...v, fitted: true });

const sameView = (a: Viewport, b: Viewport) => a.zoom === b.zoom && a.x === b.x && a.y === b.y && a.fitted === b.fitted;

// Replaced, not pushed: zooming adds no history entry. Null writes the fitted building's plain #overview.
function writeZoom(zoom: number | null) {
  const hash = hashWithFind(buildingHash(zoom), findFromHash(window.location.hash));
  window.history.replaceState(window.history.state, "", hash);
}

// Scales by next/current around the point p, given relative to the building's untransformed centre, so p stays put.
function zoomAround(v: Viewport, next: number, p: { x: number; y: number }): Viewport {
  const k = next / v.zoom;
  return { zoom: next, x: p.x - (p.x - v.x) * k, y: p.y - (p.y - v.y) * k };
}

const STATE_WORD: Record<DotState, string> = { need: "waiting", fail: "failed", run: "", idle: "", held: "" };

interface StationCardProps {
  floorKey: string;
  block: BlockView;
  /** The bottom floor's card opens upward, so it stays inside the building. */
  up: boolean;
  cardRef: RefObject<HTMLDivElement | null>;
  onLeave: () => void;
  onWorkItem: (floorKey: string, workItemId: string) => void;
}

// The card's corner sits just off the block's centre, still inside the station target, so the pointer can cross onto it.
const CARD_OFFSET = { x: 10, y: 6 };

function StationCard({ floorKey, block, up, cardRef, onLeave, onWorkItem }: StationCardProps) {
  const left = Math.round(block.dotX + CARD_OFFSET.x);
  const place = up
    ? { left, bottom: Math.round(BUILDING.height - block.dotY + CARD_OFFSET.y) }
    : { left, top: Math.round(block.dotY + CARD_OFFSET.y) };
  return (
    <div
      ref={cardRef}
      className={`bld-card${up ? " up" : ""}`}
      data-testid={`station-card-${floorKey}-${stationSlug(block.station)}`}
      style={place}
      onMouseLeave={onLeave}
    >
      <div className="bc-box">
        <div className="bc-head">
          <span className="bc-name">{block.station}</span>
          <span className="bc-count">{block.workItems.length}</span>
        </div>
        {block.workItems.map((workItem) => {
          const state = workItemDot(workItem);
          return (
            <div key={workItem.id} className="bld-item">
              <button
                type="button"
                className="bld-row"
                data-testid={`station-row-${testKey(workItem)}`}
                onClick={(event) => {
                  event.stopPropagation();
                  onWorkItem(floorKey, workItem.id);
                }}
              >
                <i className={`br-dot ${state}`} />
                <WorkItemNumber workItemRef={workItem.ref} className="br-id" />
                <span className="br-title">{cleanText(workItem.title)}</span>
                {STATE_WORD[state] !== "" ? <span className={`br-state ${state}`}>{STATE_WORD[state]}</span> : null}
              </button>
              <TrackerLinks links={workItem.links} className="br-links" />
            </div>
          );
        })}
      </div>
    </div>
  );
}

// The Overview without a floor: every floor as an isometric slab, floor 1 at the bottom. Clicking a floor, or a station
// block on it, opens the floor's map; pointing at a station with open work items shows a card listing them.
export function Building({ floors, snapshots, onOpen, onWorkItem, initial, onViewport }: Props) {
  const [viewport, setViewport] = useState<Viewport>(() => initial ?? startView(window.location.hash));
  useEffect(() => {
    onViewport?.(viewport);
  }, [viewport, onViewport]);
  const canvasRef = useRef<HTMLDivElement>(null);
  // Wheel events can come faster than renders; each step builds on the one before it, not on the last render.
  const latest = useRef(viewport);
  useLayoutEffect(() => {
    latest.current = viewport;
  }, [viewport]);
  // An edited hash or Back that still names the building sets its zoom; a hash naming anything else leaves it alone.
  useEffect(() => {
    const follow = () => {
      const route = overviewRouteFromHash(window.location.hash);
      if (route === null || route.factory !== null) return;
      const zoom = route.zoom;
      if (zoom === null) setViewport(toFitted);
      else setViewport((v) => (v.zoom === zoom && !v.fitted ? v : { zoom, x: v.x, y: v.y }));
    };
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, []);
  const stepZoom = (delta: number) => {
    const zoom = clampZoom(viewport.zoom + delta);
    setViewport((v) => ({ zoom, x: v.x, y: v.y }));
    writeZoom(zoom);
  };
  const resetView = () => {
    setViewport({ zoom: 100, x: 0, y: 0 });
    writeZoom(100);
  };
  const resting = viewport.zoom === 100 && viewport.x === 0 && viewport.y === 0;
  const fit = () => {
    setViewport(toFitted);
    writeZoom(null);
  };
  // Before the first paint and on every return to fitted, then whenever the canvas or a label resizes while fitted.
  useLayoutEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const refit = () => {
      if (!latest.current.fitted) return;
      const next = fittedView(canvas, floors.length);
      if (sameView(next, latest.current)) return;
      latest.current = next;
      setViewport(next);
    };
    refit();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(refit);
    observer.observe(canvas);
    canvas.querySelectorAll(".bld-label").forEach((label) => observer.observe(label));
    return () => observer.disconnect();
  }, [floors.length, viewport.fitted]);
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      const current = latest.current;
      if (!e.ctrlKey && !e.metaKey) {
        const moved = { zoom: current.zoom, x: current.x - e.deltaX, y: current.y - e.deltaY };
        latest.current = moved;
        setViewport(moved);
        if (current.fitted) writeZoom(current.zoom);
        return;
      }
      // A trackpad pinch arrives as a wheel event with ctrlKey set, so it steps like Ctrl + scroll.
      if (e.deltaY === 0) return;
      const next = clampZoom(current.zoom + (e.deltaY < 0 ? ZOOM_STEP : -ZOOM_STEP));
      if (next === current.zoom) return;
      // .building is centred in the canvas with left/top 50%, so its untransformed centre is the canvas's centre.
      const rect = canvas.getBoundingClientRect();
      const pointer = { x: e.clientX - (rect.left + rect.width / 2), y: e.clientY - (rect.top + rect.height / 2) };
      const zoomed = zoomAround(current, next, pointer);
      latest.current = zoomed;
      setViewport(zoomed);
      writeZoom(next);
    };
    canvas.addEventListener("wheel", onWheel, { passive: false });
    return () => canvas.removeEventListener("wheel", onWheel);
  }, []);
  // Set once a press travels past the threshold; the click that ends that press is then not a click.
  const dragged = useRef(false);
  const stopDrag = useRef<(() => void) | null>(null);
  useEffect(() => () => stopDrag.current?.(), []);
  const startDrag = (e: MouseEvent<HTMLDivElement>) => {
    dragged.current = false;
    const target = e.target;
    if (e.button !== 0 || !(target instanceof Element) || target.closest('[data-testid="zoom"]') !== null) return;
    // A press on a station card is followed only to tell a click on its row from a drag; it never moves the building.
    const moves = target.closest(".bld-card") === null;
    stopDrag.current?.();
    const start = { x: e.clientX, y: e.clientY };
    const origin = { x: viewport.x, y: viewport.y };
    const move = (ev: globalThis.MouseEvent) => {
      const dx = ev.clientX - start.x;
      const dy = ev.clientY - start.y;
      if (!dragged.current && Math.hypot(dx, dy) <= DRAG_THRESHOLD) return;
      dragged.current = true;
      if (!moves) return;
      if (latest.current.fitted) writeZoom(latest.current.zoom);
      setViewport((v) => ({ zoom: v.zoom, x: origin.x + dx, y: origin.y + dy }));
    };
    const end = () => {
      window.removeEventListener("mousemove", move);
      window.removeEventListener("mouseup", end);
      stopDrag.current = null;
      // The release's own click comes before this timer; a later click without a press is a click again.
      if (dragged.current) {
        window.setTimeout(() => {
          dragged.current = false;
        }, 0);
      }
    };
    window.addEventListener("mousemove", move);
    window.addEventListener("mouseup", end);
    stopDrag.current = end;
  };
  const swallowDragClick = (e: MouseEvent<HTMLDivElement>) => {
    if (!dragged.current) return;
    dragged.current = false;
    e.stopPropagation();
  };
  const [hovered, setHovered] = useState<string | null>(null);
  const [pointed, setPointed] = useState<PointedStation | null>(null);
  const cardRef = useRef<HTMLDivElement | null>(null);
  const open = floors.reduce((sum, floor) => sum + issueCounts(snapshots[floor.key]?.workItems ?? []).open, 0);
  const views = floors.map((floor, index) => {
    const snapshot = snapshots[floor.key];
    return { floor, view: floorView(index, snapshot?.stations ?? [], snapshot?.workItems ?? []) };
  });
  const delays = glowDelays(views.map(({ view }) => view));
  const pointedFloor = pointed ? views[pointed.floorIndex] : undefined;
  const pointedBlock = pointed ? pointedFloor?.view.blocks[pointed.blockIndex] : undefined;
  const leaveTarget = (floorIndex: number, blockIndex: number) => (event: MouseEvent) => {
    const to = event.relatedTarget;
    if (to instanceof Node && cardRef.current?.contains(to)) return;
    setPointed((current) => (current?.floorIndex === floorIndex && current.blockIndex === blockIndex ? null : current));
  };
  return (
    <div className="page" data-testid="page-overview">
      <div className="top-bar" data-testid="breadcrumb">
        <span className="crumb-factory">{FACTORY_NAME}</span> <span className="crumb-sep">/</span> <span className="crumb-page">Factory Overview</span>
      </div>
      <div
        ref={canvasRef}
        className="canvas building-canvas"
        data-testid="canvas"
        role="presentation"
        onMouseDown={startDrag}
        onClickCapture={swallowDragClick}
      >
        <div className="ov-tools">
          <span className="live" data-testid="live-pill">
            <span className="live-dot" />
            {`Live · ${open} open`}
          </span>
        </div>
        <div
          className="building"
          data-testid="building"
          style={{
            width: BUILDING.width,
            height: BUILDING.height,
            // The first translate keeps the stylesheet's centring; the scale then works around the building's centre.
            transform: resting ? undefined : `translate(-50%, -50%) translate(${viewport.x}px, ${viewport.y}px) scale(${viewport.zoom / 100})`,
          }}
        >
          {views.map(({ floor, view }, floorIndex) => {
            const highlighted = hovered === floor.key || pointed?.floorIndex === floorIndex;
            return (
              <div
                key={floor.key}
                role="presentation"
                className={`bld-floor${highlighted ? " lift" : ""}`}
                data-testid={`floor-${floor.key}`}
                onClick={() => onOpen(floor.key)}
                onMouseEnter={() => setHovered(floor.key)}
                onMouseLeave={() => setHovered((current) => (current === floor.key ? null : current))}
              >
                <svg className="bld-svg" width={BUILDING.width} height={BUILDING.height} aria-hidden="true">
                  <g className="bld-g">
                    <polygon className="bld-side l" points={view.left} />
                    <polygon className="bld-side r" points={view.right} />
                    <polygon className="bld-top" points={view.top} />
                    {view.blocks.map((block, blockIndex) => (
                      <Fragment key={block.station}>
                        <polygon className="bld-block" data-testid={`bld-block-${floor.key}-${block.station}`} points={block.points} />
                        {block.running && (
                          <ellipse
                            className="bld-glow"
                            data-testid={`bld-glow-${floor.key}-${block.station}`}
                            cx={block.dotX.toFixed(1)}
                            cy={block.dotY.toFixed(1)}
                            rx={30}
                            ry={17}
                            style={{ animationDelay: `${delays[floorIndex]?.[blockIndex] ?? 0}s` }}
                          />
                        )}
                        {block.dot && (
                          <circle
                            className={`bld-dot ${block.dot}`}
                            data-testid={`bld-dot-${floor.key}-${block.station}`}
                            cx={block.dotX.toFixed(1)}
                            cy={block.dotY.toFixed(1)}
                            r={4.5}
                          />
                        )}
                      </Fragment>
                    ))}
                  </g>
                  {/* One outline for the whole floor, so moving between its faces and blocks never leaves the floor. */}
                  <polygon className="bld-hit" data-testid={`bld-hit-${floor.key}`} points={view.hit} />
                  {/* After this floor's outline and before the next floor's, so a higher floor still covers the target. */}
                  {view.blocks.map((block, blockIndex) => {
                    const on = pointed?.floorIndex === floorIndex && pointed.blockIndex === blockIndex;
                    return (
                      <polygon
                        key={block.station}
                        className={`bld-station-hit${on ? " on" : ""}`}
                        data-testid={`floor-station-${floor.key}-${stationSlug(block.station)}`}
                        points={block.target}
                        onMouseEnter={() => setPointed({ floorIndex, blockIndex })}
                        onMouseLeave={leaveTarget(floorIndex, blockIndex)}
                      />
                    );
                  })}
                  <line className="bld-tick" x1={view.tick.x1} y1={view.tick.y} x2={view.tick.x2} y2={view.tick.y} />
                </svg>
                <button
                  type="button"
                  className="bld-label"
                  data-testid={`floor-label-${floor.key}`}
                  style={{ left: view.label.left, top: view.label.top }}
                >
                  <span className="bld-num">{view.number}</span>
                  <span className="bld-name">{floor.name}</span>
                  {view.stats.needsYou > 0 && (
                    <span className="bld-need" data-testid={`bld-need-${floor.key}`}>
                      {view.stats.needsYou}
                    </span>
                  )}
                  {view.stats.failed && <span className="bld-fail" data-testid={`bld-fail-${floor.key}`} />}
                </button>
              </div>
            );
          })}
          {/* After every floor, so the card draws above the floors higher up. */}
          {pointed && pointedFloor && pointedBlock && pointedBlock.workItems.length > 0 && (
            <StationCard
              floorKey={pointedFloor.floor.key}
              block={pointedBlock}
              up={pointed.floorIndex === 0}
              cardRef={cardRef}
              onLeave={() => setPointed(null)}
              onWorkItem={onWorkItem}
            />
          )}
        </div>
        <ZoomControl
          zoom={viewport.zoom}
          onMinus={() => stepZoom(-ZOOM_STEP)}
          onPlus={() => stepZoom(ZOOM_STEP)}
          onReset={resetView}
          onFit={fit}
        />
      </div>
    </div>
  );
}
