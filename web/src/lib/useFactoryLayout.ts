import { useEffect, useMemo, useRef, useState } from "react";
import type { Api } from "../api";
import type { FactoryLayout, LineShape } from "../types";

/** The calls of Go's API that read and write a factory's stored layout. */
export type LayoutApi = Pick<Api, "getFactoryLayout" | "saveFactoryLayout" | "resetFactoryLayout" | "deleteLayoutLine">;

const NOTHING_STORED: FactoryLayout = { pos: {}, lines: {} };
const isEmpty = (layout: FactoryLayout) => Object.keys(layout.pos).length + Object.keys(layout.lines).length === 0;

// Go stores the layout as one document, so each change is saved as the whole layout the server last accepted plus it.
export function useFactoryLayout(factoryKey: string, api: LayoutApi, liveNames: Set<string>, editing: boolean) {
  const [layout, setLayout] = useState<FactoryLayout | null>(null);
  const confirmed = useRef<FactoryLayout>(NOTHING_STORED);
  useEffect(() => {
    let live = true;
    setLayout(null);
    confirmed.current = NOTHING_STORED;
    void api.getFactoryLayout(factoryKey).then((found) => {
      if (!live || !found || isEmpty(found)) return;
      confirmed.current = found;
      setLayout(found);
    });
    return () => {
      live = false;
    };
  }, [factoryKey, api]);
  const saveConfirmed = async (next: FactoryLayout) => {
    const ok = await api.saveFactoryLayout(factoryKey, next);
    if (ok) confirmed.current = next;
    return ok;
  };
  const deleteConfirmedLine = async (key: string) => {
    const ok = await api.deleteLayoutLine(factoryKey, key);
    if (ok) {
      const lines = { ...confirmed.current.lines };
      delete lines[key];
      confirmed.current = { pos: confirmed.current.pos, lines };
    }
    return ok;
  };
  const layoutSaved = layout !== null;
  const [saveErrors, setSaveErrors] = useState<Record<string, [number, number]>>({});
  const [resetFailed, setResetFailed] = useState(false);
  const [lineError, setLineError] = useState<{ key: string; shape: LineShape } | null>(null);
  const [lineResetFailed, setLineResetFailed] = useState(false);
  useEffect(() => {
    setSaveErrors({});
    setLineError(null);
    setResetFailed(false);
  }, [factoryKey]);
  const [draftPos, setDraftPos] = useState<Record<string, Record<string, [number, number]>>>({});
  const draftPositions = draftPos[factoryKey];
  const hasDraftPositions = draftPositions !== undefined && Object.keys(draftPositions).length > 0;
  const dropDraftPosition = (name: string) =>
    setDraftPos((all) => {
      const mine = all[factoryKey];
      if (!mine || !(name in mine)) return all;
      const rest = { ...mine };
      delete rest[name];
      return { ...all, [factoryKey]: rest };
    });
  const resetLayout = async () => {
    const ok = layoutSaved ? await api.resetFactoryLayout(factoryKey) : true;
    setResetFailed(!ok);
    if (!ok) return;
    setLayout(null);
    confirmed.current = NOTHING_STORED;
    setSaveErrors({});
    setLineError(null);
    setDraftPos((all) => ({ ...all, [factoryKey]: {} }));
  };
  const editingNow = useRef(editing);
  const restoreConfirmed = (names: string[]) =>
    setLayout((prev) => {
      if (!prev) return prev;
      const pos = { ...prev.pos };
      for (const name of names) {
        const saved = confirmed.current.pos[name];
        if (saved) pos[name] = saved;
        else delete pos[name];
      }
      return Object.keys(pos).length + Object.keys(prev.lines).length > 0 ? { pos, lines: prev.lines } : null;
    });
  const savePosition = async (name: string, x: number, y: number) => {
    const ok = await saveConfirmed({ pos: { ...confirmed.current.pos, [name]: [x, y] }, lines: confirmed.current.lines });
    // Out of edit mode no error banner is drawn, so the map itself must show what the server holds.
    if (!editingNow.current) {
      if (ok) setLayout((prev) => ({ pos: { ...(prev?.pos ?? {}), [name]: [x, y] }, lines: prev?.lines ?? {} }));
      else restoreConfirmed([name]);
      return;
    }
    setSaveErrors((current) => {
      if (!ok) return { ...current, [name]: [x, y] };
      if (!(name in current)) return current;
      const rest = { ...current };
      delete rest[name];
      return rest;
    });
  };
  const failedNames = Object.keys(saveErrors);
  const retryPositions = () => {
    for (const [name, [x, y]] of Object.entries(saveErrors)) void savePosition(name, x, y);
  };
  useEffect(() => {
    editingNow.current = editing;
    const failed = Object.keys(saveErrors);
    if (editing || failed.length === 0) return;
    restoreConfirmed(failed);
    setSaveErrors({});
  }, [editing]);
  const saveLineShape = async (key: string, shape: LineShape) => {
    const automatic = shape.c.length === 0 && !shape.a0 && !shape.a1;
    const ok = automatic ? await deleteConfirmedLine(key) : await saveConfirmed({ pos: confirmed.current.pos, lines: { ...confirmed.current.lines, [key]: shape } });
    setLineError((current) => (ok ? (current?.key === key ? null : current) : { key, shape }));
  };
  const withoutLine = (key: string) =>
    setLayout((prev) => {
      if (!prev) return prev;
      const lines = { ...prev.lines };
      delete lines[key];
      return Object.keys(prev.pos).length + Object.keys(lines).length > 0 ? { pos: prev.pos, lines } : null;
    });
  const resetLine = async (selectedLine: string | null) => {
    if (selectedLine === null) return;
    const ok = await deleteConfirmedLine(selectedLine);
    setLineResetFailed(!ok);
    if (!ok) return;
    setLineError((current) => (current?.key === selectedLine ? null : current));
    withoutLine(selectedLine);
  };
  const resetLineEnd = (selectedLine: string | null, which: "a0" | "a1") => {
    if (selectedLine === null) return;
    const current = layout?.lines[selectedLine];
    if (!current || !current[which]) return;
    const next: LineShape = { c: current.c };
    const other = which === "a0" ? "a1" : "a0";
    if (current[other]) next[other] = current[other];
    setLineResetFailed(false);
    if (next.c.length === 0 && !next.a0 && !next.a1) withoutLine(selectedLine);
    else setLayout((prev) => (prev ? { pos: prev.pos, lines: { ...prev.lines, [selectedLine]: next } } : prev));
    void saveLineShape(selectedLine, next);
  };
  const flushed = useRef(new Set<string>());
  useEffect(() => {
    const mine = draftPositions ?? {};
    for (const id of [...flushed.current]) if (!(id.slice(factoryKey.length + 1) in mine)) flushed.current.delete(id);
    for (const [name, [x, y]] of Object.entries(mine)) {
      const id = `${factoryKey}/${name}`;
      if (!liveNames.has(name) || flushed.current.has(id)) continue;
      flushed.current.add(id);
      setLayout((prev) => ({ pos: { ...(prev?.pos ?? {}), [name]: [x, y] }, lines: prev?.lines ?? {} }));
      dropDraftPosition(name);
      void savePosition(name, x, y);
    }
  }, [draftPositions, liveNames, factoryKey]);
  const shownLayout = useMemo<FactoryLayout | null>(
    () => (hasDraftPositions ? { pos: { ...(layout?.pos ?? {}), ...draftPositions }, lines: layout?.lines ?? {} } : layout),
    [layout, draftPositions, hasDraftPositions],
  );
  return {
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
  };
}
