import { useState, type ReactNode } from 'react';
import type { Factory, FactoryMap, StartsOn, WorkItemStatus, WorkItemSummary } from '../data/types';
import { stationMap, type MapCard } from '../lib/stationMap';

/** The map's left and top inset in the canvas. */
const MAP_LEFT = 38;
const MAP_TOP = 40;
const CHIPS_SHOWN = 2;
const ZOOM_STEP = 10;
const ZOOM_MIN = 50;
const ZOOM_MAX = 200;

type Urgent = 'running' | 'failed';
// The most urgent work item at a station sets the card's outline; only a running one breathes.
const URGENCY: Urgent[] = ['running', 'failed'];
const STATE_CLASS: Record<Urgent, string> = { running: 'run breathe', failed: 'fail' };
const CHIP_DOT: Record<WorkItemStatus, string> = { running: 'running', failed: 'failed', done: 'idle' };
const PANEL_DOT: Record<WorkItemStatus, string> = { running: 'run', failed: 'fail', done: 'idle' };

const clampZoom = (z: number) => Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, z));

export function overviewHash(factory: string, zoom?: number, station?: string): string {
  return ['#overview', `factory=${factory}`, zoom !== undefined && `zoom=${zoom}`, station && `station=${station}`].filter(Boolean).join('/');
}

const workItemHash = (id: string, factory: string) => `#work-item/${id}/back=overview/factory=${factory}`;

function metaOf(card: MapCard): string {
  const parts = [card.waitsFor ? `waits for ${card.waitsFor}` : undefined, card.spawned > 0 ? `${card.spawned} spawned` : undefined];
  return parts.filter(Boolean).join(' · ');
}

// A station whose only work is spawned agents is running too.
function stateOf(card: MapCard, here: WorkItemSummary[]): Urgent | undefined {
  return URGENCY.find((s) => here.some((item) => item.status === s)) ?? (card.spawned > 0 ? 'running' : undefined);
}

