import type { FactoryStationWire, FactoryWire, WorkItemWire } from "../types";

// The old client's fixture world (refs/old/clean:web/src/fixtures/world.ts) as Go's API sends it, so the Issues page
// lists the same work items as design/refs/old-client.html: floors bugs, core and minimal, at its clock of 2 Nov 14:00.

const SCHEMATICX = "example-org/schematicx";
const LAYOUT = "acme/layout-studio";

const agent = (name: string): FactoryStationWire => ({ name, kind: "agent" });
const MINIMAL_STATIONS = [agent("triage"), agent("build"), agent("review"), agent("merge")];
const CORE_STATIONS = [
  agent("triage"),
  agent("spec"),
  { name: "spec_review", kind: "wait" },
  agent("plan"),
  agent("build"),
  agent("review"),
  agent("fix"),
  agent("merge"),
] satisfies FactoryStationWire[];

/** GET /api/factories of the old world, ordered by key. */
export const OLD_FACTORIES: FactoryWire[] = [
  { key: "bugs", name: "bugs", letter: "B", color: "oklch(0.66 0.15 30)", stations: MINIMAL_STATIONS, pendingEdits: [] },
  { key: "core", name: "core", letter: "C", color: "oklch(0.68 0.12 230)", stations: CORE_STATIONS, pendingEdits: [] },
  { key: "minimal", name: "minimal", letter: "M", color: "oklch(0.66 0.08 160)", stations: MINIMAL_STATIONS, pendingEdits: [] },
];

// The old world's `since`: 9:00 unless a wait began some minutes before the clock.
const NINE = "2026-11-02T09:00:00Z";
const waitedSince = (minutes: number) => new Date(Date.UTC(2026, 10, 2, 14, 0) - minutes * 60_000).toISOString();
const prUrl = (number: number) => `https://github.com/${SCHEMATICX}/pull/${number}`;

type Patch = Partial<WorkItemWire> & Pick<WorkItemWire, "title" | "station" | "status">;
// Go's id is the floor ref; the old world numbers each work item on its floor by its issue, so #42 on core is C-42.
const item = (factory: string, issue: number, patch: Patch): WorkItemWire => ({
  id: `${OLD_FACTORIES.find((f) => f.key === factory)!.letter}-${issue}`,
  issue,
  repo: SCHEMATICX,
  factory,
  startedAt: NINE,
  agentNumber: 1,
  ...patch,
});
const merged = (factory: string, issue: number, title: string, pr: number): WorkItemWire =>
  item(factory, issue, { title, station: "merge", status: "done", pr: { number: pr, url: prUrl(pr), merged: true } });

/** GET /api/work-items of the old world: its 13 work items on bugs, core and minimal. */
const OLD_WORK_ITEMS: WorkItemWire[] = [
  item("bugs", 57, {
    title: "Crash when a ticket title is empty",
    station: "merge",
    status: "needs-input",
    startedAt: waitedSince(5),
    waitingPr: 58,
    pr: { number: 58, url: prUrl(58) },
  }),
  item("bugs", 55, { title: "Wrong count after archiving", station: "build", status: "running", elapsedSeconds: 0 }),
  merged(
    "bugs",
    51,
    "Fix the sort order of done tickets on the floor page, the Work items list and search results, which put the oldest merged ticket first after a page reload",
    52,
  ),
  item("core", 42, { title: "Save canvas layout per project", repo: LAYOUT, station: "spec", status: "needs-input", startedAt: waitedSince(2) }),
  item("core", 140, {
    title: "Export invoices as CSV",
    station: "merge",
    status: "needs-input",
    startedAt: waitedSince(14),
    waitingOn: "github",
    waitingFor: "pr_merged",
    waitingPr: 141,
    pr: { number: 141, url: prUrl(141) },
  }),
  item("core", 39, {
    title: "Snap guides between frames",
    repo: LAYOUT,
    station: "build",
    status: "failed",
    startedAt: waitedSince(8),
    failReason: "npm test exited with code 1",
  }),
  item("core", 118, {
    title: "Prorate seat changes mid-cycle",
    repo: "acme/web",
    station: "review",
    status: "running",
    elapsedSeconds: 0,
    pr: { number: 130, url: prUrl(130) },
  }),
  item("core", 135, { title: "Team invites by link", station: "plan", status: "running", elapsedSeconds: 0 }),
  merged("core", 127, "Webhook retries with backoff", 129),
  merged("core", 121, "Dark mode for code blocks", 123),
  item("minimal", 12, { title: "Trim noisy log lines", station: "build", status: "running", elapsedSeconds: 0 }),
  item("minimal", 14, { title: "Retry flaky uploads", station: "triage", status: "running", elapsedSeconds: 0 }),
  merged("minimal", 9, "Split the largest test files, styles.css and CLAUDE.md so agents read less context per change", 10),
];

/** The old world's scenes that change what Go's work items list sends; the old page's other scenes change nothing here. */
export type OldScene = "agents";
const OLD_SCENES: readonly OldScene[] = ["agents"];

/** The old page's `?scene=a,b` read as OldScenes; a name it does not know is dropped, as the old page drops it. */
export function oldScenes(search: string): OldScene[] {
  const asked = (new URLSearchParams(search).get("scene") ?? "").split(",");
  return OLD_SCENES.filter((scene) => asked.includes(scene));
}

// `agents`: #118 at Review for the second time, after a Fix, as the old world's AGENTS_118 has it.
const withScene = (items: WorkItemWire[], scene: OldScene): WorkItemWire[] => {
  switch (scene) {
    case "agents":
      return items.map((wire) => (wire.id === "C-118" ? { ...wire, agentNumber: 2 } : wire));
  }
};

/** GET /api/work-items of the old world on the given scenes. */
export function oldWorkItems(scenes: readonly OldScene[]): WorkItemWire[] {
  return scenes.reduce(withScene, OLD_WORK_ITEMS);
}
