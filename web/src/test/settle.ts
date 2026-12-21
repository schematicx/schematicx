import { act } from "@testing-library/react";

// An async act, so the promises, timers' callbacks and effects the work starts settle before the test goes on.
export function settle(work: () => unknown = () => undefined): Promise<void> {
  return act(() => {
    work();
    return Promise.resolve();
  });
}
