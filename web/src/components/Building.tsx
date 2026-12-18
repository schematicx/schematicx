import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ChangeEvent,
  type FocusEvent,
  type KeyboardEvent,
  type MouseEvent,
} from "react";
import type { FactoryWire, MapStationWire, WorkItemWire } from "../types";
import { buildingView, fitBuilding, glowDelays, workItemDot, type BlockView } from "../lib/building";
import { overviewHash, workItemFromOverviewHash } from "../lib/overviewRoute";
import { findFromHash, hashWithFind, matchesFind } from "../lib/search";
import { clampZoom, DRAG_THRESHOLD, ZOOM_STEP } from "../lib/zoom";
import { ZoomControl } from "./ZoomControl";
import { FACTORY_NAME } from "./Sidebar";

export interface BuildingFloor {
  factory: FactoryWire;
  stations: MapStationWire[];
  workItems: WorkItemWire[];
}

const open = (key: string) => {
  window.location.hash = overviewHash(key);
};

const openOnKey = (key: string) => (e: KeyboardEvent) => {
  if (e.key !== "Enter" && e.key !== " ") return;
  e.preventDefault();
  open(key);
};

// A row opens its work item, not the floor its card sits on.
const keepToRow = (e: MouseEvent | KeyboardEvent) => e.stopPropagation();

const CARD = { x: 10, y: 6, width: 260, row: 26 };

// While finding, `rowFind` marks each row as a match or not; the block's one dot cannot tell its items apart.
function StationCard({ floorKey, block, rowFind }: { floorKey: string; block: BlockView; rowFind: (workItem: WorkItemWire) => string }) {
  return (
    <foreignObject x={block.dotX + CARD.x} y={block.dotY + CARD.y} width={CARD.width} height={CARD.row * block.workItems.length + 12}>
      <div className="bld-card" data-testid={`station-card-${floorKey}-${block.station}`}>
        {block.workItems.map((workItem) => (
          <a
            key={workItem.id}
            className={`bld-row${rowFind(workItem)}`}
            data-testid={`station-row-${workItem.id}`}
            href={workItemFromOverviewHash(workItem.id, "building")}
            onClick={keepToRow}
            onKeyDown={keepToRow}
          >
            <i className={`br-dot ${workItemDot(workItem)}`} />
            {!workItem.scheduledBy && <span className="br-id">#{workItem.issue} </span>}
            <span className="br-title">{workItem.title}</span>
          </a>
        ))}
      </div>
    </foreignObject>
  );
}

interface Viewport {
  zoom: number;
  x: number;
  y: number;
  /** Set while the building follows the canvas, fitted and centred, until the user pans or zooms. */
  fitted: boolean;
}

// Replaced, not pushed: zooming adds no history entry. Null writes the fitted building's #overview, keeping its find.
function writeZoom(zoom: number | null) {
  window.history.replaceState(window.history.state, "", hashWithFind(overviewHash(null, zoom), findFromHash(window.location.hash)));
}

// Replaced, not pushed: each keystroke adds no history entry, and Back from a floor's map returns to the same find.
function writeFind(text: string) {
  window.history.replaceState(window.history.state, "", hashWithFind(window.location.hash, text));
}

// The find text, starting from the hash's; a changed hash find is a navigation, an edited hash or Back.
function useFind(initial: string) {
  const [text, setText] = useState(initial);
  // Synced while rendering, not in an effect: a mount effect flushed after the first keystroke would erase it.
  const [followed, setFollowed] = useState(initial);
  if (followed !== initial) {
    setFollowed(initial);
    setText(initial);
  }
  const change = (next: string) => {
    setText(next);
    writeFind(next);
  };
  const onChange = (e: ChangeEvent<HTMLInputElement>) => change(e.target.value);
  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Escape") change("");
  };
  return { text, onChange, onKeyDown };
}

const isOpenItem = (workItem: WorkItemWire) => workItem.status !== "done";

