import { useEffect, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent } from "react";
import { changedStationCount, overviewHash, overviewRouteFromHash, type EditView } from "../lib/overviewRoute";
import { END, addStation, deleteStation, draftGraph, draftMeta, replaceStation, updatePrompt, updateStation } from "../lib/draftMap";
import { draftProblems, type DraftProblem } from "../lib/draftProblems";
import { editBody, fetchDryRunProblems, mergeProblems } from "../lib/dryRun";
import { parseStation, type StationTextError } from "../lib/stationText";
import { StationEditPanel } from "./StationEditPanel";
import { StationPanelStartsOn } from "./StationPanelStartsOn";
import { ZoomControl } from "./ZoomControl";
import { WorkItemNumber } from "./WorkItemNumber";
import { Breadcrumb } from "./Breadcrumb";
import type { Crumb } from "../lib/breadcrumb";
import { clampZoom, DRAG_THRESHOLD, ZOOM_STEP } from "../lib/zoom";
import { openEditPullRequest, pullRequestLabel, type EditPullRequest, type EditRefusal } from "../lib/openPullRequest";
import { CARD_H, CARD_W, stationMap, type MapCard } from "../lib/stationMap";
import { lineHandles, type LineHandle, type Rect } from "../lib/mapLines";
import { moveEnd, moveSegment, resetEnd, sideMiddles, type FullShape } from "../lib/lineDrag";
import { useWindowDrag } from "../lib/useWindowDrag";
import { fetchStationFiles } from "../lib/stationFiles";
import { clearKeptDraft, readKeptDraft, sameFiles, writeKeptDraft } from "../lib/draftStore";
import { cleanText } from "../lib/text";
import { isBackKey, isMenuOpen, isTypingTarget } from "../lib/backKeys";
import { useFactoryLayout, type LayoutApi } from "../lib/useFactoryLayout";
import type { Api } from "../api";
import type { FloorSnapshot, StationFiles, WorkItem } from "../issueTypes";
import type { BrokenStationFile, SaveBy } from "../types";

/** The calls of Go's API the floor and its editor make. */
type FloorApi = LayoutApi & Pick<Api, "getStations" | "checkEdit" | "saveEdit">;

interface Props {
  snapshot: FloorSnapshot;
  onSelect: (workItemId: string) => void;
  factoryKey: string;
  factoryName?: string;
  api: FloorApi;
  onOpened?: (key: string, pullRequest: number) => void;
  /** Shows the building, the Overview without a floor; the caller writes its hash. */
  onBuilding?: () => void;
}

const copyOf = (files: StationFiles): StationFiles => structuredClone(files);

// The station, zoom and edit state a route names for this factory, so a direct link opens them.
function bootRoute(factoryKey: string): {
  editing: boolean;
  station: string | null;
  zoom: number;
  line: string | null;
  raw: boolean;
  allTools: boolean;
  connect: boolean;
  promptEdit: boolean;
  draftAdd: boolean;
  problems: boolean;
  saved: boolean;
} {
  const route = overviewRouteFromHash(window.location.hash);
  const ours = route !== null && (route.factory ?? factoryKey) === factoryKey;
  const editing = ours && route.edit;
  const station = ours ? route.station : null;
  const raw = station !== null && route?.raw === true;
  return {
    editing,
    station,
    zoom: (ours ? route.zoom : null) ?? 100,
    line: editing ? route.line : null,
    raw,
    allTools: editing && route.allTools,
    connect: station !== null && !raw && route?.connect === true,
    promptEdit: station !== null && !raw && route?.promptEdit === true,
    draftAdd: editing && route.draft === "add",
    problems: editing && route.problems,
    saved: ours && route.saved,
  };
}

function metaOf(card: MapCard): string {
  const parts = [card.role, card.waitsFor ? `waits for ${card.waitsFor}` : undefined].filter(Boolean);
  return parts.join(" · ");
}

const STATE_CLASS = { running: "run breathe", failed: "fail", "needs-input": "need" } as const;
const URGENCY = ["running", "failed", "needs-input"] as const;

function stateOf(here: WorkItem[]): (typeof URGENCY)[number] | undefined {
  return URGENCY.find((s) => here.some((t) => t.status === s));
}

const DRY_RUN_PAUSE_MS = 600;
const NO_PROBLEMS: DraftProblem[] = [];
const ENGINE_NOTE = "The engine check did not run";
const DROPPED_NOTE = "Your unsaved draft was dropped because the floor changed.";
const DISCARD_LABEL = "Discard changes";
const DISCARD_QUESTION = "Discard all unsaved changes?";
const TIP_MAP = "Click a station to edit it, or a line to shape it. Drag stations to move them.";
const TIP_LINE = "Drag the line’s parts to move them · drag the blue ends along the station’s edge (snaps to the middle of each side)";
const HANDLE_TITLE_SEG = "Drag to move this part of the line";
const HANDLE_TITLE_END = "Drag along the edge to move where the line connects · snaps to the middle of each side";
const TIP_STATION = "Add lines with “+ connect to…” in the panel. Delete removes the station.";
const RESET_TITLE = "Put every station and line back where the automatic layout puts them";
const RESET_TITLE_DISABLED = "The map already uses the automatic layout";
const MAP_LEFT = 38;
const MAP_TOP = 151;
const WHEEL_SENSITIVITY = 500;
const DOT_CLASS = { running: "run", failed: "fail", "needs-input": "need", idle: "idle", held: "held", done: "idle", closed: "idle" } as const;
const finished = (t: WorkItem) => t.status === "done" || t.status === "closed";

/**
 * One floor's map: its stations and lines, the open work items at each station and a station's panel; in edit mode,
 * the editor of its station files.
 */