function FactoryMenu({ name, factories }: { name: string; factories: Factory[] }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="ov-factory">
      <h1 className="bar-title">
        <button type="button" className="ov-factory-button" data-testid="overview-factory" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen((o) => !o)}>
          {name}
        </button>
      </h1>
      {open && (
        <div className="ov-factory-menu" role="menu">
          {factories.map((f) => (
            <button
              type="button"
              key={f.key}
              role="menuitem"
              className="ov-factory-item"
              data-testid={`overview-factory-${f.key}`}
              onClick={() => { setOpen(false); window.location.hash = overviewHash(f.key); }}
            >
              {f.name}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

function Chips({ station, here, factory }: { station: string; here: WorkItemSummary[]; factory: string }) {
  return (
    <span className="station-chips">
      {here.slice(0, CHIPS_SHOWN).map((item) => (
        <a key={item.id} className="chip" href={workItemHash(item.id, factory)} data-testid={`chip-${item.id}`} onClick={(e) => e.stopPropagation()}>
          <i className={CHIP_DOT[item.status]} />{item.id}
        </a>
      ))}
      {here.length > CHIPS_SHOWN && <span className="chip" data-testid={`chip-more-${station}`}>{`+${here.length - CHIPS_SHOWN}`}</span>}
    </span>
  );
}

function StartsOnList({ startsOn }: { startsOn: StartsOn }) {
  const rows = [
    startsOn.label !== undefined && <><span className="fe-tk">label</span><span className="fe-chip">{startsOn.label}</span></>,
    startsOn.schedule !== undefined && <><span className="fe-tk">schedule</span><span className="panel-cron">{startsOn.schedule}</span></>,
    startsOn.manual === true && <span className="fe-tk">Manual</span>,
  ].filter(Boolean);
  return (
    <div className="panel-starts" data-testid="station-panel-starts">
      <div className="panel-starts-key">Starts on</div>
      {rows.map((row, i) => <div key={i} className="panel-trig" data-testid={`station-panel-trigger-${i}`}>{row}</div>)}
    </div>
  );
}

function StationPanel({ title, factory, startsOn, workItems, closeHref, editHref }: { title: string; factory: string; startsOn?: StartsOn; workItems: WorkItemSummary[]; closeHref: string; editHref?: string }) {
  return (
    <div className="panel" data-testid="station-panel">
      <div className="panel-head">
        <span className="panel-name">{title}</span>
        <span className="panel-count">{`${workItems.length} ${workItems.length === 1 ? 'work item' : 'work items'}`}</span>
        <button type="button" className="panel-close" data-testid="station-panel-close" aria-label="Close panel" onClick={() => { window.location.hash = closeHref; }}>
          ✕
        </button>
      </div>
      {startsOn && <StartsOnList startsOn={startsOn} />}
      <div className="panel-list">
        {workItems.length === 0 && <div className="panel-empty" data-testid="station-panel-empty">No open work items at this station</div>}
        {workItems.map((item) => (
          <a key={item.id} className="panel-row" href={workItemHash(item.id, factory)} data-testid={`station-panel-row-${item.id}`}>
            <span className={`panel-dot ${PANEL_DOT[item.status]}`} />
            <span className="pid">{item.id}</span>
            <span className="ptitle">{item.title}</span>
          </a>
        ))}
      </div>
      {editHref && (
        <div className="panel-foot">
          <a className="panel-edit" data-testid="station-panel-edit" href={editHref}>✎ Edit this station</a>
        </div>
      )}
    </div>
  );
}

function ZoomControl({ zoom, withPanel, onZoom }: { zoom: number; withPanel: boolean; onZoom: (zoom: number) => void }) {
  return (
    <div className={withPanel ? 'zoom with-panel' : 'zoom'} data-testid="zoom">
      <button type="button" data-testid="zoom-minus" aria-label="Zoom out" onClick={() => onZoom(clampZoom(zoom - ZOOM_STEP))}>−</button>
      <button type="button" className="txt" data-testid="zoom-value" onClick={() => onZoom(100)}>{`${zoom}%`}</button>
      <button type="button" data-testid="zoom-plus" aria-label="Zoom in" onClick={() => onZoom(clampZoom(zoom + ZOOM_STEP))}>+</button>
      <button type="button" className="txt" data-testid="zoom-fit" onClick={() => onZoom(100)}>Fit</button>
    </div>
  );
}

export interface OverviewPageProps {
  factory: FactoryMap;
  factories: Factory[];
  /** The zoom in percent the map opens at. */
  zoom: number;
  /** The station whose panel is open. */
  station?: string;
  /** Where Edit leads, for the factory and for a station; without it the map has no Edit. */
  editHref?: (station?: string) => string;
  /** A note at the top right, such as an open edit pull request. */
  note?: ReactNode;
}

/** One factory's map at #overview: station cards with work item chips, the lines between them, START, Live and zoom. */
export function OverviewPage({ factory, factories, zoom: initialZoom, station, editHref, note }: OverviewPageProps) {
  const map = stationMap(factory.stations, factory.edges);
  const [zoom, setZoom] = useState(clampZoom(initialZoom));
  const at = (name: string) => factory.workItems.filter((item) => item.station === name);
  const selected = factory.stations.find((s) => s.name === station);
  return (
    <div className="ov-page" data-testid="page-overview">
      <div className="bar" data-testid="page-bar">
        <FactoryMenu name={factory.name} factories={factories} />
      </div>
      <div className="canvas" data-testid="canvas">
        <div className="ov-tools">
          <span className="live" data-testid="live-pill"><span className="live-dot" />{`Live · ${factory.workItems.length} open`}</span>
          {editHref && <a className="ov-btn" data-testid="edit-floor" href={editHref()}>✎ Edit factory</a>}
        </div>
        {note}
        <div
          className="map"
          data-testid="fe-map"
          style={{ left: MAP_LEFT, top: MAP_TOP, width: map.width, height: map.height, transform: zoom === 100 ? undefined : `translate(0px, 0px) scale(${zoom / 100})` }}
        >
          <svg className="edges" width={map.width} height={map.height} aria-hidden="true">
            <defs>
              <marker id="map-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                <path d="M0,0 L10,5 L0,10 z" fill="var(--done-fill)" />
              </marker>
            </defs>
            {map.arrows.map((a) => (
              <path
                key={`${a.from}>${a.to}>${a.kind}`}
                d={a.d}
                fill="none"
                stroke="var(--done-fill)"
                strokeWidth="1.5"
                strokeDasharray={a.kind === 'spawn' ? '5 4' : undefined}
                markerEnd="url(#map-arrow)"
              />
            ))}
          </svg>
          {map.arrows.map((a) => a.kind === 'next' && a.label && (
            <span key={`${a.from}>${a.to}`} className="edge-label" data-testid={`edge-label-${a.outcomes.join('-')}`} style={{ left: a.labelX, top: a.labelY }}>{a.label}</span>
          ))}
          {map.cards.filter((card) => card.entry).map((card) => (
            <span key={`start-${card.name}`} className="start-mark" data-testid={`start-${card.name}`} style={{ left: card.x - 2, top: card.y - 18 }}>START</span>
          ))}
          {map.cards.map((card) => {
            const here = at(card.name);
            const state = stateOf(card, here);
            const meta = metaOf(card);
            const className = ['station', card.kind === 'end' && 'terminal', state && STATE_CLASS[state], station === card.name && 'on']
              .filter(Boolean)
              .join(' ');
            return (
              <div
                key={card.name}
                className={className}
                data-testid={`station-${card.name}`}
                style={{ left: card.x, top: card.y }}
                onClick={() => { window.location.hash = overviewHash(factory.key, zoom === 100 ? undefined : zoom, card.name); }}
              >
                <span className="station-name">
                  <span className="station-glyph" aria-hidden="true">{card.kind === 'end' ? '■' : '◆'}</span>
                  <span className="station-label">{card.title}</span>
                </span>
                {meta && <span className="station-meta">{meta}</span>}
                {here.length > 0 && <Chips station={card.name} here={here} factory={factory.key} />}
              </div>
            );
          })}
        </div>
        {selected && (
          <StationPanel
            title={selected.title}
            factory={factory.key}
            startsOn={selected.startsOn}
            workItems={at(selected.name)}
            closeHref={overviewHash(factory.key, zoom === 100 ? undefined : zoom)}
            editHref={editHref?.(selected.name)}
          />
        )}
        <ZoomControl zoom={zoom} withPanel={selected !== undefined} onZoom={setZoom} />
      </div>
    </div>
  );
}
