import { useCallback, useEffect, useMemo, useState, type MouseEvent as ReactMouseEvent, type ReactNode, type RefCallback } from "react";
import type { Api, Edit, FactoryMap, SaveResult } from "../api";
import { addStation, changedStations, deleteStation, draftGraph, draftMeta, draftTitle, replaceStation, updatePrompt, updateStation, type StationFiles } from "../lib/draftMap";
import { isWaitStation } from "../lib/draftProblems";
import { clearKeptDraft, readKeptDraft, sameFiles, writeKeptDraft } from "../lib/draftStore";
import { editOf, useDryRun, type ShownProblem } from "../lib/dryRun";
import { overviewHash } from "../lib/overviewRoute";
import { dragHandle, lineHandles } from "../lib/lineShape";
import { END, stationMap, type MapArrow } from "../lib/editStationMap";
import type { FactoryLayoutState } from "../lib/useEditFactoryLayout";
import type { EditProblemWire, SaveBy } from "../types";
import { MAP_LEFT, type MapView } from "./StationMapView";
import { StationEditPanel, type PanelView } from "./StationEditPanel";

const MAP_TOP = 40;
const TIP_MAP = "Click a station to edit it.";
const TIP_STATION = "Add lines with “+ connect to…” in the panel. Delete removes the station.";
const TIP_LINE = "Drag the line’s parts to move them · drag the blue ends along the station’s edge (snaps to the middle of each side)";
const DISCARD_LABEL = "Discard changes";
const DISCARD_QUESTION = "Discard all unsaved changes?";
const DROPPED_NOTE = "Your unsaved draft was dropped because the definition changed.";
const OFFLINE_REFUSAL = "Not saved: the server could not be reached. Try again.";

const plural = (n: number, one: string) => `${n} ${n === 1 ? one : `${one}s`}`;

/** Which station's panel is open in edit mode, and what it shows, or which line is selected. */
export interface EditSelection extends PanelView {
  station: string | null;
  /** The selected line as its layout key `<from>><to>`; null when none. */
  line: string | null;
}

const CLOSED: PanelView = { raw: false, promptEdit: false, allTools: false, connect: false };
const lineKey = (a: MapArrow) => `${a.from}>${a.to}`;
const lineName = (line: string) => line.split(">").map(draftTitle).join(" to ");

export interface EditFloorProps {
  api: Api;
  /** The factory's live map, for its name and its open work items. */
  factory: FactoryMap;
  /** The factory's stored card positions and line shapes, and the card moves that change them. */
  layout: FactoryLayoutState;
  selection: EditSelection;
  onSelect: (selection: EditSelection) => void;
  /** Leaves edit mode; the draft stays kept. */
  onDone: () => void;
  /** The edit was written into the definition folder, or opened as a pull request. */
  onSaved: (result: Extract<SaveResult, { kind: "saved" | "opened" }>) => void;
  view: MapView;
  bindCanvas: RefCallback<HTMLDivElement>;
  onCanvasMouseDown: (e: ReactMouseEvent<HTMLDivElement>) => void;
  zoomControl: (className: string | undefined) => ReactNode;
}

interface Loaded {
  base: StationFiles;
  saveBy: SaveBy;
  model: string | undefined;
}

interface Refusal {
  message: string;
  problems: EditProblemWire[];
}

function ProblemRow({ problem, testId }: { problem: EditProblemWire; testId: string }) {
  return (
    <div className="fe-menu-item" data-testid={testId}>
      <span className="fe-sev error" />
      <span className="fe-pn">{problem.station ?? "factory"}</span>
      <span className="fe-pm">{problem.key ? `${problem.key}: ${problem.message}` : problem.message}</span>
    </div>
  );
}

function refusalOf(result: Exclude<SaveResult, { kind: "saved" | "opened" }>): Refusal {
  switch (result.kind) {
    case "problems":
      return { message: `Not saved: schematicx check found ${plural(result.problems.length, "problem")}.`, problems: result.problems };
    case "refused":
      return { message: `Not saved: ${result.message}`, problems: [] };
    case "offline":
      return { message: OFFLINE_REFUSAL, problems: [] };
  }
}

const transformOf = (view: MapView) => (view.zoom === 100 && view.x === 0 && view.y === 0 ? undefined : `translate(${view.x}px, ${view.y}px) scale(${view.zoom / 100})`);

