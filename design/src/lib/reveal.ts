export const BASE_UNITS_PER_SECOND = 22;
const BACKLOG_GAIN = 0.8;
const END_CAP = 1.1;
const RATE_SMOOTHING_SECONDS = 0.35;

export interface RevealState {
  rev: number;
  rate: number;
}

// One frame of the reveal: the target speed follows the backlog, the speed itself is low-passed, and a finished message
// never sprints, so the last words arrive as calmly as the first.
export function stepReveal(state: RevealState, dt: number, recv: number, finished: boolean): RevealState {
  const backlog = Math.max(0, recv - state.rev);
  let target = BASE_UNITS_PER_SECOND + backlog * BACKLOG_GAIN;
  if (finished) target = Math.min(target, BASE_UNITS_PER_SECOND * END_CAP);
  const rate = state.rate + (target - state.rate) * Math.min(1, dt / RATE_SMOOTHING_SECONDS);
  return { rev: Math.min(recv, state.rev + rate * dt), rate };
}
