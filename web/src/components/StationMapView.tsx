import type { WorkItemSummary } from "../data/types";
import { workItemFromMapHash } from "../lib/overviewRoute";
import type { MapCard, StationMap } from "../lib/stationMap";

export interface StationMapViewProps {
  map: StationMap;
  /** The key of the factory drawn, which each chip's work item link leads back to. */
  factoryKey: string;
  /** The factory's open work items; each shows as a chip on the card of its station. */
  workItems: WorkItemSummary[];
  /** The name of the selected station, drawn with a ring. */
  selected?: string | null;
  onSelectStation?: (name: string) => void;
  /** The map's pan in pixels and its zoom in percent; none draws it unmoved at 100%. */
  view?: MapView;
}

export interface MapView {
  zoom: number;
  x: number;
  y: number;
}

/** The map's left inset in the canvas, kept on both sides when the map is fitted to it. */
export const MAP_LEFT = 38;
const MAP_TOP = 40;
const CHIPS_SHOWN = 2;

type Urgent = "running" | "failed" | "waiting";
// The most urgent work item at a station sets the card's outline; only a running one breathes.
const URGENCY: Urgent[] = ["running", "failed", "waiting"];
const STATE_CLASS: Record<Urgent, string> = { running: "run breathe", failed: "fail", waiting: "need" };
const DOT_CLASS: Record<WorkItemSummary["status"], string> = { running: "running", waiting: "needs-input", failed: "failed", done: "idle" };

function metaOf(card: MapCard): string {
  const parts = [card.waitsFor ? `waits for ${card.waitsFor}` : undefined, card.spawned > 0 ? `${card.spawned} spawned` : undefined];
  return parts.filter(Boolean).join(" · ");
}

// A station whose only work is spawned agents is running too.
function stateOf(card: MapCard, here: WorkItemSummary[]): Urgent | undefined {
  return URGENCY.find((s) => here.some((item) => item.status === s)) ?? (card.spawned > 0 ? "running" : undefined);
}

const reference = (item: WorkItemSummary) => (item.scheduledBy ? item.id : `#${item.issue}`);

function Chips({ station, here, factoryKey }: { station: string; here: WorkItemSummary[]; factoryKey: string }) {
  return (
    <span className="station-chips">
      {here.slice(0, CHIPS_SHOWN).map((item) => (
        <a
          key={item.id}
          className="chip"
          href={workItemFromMapHash(item.id, factoryKey)}
          data-testid={`chip-${item.id}`}
          onClick={(e) => e.stopPropagation()}
        >
          <i className={DOT_CLASS[item.status]} />
          {reference(item)}
        </a>
      ))}
      {here.length > CHIPS_SHOWN && (
        <span className="chip" data-testid={`chip-more-${station}`}>
          {`+${here.length - CHIPS_SHOWN}`}
        </span>
      )}
    </span>
  );
}

const transformOf = (view: MapView | undefined) =>
  view === undefined || (view.zoom === 100 && view.x === 0 && view.y === 0) ? undefined : `translate(${view.x}px, ${view.y}px) scale(${view.zoom / 100})`;

/** One factory's map: its station cards with their work items as chips, the lines between them and START markers. */
export function StationMapView({ map, factoryKey, workItems, selected = null, onSelectStation, view }: StationMapViewProps) {
  const at = (name: string) => workItems.filter((item) => item.station === name);
  return (
    <div className="map" data-testid="fe-map" style={{ left: MAP_LEFT, top: MAP_TOP, width: map.width, height: map.height, transform: transformOf(view) }}>
      <svg className="edges" width={map.width} height={map.height} aria-hidden="true">
        <defs>
          <marker id="map-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M0,0 L10,5 L0,10 z" fill="var(--done-fill)" />
          </marker>
        </defs>
        {map.arrows.map((a) => (
          <path
            key={`${a.from}>${a.to}>${a.kind}`}
            data-edge={`${a.from}>${a.to}`}
            data-kind={a.kind}
            d={a.d}
            fill="none"
            stroke="var(--done-fill)"
            strokeWidth="1.5"
            strokeDasharray={a.kind === "spawn" ? "5 4" : undefined}
            markerEnd="url(#map-arrow)"
          />
        ))}
      </svg>
      {map.arrows.map(
        (a) =>
          a.kind === "next" &&
          a.label && (
            <span
              key={`${a.from}>${a.to}`}
              className="edge-label"
              data-testid={`edge-label-${a.outcomes.join("-")}`}
              style={{ left: a.labelX, top: a.labelY }}
            >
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
        const here = at(card.name);
        const state = stateOf(card, here);
        const meta = metaOf(card);
        const className = [
          "station",
          card.kind === "end" && "terminal",
          state && STATE_CLASS[state],
          here.length > 0 && "has-chips",
          selected === card.name && "on",
        ]
          .filter(Boolean)
          .join(" ");
        return (
          <div
            key={card.name}
            className={className}
            data-testid={`station-${card.name}`}
            style={{ left: card.x, top: card.y }}
            onClick={onSelectStation && (() => onSelectStation(card.name))}
          >
            <span className="station-name">
              <span className="station-glyph" aria-hidden="true">{card.kind === "end" ? "■" : "◆"}</span>
              <span className="station-label">{card.title}</span>
            </span>
            {meta && <span className="station-meta">{meta}</span>}
            {here.length > 0 && <Chips station={card.name} here={here} factoryKey={factoryKey} />}
          </div>
        );
      })}
    </div>
  );
}
