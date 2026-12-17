import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, vi } from "vitest";
import { createApi } from "../api";
import { App } from "../App";
import { strictFetch, type RouteTable } from "../lib/strictFetch";
import type { FactoryMapResponse, FactoryWire, MapStationWire, WorkItemWire } from "../types";
import { FactoryMapPage } from "./FactoryMapPage";

export const setupMap = () =>
  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    window.location.hash = "";
  });

const agent = (name: string, title: string, patch: Partial<MapStationWire> = {}): MapStationWire => ({ name, title, kind: "agent", spawned: 0, ...patch });

/** The map of a factory shaped as examples/full: Triage starts work, Build spawns Implement, Merge ends it. */
export const FULL: FactoryMapResponse = {
  key: "full",
  name: "Full",
  letter: "F",
  color: "oklch(0.66 0.08 160)",
  stations: [
    agent("build", "Build"),
    agent("implement", "Implement"),
    agent("merge", "Merge"),
    agent("review", "Review"),
    agent("triage", "Triage", { startsOn: { label: "factory:ready" } }),
  ],
  edges: [
    { from: "build", to: "review", kind: "next" },
    { from: "build", to: "implement", kind: "spawn" },
    { from: "merge", to: "build", outcome: "conflict", kind: "next" },
    { from: "merge", to: "end", outcome: "merged", kind: "next" },
    { from: "review", to: "build", outcome: "changes", kind: "next" },
    { from: "review", to: "merge", outcome: "pass", kind: "next" },
    { from: "triage", to: "build", kind: "next" },
  ],
  workItems: [],
};

/** A factory with one station and a wait station after it, for the meta line. */
export const WAITING: FactoryMapResponse = {
  ...FULL,
  key: "waiting",
  stations: [agent("spec", "Spec"), { name: "spec_review", title: "Spec review", kind: "wait", waitsFor: "spec_pr_approved", spawned: 0 }],
  edges: [
    { from: "spec", to: "spec_review", kind: "next" },
    { from: "spec_review", to: "end", kind: "next" },
  ],
};

export const workItem = (id: string, station: string, status: WorkItemWire["status"], issue = 1): WorkItemWire => ({
  id,
  issue,
  title: `Work item ${id}`,
  repo: "acme/billing",
  station,
  status,
  startedAt: "2026-12-03T14:20:00Z",
});

export const withWorkItems = (...workItems: WorkItemWire[]): FactoryMapResponse => ({ ...FULL, workItems });

export const FACTORIES: FactoryWire[] = [
  { key: "full", name: "Full", letter: "F", color: "oklch(0.66 0.08 160)" },
  { key: "minimal", name: "Minimal", letter: "M", color: "oklch(0.68 0.12 230)" },
];

/** Renders the map page of `body`'s factory, and resolves once the map shows. */
export async function mount(body: FactoryMapResponse) {
  const api = createApi(strictFetch({ [`GET /api/factories/${body.key}/map`]: { status: 200, body } }));
  render(<FactoryMapPage api={api} factoryKey={body.key} />);
  return screen.findByTestId("fe-map");
}

/** Renders the signed-in app at `hash` over a server that answers `routes`. */
export function mountApp(hash: string, routes: RouteTable) {
  window.location.hash = hash;
  render(<App api={createApi(strictFetch({ "GET /api/session": { status: 204 }, ...routes }))} />);
}

export const station = (name: string) => screen.getByTestId(`station-${name}`);
