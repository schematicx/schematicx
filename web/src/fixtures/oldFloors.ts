import type { FinalStation, StationEdge, StationInfo } from "../issueTypes";
import type { FactoryLayout } from "../types";

// The floors of the old client's fixture world (refs/old/clean:web/src/fixtures/world.ts) in the old snapshot's shape:
// core's beltify graph, and the minimal chain that bugs and minimal share.

const TRIAGE_TRIGGERS: StationInfo["triggers"] = [{ kind: "issue", labels: ["factory:triage"] }, { kind: "manual" }];

export const STATIONS: StationInfo[] = [
  { name: "triage", title: "Triage", agent: true, entry: true, triggers: TRIAGE_TRIGGERS },
  { name: "spec", title: "Spec", agent: true, role: "spec" },
  { name: "spec_review", title: "Spec review", agent: false, waitsFor: "spec_pr_approved" },
  { name: "plan", title: "Plan", agent: true },
  { name: "build", title: "Build", agent: true },
  { name: "review", title: "Review", agent: true, role: "review" },
  { name: "fix", title: "Fix", agent: true },
  { name: "merge", title: "Merge", agent: true, role: "merge" },
];

export const EDGES: StationEdge[] = [
  { from: "triage", to: "build", outcome: "xs" },
  { from: "triage", to: "build", outcome: "s" },
  { from: "triage", to: "plan", outcome: "m" },
  { from: "triage", to: "spec", outcome: "l" },
  { from: "triage", to: "spec", outcome: "xl" },
  { from: "spec", to: "spec_review" },
  { from: "spec_review", to: "plan" },
  { from: "plan", to: "build" },
  { from: "build", to: "review" },
  { from: "review", to: "merge", outcome: "pass" },
  { from: "review", to: "fix", outcome: "changes" },
  { from: "fix", to: "review" },
  { from: "merge", to: "done", outcome: "merged" },
  { from: "merge", to: "build", outcome: "conflict" },
];

export const FINAL: FinalStation = { name: "done", title: "Done" };

export const MINIMAL_STATIONS: StationInfo[] = [
  { name: "triage", title: "Triage", agent: true, entry: true, triggers: TRIAGE_TRIGGERS },
  { name: "build", title: "Build", agent: true },
  { name: "review", title: "Review", agent: true, role: "review" },
  { name: "merge", title: "Merge", agent: true, role: "merge" },
];

export const MINIMAL_EDGES: StationEdge[] = [
  { from: "triage", to: "build" },
  { from: "build", to: "review" },
  { from: "review", to: "merge", outcome: "pass" },
  { from: "review", to: "build", outcome: "changes" },
  { from: "merge", to: "done", outcome: "merged" },
  { from: "merge", to: "build", outcome: "conflict" },
];

const MERGE_BUILD_SIDES = { a0: { side: "b", t: 0.5 }, a1: { side: "b", t: 0.5 } } as const;

/** A saved map layout of the core factory: `fix` moved, and the `merge>build` line drawn under the cards. */
export const CORE_LAYOUT: FactoryLayout = {
  pos: { fix: [640, 372] },
  lines: { "merge>build": { ...MERGE_BUILD_SIDES, c: [[355, 470], [835, 470]] } },
};

/** The `layout` scene's saved layout of core: the design's `layout=shaped` sample, with the shaped line lower. */
export const SHAPED_LAYOUT: FactoryLayout = {
  ...CORE_LAYOUT,
  lines: { "merge>build": { ...MERGE_BUILD_SIDES, c: [[355, 520], [835, 520]] } },
};

/** The `layout-moved` scene's saved layout of core: the design's `layout=moved` sample, only `fix` moved. */
export const MOVED_LAYOUT: FactoryLayout = { pos: { fix: [640, 372] }, lines: {} };