function DraftMap({
  draft,
  layout,
  selected,
  line,
  problems,
  view,
  onSelect,
  onSelectLine,
}: {
  draft: StationFiles;
  layout: FactoryLayoutState;
  selected: string | null;
  line: string | null;
  problems: ShownProblem[];
  view: MapView;
  onSelect: (name: string) => void;
  onSelectLine: (line: string) => void;
}) {
  const map = useMemo(() => {
    const graph = draftGraph(draft);
    return stationMap(graph.stations, graph.edges, layout.layout);
  }, [draft, layout.layout]);
  const metaOf = (name: string) => draftMeta(draft.stations.find((f) => f.name === name)?.frontMatter ?? {});
  const on = line === null ? undefined : map.arrows.find((a) => lineKey(a) === line);
  const from = on && map.cards.find((c) => c.name === on.from);
  const to = on && map.cards.find((c) => c.name === on.to);
  return (
    <div className="map" data-testid="fe-map" style={{ left: MAP_LEFT, top: MAP_TOP, width: map.width, height: map.height, transform: transformOf(view) }}>
      <svg className="edges" width={map.width} height={map.height} aria-hidden="true">
        <defs>
          <marker id="edit-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M0,0 L10,5 L0,10 z" fill="var(--done-fill)" />
          </marker>
          <marker id="edit-arrow-on" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M0,0 L10,5 L0,10 z" fill="var(--select-line)" />
          </marker>
        </defs>
        {map.arrows.map((a) => (
          <path
            key={`${a.from}>${a.to}>${a.kind}`}
            className={a === on ? "fe-line-on" : undefined}
            data-edge={`${a.from}>${a.to}`}
            data-kind={a.kind}
            d={a.d}
            fill="none"
            stroke="var(--done-fill)"
            strokeWidth="1.5"
            strokeDasharray={a.kind === "spawn" ? "5 4" : undefined}
            markerEnd={a === on ? "url(#edit-arrow-on)" : "url(#edit-arrow)"}
          />
        ))}
        {map.arrows.map((a) => (
          <path
            key={`hit-${a.from}>${a.to}>${a.kind}`}
            className="fe-line-hit"
            data-testid={`fe-line-${a.from}-${a.to}`}
            d={a.d}
            fill="none"
            stroke="transparent"
            strokeWidth="14"
            onClick={() => onSelectLine(lineKey(a))}
          />
        ))}
      </svg>
      {map.arrows.map(
        (a) =>
          a.kind === "next" &&
          a.label && (
            <span
              key={`${a.from}>${a.to}`}
              className="edge-label fe-label"
              data-testid={`edge-label-${a.outcomes.join("-")}`}
              tabIndex={0}
              style={{ left: a.labelX, top: a.labelY }}
              onClick={() => onSelectLine(lineKey(a))}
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
        const end = card.kind === "end" && card.name === END;
        const here = end ? 0 : problems.filter((p) => p.station === card.name).length;
        const meta = end ? "" : metaOf(card.name);
        const className = ["station", end && "end-card", here > 0 && "bad", selected === card.name && "on"].filter(Boolean).join(" ");
        return (
          <div
            key={card.name}
            className={className}
            data-testid={`station-${card.name}`}
            style={{ left: card.x, top: card.y, cursor: end ? undefined : "grab" }}
            onPointerDown={end ? undefined : (e) => layout.pressCard(card.name, [card.x, card.y], e, view.zoom)}
            onClick={
              end
                ? undefined
                : () => {
                    if (!layout.clickEndsDrag()) onSelect(card.name);
                  }
            }
          >
            <span className="station-name">
              <span className="station-glyph" aria-hidden="true">
                {end ? "■" : "◆"}
              </span>
              <span className="station-label">{card.title}</span>
            </span>
            {meta && <span className="station-meta">{meta}</span>}
            {here > 0 && (
              <span className="fe-badge error" data-testid={`fe-badge-${card.name}`}>
                {here}
              </span>
            )}
          </div>
        );
      })}
      {on &&
        from &&
        to &&
        lineHandles(on.points).map((h) => (
          <span
            key={h.id}
            className={h.className}
            data-testid={`fe-line-handle-${h.id}`}
            style={{ left: h.x, top: h.y }}
            onPointerDown={(e) => layout.pressLine(lineKey(on), (dx, dy) => dragHandle(on.points, h.id, dx, dy, from, to), e, view.zoom)}
          />
        ))}
    </div>
  );
}

// The live files and the draft to start from: the kept draft when it was copied from these very files, else the files.
function startingDraft(key: string, base: StationFiles): { draft: StationFiles; dropped: boolean } {
  const kept = readKeptDraft(key);
  if (kept === null) return { draft: base, dropped: false };
  if (sameFiles(kept.base, base)) return { draft: kept.draft, dropped: false };
  clearKeptDraft(key);
  return { draft: base, dropped: true };
}

