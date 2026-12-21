import { useCallback, useEffect, useRef } from "react";

interface Point {
  x: number;
  y: number;
}

/**
 * One mouse drag at a time, followed on the window from the press until the button is released. A drag moves only once
 * the pointer has gone `threshold` pixels from where it was pressed; `onMove` gets the offset from there, and `onEnd`
 * whether it moved. `release` ends the drag as letting go would; unmounting ends it without `onEnd`.
 */
export function useWindowDrag(threshold: number) {
  const stopRef = useRef<(() => void) | null>(null);
  const releaseRef = useRef<(() => void) | null>(null);
  useEffect(() => () => stopRef.current?.(), []);
  const begin = (start: Point, onMove: (dx: number, dy: number) => void, onEnd: (moved: boolean) => void) => {
    stopRef.current?.();
    let moved = false;
    const move = (ev: MouseEvent) => {
      const dx = ev.clientX - start.x;
      const dy = ev.clientY - start.y;
      if (!moved && Math.hypot(dx, dy) < threshold) return;
      moved = true;
      onMove(dx, dy);
    };
    const stop = () => {
      window.removeEventListener("mousemove", move);
      window.removeEventListener("mouseup", up);
      stopRef.current = null;
      releaseRef.current = null;
    };
    const up = () => {
      stop();
      onEnd(moved);
    };
    window.addEventListener("mousemove", move);
    window.addEventListener("mouseup", up);
    stopRef.current = stop;
    releaseRef.current = up;
  };
  const release = useCallback(() => releaseRef.current?.(), []);
  return { begin, release };
}
