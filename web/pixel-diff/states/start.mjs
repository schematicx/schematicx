// Where a state can be reached from by hand: its last goto, as a goto reopens the page, and the steps after it.
export function startOf(steps) {
  const at = steps.findLastIndex((step) => step.goto !== undefined);
  return { hash: at < 0 ? "" : steps[at].goto, steps: steps.slice(at + 1) };
}
