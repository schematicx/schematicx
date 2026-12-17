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
  /** What the server holds, as far as its answers tell. */
  confirmed: FactoryLayout;
  /** Positions sent and not answered yet. */
  sent: Positions;
  /** Positions the server refused while in edit mode; their cards are drawn at the confirmed spot. */
  failed: Positions;
  drag: { name: string; at: Point } | null;
  /** Line shapes sent and not answered yet, by `<from>><to>`. */
  sentLines: Lines;
  lineDrag: { key: string; shape: LineShape } | null;
  /** The line whose last save the server refused, in edit mode; it is drawn on its confirmed shape. */
  lineError: string | null;
  lineResetFailed: boolean;
}

const EMPTY: FactoryLayout = { pos: {}, lines: {} };
const fresh = (key: string): Store => ({
  key,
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

  useEffect(() => {
    let live = true;
    update(() => fresh(key));
    void api.getFactoryLayout(key).then((found) => {
      if (live && found) update((s) => ({ ...s, confirmed: found }));
    });
    return () => {
      live = false;
    };
  }, [api, key, update]);

  const send = useCallback(
    async (positions: Positions) => {
      const before = current.current;
      const body = withPositions(sentLayout(before), positions);
      const names = Object.keys(positions);
      update((s) => ({ ...s, sent: { ...s.sent, ...positions }, failed: without(s.failed, names) }));
      const ok = await api.saveFactoryLayout(key, body);
      if (current.current.key !== key) return;
      update((s) => {
        // A card moved again while this save was out stays as the newer move.
        const answered = names.filter((name) => s.sent[name] === positions[name]);
        const sent = without(s.sent, answered);
        const mine = Object.fromEntries(answered.map((name) => [name, positions[name]!]));
        if (ok) return { ...s, sent, confirmed: withPositions(s.confirmed, mine) };
        return { ...s, sent, failed: editingNow.current ? { ...s.failed, ...mine } : s.failed };
      });
    },
    [api, key, update],
  );

  const sendLine = useCallback(
    async (line: string, shape: LineShape) => {
      const body = withLines(sentLayout(current.current), { [line]: shape });
      update((s) => ({ ...s, sentLines: { ...s.sentLines, [line]: shape }, lineResetFailed: false }));
      const ok = await api.saveFactoryLayout(key, body);
      if (current.current.key !== key) return;
      update((s) => {
        // A line reshaped again while this save was out stays as the newer shape.
        if (s.sentLines[line] !== shape) return s;
        const sentLines = without(s.sentLines, [line]);
        if (ok) return { ...s, sentLines, confirmed: withLines(s.confirmed, { [line]: shape }), lineError: s.lineError === line ? null : s.lineError };
        return { ...s, sentLines, lineError: editingNow.current ? line : s.lineError };
      });
    },
    [api, key, update],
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

  const resetLayout = async () => {
    const ok = await api.resetFactoryLayout(key);
    if (!ok || current.current.key !== key) return;
    update((s) => ({ ...s, confirmed: EMPTY, sent: {}, failed: {}, sentLines: {}, lineError: null, lineResetFailed: false }));
  };

  const resetLine = async (line: string) => {
    const ok = await api.deleteLayoutLine(key, line);
    if (current.current.key !== key) return;
    if (!ok) {
      update((s) => ({ ...s, lineResetFailed: true }));
      return;
    }
    update((s) => ({
      ...s,
      confirmed: { pos: s.confirmed.pos, lines: without(s.confirmed.lines, [line]) },
      sentLines: without(s.sentLines, [line]),
      lineError: s.lineError === line ? null : s.lineError,
      lineResetFailed: false,
    }));
  };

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