export function FactoryOverviewPage({ snapshot, onSelect, factoryKey, factoryName, api, onOpened, onBuilding }: Props) {
  const { stations, edges, final, workItems } = snapshot;
  const floorName = factoryName ?? factoryKey;
  const [boot, setBoot] = useState(() => ({ key: factoryKey, ...bootRoute(factoryKey) }));
  const [editingKey, setEditingKey] = useState<string | null>(boot.editing ? factoryKey : null);
  const [selected, setSelected] = useState<string | null>(boot.station);
  const [selectedLine, setSelectedLine] = useState<string | null>(boot.line);
  const [allTools, setAllTools] = useState(boot.allTools);
  const [connectOpen, setConnectOpen] = useState(boot.connect);
  const [promptEdit, setPromptEdit] = useState(boot.promptEdit);
  const [raw, setRaw] = useState(boot.raw);
  const [loaded, setLoaded] = useState<Record<string, StationFiles>>({});
  const [saveBy, setSaveBy] = useState<Record<string, SaveBy>>({});
  const [broken, setBroken] = useState<Record<string, BrokenStationFile[]>>({});
  const [saved, setSaved] = useState<string | null>(boot.saved ? factoryKey : null);
  const [drafts, setDrafts] = useState<Record<string, StationFiles>>({});
  const [problemsOpen, setProblemsOpen] = useState(boot.problems);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [sending, setSending] = useState(false);
  const [opened, setOpened] = useState<(EditPullRequest & { key: string }) | null>(null);
  const [refusal, setRefusal] = useState<EditRefusal | null>(null);
  const [droppedNotice, setDroppedNotice] = useState<string | null>(null);
  const [askDiscard, setAskDiscard] = useState(false);
  const draftsRef = useRef(drafts);
  draftsRef.current = drafts;
  const loadedRef = useRef(loaded);
  loadedRef.current = loaded;
  // Set at once, unlike state, so a change made while the edit is being sent is refused and never silently dropped.
  const sendingRef = useRef(false);
  // The floor whose files this edit mode has loaded; until then a held draft may rest on files changed upstream.
  const [checked, setChecked] = useState<string | null>(null);
  const checkedRef = useRef<string | null>(null);
  const draftLocked = () => sendingRef.current || checkedRef.current !== factoryKey;
  const editDraft = (change: (files: StationFiles) => StationFiles) => {
    if (draftLocked()) return;
    setDrafts((all) => (all[factoryKey] ? { ...all, [factoryKey]: change(all[factoryKey]) } : all));
  };
  // The page stays mounted when the address names another floor, so that floor's route is read here.
  if (boot.key !== factoryKey) {
    const next = bootRoute(factoryKey);
    setBoot({ key: factoryKey, ...next });
    setDroppedNotice(null);
    setAskDiscard(false);
    setSaved(next.saved ? factoryKey : null);
    setEditingKey(next.editing ? factoryKey : null);
    setSelected(next.station);
    setSelectedLine(next.line);
    setAllTools(next.allTools);
    setConnectOpen(next.connect);
    setPromptEdit(next.promptEdit);
    setRaw(next.raw);
    setProblemsOpen(next.problems);
  }
  const editing = editingKey === factoryKey;
  const editingRef = useRef(editing);
  editingRef.current = editing;
  const keyRef = useRef(factoryKey);
  keyRef.current = factoryKey;
  const liveNames = useMemo(() => new Set([...stations.map((s) => s.name), final.name]), [stations, final]);
  const liveNamesRef = useRef(liveNames);
  liveNamesRef.current = liveNames;
  const {
    layout,
    setLayout,
    shownLayout,
    layoutSaved,
    hasDraftPositions,
    draftPositions,
    setDraftPos,
    dropDraftPosition,
    resetLayout,
    savePosition,
    failedNames,
    retryPositions,
    saveLineShape,
    lineError,
    resetFailed,
    lineResetFailed,
    resetLine,
    resetLineEnd,
  } = useFactoryLayout(factoryKey, api, liveNames, editing);

  useEffect(() => {
    if (!editing) return;
    let live = true;
    checkedRef.current = null;
    setChecked(null);
    fetchStationFiles(factoryKey, api).then(
      ({ files, broken: brokenFiles, saveBy: by }) => {
        if (!live) return;
        checkedRef.current = factoryKey;
        setChecked(factoryKey);
        const held = draftsRef.current[factoryKey];
        const heldBase = loadedRef.current[factoryKey];
        const brokenNames = new Set(brokenFiles.map((b) => b.name));
        const brokenRaws = new Map(brokenFiles.map((b) => [b.path, b.raw]));
        // A draft station named as a broken file would be written over that file, unread.
        const collides = (draft: StationFiles) => draft.stations.some((s) => brokenNames.has(s.name));
        // A draft built on older files, held or kept, would quietly undo the upstream changes in the next pull request.
        const heldStale = held !== undefined && heldBase !== undefined && (!sameFiles(heldBase, files) || collides(held));
        setLoaded((all) => ({ ...all, [factoryKey]: files }));
        setSaveBy((all) => ({ ...all, [factoryKey]: by }));
        setBroken((all) => ({ ...all, [factoryKey]: brokenFiles }));
        if (heldStale) {
          if (changedStationCount(held, heldBase) > 0) setDroppedNotice(factoryKey);
          clearKeptDraft(factoryKey);
          setDraftPos((all) => ({ ...all, [factoryKey]: {} }));
          setDrafts((all) => ({ ...all, [factoryKey]: copyOf(files) }));
          setLoadError(null);
          return;
        }
        const kept = held ? null : readKeptDraft(factoryKey);
        const stale = kept !== null && (!sameFiles(kept.base, files) || collides(kept.draft));
        if (stale) {
          clearKeptDraft(factoryKey);
          setDroppedNotice(factoryKey);
        }
        // A broken file that has left the folder or changed since it was marked is not the one chosen for deletion.
        const withLiveDeletes = (draft: StationFiles): StationFiles => ({
          ...draft,
          brokenDeletes: (draft.brokenDeletes ?? []).filter((d) => brokenRaws.get(d.path) === d.raw),
        });
        const restored = kept !== null && !stale ? withLiveDeletes(kept.draft) : null;
        if (kept !== null && restored !== null) {
          const draftNames = new Set(restored.stations.map((s) => s.name));
          const positions = Object.fromEntries(
            Object.entries(kept.positions).filter(([name]) => draftNames.has(name) && !liveNamesRef.current.has(name)),
          );
          setDraftPos((all) => ({ ...all, [factoryKey]: positions }));
        }
        setDrafts((all) => {
          const current = all[factoryKey];
          if (current) return { ...all, [factoryKey]: withLiveDeletes(current) };
          const start = restored ?? copyOf(files);
          return { ...all, [factoryKey]: boot.draftAdd ? addStation(start, factoryKey, brokenNames) : start };
        });
        setLoadError(null);
      },
      (error: unknown) => {
        if (live) setLoadError(error instanceof Error ? error.message : String(error));
      },
    );
    return () => {
      live = false;
    };
  }, [editing, factoryKey, api, boot.draftAdd, setDraftPos]);

  // A link left in the address bar must not reopen edit mode when the page is shown again later.
  // A hash that already moved elsewhere (Back to #overview) is left alone, or the floor would reopen.
  useEffect(
    () => () => {
      const route = overviewRouteFromHash(window.location.hash);
      const hashStillEditsThisFloor = route !== null && route.edit && route.factory === keyRef.current;
      if (editingRef.current && hashStillEditsThisFloor) window.location.hash = overviewHash(keyRef.current);
    },
    [],
  );

  const [view, setView] = useState({ zoom: boot.zoom, x: 0, y: 0 });
  const zoom = view.zoom;
  // The hash the page wrote last, which the hashchange listener knows as its own and does not follow.
  const written = useRef<string | null>(null);
  const goTo = (hash: string) => {
    written.current = hash;
    window.location.hash = hash;
  };
  const editHash = (station: string | null, edit: EditView = {}) => overviewHash(factoryKey, null, station, edit);
  // replaceState, so zooming and opening and closing panels leave no trail of history entries for Back to walk through.
  const writeHash = (z: number, station: string | null) =>
    window.history.replaceState(window.history.state, "", overviewHash(factoryKey, z === 100 ? null : z, station));
  // A hashchange the page did not write is a navigation it follows: another station or zoom, or out of edit mode.
  useEffect(() => {
    const follow = () => {
      if (window.location.hash === written.current) return;
      const route = overviewRouteFromHash(window.location.hash);
      if (route === null || route.factory !== factoryKey || route.edit) return;
      setEditingKey(null);
      setSelected(route.station);
      setSelectedLine(null);
      setView({ zoom: route.zoom ?? 100, x: 0, y: 0 });
    };
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, [factoryKey]);

  const enterEdit = (station: string | null) => {
    setEditingKey(factoryKey);
    setSaved(null);
    setSelected(station);
    setSelectedLine(null);
    setPromptEdit(false);
    setRaw(false);
    goTo(editHash(station));
  };
  const leaveEdit = () => {
    setEditingKey(null);
    setSelectedLine(null);
    setDroppedNotice(null);
    setAskDiscard(false);
    goTo(overviewHash(factoryKey));
  };
  const toBuilding = () => {
    // The page unmounts before it renders again, so the unmount hook must already see edit mode as left.
    editingRef.current = false;
    setEditingKey(null);
    setSelectedLine(null);
    setDroppedNotice(null);
    setAskDiscard(false);
    onBuilding?.();
  };
  const choose = (station: string | null) => {
    setSelected(station);
    setSelectedLine(null);
    setProblemsOpen(false);
    setConnectOpen(false);
    setPromptEdit(false);
    setRaw(false);
    if (editing) goTo(editHash(station, { allTools }));
    else writeHash(zoom, station);
  };
  // Marks a back key handled so the floor stays: Esc only clears the station, ⌘[ / Ctrl+[ do nothing.
  useEffect(() => {
    if (editing || selected === null) return;
    const clearOnEscape = (event: KeyboardEvent) => {
      if (!isBackKey(event) || event.defaultPrevented || isTypingTarget(event.target) || isMenuOpen()) return;
      event.preventDefault();
      if (event.key === "Escape") choose(null);
    };
    document.addEventListener("keydown", clearOnEscape);
    return () => document.removeEventListener("keydown", clearOnEscape);
  });
  const chooseLine = (key: string) => {
    choose(null);
    setSelectedLine(key);
  };
  const toggleConnect = () => {
    setConnectOpen(!connectOpen);
    goTo(editHash(selected, { allTools, connect: !connectOpen, promptEdit }));
  };
  const showAllTools = () => {
    setAllTools(true);
    goTo(editHash(selected, { allTools: true, connect: connectOpen, promptEdit }));
  };
  const changePromptEdit = (on: boolean) => {
    setPromptEdit(on);
    goTo(editHash(selected, { allTools, connect: connectOpen, promptEdit: on }));
  };
  const changeTab = (toRaw: boolean) => {
    setRaw(toRaw);
    if (toRaw) {
      setConnectOpen(false);
      setPromptEdit(false);
    }
    goTo(editHash(selected, { raw: toRaw, allTools, connect: toRaw ? false : connectOpen, promptEdit: toRaw ? false : promptEdit }));
  };
  const commitRaw = (name: string, text: string): StationTextError | null => {
    const parsed = parseStation(text);
    if ("error" in parsed) return parsed.error;
    editDraft((files) => replaceStation(files, name, parsed.frontMatter, parsed.prompt));
    return null;
  };
  const changed = changedStationCount(drafts[factoryKey], loaded[factoryKey]);
  const locked = sending || checked !== factoryKey;
  const floorDraft = drafts[factoryKey];
  const floorBase = loaded[factoryKey];
  // Waits for both, or the kept entry would be cleared before the load effect restored it.
  useEffect(() => {
    if (!floorDraft || !floorBase) return;
    if (changedStationCount(floorDraft, floorBase) > 0) {
      writeKeptDraft(factoryKey, { version: 1, base: floorBase, draft: floorDraft, positions: draftPositions ?? {} });
    } else clearKeptDraft(factoryKey);
  }, [floorDraft, floorBase, factoryKey, draftPositions]);
  const setZoom = (next: number) => {
    setView((v) => ({ ...v, zoom: next }));
    if (!editing) writeHash(next, selected);
  };
  const canvasRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const onWheel = (e: WheelEvent) => {
      if (!e.ctrlKey && !e.metaKey) {
        // A plain wheel or trackpad scroll over the map pans it; over a toolbar or the station panel it scrolls that as usual.
        const target = e.target;
        if (!(target instanceof Element) || (target !== canvas && !target.closest(".map"))) return;
        e.preventDefault();
        setView((v) => ({ ...v, x: v.x - e.deltaX, y: v.y - e.deltaY }));
        return;
      }
      if (!editing) return;
      e.preventDefault();
      const rect = canvas.getBoundingClientRect();
      const px = e.clientX - rect.left - MAP_LEFT;
      const py = e.clientY - rect.top - MAP_TOP;
      setView((v) => {
        const zoomed = clampZoom(Math.round(v.zoom * Math.exp(-e.deltaY / WHEEL_SENSITIVITY)));
        const k = zoomed / v.zoom;
        return { zoom: zoomed, x: px - (px - v.x) * k, y: py - (py - v.y) * k };
      });
    };
    canvas.addEventListener("wheel", onWheel, { passive: false });
    return () => canvas.removeEventListener("wheel", onWheel);
  }, [editing]);
  const stopPan = useRef<(() => void) | null>(null);
  useEffect(() => () => stopPan.current?.(), []);
  const startPan = (e: ReactMouseEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    const target = e.target;
    if (!(target instanceof Element) || target.closest(".station")) return;
    if (target !== e.currentTarget && !target.closest(".map")) return;
    if (!target.closest(".fe-line-hit, .edge-label, .lo-h")) setSelectedLine(null);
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
  const draft = editing ? drafts[factoryKey] : undefined;
  const graph = useMemo(() => (draft ? draftGraph(draft) : { stations, edges, final }), [draft, stations, edges, final]);
  const [endDrag, setEndDrag] = useState<Rect | null>(null);
  const drag = useWindowDrag(DRAG_THRESHOLD);
  const releaseDrag = drag.release;
  const justDragged = useRef(false);
  // Leaving edit mode mid-drag releases the card where it is shown, so the read-only map matches what is saved.
  useEffect(() => {
    if (!editing) releaseDrag();
  }, [editing, releaseDrag]);
  const startDrag = (e: ReactMouseEvent, card: MapCard) => {
    if (!editing || e.button !== 0) return;
    justDragged.current = false;
    const scale = zoom / 100;
    let at: [number, number] | null = null;
    drag.begin(
      { x: e.clientX, y: e.clientY },
      (dx, dy) => {
        const next: [number, number] = [Math.max(0, Math.round(card.x + dx / scale)), Math.max(0, Math.round(card.y + dy / scale))];
        at = next;
        if (liveNames.has(card.name)) setLayout((prev) => ({ pos: { ...prev?.pos, [card.name]: next }, lines: prev?.lines ?? {} }));
        else setDraftPos((all) => ({ ...all, [factoryKey]: { ...all[factoryKey], [card.name]: next } }));
      },
      () => {
        if (at === null) return;
        justDragged.current = true;
        if (liveNames.has(card.name)) void savePosition(card.name, at[0], at[1]);
      },
    );
  };
  const map = useMemo(
    () =>
      draft
        ? stationMap(graph.stations, graph.edges, graph.final, { stations, edges, final }, shownLayout ?? undefined)
        : stationMap(graph.stations, graph.edges, graph.final, undefined, shownLayout ?? undefined),
    [graph, draft, stations, edges, final, shownLayout],
  );
  const loadedFiles = loaded[factoryKey];
  const [engineProblems, setEngineProblems] = useState<DraftProblem[]>(NO_PROBLEMS);
  const [engineFailed, setEngineFailed] = useState(false);
  useEffect(() => {
    const body = draft && loadedFiles ? editBody(draft, loadedFiles) : null;
    if (!body) {
      setEngineProblems(NO_PROBLEMS);
      setEngineFailed(false);
      return;
    }
    let live = true;
    const timer = setTimeout(() => {
      fetchDryRunProblems(factoryKey, body, api).then(
        (found) => {
          if (!live) return;
          setEngineProblems(found);
          setEngineFailed(false);
        },
        () => {
          if (!live) return;
          setEngineProblems(NO_PROBLEMS);
          setEngineFailed(true);
        },
      );
    }, DRY_RUN_PAUSE_MS);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [draft, loadedFiles, factoryKey, api]);
  const problems = useMemo(() => (draft ? mergeProblems(draftProblems(draft, factoryKey), engineProblems) : []), [draft, engineProblems, factoryKey]);
  const problemsAt = (name: string) => problems.filter((p) => p.station === name);
  const errorCount = problems.filter((p) => p.severity === "error").length;
  const warningCount = problems.length - errorCount;
  const problemsLabel = [
    errorCount > 0 && `${errorCount} ${errorCount === 1 ? "error" : "errors"}`,
    warningCount > 0 && `${warningCount} ${warningCount === 1 ? "warning" : "warnings"}`,
  ]
    .filter(Boolean)
    .join(" · ");
  const draftFiles = useMemo(() => new Map((draft?.stations ?? []).map((f) => [f.name, f])), [draft]);
  const openAt = useMemo(() => {
    const byStation = new Map<string, WorkItem[]>();
    if (editing) return byStation;
    for (const t of workItems) {
      if (finished(t)) continue;
      byStation.set(t.currentStation, [...(byStation.get(t.currentStation) ?? []), t]);
    }
    return byStation;
  }, [workItems, editing]);
  const open = workItems.filter((t) => !finished(t)).length;
  const selectedCard = map.cards.find((c) => c.name === selected);
  const selectedInfo = stations.find((s) => s.name === selected);
  const lineArrow = editing && selectedLine ? map.arrows.find((a) => `${a.from}>${a.to}` === selectedLine) : undefined;
  const lineTarget = lineArrow ? map.cards.find((c) => c.name === lineArrow.to) : undefined;
  const handles =
    lineArrow && lineTarget
      ? lineHandles(
          lineArrow.d,
          { x: lineTarget.x, y: lineTarget.y, w: CARD_W, h: CARD_H },
          lineArrow.label ? { x: lineArrow.labelX, y: lineArrow.labelY } : null,
        )
      : [];
  const lineSaved =
    selectedLine !== null && layout !== null && Object.prototype.hasOwnProperty.call(layout.lines, selectedLine) && lineError?.key !== selectedLine;
  const startHandleDrag = (e: ReactMouseEvent, handle: LineHandle) => {
    const source = lineArrow ? map.cards.find((c) => c.name === lineArrow.from) : undefined;
    if (!editing || e.button !== 0 || !lineArrow || !lineTarget || !source) return;
    e.stopPropagation();
    e.preventDefault();
    const key = `${lineArrow.from}>${lineArrow.to}`;
    const d = lineArrow.d;
    const a: Rect = { x: source.x, y: source.y, w: CARD_W, h: CARD_H };
    const b: Rect = { x: lineTarget.x, y: lineTarget.y, w: CARD_W, h: CARD_H };
    const scale = zoom / 100;
    let latest: FullShape | null = null;
    drag.begin(
      { x: e.clientX, y: e.clientY },
      (rawDx, rawDy) => {
        const dx = Math.round(rawDx / scale);
        const dy = Math.round(rawDy / scale);
        const shape =
          handle.kind === "seg"
            ? moveSegment(d, a, b, { from: handle.from ?? 0, to: handle.to ?? 0, hz: handle.hz }, handle.hz ? dy : dx)
            : moveEnd(d, a, b, handle.kind, dx, dy);
        latest = shape;
        if (handle.kind !== "seg") setEndDrag(handle.kind === "a0" ? a : b);
        setLayout((prev) => ({ pos: prev?.pos ?? {}, lines: { ...prev?.lines, [key]: shape } }));
      },
      () => {
        setEndDrag(null);
        if (latest !== null) void saveLineShape(key, latest);
      },
    );
  };
  const resetEndOnDoubleClick = (which: "a0" | "a1") => () => resetHandleEnd(which);
  const resetHandleEnd = (which: "a0" | "a1") => {
    const source = lineArrow ? map.cards.find((c) => c.name === lineArrow.from) : undefined;
    if (!lineArrow || !lineTarget || !source) return;
    const a: Rect = { x: source.x, y: source.y, w: CARD_W, h: CARD_H };
    const b: Rect = { x: lineTarget.x, y: lineTarget.y, w: CARD_W, h: CARD_H };
    resetLineEnd(selectedLine, which, (shape) => resetEnd(lineArrow.d, a, b, shape, which));
  };
  const selectedWorkItems = selectedCard ? (openAt.get(selectedCard.name) ?? []) : [];
  const addNewStation = () => {
    if (!draft || draftLocked()) return;
    const added = addStation(draft, factoryKey, (broken[factoryKey] ?? []).map((b) => b.name));
    setDrafts((all) => ({ ...all, [factoryKey]: added }));
    choose(added.stations[added.stations.length - 1]!.name);
  };
  const openPullRequest = async () => {
    const body = draft && loadedFiles ? editBody(draft, loadedFiles) : null;
    if (!body) return;
    sendingRef.current = true;
    setSending(true);
    setRefusal(null);
    const result = await openEditPullRequest(factoryKey, body, api);
    sendingRef.current = false;
    setSending(false);
    if (!result.ok) {
      setRefusal(result.refusal);
      return;
    }
    setDrafts(({ [factoryKey]: _sent, ...rest }) => rest);
    clearKeptDraft(factoryKey);
    setDroppedNotice(null);
    setAskDiscard(false);
    setEditingKey(null);
    if ("saved" in result) {
      setSaved(factoryKey);
      goTo(overviewHash(factoryKey, null, selected));
      return;
    }
    setOpened({ ...result.opened, key: factoryKey });
    goTo(`${overviewHash(factoryKey)}/pending-edit=${encodeURIComponent(factoryKey)}`);
    onOpened?.(factoryKey, result.opened.pullRequest);
  };
  const discardDraft = () => {
    setAskDiscard(false);
    if (!loadedFiles || draftLocked()) return;
    setDrafts((all) => ({ ...all, [factoryKey]: copyOf(loadedFiles) }));
    setDraftPos((all) => ({ ...all, [factoryKey]: {} }));
    clearKeptDraft(factoryKey);
    if (selected !== null && !loadedFiles.stations.some((f) => f.name === selected)) choose(null);
  };
  const crumbs: Crumb[] = [
    { label: "Factory Overview", open: onBuilding ? toBuilding : null, testId: "crumb-overview" },
    { label: `${floorName} floor`, open: editing ? leaveEdit : null, testId: "crumb-floor" },
    ...(editing ? [{ label: "Editing", open: null, testId: "crumb-page" }] : []),
  ];
  const fit = () => {
    const width = canvasRef.current?.clientWidth ?? 0;
    const fitted = width <= 0 ? 100 : clampZoom(Math.min(100, Math.floor(((width - MAP_LEFT * 2) / map.width) * 100)));
    setView({ zoom: fitted, x: 0, y: 0 });
    if (!editing) writeHash(fitted, selected);
  };
  return (
    <div className="page" data-testid="page-overview">
      <Breadcrumb crumbs={crumbs} />
      <div className="canvas" data-testid="canvas" role="presentation" ref={canvasRef} onMouseDown={startPan}>
        <div className={["ov-tools", editing && "fe-tools", editing && selectedCard && "with-panel"].filter(Boolean).join(" ")}>
          <span className="live" data-testid="live-pill">
            <span className="live-dot" />
            {`Live · ${open} open`}
          </span>
          {editing ? (
            <>
              <button type="button" className="ov-btn" data-testid="fe-add" disabled={draft === undefined} onClick={addNewStation}>
                + Add
              </button>
              <button
                type="button"
                className="ov-btn"
                data-testid="fe-reset-layout"
                disabled={!layoutSaved && !hasDraftPositions}
                title={layoutSaved || hasDraftPositions ? RESET_TITLE : RESET_TITLE_DISABLED}
                onClick={() => void resetLayout()}
              >
                Reset layout
              </button>
              {lineArrow && (
                <button type="button" className="ov-btn" data-testid="fe-reset-line" disabled={!lineSaved} onClick={() => void resetLine(selectedLine)}>
                  Reset line
                </button>
              )}
              {problems.length > 0 && (
                <span className="fe-problems-wrap">
                  <button
                    type="button"
                    className={errorCount > 0 ? "fe-problems error" : "fe-problems"}
                    data-testid="fe-problems"
                    onClick={() => setProblemsOpen(!problemsOpen)}
                  >
                    {`${problemsLabel} ⌄`}
                  </button>
                  {problemsOpen && (
                    <div className="fe-menu wide" data-testid="fe-problems-menu">
                      {engineFailed && (
                        <div className="fe-menu-note" data-testid="fe-engine-note">
                          {ENGINE_NOTE}
                        </div>
                      )}
                      {problems.map((p, i) => (
                        <button
                          key={`${p.station}-${p.rule}-${i}`}
                          type="button"
                          className="fe-menu-item"
                          data-testid={`fe-problem-${i}`}
                          onClick={() => (p.station === null ? setProblemsOpen(false) : choose(p.station))}
                        >
                          <span className={`fe-sev ${p.severity}`} />
                          <span className="fe-pn">{p.station === null ? "factory" : cleanText(p.station)}</span>
                          <span className="fe-pm">{`${p.rule}: ${p.message}`}</span>
                        </button>
                      ))}
                    </div>
                  )}
                </span>
              )}
              {engineFailed && problems.length === 0 && (
                <span className="fe-engine-note" data-testid="fe-engine-note">
                  {ENGINE_NOTE}
                </span>
              )}
              {droppedNotice === factoryKey && (
                <span className="fe-engine-note" data-testid="fe-draft-dropped">
                  {DROPPED_NOTE}
                  <button type="button" className="ov-btn" data-testid="fe-draft-dropped-dismiss" onClick={() => setDroppedNotice(null)}>
                    Dismiss
                  </button>
                </span>
              )}
              <span className="fe-tip" data-testid="fe-tip">
                {lineArrow ? TIP_LINE : selectedCard ? TIP_STATION : TIP_MAP}
              </span>
              {resetFailed && (
                <span className="fe-engine-note" data-testid="fe-reset-error">
                  Could not reset the layout
                </span>
              )}
              {lineResetFailed && (
                <span className="fe-engine-note" data-testid="fe-line-reset-error">
                  Could not reset the line
                </span>
              )}
              {lineError && (
                <span className="fe-engine-note" data-testid="fe-line-error">
                  {`Could not save the line ${cleanText(lineError.key.replaceAll(">", " to "))}`}
                  <button type="button" className="ov-btn" data-testid="fe-line-retry" onClick={() => void saveLineShape(lineError.key, lineError.shape)}>
                    Retry
                  </button>
                </span>
              )}
              {failedNames.length > 0 && (
                <span className="fe-engine-note" data-testid="fe-position-error">
                  {`Could not save the position of ${failedNames.map(cleanText).join(", ")}`}
                  <button type="button" className="ov-btn" data-testid="fe-position-retry" onClick={retryPositions}>
                    Retry
                  </button>
                </span>
              )}
            </>
          ) : (
            <button type="button" className="ov-btn" data-testid="edit-floor" onClick={() => enterEdit(null)}>
              ✎ Edit floor
            </button>
          )}
        </div>
        {editing && (broken[factoryKey]?.length ?? 0) > 0 && (
          <div className="fe-broken" data-testid="fe-broken" role="region" aria-label="Station files that cannot be read">
            {broken[factoryKey]!.map((b) => {
              const deleting = draft?.brokenDeletes?.some((d) => d.path === b.path) ?? false;
              return (
                <div className="fe-broken-file" key={b.path} data-testid={`fe-broken-${b.name}`}>
                  <span className="fe-broken-head">
                    <b>{cleanText(b.path)}</b>
                    <span className="fe-broken-problem">{deleting ? "Deleted by this edit" : cleanText(b.problem)}</span>
                    <button
                      type="button"
                      className="ov-btn fe-broken-toggle"
                      data-testid={deleting ? `fe-broken-keep-${b.name}` : `fe-broken-delete-${b.name}`}
                      disabled={draft === undefined || locked}
                      onClick={() =>
                        editDraft((files) => {
                          const rest = (files.brokenDeletes ?? []).filter((d) => d.path !== b.path);
                          return { ...files, brokenDeletes: deleting ? rest : [...rest, { path: b.path, raw: b.raw }] };
                        })
                      }
                    >
                      {deleting ? "Keep file" : "Delete file"}
                    </button>
                  </span>
                  <pre className="fe-broken-raw" tabIndex={0} aria-label={`Text of ${cleanText(b.path)}`}>
                    {b.raw}
                  </pre>
                </div>
              );
            })}
          </div>
        )}
        {!editing && opened?.key === factoryKey && (
          <div className="fe-pending" data-testid="fe-pending">
            <span className="nf-dot" />
            <span className="fe-pending-text">
              <b>Pull request opened</b>
              {` with edits to ${cleanText(floorName)}. The changes go live after you merge the pull request and promote.`}
            </span>
            <a className="nf-link" data-testid="fe-pr-link" href={opened.url} target="_blank" rel="noopener noreferrer">
              {pullRequestLabel(opened.url, opened.pullRequest)}
            </a>
          </div>
        )}
        {!editing && saved === factoryKey && (
          <div className={selectedCard ? "fe-pending saved with-panel" : "fe-pending saved"} data-testid="fe-saved">
            <span className="nf-dot" />
            <span className="fe-pending-text">
              <b>Saved</b>
              {" to the definition folder. New work items follow it."}
            </span>
          </div>
        )}
        {editing && (
          <div className={`ov-tools-right${selectedCard ? " with-panel" : ""}`}>
            {loadError !== null && <span data-testid="fe-error">{loadError}</span>}
            <span className="fe-changes" data-testid="fe-changes">{`${changed} ${changed === 1 ? "station" : "stations"} changed`}</span>
            {askDiscard ? (
              <span className="fe-discard-ask" data-testid="fe-discard-ask">
                {DISCARD_QUESTION}
                <button type="button" className="ov-btn" data-testid="fe-discard-confirm" onClick={discardDraft}>
                  Discard
                </button>
                <button type="button" className="ov-btn" data-testid="fe-discard-cancel" onClick={() => setAskDiscard(false)}>
                  Keep editing
                </button>
              </span>
            ) : (
              // Icon-sized so both toolbars still share one row beside the station panel at 1440px.
              <button
                type="button"
                className="ov-btn fe-discard"
                data-testid="fe-discard"
                aria-label={DISCARD_LABEL}
                title={DISCARD_LABEL}
                disabled={changed === 0}
                onClick={() => setAskDiscard(true)}
              >
                ↺
              </button>
            )}
            {/* Go saves a definition folder outside a GitHub checkout in place, so that edit has no pull request. */}
            <button
              type="button"
              className="ov-btn fe-open"
              data-testid={saveBy[factoryKey] === "folder" ? "fe-save" : "fe-open-pr"}
              disabled={changed === 0 || errorCount > 0 || locked}
              onClick={() => void openPullRequest()}
            >
              {saveBy[factoryKey] === "folder" ? "Save" : "Open pull request"}
            </button>
            <button type="button" className="ov-btn fe-done" data-testid="fe-done" onClick={leaveEdit}>
              ✓ Done editing
            </button>
            {refusal && (
              <div className="fe-menu wide" data-testid="fe-refusal">
                <div className="fe-menu-note" data-testid="fe-refusal-message">
                  {refusal.message}
                </div>
                {refusal.problems.map((p, i) => (
                  <div key={`${p.station}-${p.rule}-${i}`} className="fe-menu-item" data-testid={`fe-refusal-problem-${i}`}>
                    <span className={`fe-sev ${p.severity}`} />
                    <span className="fe-pn">{p.station === null ? "factory" : cleanText(p.station)}</span>
                    <span className="fe-pm">{`${p.rule}: ${p.message}`}</span>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
        <div className="map" data-testid="fe-map" style={{ left: MAP_LEFT, top: MAP_TOP, width: map.width, height: map.height, transform: zoom === 100 && view.x === 0 && view.y === 0 ? undefined : `translate(${view.x}px, ${view.y}px) scale(${zoom / 100})` }}>
          <svg className="edges" width={map.width} height={map.height} aria-hidden="true">
            <defs>
              <marker id="map-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                <path d="M0,0 L10,5 L0,10 z" fill="var(--done-fill)" />
              </marker>
              <marker id="map-arrow-sel" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                <path d="M0,0 L10,5 L0,10 z" fill="var(--select-line)" />
              </marker>
            </defs>
            {map.arrows.map((a) => {
              const on = lineArrow === a;
              return (
                <path
                  key={`${a.from}>${a.to}`}
                  data-edge={`${a.from}>${a.to}`}
                  d={a.d}
                  fill="none"
                  stroke={on ? "var(--select-line)" : "var(--done-fill)"}
                  strokeWidth={on ? "2.2" : "1.5"}
                  markerEnd={on ? "url(#map-arrow-sel)" : "url(#map-arrow)"}
                />
              );
            })}
            {editing &&
              map.arrows.map((a) => (
                <path
                  key={`hit-${a.from}>${a.to}`}
                  className="fe-line-hit"
                  data-testid={`fe-line-${a.from}-${a.to}`}
                  d={a.d}
                  fill="none"
                  stroke="transparent"
                  strokeWidth="14"
                  onClick={() => chooseLine(`${a.from}>${a.to}`)}
                />
              ))}
          </svg>
          {map.arrows.map(
            (a) =>
              a.label && (
                <span
                  key={`${a.from}>${a.to}`}
                  className={editing ? "edge-label fe-label" : "edge-label"}
                  data-testid={`edge-label-${a.outcomes.join("-")}`}
                  style={{ left: a.labelX, top: a.labelY }}
                  role={editing ? "button" : undefined}
                  tabIndex={editing ? 0 : undefined}
                  onClick={editing ? () => chooseLine(`${a.from}>${a.to}`) : undefined}
                  onKeyDown={
                    editing
                      ? (e) => {
                          if (e.key === "Enter" || e.key === " ") {
                            e.preventDefault();
                            chooseLine(`${a.from}>${a.to}`);
                          }
                        }
                      : undefined
                  }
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
            const meta = draft ? draftMeta(draftFiles.get(card.name)) : metaOf(card);
            const here = openAt.get(card.name) ?? [];
            const state = stateOf(here);
            const cardProblems = draft ? problemsAt(card.name) : [];
            const hasError = cardProblems.some((p) => p.severity === "error");
            const className = [
              "station",
              hasError && "bad",
              card.terminal && "terminal",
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
                data-testid={card.terminal ? "station-done" : `station-${card.name}`}
                style={{ left: card.x, top: card.y, ...(editing ? { cursor: "grab" } : {}) }}
                onMouseDown={(e) => startDrag(e, card)}
                onClick={() => {
                  if (justDragged.current) {
                    justDragged.current = false;
                    return;
                  }
                  choose(card.name);
                }}
              >
                <button
                  type="button"
                  className="station-open"
                  onKeyDown={(e) => {
                    if (e.key === "Enter" || e.key === " ") {
                      e.preventDefault();
                      choose(card.name);
                    } else if (e.key === "Escape" && selected !== null) {
                      e.preventDefault();
                      choose(null);
                    }
                  }}
                >
                  <span className="station-name">
                    <span className="station-glyph" aria-hidden="true">{card.terminal ? "■" : "◆"}</span>
                    <span className="station-label">{cleanText(card.title)}</span>
                  </span>
                  {meta && <span className="station-meta">{meta}</span>}
                </button>
                {cardProblems.length > 0 && (
                  <span className={hasError ? "fe-badge error" : "fe-badge warn"} data-testid={`fe-badge-${card.name}`}>
                    {cardProblems.length}
                  </span>
                )}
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
          {endDrag &&
            sideMiddles(endDrag).map((dot) => (
              <span key={dot.side} className="lo-h side" data-testid={`fe-side-dot-${dot.side}`} style={{ left: dot.x, top: dot.y }} />
            ))}
          {handles.map((h) => (
            <span
              key={h.id}
              role="presentation"
              className={`lo-h ${h.kind === "seg" ? `seg ${h.hz ? "hz" : "vt"}` : h.kind === "a0" ? "start" : "end"}`}
              data-testid={`fe-line-handle-${h.id}`}
              title={h.kind === "seg" ? HANDLE_TITLE_SEG : HANDLE_TITLE_END}
              style={{ left: h.x, top: h.y }}
              onMouseDown={(e) => startHandleDrag(e, h)}
              onDoubleClick={h.kind === "seg" ? undefined : resetEndOnDoubleClick(h.kind)}
            />
          ))}
        </div>
        {selectedCard && (editing ? (
          <StationEditPanel
            file={draftFiles.get(selectedCard.name)}
            title={selectedCard.title}
            terminal={selectedCard.terminal}
            targets={[...(draft?.stations ?? []).map((f) => f.name).filter((n) => n !== selectedCard.name), END.name]}
            connectOpen={connectOpen}
            onToggleConnect={toggleConnect}
            allTools={allTools}
            onShowAllTools={showAllTools}
            onChange={(patch) => editDraft((files) => updateStation(files, selectedCard.name, patch))}
            raw={raw}
            onTab={changeTab}
            onRawCommit={(text) => commitRaw(selectedCard.name, text)}
            promptEdit={promptEdit}
            onPromptEdit={changePromptEdit}
            onPromptChange={(prompt) => editDraft((files) => updatePrompt(files, selectedCard.name, prompt))}
            problems={problemsAt(selectedCard.name)}
            locked={locked}
            onClose={() => choose(null)}
            onDelete={() => {
              if (draftLocked()) return;
              editDraft((files) => deleteStation(files, selectedCard.name));
              dropDraftPosition(selectedCard.name);
              choose(null);
            }}
          />
        ) : (
          <div className="panel" data-testid="station-panel">
            <div className="panel-head">
              <span className="panel-name">{cleanText(selectedCard.title)}</span>
              <span className="panel-count">{`${selectedWorkItems.length} ${selectedWorkItems.length === 1 ? "work item" : "work items"}`}</span>
              <button type="button" className="panel-close" data-testid="station-panel-close" aria-label="Close panel" onClick={() => choose(null)}>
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
              <button type="button" className="panel-edit" data-testid="station-panel-edit" onClick={() => enterEdit(selectedCard.name)}>
                ✎ Edit this station
              </button>
            </div>
          </div>
        ))}
        <ZoomControl
          zoom={zoom}
          className={[selectedCard && "with-panel", selectedCard && editing && "edit"].filter(Boolean).join(" ") || undefined}
          onMinus={() => setZoom(clampZoom(zoom - ZOOM_STEP))}
          onReset={() => setZoom(100)}
          onPlus={() => setZoom(clampZoom(zoom + ZOOM_STEP))}
          onFit={fit}
        />
      </div>
    </div>
  );
}
