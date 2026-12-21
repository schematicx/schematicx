import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, vi } from "vitest";
import { createApi, type Api, type Fetcher } from "../api";
import { stationFiles } from "../fixtures/oldDefinitions";
import { CORE_LAYOUT, EDGES, FINAL, MINIMAL_EDGES, MINIMAL_STATIONS, STATIONS } from "../fixtures/oldFloors";
import { OLD_FACTORIES, oldWorkItems, type OldScene } from "../fixtures/oldWorld";
import type { FloorSnapshot, StationFiles, WorkItem } from "../issueTypes";
import { issueWorkItems } from "../lib/issueItems";
import { FactoryOverviewPage } from "./FactoryOverviewPage";

export const setupOverview = () => {
  beforeEach(() => localStorage.clear());
  afterEach(() => {
    cleanup();
    window.location.hash = "";
  });
};

/** Core's or minimal's floor of the old world on `scenes`: its graph and its work items as Go's list sends them. */
export const worldSnapshot = (scenes: OldScene[], factory: "core" | "minimal" = "core"): FloorSnapshot => ({
  stations: factory === "core" ? STATIONS : MINIMAL_STATIONS,
  edges: factory === "core" ? EDGES : MINIMAL_EDGES,
  final: FINAL,
  workItems: issueWorkItems(
    oldWorkItems(scenes).filter((wire) => wire.factory === factory),
    OLD_FACTORIES,
  ).map((row) => row.workItem),
});

const apis = new WeakMap<Fetcher, Api>();

/** Go's client over `fetcher`, the same one for the same fetcher, so a rerender does not ask the server again. */
export const apiOf = (fetcher: Fetcher): Api => {
  const known = apis.get(fetcher);
  if (known) return known;
  const api = createApi(fetcher);
  apis.set(fetcher, api);
  return api;
};

/** A server whose layout reads answer as `fetcher` does. */
export const layoutApi = (fetcher: Fetcher): Api => apiOf(fetcher);
export const nothingStored = layoutApi(() => Promise.resolve(new Response(JSON.stringify({ pos: {}, lines: {} }), { status: 200 })));

export const mount = (snapshot: FloorSnapshot, api: Api = nothingStored) =>
  render(<FactoryOverviewPage snapshot={snapshot} onSelect={vi.fn()} factoryKey="core" api={api} />);
export const ticket = (number: number, status: WorkItem["status"]): WorkItem => ({
  id: `t${number}`, number, ref: `C-${number}`, links: [], title: `Ticket ${number}`, repo: "o/r", route: [], currentStation: "build", currentTitle: "Build", status, since: 0, agents: [], pullRequests: [], subIssues: [], stations: {},
});
export const station = (name: string) => screen.getByTestId(`station-${name}`);
export const stationButton = (name: string): HTMLElement => {
  const [own] = within(station(name)).getAllByRole("button");
  if (own === undefined) throw new Error(`station ${name} has no button`);
  return own;
};

export const files = (): StationFiles => stationFiles("core")!;
export const respond = (body: StationFiles | typeof CORE_LAYOUT) => Promise.resolve(new Response(JSON.stringify(body), { status: 200 }));
export const mountEditable = (fetcher: Fetcher) =>
  render(<FactoryOverviewPage snapshot={worldSnapshot(["overview"])} onSelect={vi.fn()} factoryKey="core" factoryName="Core" api={apiOf(fetcher)} />);
// Edit mode keeps its state in the hash, so each test starts from the plain map.
export const setupEditable = () => {
  afterEach(() => {
    window.location.hash = "";
  });
};
