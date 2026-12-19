import { useEffect, useRef, useState } from "react";
import { prefersReducedMotion } from "./motion";
import { BASE_UNITS_PER_SECOND, stepReveal } from "./reveal";

const MAX_FRAME_SECONDS = 0.1;
const FIRST_FRAME_SECONDS = 1 / 60;

interface Options {
  recv: number;
  finished: boolean;
  enabled: boolean;
  // Stops where it is and never reveals more.
  halted: boolean;
}

// The reveal position of a streaming message: whole units shown, and the offset below which units arrived while the
// page was hidden, or motion is reduced, and so should appear without animation.
export function useReveal({ recv, finished, enabled, halted }: Options): { shown: number; still: number } {
  const [shown, setShown] = useState(0);
  const [still, setStill] = useState(0);
  const run = useRef({ rev: 0, rate: BASE_UNITS_PER_SECOND, last: null as number | null, frame: null as number | null, recv, finished, halted });

  useEffect(() => {
    const state = run.current;
    state.recv = recv;
    state.finished = finished;
    state.halted = halted;
    if (!enabled) return;

    const stop = () => {
      if (state.frame !== null) cancelAnimationFrame(state.frame);
      state.frame = null;
      state.last = null;
    };
    const jump = () => {
      stop();
      state.rev = state.recv;
      setShown(state.recv);
      setStill(state.recv);
    };
    const tick = (now: number) => {
      state.frame = null;
      const dt = state.last === null ? FIRST_FRAME_SECONDS : Math.min((now - state.last) / 1000, MAX_FRAME_SECONDS);
      state.last = now;
      const next = stepReveal(state, dt, state.recv, state.finished);
      state.rev = next.rev;
      state.rate = next.rate;
      setShown(Math.floor(state.rev));
      if (state.rev < state.recv && !state.halted) state.frame = requestAnimationFrame(tick);
      else state.last = null;
    };
    const onVisibility = () => {
      if (state.rev < state.recv && !state.halted) jump();
    };

    if (state.halted) stop();
    else if (document.hidden || prefersReducedMotion()) jump();
    else if (state.frame === null && state.rev < state.recv) state.frame = requestAnimationFrame(tick);

    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, [recv, finished, enabled, halted]);

  useEffect(() => {
    const state = run.current;
    return () => {
      if (state.frame !== null) cancelAnimationFrame(state.frame);
      state.frame = null;
      state.last = null;
    };
  }, []);

  return enabled ? { shown, still } : { shown: Infinity, still: Infinity };
}
