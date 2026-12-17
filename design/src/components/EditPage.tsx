import type { Factory } from '../data/types';
import { MOVED_TO, SAVE_REFUSAL, type Draft, type EditProblem } from '../data/definition';
import { isEndCard, isSpawnLine, pathOf, stationMap, type MapArrow, type Point } from '../lib/stationMap';
import { mapOf, titleOf } from '../lib/stationFile';
import { StationEditPanel } from './StationEditPanel';
import { overviewHash } from './OverviewPage';

const MAP_LEFT = 38;
const MAP_TOP = 40;
// How far a shaped line's lowest middle segment is dragged down from where the map routes it.
const SHAPE_DROP = 60;

const TIP_MAP = 'Click a station to edit it, or a line to shape it. Drag stations to move them.';
const TIP_LINE = 'Drag the line’s parts to move them · drag the blue ends along the station’s edge (snaps to the middle of each side)';
const TIP_STATION = 'Add lines with “+ connect to…” in the panel. Delete removes the station.';
const DISCARD_LABEL = 'Discard changes';
const DISCARD_QUESTION = 'Discard all unsaved changes?';
const DROPPED_NOTE = 'Your unsaved draft was dropped because the definition changed.';

/** What an edit state shows beyond its draft: what is selected, which tab and menus are open, and which notes show. */
export interface EditView {
  station?: string;
  /** The selected line, as `<from>:<to>`. */
  line?: string;
  shaped: boolean;
  moved?: string;
  positionError: boolean;
  raw: boolean;
  promptEdit: boolean;
  allTools: boolean;
  connect: boolean;
  problemsOpen: boolean;
  askDiscard: boolean;
  refusal: boolean;
  draftDropped: boolean;
}

export const editHash = (factory: string, station?: string) =>
  ['#overview', `factory=${factory}`, 'edit', station && `station=${station}`].filter(Boolean).join('/');

const plural = (n: number, one: string) => `${n} ${n === 1 ? one : `${one}s`}`;

// The interior horizontal segment a shaped line drags down: the lowest one, so it moves away from the cards.
function draggedSegment(points: Point[]): number {
  let best = -1;
  for (let i = 1; i < points.length - 2; i++) {
    if (points[i].y === points[i + 1].y && (best < 0 || points[i].y > points[best].y)) best = i;
  }
  return best;
}

function shaped(points: Point[]): Point[] {
  const i = draggedSegment(points);
  return points.map((p, j) => (i >= 0 && (j === i || j === i + 1) ? { x: p.x, y: p.y + SHAPE_DROP } : p));
}

interface Handle {
  id: string;
  x: number;
  y: number;
  className: string;
}

function handlesOf(points: Point[]): Handle[] {
  const last = points.length - 1;
  const segments = points.slice(1, last - 1).map((p, i): Handle => {
    const q = points[i + 2];
    return { id: `s${i + 1}`, x: (p.x + q.x) / 2, y: (p.y + q.y) / 2, className: `lo-h seg ${p.y === q.y ? 'hz' : 'vt'}` };
  });
  return [
    { id: 'a0', ...points[0], className: 'lo-h start' },
    ...segments,
    { id: 'a1', ...points[last], className: 'lo-h end' },
  ];
}

function ProblemRow({ p, testId }: { p: EditProblem; testId: string }) {
  return (
    <div className="fe-menu-item" data-testid={testId}>
      <span className="fe-sev error" />
      <span className="fe-pn">{p.station ?? 'factory'}</span>
      <span className="fe-pm">{p.key ? `${p.key}: ${p.message}` : p.message}</span>
    </div>
  );
}

export interface EditPageProps {
  factory: Factory;
  draft: Draft;
  /** The open work items, for the Live pill. */
  open: number;
  view: EditView;
}

