import { useCallback, useEffect, useRef, useState } from "react";
import type { Api } from "../api";
import type { FactoryLayout, LineShape } from "../types";

type Point = [number, number];
type Positions = Record<string, Point>;
type Lines = Record<string, LineShape>;

/** The parts of a pointer press on a card that a drag reads. */
export interface Press {
  button: number;
  clientX: number;
  clientY: number;
}

/** A press that moves less than this many pixels is a click, not a drag. */
const DRAG_THRESHOLD_PX = 3;

interface Store {
  key: string;
  /** True once the server's layout was read, or emptied by a reset; a save before that would overwrite it unseen. */
  read: boolean;
  /** What the server holds, as far as its answers tell. */
  confirmed: FactoryLayout;
  /** Positions waiting to be saved or out in a save. */
  sent: Positions;
  /** Positions the server refused while in edit mode; their cards are drawn at the confirmed spot. */
  failed: Positions;
  drag: { name: string; at: Point } | null;
  /** Line shapes waiting to be saved or out in a save, by `<from>><to>`. */
  sentLines: Lines;
  lineDrag: { key: string; shape: LineShape } | null;
  /** The line whose last save the server refused, in edit mode; it is drawn on its confirmed shape. */
  lineError: string | null;
  lineResetFailed: boolean;
}

const EMPTY: FactoryLayout = { pos: {}, lines: {} };
const fresh = (key: string): Store => ({
  key,
  read: false,
  confirmed: EMPTY,
  sent: {},
  failed: {},
  drag: null,
  sentLines: {},
  lineDrag: null,
  lineError: null,
  lineResetFailed: false,
});
const withPositions = (layout: FactoryLayout, pos: Positions): FactoryLayout => ({ pos: { ...layout.pos, ...pos }, lines: layout.lines });
const withLines = (layout: FactoryLayout, lines: Lines): FactoryLayout => ({ pos: layout.pos, lines: { ...layout.lines, ...lines } });
// What the server holds once everything sent is taken: the whole document a save replaces.
const sentLayout = (store: Store): FactoryLayout => withLines(withPositions(store.confirmed, store.sent), store.sentLines);

function without<T>(positions: Record<string, T>, names: string[]): Record<string, T> {
  const rest = { ...positions };
  for (const name of names) delete rest[name];
  return rest;
}

function shownOf(store: Store): FactoryLayout | null {
  const dragged = withPositions(sentLayout(store), store.drag ? { [store.drag.name]: store.drag.at } : {});
  const shown = withLines(dragged, store.lineDrag ? { [store.lineDrag.key]: store.lineDrag.shape } : {});
  return Object.keys(shown.pos).length + Object.keys(shown.lines).length > 0 ? shown : null;
}

/** The layout of one factory's map and the moves of its cards, as useFactoryLayout returns them. */
export interface FactoryLayoutState {
  /** The layout to draw: the stored one with the cards being moved or saved; null draws the computed layout. */
  layout: FactoryLayout | null;
  /** The stations whose position the server refused, in edit mode. */
  failedNames: string[];
  /** Sends the refused positions again. */
  retry: () => void;
  /** Forgets the stored layout on the server; once it is gone the map draws the computed layout. */
  resetLayout: () => Promise<void>;
  /** Starts a press on a card at `origin`; in edit mode, moving it at least DRAG_THRESHOLD_PX drags the card. */
  pressCard: (name: string, origin: Point, e: Press, zoom: number) => void;
  /** True once for the click that ends a drag, which must not count as a click on the card. */
  clickEndsDrag: () => boolean;
  /**
   * Starts a press on a handle of line `line` (`<from>><to>`); in edit mode, moving it at least DRAG_THRESHOLD_PX
   * reshapes the line as `shapeAt` says for the move in map pixels, and releasing it saves the shape.
   */
  pressLine: (line: string, shapeAt: (dx: number, dy: number) => LineShape, e: Press, zoom: number) => void;
  /** The line whose last save the server refused, drawn on its confirmed shape; null when none. */
  lineError: string | null;
  /** Forgets the stored shape of `line`; once it is gone the line is drawn on its computed path. */
  resetLine: (line: string) => Promise<void>;
  /** True when the last Reset line was refused. */
  lineResetFailed: boolean;
}