// The labels are measured, in drawing units: their width depends on the floor names, the counts and the loaded font.
function labelsEnd(svg: SVGSVGElement, drawingWidth: number): number {
  const box = svg.getBoundingClientRect();
  if (box.width <= 0) return 0;
  const ends = [...svg.querySelectorAll(".bld-label")].map((label) => (label.getBoundingClientRect().right - box.left) * (drawingWidth / box.width));
  return Math.max(0, ...ends);
}

const sameView = (a: Viewport, b: Viewport) => a.zoom === b.zoom && a.x === b.x && a.y === b.y && a.fitted === b.fitted;

// Pans by a drag or a plain wheel and zooms by the control; the zoom it chooses is kept in the hash.
function useBuildingView(initialZoom: number | null, floorCount: number, drawingWidth: number) {
  const [viewport, setViewport] = useState<Viewport>(() =>
    initialZoom === null ? { zoom: 100, x: 0, y: 0, fitted: true } : { zoom: initialZoom, x: 0, y: 0, fitted: false },
  );
  // Wheel events can come faster than renders; each step builds on the one before it, not on the last render.
  const latest = useRef(viewport);
  const show = useCallback((next: Viewport) => {
    latest.current = next;
    setViewport(next);
  }, []);
  // A changed hash zoom is a navigation, an edited hash or Back; the building follows it.
  useEffect(() => {
    const v = latest.current;
    if (initialZoom === null) {
      if (!v.fitted) show({ ...v, fitted: true });
    } else if (v.zoom !== initialZoom || v.fitted) show({ zoom: initialZoom, x: v.x, y: v.y, fitted: false });
  }, [initialZoom, show]);
  const canvasRef = useRef<HTMLDivElement | null>(null);
  const svgRef = useRef<SVGSVGElement | null>(null);
  // Before the first paint and on every return to fitted, then whenever the canvas resizes while fitted.
  useLayoutEffect(() => {
    const canvas = canvasRef.current;
    const svg = svgRef.current;
    if (!canvas || !svg) return;
    const refit = () => {
      if (!latest.current.fitted) return;
      const fit = fitBuilding({ width: canvas.clientWidth, height: canvas.clientHeight }, floorCount, labelsEnd(svg, drawingWidth));
      const next = { ...fit, fitted: true };
      if (!sameView(next, latest.current)) show(next);
    };
    refit();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(refit);
    observer.observe(canvas);
    return () => observer.disconnect();
  }, [floorCount, drawingWidth, viewport.fitted, show]);
  // Panning a fitted building keeps its zoom, so the hash names that zoom from then on.
  const pan = useCallback(
    (x: number, y: number) => {
      const v = latest.current;
      if (v.fitted) writeZoom(v.zoom);
      show({ zoom: v.zoom, x, y, fitted: false });
    },
    [show],
  );
  // A ref callback, not an effect: it binds in the commit that adds the canvas, so no wheel lands before the listener.
  const bindCanvas = useCallback(
    (canvas: HTMLDivElement) => {
      canvasRef.current = canvas;
      const onWheel = (e: WheelEvent) => {
        if (e.ctrlKey || e.metaKey) return;
        e.preventDefault();
        pan(latest.current.x - e.deltaX, latest.current.y - e.deltaY);
      };
      canvas.addEventListener("wheel", onWheel, { passive: false });
      return () => {
        canvas.removeEventListener("wheel", onWheel);
        canvasRef.current = null;
      };
    },
    [pan],
  );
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
    const origin = { x: latest.current.x, y: latest.current.y };
    const move = (ev: globalThis.MouseEvent) => {
      const dx = ev.clientX - start.x;
      const dy = ev.clientY - start.y;
      if (!dragged.current && Math.hypot(dx, dy) <= DRAG_THRESHOLD) return;
      dragged.current = true;
      if (moves) pan(origin.x + dx, origin.y + dy);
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
  const zoomTo = (zoom: number, at?: { x: number; y: number }) => {
    const v = latest.current;
    show({ zoom, ...(at ?? { x: v.x, y: v.y }), fitted: false });
    writeZoom(zoom);
  };
  const zoom = {
    minus: () => zoomTo(clampZoom(viewport.zoom - ZOOM_STEP)),
    plus: () => zoomTo(clampZoom(viewport.zoom + ZOOM_STEP)),
    reset: () => zoomTo(100, { x: 0, y: 0 }),
    fit: () => {
      show({ ...latest.current, fitted: true });
      writeZoom(null);
    },
  };
  return { viewport, svgRef, bindCanvas, startDrag, swallowDragClick, zoom };
}

// The stylesheet centres the building with translate(-50%, -50%); the pan moves it from there.
const transformOf = ({ zoom, x, y }: Viewport) => `translate(calc(-50% + ${x}px), calc(-50% + ${y}px)) scale(${zoom / 100})`;

/**
 * The Overview of several factories: each factory a floor of one isometric building, floor 1 at the bottom, with a
 * block per agent station and a dot on each block that holds open work items. Clicking a floor or its label opens that
 * factory's map; hovering or focusing a block lists its work items, each linking to its page. It opens at `zoom`, or
 * fitted to the canvas when that is null, and pans by a drag or a wheel. The find field highlights the blocks holding
 * a work item whose number or title matches, starting from `find`, and counts the matches on each floor.
 */
export function Building({ floors, zoom = null, find = "" }: { floors: BuildingFloor[]; zoom?: number | null; find?: string }) {
  const [pointed, setPointed] = useState<{ key: string; station: string } | null>(null);
  const view = buildingView(floors.map((f) => ({ key: f.factory.key, stations: f.stations, workItems: f.workItems })));
  const { viewport, svgRef, bindCanvas, startDrag, swallowDragClick, zoom: zoomBy } = useBuildingView(zoom, floors.length, view.width);
  const delays = glowDelays(view.floors);
  const finder = useFind(find);
  const finding = finder.text.trim() !== "";
  const matches = (workItem: WorkItemWire) => matchesFind(workItem, finder.text);
  const matchCounts = floors.map((f) => f.workItems.filter((w) => isOpenItem(w) && matches(w)).length);
  const nothing = finding && matchCounts.every((n) => n === 0);
  const blockFind = (block: BlockView) => (!finding ? "" : block.workItems.some(matches) ? " hit" : " dim");
  const rowFind = (workItem: WorkItemWire) => (!finding ? "" : matches(workItem) ? " hit" : " dim");
  const leave = (key: string, station: string) => setPointed((p) => (p?.key === key && p.station === station ? null : p));
  const blur = (key: string, station: string) => (e: FocusEvent) => {
    if (!e.currentTarget.contains(e.relatedTarget as Node | null)) leave(key, station);
  };
  return (
    <div className="ov-page" data-testid="page-overview">
      <div className="top-bar" data-testid="breadcrumb">
        <span className="crumb-factory">{FACTORY_NAME}</span> <span className="crumb-sep">/</span> <span className="crumb-page">Factory Overview</span>
      </div>
      <div className="bld-find-tools">
        {nothing && (
          <span className="bld-find-none" data-testid="building-find-none">
            Nothing matches
          </span>
        )}
        <label className={`bld-find${finding ? " has-query" : ""}`}>
          <span className="bld-find-mag" aria-hidden="true">
            ⌕
          </span>
          <input
            data-testid="building-find"
            type="search"
            aria-label="Find work items by number or title"
            placeholder="Find #number or title"
            spellCheck={false}
            autoComplete="off"
            value={finder.text}
            onChange={finder.onChange}
            onKeyDown={finder.onKeyDown}
          />
        </label>
      </div>
      <div
        ref={bindCanvas}
        className="canvas building-canvas"
        data-testid="canvas"
        role="presentation"
        onMouseDown={startDrag}
        onClickCapture={swallowDragClick}
      >
        <svg
          ref={svgRef}
          className="building"
          data-testid="building"
          width={view.width}
          height={view.height}
          viewBox={`0 0 ${view.width} ${view.height}`}
          style={{ transform: transformOf(viewport) }}
        >
          {view.floors.map((floor, floorIndex) => {
            const { factory } = floors[floorIndex]!;
            const matchCount = matchCounts[floorIndex] ?? 0;
            return (
              <g
                key={floor.key}
                className={`bld-floor${matchCount > 0 ? " match" : ""}`}
                data-testid={`floor-${floor.key}`}
                role="link"
                tabIndex={0}
                aria-label={`Floor ${floor.number}: ${factory.name}`}
                onClick={() => open(floor.key)}
                onKeyDown={openOnKey(floor.key)}
              >
                <polygon className="bld-side l" points={floor.left} />
                <polygon className="bld-side r" points={floor.right} />
                <polygon className="bld-top" points={floor.top} />
                {floor.blocks.map((block) => (
                  <polygon key={block.station} className={`bld-block${block.wait ? " wait" : ""}${blockFind(block)}`} data-testid={`floor-block-${floor.key}-${block.station}`} points={block.points}>
                    <title>{block.title}</title>
                  </polygon>
                ))}
                {/* After the faces and blocks and before the station targets, so a station still takes its own pointer. */}
                <polygon className="bld-hit" data-testid={`bld-hit-${floor.key}`} points={floor.hit} />
                {floor.blocks.map((block, blockIndex) => {
                  if (!block.dot) return null;
                  const cx = block.dotX.toFixed(1);
                  const cy = block.dotY.toFixed(1);
                  const shown = pointed?.key === floor.key && pointed.station === block.station;
                  return (
                    <g
                      key={block.station}
                      className="bld-station"
                      data-testid={`floor-station-${floor.key}-${block.station}`}
                      tabIndex={0}
                      aria-label={`${block.title}: ${block.workItems.length} open`}
                      onMouseEnter={() => setPointed({ key: floor.key, station: block.station })}
                      onMouseLeave={() => leave(floor.key, block.station)}
                      onFocus={() => setPointed({ key: floor.key, station: block.station })}
                      onBlur={blur(floor.key, block.station)}
                    >
                      <polygon className="bld-station-hit" points={block.points} />
                      {block.running && (
                        <ellipse
                          className="bld-glow"
                          data-testid={`bld-glow-${floor.key}-${block.station}`}
                          cx={cx}
                          cy={cy}
                          rx={30}
                          ry={17}
                          style={{ animationDelay: `${delays[floorIndex]?.[blockIndex] ?? 0}s` }}
                        />
                      )}
                      <circle className={`bld-dot ${block.dot}${blockFind(block)}`} data-testid={`bld-dot-${floor.key}-${block.station}`} cx={cx} cy={cy} r={4.5} />
                      {shown && <StationCard floorKey={floor.key} block={block} rowFind={rowFind} />}
                    </g>
                  );
                })}
                <line className="bld-tick" x1={floor.tick.x1} y1={floor.tick.y} x2={floor.tick.x2} y2={floor.tick.y} />
                <g className="bld-label" data-testid={`floor-label-${floor.key}`} transform={`translate(${floor.label.x} ${floor.label.y})`}>
                  <rect className="bld-letter-box" x={0} y={-10} width={20} height={20} rx={5} style={{ fill: factory.color }} />
                  <text className="bld-letter" x={10} y={0}>
                    {factory.letter}
                  </text>
                  <text className="bld-name" x={28} y={0}>
                    <tspan data-testid={`bld-name-${floor.key}`}>{factory.name}</tspan>
                    <tspan className="bld-open" data-testid={`bld-open-${floor.key}`} dx={8}>
                      {floor.stats.open}
                    </tspan>
                    {floor.stats.needsYou > 0 && (
                      <tspan className="bld-need" data-testid={`bld-need-${floor.key}`} dx={8}>
                        {floor.stats.needsYou}
                      </tspan>
                    )}
                    {matchCount > 0 && (
                      <tspan className="bld-matches" data-testid={`bld-matches-${floor.key}`} dx={8}>
                        {matchCount} found
                      </tspan>
                    )}
                    {floor.stats.failed && (
                      <tspan className="bld-fail" data-testid={`bld-fail-${floor.key}`} dx={8} aria-label="failed">
                        ●
                      </tspan>
                    )}
                  </text>
                </g>
              </g>
            );
          })}
        </svg>
        <ZoomControl zoom={viewport.zoom} onMinus={zoomBy.minus} onPlus={zoomBy.plus} onReset={zoomBy.reset} onFit={zoomBy.fit} />
      </div>
    </div>
  );
}
