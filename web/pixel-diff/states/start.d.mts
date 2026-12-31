import type { Step } from "./app.mjs";

export function startOf(steps: Step[]): { hash: string; steps: Step[] };