/**
 * The stored layout of factory `key` and the moves of its cards. Each drag in edit mode saves the whole layout with
 * the card's new position; a refused save puts the card back where the server has it until Retry succeeds.
 */
export function useFactoryLayout(api: Api, key: string, editing: boolean): FactoryLayoutState {
  const [store, setStore] = useState<Store>(() => fresh(key));
  const current = useRef(store);
  const update = useCallback((next: (s: Store) => Store) => {
    current.current = next(current.current);
    setStore(current.current);
  }, []);
  const editingNow = useRef(editing);
  const stopPress = useRef<(() => void) | null>(null);
  const dragEnded = useRef(false);

  // Every read and write of the layout runs after the one before it: each PUT replaces the whole document, so two
  // saves out at once could land in either order, and a save must start from what the server holds.
  const queue = useRef<Promise<unknown>>(Promise.resolve());
  const enqueue = useCallback(<T,>(op: () => Promise<T>): Promise<T> => {
    const next = queue.current.then(op);
    queue.current = next;
    return next;
  }, []);

  const ensureRead = useCallback(async (): Promise<boolean> => {
    if (current.current.key !== key) return false;
    if (current.current.read) return true;
    const found = await api.getFactoryLayout(key);
    if (current.current.key !== key || found === null) return false;
    if (!current.current.read) update((s) => ({ ...s, read: true, confirmed: found }));
    return true;
  }, [api, key, update]);

  useEffect(() => {
    update(() => fresh(key));
    queue.current = Promise.resolve();
    void enqueue(ensureRead);
  }, [key, update, enqueue, ensureRead]);

  // Saves one edit on top of what the server holds when its turn comes, so a reset queued before it is not undone
  // and one queued after it is. A part changed again since is left to the later edit's own save.
  const save = useCallback(
    async (pos: Positions, lines: Lines) => {
      await ensureRead();
      const s0 = current.current;
      if (s0.key !== key) return;
      const names = Object.keys(pos).filter((name) => s0.sent[name] === pos[name]);
      const lineKeys = Object.keys(lines).filter((line) => s0.sentLines[line] === lines[line]);
      if (names.length + lineKeys.length === 0) return;
      const mine = Object.fromEntries(names.map((name) => [name, pos[name]!]));
      const myLines = Object.fromEntries(lineKeys.map((line) => [line, lines[line]!]));
      const body = withLines(withPositions(s0.confirmed, mine), myLines);
      const saved = s0.read && (await api.saveFactoryLayout(key, body));
      if (current.current.key !== key) return;
      update((s) => {
        const answered = names.filter((name) => s.sent[name] === pos[name]);
        const answeredLines = lineKeys.filter((line) => s.sentLines[line] === lines[line]);
        const sent = without(s.sent, answered);
        const sentLines = without(s.sentLines, answeredLines);
        if (saved) {
          const lineError = s.lineError !== null && answeredLines.includes(s.lineError) ? null : s.lineError;
          return { ...s, sent, sentLines, confirmed: body, lineError };
        }
        if (!editingNow.current) return { ...s, sent, sentLines };
        const refused = Object.fromEntries(answered.map((name) => [name, pos[name]!]));
        return { ...s, sent, sentLines, failed: { ...s.failed, ...refused }, lineError: answeredLines.at(-1) ?? s.lineError };
      });
    },
    [api, key, ensureRead, update],
  );

  const send = useCallback(
    (positions: Positions) => {
      const names = Object.keys(positions);
      update((s) => ({ ...s, sent: { ...s.sent, ...positions }, failed: without(s.failed, names) }));
      return enqueue(() => save(positions, {}));
    },
    [enqueue, save, update],
  );

  const sendLine = useCallback(
    (line: string, shape: LineShape) => {
      update((s) => ({ ...s, sentLines: { ...s.sentLines, [line]: shape }, lineResetFailed: false }));
      return enqueue(() => save({}, { [line]: shape }));
    },
    [enqueue, save, update],
  );

  const endDrag = useCallback(() => {
    stopPress.current?.();
    const drag = current.current.drag;
    if (drag === null) return;
    update((s) => ({ ...s, drag: null }));
    void send({ [drag.name]: drag.at });
  }, [send, update]);

  const endLineDrag = useCallback(() => {
    stopPress.current?.();
    const drag = current.current.lineDrag;
    if (drag === null) return;
    update((s) => ({ ...s, lineDrag: null }));
    void sendLine(drag.key, drag.shape);
  }, [sendLine, update]);

  useEffect(() => {
    editingNow.current = editing;
    if (editing) return;
    endDrag();
    endLineDrag();
    update((s) => ({ ...s, failed: {}, lineError: null, lineResetFailed: false }));
  }, [editing, endDrag, endLineDrag, update]);

  useEffect(() => () => stopPress.current?.(), []);

  const pressCard = (name: string, origin: Point, e: Press, zoom: number) => {
    dragEnded.current = false;
    if (!editingNow.current || e.button !== 0) return;
    stopPress.current?.();
    const start = { x: e.clientX, y: e.clientY };
    const scale = zoom / 100;
    const move = (ev: PointerEvent) => {
      const dx = ev.clientX - start.x;
      const dy = ev.clientY - start.y;
      if (current.current.drag === null && Math.hypot(dx, dy) < DRAG_THRESHOLD_PX) return;
      const at: Point = [Math.round(origin[0] + dx / scale), Math.round(origin[1] + dy / scale)];
      update((s) => ({ ...s, drag: { name, at } }));
    };
    const up = () => {
      dragEnded.current = current.current.drag !== null;
      endDrag();
    };
    const stop = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      stopPress.current = null;
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    stopPress.current = stop;
  };

  const pressLine = (line: string, shapeAt: (dx: number, dy: number) => LineShape, e: Press, zoom: number) => {
    if (!editingNow.current || e.button !== 0) return;
    stopPress.current?.();
    const start = { x: e.clientX, y: e.clientY };
    const scale = zoom / 100;
    const move = (ev: PointerEvent) => {
      const dx = ev.clientX - start.x;
      const dy = ev.clientY - start.y;
      if (current.current.lineDrag === null && Math.hypot(dx, dy) < DRAG_THRESHOLD_PX) return;
      update((s) => ({ ...s, lineDrag: { key: line, shape: shapeAt(dx / scale, dy / scale) } }));
    };
    const stop = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", endLineDrag);
      stopPress.current = null;
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", endLineDrag);
    stopPress.current = stop;
  };

  const clickEndsDrag = () => {
    const ended = dragEnded.current;
    dragEnded.current = false;
    return ended;
  };

  const retry = () => void send(current.current.failed);

  const resetLayout = () =>
    enqueue(async () => {
      const ok = await api.resetFactoryLayout(key);
      if (!ok || current.current.key !== key) return;
      update((s) => ({ ...s, read: true, confirmed: EMPTY, failed: {}, lineError: null, lineResetFailed: false }));
    });

  const resetLine = (line: string) =>
    enqueue(async () => {
      const ok = await api.deleteLayoutLine(key, line);
      if (current.current.key !== key) return;
      if (!ok) {
        update((s) => ({ ...s, lineResetFailed: true }));
        return;
      }
      update((s) => ({
        ...s,
        confirmed: { pos: s.confirmed.pos, lines: without(s.confirmed.lines, [line]) },
        lineError: s.lineError === line ? null : s.lineError,
        lineResetFailed: false,
      }));
    });

  const shown = store.key === key ? store : fresh(key);
  return {
    layout: shownOf(shown),
    failedNames: Object.keys(shown.failed),
    retry,
    resetLayout,
    pressCard,
    clickEndsDrag,
    pressLine,
    lineError: shown.lineError,
    resetLine,
    lineResetFailed: shown.lineResetFailed,
  };
}