/** A factory's map in edit mode at #overview/factory=<key>/edit: the draft's stations and lines, the edit toolbars and the station edit panel. */
export function EditPage({ factory, draft, open, view }: EditPageProps) {
  const def = draft.definition;
  const { stations, edges } = mapOf(def);
  const map = stationMap(stations, edges, view.moved ? { [view.moved]: MOVED_TO } : {});
  const selected = def.stations.find((s) => s.name === view.station);
  const lineArrow = view.line ? map.arrows.find((a) => `${a.from}:${a.to}` === view.line) : undefined;
  const pointsOf = (a: MapArrow) => (a === lineArrow && view.shaped ? shaped(a.points) : a.points);
  const problemsAt = (name: string) => draft.problems.filter((p) => p.station === name);
  const changed = draft.changed.length;
  const problemCount = draft.problems.length;
  const withPanel = selected !== undefined;
  const tip = lineArrow ? TIP_LINE : withPanel ? TIP_STATION : TIP_MAP;
  const here = editHash(factory.key);
  return (
    <div className="ov-page" data-testid="page-overview">
      <div className="bar" data-testid="page-bar">
        <a className="bar-crumb" data-testid="crumb-factory" href={overviewHash(factory.key)}>{factory.name}</a>
        <span className="bar-sep">›</span>
        <span className="bar-cur" data-testid="crumb-page">Editing</span>
      </div>
      <div className="canvas" data-testid="canvas">
        <div className={['ov-tools', 'fe-tools', withPanel && 'with-panel'].filter(Boolean).join(' ')}>
          <span className="live" data-testid="live-pill"><span className="live-dot" />{`Live · ${open} open`}</span>
          <button type="button" className="ov-btn" data-testid="fe-add">+ Add</button>
          <button type="button" className="ov-btn" data-testid="fe-reset-layout" disabled={!view.moved}>Reset layout</button>
          {lineArrow && <button type="button" className="ov-btn" data-testid="fe-reset-line" disabled={!view.shaped}>Reset line</button>}
          {problemCount > 0 && (
            <span className="fe-problems-wrap">
              <button type="button" className="fe-problems error" data-testid="fe-problems" aria-expanded={view.problemsOpen}>
                {`${plural(problemCount, 'problem')} ⌄`}
              </button>
              {view.problemsOpen && (
                <div className="fe-menu wide" data-testid="fe-problems-menu">
                  {draft.problems.map((p, i) => <ProblemRow key={i} p={p} testId={`fe-problem-${i}`} />)}
                </div>
              )}
            </span>
          )}
          {view.draftDropped && (
            <span className="fe-engine-note" data-testid="fe-draft-dropped">
              {DROPPED_NOTE}
              <button type="button" className="ov-btn" data-testid="fe-draft-dropped-dismiss">Dismiss</button>
            </span>
          )}
          {view.positionError && view.moved && (
            <span className="fe-engine-note" data-testid="fe-position-error">
              {`Could not save the position of ${titleOf(view.moved)}`}
              <button type="button" className="ov-btn" data-testid="fe-position-retry">Retry</button>
            </span>
          )}
          <span className="fe-tip" data-testid="fe-tip">{tip}</span>
        </div>
        <div className={withPanel ? 'ov-tools-right with-panel' : 'ov-tools-right'}>
          <span className="fe-changes" data-testid="fe-changes">{`${plural(changed, 'station')} changed`}</span>
          {view.askDiscard ? (
            <span className="fe-discard-ask" data-testid="fe-discard-ask">
              {DISCARD_QUESTION}
              <button type="button" className="ov-btn" data-testid="fe-discard-confirm">Discard</button>
              <button type="button" className="ov-btn" data-testid="fe-discard-cancel">Keep editing</button>
            </span>
          ) : (
            <button type="button" className="ov-btn fe-discard" data-testid="fe-discard" aria-label={DISCARD_LABEL} title={DISCARD_LABEL} disabled={changed === 0}>
              ↺
            </button>
          )}
          {def.saveBy === 'folder' ? (
            <button type="button" className="ov-btn fe-open" data-testid="fe-save" disabled={changed === 0 || problemCount > 0}>Save</button>
          ) : (
            <button type="button" className="ov-btn fe-open" data-testid="fe-open-pr" disabled={changed === 0 || problemCount > 0}>Open pull request</button>
          )}
          <button type="button" className="ov-btn fe-done" data-testid="fe-done" onClick={() => { window.location.hash = overviewHash(factory.key); }}>
            ✓ Done editing
          </button>
          {view.refusal && (
            <div className="fe-menu wide fe-refusal" data-testid="fe-refusal">
              <div className="fe-menu-note" data-testid="fe-refusal-message">{SAVE_REFUSAL.message}</div>
              {SAVE_REFUSAL.problems.map((p, i) => <ProblemRow key={i} p={p} testId={`fe-refusal-problem-${i}`} />)}
            </div>
          )}
        </div>
        <div className="map" data-testid="fe-map" style={{ left: MAP_LEFT, top: MAP_TOP, width: map.width, height: map.height + (view.shaped ? SHAPE_DROP : 0) }}>
          <svg className="edges" width={map.width} height={map.height + (view.shaped ? SHAPE_DROP : 0)} aria-hidden="true">
            <defs>
              <marker id="edit-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                <path d="M0,0 L10,5 L0,10 z" fill="var(--done-fill)" />
              </marker>
              <marker id="edit-arrow-on" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                <path d="M0,0 L10,5 L0,10 z" fill="var(--select-line)" />
              </marker>
            </defs>
            {map.arrows.map((a, i) => (
              <path
                key={i}
                className={a === lineArrow ? 'fe-line-on' : undefined}
                d={pathOf(pointsOf(a))}
                fill="none"
                stroke="var(--done-fill)"
                strokeWidth="1.5"
                strokeDasharray={isSpawnLine(a) ? '5 4' : undefined}
                markerEnd={a === lineArrow ? 'url(#edit-arrow-on)' : 'url(#edit-arrow)'}
              />
            ))}
            {map.arrows.map((a, i) => (
              <path
                key={`hit-${i}`}
                className="fe-line-hit"
                data-testid={`fe-line-${a.from}-${a.to}`}
                d={pathOf(pointsOf(a))}
                fill="none"
                stroke="transparent"
                strokeWidth="14"
              />
            ))}
          </svg>
          {map.arrows.map((a) => {
            if (isSpawnLine(a) || !a.label) return null;
            const i = draggedSegment(a.points);
            const moved = a === lineArrow && view.shaped && i >= 0 && a.labelY === a.points[i].y;
            const at = { left: a.labelX, top: moved ? a.labelY + SHAPE_DROP : a.labelY };
            return (
              <span key={`${a.from}>${a.to}`} className="edge-label fe-label" data-testid={`edge-label-${a.outcomes.join('-')}`} tabIndex={0} style={at}>
                {a.label}
              </span>
            );
          })}
          {map.cards.filter((card) => card.entry).map((card) => (
            <span key={`start-${card.name}`} className="start-mark" data-testid={`start-${card.name}`} style={{ left: card.x - 2, top: card.y - 18 }}>START</span>
          ))}
          {map.cards.map((card) => {
            const end = isEndCard(card);
            const problems = end ? [] : problemsAt(card.name);
            const className = ['station', end && 'end-card', problems.length > 0 && 'bad', view.station === card.name && 'on'].filter(Boolean).join(' ');
            return (
              <div
                key={card.name}
                className={className}
                data-testid={`station-${card.name}`}
                style={{ left: card.x, top: card.y, cursor: end ? undefined : 'grab' }}
                onClick={end ? undefined : () => { window.location.hash = editHash(factory.key, card.name); }}
              >
                <span className="station-name">
                  <span className="station-glyph" aria-hidden="true">{end ? '■' : '◆'}</span>
                  <span className="station-label">{card.title}</span>
                </span>
                {card.waitsFor && <span className="station-meta">{`waits for ${card.waitsFor}`}</span>}
                {problems.length > 0 && <span className="fe-badge error" data-testid={`fe-badge-${card.name}`}>{problems.length}</span>}
              </div>
            );
          })}
          {lineArrow && handlesOf(pointsOf(lineArrow)).map((h) => (
            <span key={h.id} className={h.className} data-testid={`fe-line-handle-${h.id}`} style={{ left: h.x, top: h.y }} />
          ))}
        </div>
        {selected && (
          <StationEditPanel
            factory={factory.key}
            station={selected}
            targets={[...def.stations.map((s) => s.name).filter((n) => n !== selected.name), 'end']}
            factoryModel={def.model}
            problems={problemsAt(selected.name)}
            raw={view.raw}
            promptEdit={view.promptEdit}
            allTools={view.allTools}
            connect={view.connect}
            closeHref={here}
          />
        )}
        <div className={withPanel ? 'zoom with-panel edit' : 'zoom'} data-testid="zoom">
          <button type="button" data-testid="zoom-minus" aria-label="Zoom out">−</button>
          <button type="button" className="txt" data-testid="zoom-value">100%</button>
          <button type="button" data-testid="zoom-plus" aria-label="Zoom in">+</button>
          <button type="button" className="txt" data-testid="zoom-fit">Fit</button>
        </div>
      </div>
    </div>
  );
}
