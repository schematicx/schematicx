// The shape of app.mjs's states, for the fixture page's list of them; the steps are as README.md's "A state" has them.
export type Step =
  | { click: string; arg?: string | number }
  | { hover: string; arg?: string | number }
  | { type: string; into: string }
  | { wait: string; arg?: string | number }
  | { gone: string; arg?: string | number }
  | { goto: string };

export interface State {
  name: string;
  scene?: string[];
  route?: string;
  expect?: string;
  clock?: string;
  exempt?: string[];
  steps: Step[];
}

export const targets: Record<string, unknown>;

declare const states: State[];
export default states;
