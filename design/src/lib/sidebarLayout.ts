import { useEffect, useState } from "react";
import { readStored, storedFlag, writeStored } from "./storage";

export const DEFAULT_WIDTH = 304;
export const MIN_WIDTH = 180;
export const MAX_WIDTH = 440;
export const WIDTH_KEY = "factorySideW3";
export const COLLAPSED_KEY = "factorySideC";
const collapsedFlag = storedFlag(COLLAPSED_KEY);

/** Viewports narrower than this many pixels take the sidebar out of the row. */
export const NARROW_BREAKPOINT = 768;
const NARROW_QUERY = `(max-width: ${NARROW_BREAKPOINT - 0.02}px)`;

export const clampWidth = (width: number): number => Math.min(MAX_WIDTH, Math.max(MIN_WIDTH, width));

function storedWidth(): number {
  const raw = readStored(WIDTH_KEY);
  const parsed = raw === null || raw.trim() === "" ? NaN : Number(raw);
  return Number.isFinite(parsed) ? clampWidth(parsed) : DEFAULT_WIDTH;
}

// The sidebar's width and collapsed state; both persist, the width only when a drag ends or is reset.
export function useSidebarLayout() {
  const [width, setWidth] = useState(storedWidth);
  const [collapsed, setCollapsedState] = useState(() => collapsedFlag.read());

  return {
    width,
    collapsed,
    resize: (next: number) => setWidth(clampWidth(next)),
    commitWidth: (next: number) => {
      const clamped = clampWidth(next);
      setWidth(clamped);
      writeStored(WIDTH_KEY, String(clamped));
    },
    resetWidth: () => {
      setWidth(DEFAULT_WIDTH);
      writeStored(WIDTH_KEY, String(DEFAULT_WIDTH));
    },
    setCollapsed: (next: boolean) => {
      setCollapsedState(next);
      collapsedFlag.write(next);
    },
  };
}

// Held in memory only: narrow mode must never touch the stored width or collapsed flag, so widening restores them.
export function useNarrowViewport(): boolean {
  const [narrow, setNarrow] = useState(() => window.matchMedia(NARROW_QUERY).matches);

  useEffect(() => {
    const query = window.matchMedia(NARROW_QUERY);
    const update = () => setNarrow(query.matches);
    update();
    query.addEventListener("change", update);
    return () => query.removeEventListener("change", update);
  }, []);

  return narrow;
}
