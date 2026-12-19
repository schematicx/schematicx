import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, vi } from "vitest";
import { createApi } from "../api";
import { createSnapshotApi } from "../fixtures/workItemsStreams";
import { App } from "../App";
import { strictFetch, type Answer, type RouteTable } from "../lib/strictFetch";
import type { EditProblemWire, EditRequest, FactoryMapResponse, FactoryWire, MapStationWire, SaveBy, StationFileWire, WorkItemWire } from "../types";
import { overviewRouteFromHash } from "../lib/overviewRoute";
import { FactoryMapPage } from "./FactoryMapPage";

export const setupMap = () =>
  afterEach(() => {
    cleanup();
    vi.useRealTimers();
    window.location.hash = "";
    localStorage.clear();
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
  factory: "full",
  issue,
  title: `Work item ${id}`,
  repo: "acme/billing",
  station,
  status,
  startedAt: "2026-12-03T14:20:00Z",
});

export const withWorkItems = (...workItems: WorkItemWire[]): FactoryMapResponse => ({ ...FULL, workItems });

export const FACTORIES: FactoryWire[] = [
  { key: "full", name: "Full", letter: "F", color: "oklch(0.66 0.08 160)", stations: [{ name: "triage", kind: "agent" }, { name: "build", kind: "agent" }, { name: "review", kind: "agent" }, { name: "merge", kind: "agent" }], pendingEdits: [] },
  { key: "minimal", name: "Minimal", letter: "M", color: "oklch(0.68 0.12 230)", stations: [{ name: "build", kind: "agent" }], pendingEdits: [] },
];

/** Renders the map page of `body`'s factory, and resolves once the map shows. */
export async function mount(body: FactoryMapResponse) {
  const api = createApi(strictFetch({ [`GET /api/factories/${body.key}/map`]: { status: 200, body } }));
  render(<FactoryMapPage api={api} factoryKey={body.key} />);
  return screen.findByTestId("fe-map");
}

const NO_WORK_ITEMS: Answer = { status: 200, body: { items: [], repos: [], factoryLabel: "factory:full", triggerLabel: "ready", github: { ok: true } } };

/** Renders the signed-in app at `hash` over a server that answers `routes`, with no work items unless they say so. */
export function mountApp(hash: string, routes: RouteTable) {
  window.location.hash = hash;
  render(<App api={createSnapshotApi(strictFetch({ "GET /api/session": { status: 204 }, "GET /api/work-items": NO_WORK_ITEMS, ...routes }))} />);
}

/**
 * Renders Go's map page at `hash`, outside edit mode, over a server that answers `routes`: the view its editor returns to,
 * which the app shows only after an edit since the old floor page took its route.
 */
export function mountMap(hash: string, routes: RouteTable) {
  window.location.hash = hash;
  const route = overviewRouteFromHash(hash);
  render(<FactoryMapPage api={createApi(strictFetch(routes))} factoryKey={route?.factory ?? null} zoom={route?.zoom ?? null} station={route?.station ?? null} />);
}

export const station = (name: string) => screen.getByTestId(`station-${name}`);

const file = (name: string, head: string, prompt: string): StationFileWire => ({
  name,
  path: `factories/full/stations/${name}.md`,
  frontMatter: {},
  prompt,
  raw: `---\n${head}\n---\n${prompt}`,
});

/** Full's station files on disk, enough for the map's lines: the front matter the map is drawn from, and a prompt each. */
export const FULL_FILES: StationFileWire[] = [
  { ...file("build", "next: review\nspawns: [implement]", "Build it.\n"), frontMatter: { next: "review", spawns: ["implement"] } },
  { ...file("implement", "next: end", "Implement it.\n"), frontMatter: { next: "end" } },
  { ...file("merge", "next: { merged: end, conflict: build }", "Merge it.\n"), frontMatter: { next: { merged: "end", conflict: "build" } } },
  { ...file("review", "next: { pass: merge, changes: build }", "Review it.\n"), frontMatter: { next: { pass: "merge", changes: "build" } } },
  {
    ...file("triage", "starts_on: { label: factory:ready }\nnext: build", "Sort the issue.\n"),
    frontMatter: { starts_on: { label: "factory:ready" }, next: "build" },
  },
];

export interface EditServer {
  routes: RouteTable;
  /** Every edit posted, dry runs included, oldest first. */
  sent: EditRequest[];
}

/**
 * The server of Full's map in edit mode: its map, its station files saved by `saveBy`, a dry run that finds `problems`
 * and a save answered with `saved`.
 */
export function editServer({
  saveBy = "folder",
  files = FULL_FILES,
  problems = () => [],
  saved = { status: 200, body: { key: "full", problems: [] } },
}: { saveBy?: SaveBy; files?: StationFileWire[]; problems?: (edit: EditRequest) => EditProblemWire[]; saved?: Answer } = {}): EditServer {
  const sent: EditRequest[] = [];
  return {
    sent,
    routes: {
      "GET /api/factories/full/map": { status: 200, body: FULL },
      "GET /api/factories/full/stations": { status: 200, body: { stations: files, saveBy } },
      "POST /api/factories/full/edits": ({ body }) => {
        const edit = body as EditRequest;
        sent.push(edit);
        return edit.dryRun ? { status: 200, body: { key: "full", problems: problems(edit) } } : saved;
      },
    },
  };
}

/** Opens Full in edit mode over `server` at `hash`, and resolves once the draft's map shows. */
export async function mountEdit(server: EditServer, hash = "#overview/factory=full/edit") {
  mountApp(hash, server.routes);
  await screen.findByTestId("fe-changes");
  return screen.findByTestId("station-triage");
}

/** Opens a station's panel, then its prompt as text, and types `text` as the whole prompt. */
export function typePrompt(name: string, text: string) {
  fireEvent.click(station(name));
  fireEvent.click(screen.getByTestId("fe-prompt-edit"));
  fireEvent.change(screen.getByTestId("fe-prompt-text"), { target: { value: text } });
}