/**
 * A factory's map in edit mode: the draft's stations and lines, the station edit panel, the draft's problems as the
 * engine's dry run finds them, and Save or Open pull request. The draft is kept in local storage until it is saved or
 * discarded, and dropped when the files it was copied from changed on disk.
 */
export function EditFloor({ api, factory, layout, selection, onSelect, onDone, onSaved, view, bindCanvas, onCanvasMouseDown, zoomControl }: EditFloorProps) {
  const key = factory.key;
  const [loaded, setLoaded] = useState<Loaded | null>(null);
  const [draft, setDraft] = useState<StationFiles | null>(null);
  const [dropped, setDropped] = useState(false);
  const [problemsOpen, setProblemsOpen] = useState(false);
  const [askDiscard, setAskDiscard] = useState(false);
  const [refusal, setRefusal] = useState<Refusal | null>(null);
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    let active = true;
    void api.getStations(key).then(
      (result) => {
        if (!active || result.kind !== "ok") return;
        const base = { stations: result.files.stations };
        const start = startingDraft(key, base);
        setLoaded({ base, saveBy: result.files.saveBy, model: result.files.model });
        setDraft(start.draft);
        setDropped(start.dropped);
      },
      () => undefined,
    );
    return () => {
      active = false;
    };
  }, [api, key]);
  const check = useCallback((edit: Edit) => api.checkEdit(key, edit), [api, key]);
  const problems = useDryRun(check, draft, loaded?.base ?? null, key);
  const changed = draft && loaded ? changedStations(draft, loaded.base) : [];

  const change = (next: StationFiles) => {
    if (!loaded) return;
    setDraft(next);
    setRefusal(null);
    if (changedStations(next, loaded.base).length === 0) clearKeptDraft(key);
    else writeKeptDraft(key, { version: 1, base: loaded.base, draft: next, positions: {} });
  };
  const select = (station: string | null) => onSelect({ ...selection, station, connect: false, line: null });
  const selectLine = (line: string) => onSelect({ ...CLOSED, station: null, line });
  const add = () => {
    if (!draft) return;
    const added = addStation(draft, key);
    change(added.files);
    onSelect({ station: added.name, line: null, ...CLOSED });
  };
  const discard = () => {
    if (!loaded) return;
    change(loaded.base);
    setAskDiscard(false);
  };
  const save = async () => {
    if (!draft || !loaded) return;
    const edit = editOf(draft, loaded.base);
    if (edit === null) return;
    setSaving(true);
    const result = await api.saveEdit(key, edit).catch((): SaveResult => ({ kind: "refused", message: "the server answered in a way the page does not know." }));
    setSaving(false);
    if (result.kind === "saved" || result.kind === "opened") {
      clearKeptDraft(key);
      onSaved(result);
      return;
    }
    setRefusal(refusalOf(result));
  };

  const file = draft?.stations.find((f) => f.name === selection.station);
  const line = selection.line;
  const moved = layout.layout !== null && Object.keys(layout.layout.pos).length > 0;
  const shaped = line !== null && layout.layout !== null && Object.hasOwn(layout.layout.lines, line);
  const withPanel = file !== undefined;
  const blocked = changed.length === 0 || problems.length > 0 || saving;
  const panelClass = withPanel ? "with-panel" : undefined;
  return (
    <div className="ov-page" data-testid="page-overview">
      <div className="bar" data-testid="page-bar">
        <a className="bar-crumb" data-testid="crumb-factory" href={overviewHash(key)}>
          {factory.name}
        </a>
        <span className="bar-sep">›</span>
        <span className="bar-cur" data-testid="crumb-page">
          Editing
        </span>
      </div>
      <div className="canvas" data-testid="canvas" role="presentation" ref={bindCanvas} onMouseDown={onCanvasMouseDown}>
        <div className={["ov-tools", "fe-tools", panelClass].filter(Boolean).join(" ")}>
          <span className="live" data-testid="live-pill">
            <span className="live-dot" />
            {`Live · ${factory.workItems.length} open`}
          </span>
          <button type="button" className="ov-btn" data-testid="fe-add" disabled={!draft} onClick={add}>
            + Add
          </button>
          <button type="button" className="ov-btn" data-testid="fe-reset-layout" disabled={!moved} onClick={() => void layout.resetLayout()}>
            Reset layout
          </button>
          {line !== null && (
            <button type="button" className="ov-btn" data-testid="fe-reset-line" disabled={!shaped} onClick={() => void layout.resetLine(line)}>
              Reset line
            </button>
          )}
          {problems.length > 0 && (
            <span className="fe-problems-wrap">
              <button type="button" className="fe-problems error" data-testid="fe-problems" aria-expanded={problemsOpen} onClick={() => setProblemsOpen((o) => !o)}>
                {`${plural(problems.length, "problem")} ⌄`}
              </button>
              {problemsOpen && (
                <div className="fe-menu wide" data-testid="fe-problems-menu">
                  {problems.map((p, i) => (
                    <ProblemRow key={i} problem={p} testId={`fe-problem-${i}`} />
                  ))}
                </div>
              )}
            </span>
          )}
          {dropped && (
            <span className="fe-engine-note" data-testid="fe-draft-dropped">
              {DROPPED_NOTE}
              <button type="button" className="ov-btn" data-testid="fe-draft-dropped-dismiss" onClick={() => setDropped(false)}>
                Dismiss
              </button>
            </span>
          )}
          {layout.failedNames.length > 0 && (
            <span className="fe-engine-note" data-testid="fe-position-error">
              {`Could not save the position of ${layout.failedNames.map(draftTitle).join(", ")}`}
              <button type="button" className="ov-btn" data-testid="fe-position-retry" onClick={layout.retry}>
                Retry
              </button>
            </span>
          )}
          {layout.lineError !== null && (
            <span className="fe-engine-note" data-testid="fe-line-error">
              {`Could not save the line ${lineName(layout.lineError)}`}
            </span>
          )}
          {layout.lineResetFailed && (
            <span className="fe-engine-note" data-testid="fe-line-reset-error">
              Could not reset the line
            </span>
          )}
          <span className="fe-tip" data-testid="fe-tip">
            {line !== null ? TIP_LINE : withPanel ? TIP_STATION : TIP_MAP}
          </span>
        </div>
        <div className={["ov-tools-right", panelClass].filter(Boolean).join(" ")}>
          <span className="fe-changes" data-testid="fe-changes">{`${plural(changed.length, "station")} changed`}</span>
          {askDiscard ? (
            <span className="fe-discard-ask" data-testid="fe-discard-ask">
              {DISCARD_QUESTION}
              <button type="button" className="ov-btn" data-testid="fe-discard-confirm" onClick={discard}>
                Discard
              </button>
              <button type="button" className="ov-btn" data-testid="fe-discard-cancel" onClick={() => setAskDiscard(false)}>
                Keep editing
              </button>
            </span>
          ) : (
            <button
              type="button"
              className="ov-btn fe-discard"
              data-testid="fe-discard"
              aria-label={DISCARD_LABEL}
              title={DISCARD_LABEL}
              disabled={changed.length === 0}
              onClick={() => setAskDiscard(true)}
            >
              ↺
            </button>
          )}
          {loaded?.saveBy === "pull_request" ? (
            <button type="button" className="ov-btn fe-open" data-testid="fe-open-pr" disabled={blocked} onClick={() => void save()}>
              Open pull request
            </button>
          ) : (
            <button type="button" className="ov-btn fe-open" data-testid="fe-save" disabled={blocked} onClick={() => void save()}>
              Save
            </button>
          )}
          <button type="button" className="ov-btn fe-done" data-testid="fe-done" onClick={onDone}>
            ✓ Done editing
          </button>
          {refusal && (
            <div className="fe-menu wide fe-refusal" data-testid="fe-refusal">
              <div className="fe-menu-note" data-testid="fe-refusal-message">
                {refusal.message}
              </div>
              {refusal.problems.map((p, i) => (
                <ProblemRow key={i} problem={p} testId={`fe-refusal-problem-${i}`} />
              ))}
            </div>
          )}
        </div>
        {draft && (
          <DraftMap
            draft={draft}
            layout={layout}
            selected={selection.station}
            line={line}
            problems={problems}
            view={view}
            onSelect={select}
            onSelectLine={selectLine}
          />
        )}
        {file && draft && (
          <StationEditPanel
            key={file.name}
            file={file}
            view={selection}
            targets={[...draft.stations.map((f) => f.name).filter((n) => n !== file.name), "end"]}
            spawnTargets={draft.stations.filter((f) => f.name !== file.name && !isWaitStation(f)).map((f) => f.name)}
            factoryModel={loaded?.model}
            problems={problems.filter((p) => p.station === file.name)}
            onView={(v) => onSelect({ ...selection, ...v, station: file.name })}
            onChange={(patch) => change(updateStation(draft, file.name, patch))}
            onPrompt={(prompt) => change(updatePrompt(draft, file.name, prompt))}
            onRaw={(text) => change(replaceStation(draft, file.name, text))}
            onDelete={() => {
              change(deleteStation(draft, file.name));
              select(null);
            }}
            onClose={() => select(null)}
          />
        )}
        {zoomControl(withPanel ? "with-panel edit" : undefined)}
      </div>
    </div>
  );
}
