import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type PointerEvent, type WheelEvent } from "react";

const PIN_PX = 6;
const JUMP_PX = 60;
const EASE = 0.1;

// Follows the bottom of a scroll box while the reader has not scrolled away. Only the reader's own input unpins it;
// scroll events caused by the page itself never do.
export function useChatScroll() {
  const box = useRef<HTMLDivElement>(null);
  const state = useRef({ pinned: true, target: null as number | null, frame: null as number | null });
  const [showJump, setShowJump] = useState(false);

  useEffect(
    () => () => {
      if (state.current.frame !== null) cancelAnimationFrame(state.current.frame);
      state.current.frame = null;
    },
    [],
  );

  // Built once, so callers can list these functions as effect dependencies without re-running the effect each render.
  const controls = useMemo(() => {
    const run = () => {
      const s = state.current;
      s.frame = null;
      const el = box.current;
      if (!el) return;
      const goal = s.target ?? (s.pinned ? el.scrollHeight - el.clientHeight : null);
      if (goal === null) return;
      const gap = goal - el.scrollTop;
      if (Math.abs(gap) <= 1) {
        el.scrollTop = goal;
        s.target = null;
        return;
      }
      el.scrollTop += Math.sign(gap) * Math.min(Math.abs(gap), Math.max(1, Math.abs(gap) * EASE));
      s.frame = requestAnimationFrame(run);
    };

    const start = () => {
      if (state.current.frame === null) run();
    };

    const unpin = () => {
      state.current.pinned = false;
      state.current.target = null;
    };

    return {
      // Call after the content changed.
      follow: () => {
        const el = box.current;
        if (!el) return;
        if (state.current.pinned || state.current.target !== null) start();
        else if (el.scrollHeight - el.clientHeight - el.scrollTop > JUMP_PX) setShowJump(true);
      },
      jumpToLatest: () => {
        state.current.pinned = true;
        state.current.target = null;
        setShowJump(false);
        start();
      },
      // Goes to the bottom now and keeps following it, as when another ticket or agent opens.
      pin: () => {
        state.current.pinned = true;
        state.current.target = null;
        setShowJump(false);
        const el = box.current;
        if (el) el.scrollTop = el.scrollHeight;
      },
      handlers: {
        onScroll: () => {
          const el = box.current;
          if (el && el.scrollHeight - el.scrollTop - el.clientHeight <= PIN_PX) {
            state.current.pinned = true;
            setShowJump(false);
          }
        },
        onWheel: (event: WheelEvent) => {
          if (event.deltaY < 0) unpin();
        },
        onTouchMove: unpin,
        onKeyDown: (event: KeyboardEvent) => {
          if (event.key === "ArrowUp" || event.key === "PageUp" || event.key === "Home") unpin();
        },
        onPointerDown: (event: PointerEvent<HTMLDivElement>) => {
          const el = box.current;
          if (el && event.target === el && event.nativeEvent.offsetX > el.clientWidth) unpin();
        },
      },
    };
  }, []);

  return { box, showJump, ...controls };
}
