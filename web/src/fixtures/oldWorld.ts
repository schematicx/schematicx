import { sentBody, type Answer, type RouteTable } from "../lib/strictFetch";
import { parseStation } from "../lib/stationText";
import { stationFiles } from "./oldDefinitions";
import { GITHUB_AVATAR_URLS } from "./avatars";
import type { StationEdge, StationInfo, StationTrigger } from "../issueTypes";
import { EDGES, FINAL, MINIMAL_EDGES, MINIMAL_STATIONS, MOVED_LAYOUT, SHAPED_LAYOUT, STATIONS } from "./oldFloors";
import type {
  AgentWire,
  EditProblemWire,
  EditRequest,
  FactoryLayout,
  FactoryMapResponse,
  FactoryStationWire,
  FactoryWire,
  LineShape,
  MapEdgeWire,
  MapStationWire,
  PullRequestReview,
  PullRequestWire,
  RunEntryWire,
  RunWire,
  StartsOnWire,
  WorkItemDetailResponse,
  WorkItemWire,
} from "../types";

// The old client's fixture world (refs/old/clean:web/src/fixtures/world.ts) as Go's API sends it, so the Issues page
// lists the old client's work items: floors bugs, core and minimal, at its clock of 2 Nov 14:00.

const SCHEMATICX = "example-org/schematicx";
const LAYOUT = "acme/layout-studio";

const factoryStations = (stations: StationInfo[]): FactoryStationWire[] => stations.map((s) => ({ name: s.name, kind: s.agent ? "agent" : "wait" }));
const MINIMAL_FACTORY_STATIONS = factoryStations(MINIMAL_STATIONS);
const CORE_FACTORY_STATIONS = factoryStations(STATIONS);

/** GET /api/factories of the old world, ordered by key. */
export const OLD_FACTORIES: FactoryWire[] = [
  { key: "bugs", name: "bugs", letter: "B", color: "oklch(0.66 0.15 30)", stations: MINIMAL_FACTORY_STATIONS, pendingEdits: [] },
  { key: "core", name: "core", letter: "C", color: "oklch(0.68 0.12 230)", stations: CORE_FACTORY_STATIONS, pendingEdits: [] },
  { key: "minimal", name: "minimal", letter: "M", color: "oklch(0.66 0.08 160)", stations: MINIMAL_FACTORY_STATIONS, pendingEdits: [] },
];

/** GET /api/factories of the old world on the given scenes: OLD_FACTORIES, or only core in `one-floor`. */
export function oldFactories(scenes: readonly OldScene[]): FactoryWire[] {
  return scenes.includes("one-floor") ? OLD_FACTORIES.filter((factory) => factory.key === "core") : OLD_FACTORIES;
}

// The old world's `since`: 9:00 unless a wait began some minutes before the clock.
const NINE = "2026-11-02T09:00:00Z";
const waitedSince = (minutes: number) => new Date(Date.UTC(2026, 10, 2, 14, 0) - minutes * 60_000).toISOString();
const prUrl = (number: number) => `https://github.com/${SCHEMATICX}/pull/${number}`;
// The old world's diff of a PR is made up from its number.
const pull = (number: number, title: string, merged: boolean, spec = false): PullRequestWire => ({
  number,
  url: prUrl(number),
  title,
  merged,
  spec,
  additions: ((number * 37) % 400) + 12,
  deletions: ((number * 11) % 90) + 3,
});

// Reviewers on the old world's pull requests, as the design's world has them: the factory's two review agents,
// CodeRabbit, and a person, who has no avatar and shows a letter.
type ReviewState = PullRequestReview["state"];
const reviewedAt = (hours: number, minutes: number) => Date.UTC(2026, 10, 2, hours, minutes);
const reviewer = (login: string, name: string, kind: PullRequestReview["kind"], state: ReviewState, at?: number): PullRequestReview => {
  const avatar = GITHUB_AVATAR_URLS[login];
  return { login, name, kind, state, ...(avatar === undefined ? {} : { avatar }), ...(at === undefined ? {} : { at }) };
};
const reviewers = (states: readonly [ReviewState, ReviewState, ReviewState, ReviewState], times: readonly number[]): PullRequestReview[] => [
  reviewer("schematicx-amberjack[bot]", "amberjack", "agent", states[0], times[0]),
  reviewer("schematicx-whitecap[bot]", "whitecap", "agent", states[1], times[1]),
  reviewer("coderabbitai[bot]", "CodeRabbit", "app", states[2], times[2]),
  reviewer("mkarlsson", "mkarlsson", "person", states[3], times[3]),
];
// A spec PR: the spec review agent and a person approved it before it merged.
const specReviews = (): PullRequestReview[] => [
  reviewer("schematicx-amberjack[bot]", "amberjack", "agent", "approved"),
  reviewer("mkarlsson", "mkarlsson", "person", "approved"),
];
const reviewed = (pr: PullRequestWire, reviews: PullRequestReview[]): PullRequestWire => ({ ...pr, reviews });
const ALL_APPROVED = ["approved", "approved", "approved", "approved"] as const;

// Who opened the issue and on which November day; noon UTC keeps the day in any time zone.
const openedBy = (login: string, day: number): Pick<WorkItemWire, "openedBy" | "openedAt"> => ({
  openedBy: login,
  openedAt: new Date(Date.UTC(2026, 10, day, 12)).toISOString(),
});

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
// Core's done work items, which merged their spec PR before their code PR.
const mergedWithSpec = (issue: number, title: string, pr: number, specPr: number, mergeReviewTimes: readonly number[]): WorkItemWire => ({
  ...merged("core", issue, title, pr),
  pullRequests: [reviewed(pull(pr, title, true), reviewers(ALL_APPROVED, mergeReviewTimes)), reviewed(pull(specPr, `Spec: ${title}`, true, true), specReviews())],
});
// The bugs and minimal floors' done work items, with the diffs the old world gives their PRs.
const smallDone = (factory: string, issue: number, title: string, pr: number, additions: number, deletions: number): WorkItemWire => ({
  ...merged(factory, issue, title, pr),
  pullRequests: [{ ...pull(pr, title, true), additions, deletions }],
});

/** GET /api/work-items of the old world: its 13 work items on bugs, core and minimal. */
const OLD_WORK_ITEMS: WorkItemWire[] = [
  item("bugs", 57, {
    title: "Crash when a ticket title is empty",
    station: "merge",
    status: "needs-input",
    startedAt: waitedSince(5),
    waitingOn: "github",
    waitingFor: "pr_merged",
    waitingPr: 58,
    pr: { number: 58, url: prUrl(58) },
    pullRequests: [{ ...pull(58, "Crash when a ticket title is empty", false), additions: 9, deletions: 2 }],
  }),
  item("bugs", 55, { title: "Wrong count after archiving", station: "build", status: "running", elapsedSeconds: 0 }),
  smallDone(
    "bugs",
    51,
    "Fix the sort order of done tickets on the floor page, the Work items list and search results, which put the oldest merged ticket first after a page reload",
    52,
    31,
    12,
  ),
  item("core", 42, {
    ...openedBy("lnguyen", 12),
    title: "Save canvas layout per project",
    repo: LAYOUT,
    station: "spec",
    status: "needs-input",
    startedAt: waitedSince(2),
  }),
  item("core", 140, {
    ...openedBy("mkarlsson", 10),
    title: "Export invoices as CSV",
    station: "merge",
    status: "needs-input",
    startedAt: waitedSince(14),
    waitingOn: "github",
    waitingFor: "pr_merged",
    waitingPr: 141,
    pr: { number: 141, url: prUrl(141) },
    pullRequests: [
      reviewed(pull(141, "Export invoices as CSV", false), reviewers(["approved", "approved", "approved", "requested"], [reviewedAt(10, 14), reviewedAt(10, 18), reviewedAt(10, 25), reviewedAt(10, 10)])),
      reviewed(pull(18, "Spec: Export invoices as CSV", true, true), specReviews()),
    ],
  }),
  item("core", 39, {
    // From a Jira ticket, with two sub-tasks: the engine sends no issue number for it, only its ticket.
    issue: 0,
    ticket: { tracker: "jira", key: "LS-412", url: "https://example.atlassian.net/browse/LS-412" },
    title: "Snap guides between frames",
    repo: LAYOUT,
    station: "build",
    status: "failed",
    startedAt: waitedSince(8),
    failReason: "npm test exited with code 1",
  }),
  item("core", 118, {
    ...openedBy("mkarlsson", 3),
    title: "Prorate seat changes mid-cycle",
    repo: "acme/web",
    station: "review",
    status: "running",
    elapsedSeconds: 0,
    pr: { number: 130, url: prUrl(130) },
    pullRequests: [
      reviewed(pull(130, "Prorate seat changes mid-cycle", false), reviewers(["approved", "commented", "requested", "requested"], [reviewedAt(11, 52), reviewedAt(12, 1), reviewedAt(11, 48), reviewedAt(11, 48)])),
      reviewed(pull(22, "Spec: Prorate seat changes mid-cycle", true, true), specReviews()),
    ],
  }),
  item("core", 135, {
    // From a Linear issue, with one sub-issue.
    issue: 0,
    ticket: { tracker: "linear", key: "ENG-212", url: "https://linear.app/example/issue/ENG-212" },
    title: "Team invites by link",
    station: "plan",
    status: "running",
    elapsedSeconds: 0,
    pullRequests: [reviewed(pull(24, "Spec: Team invites by link", true, true), specReviews())],
  }),
  { ...mergedWithSpec(127, "Webhook retries with backoff", 129, 16, [reviewedAt(8, 42), reviewedAt(8, 43), reviewedAt(8, 46), reviewedAt(8, 51)]), ...openedBy("jdoe", 6) },
  { ...mergedWithSpec(121, "Dark mode for code blocks", 123, 12, [reviewedAt(-16, 42), reviewedAt(-16, 43), reviewedAt(-16, 46), reviewedAt(-16, 51)]), ...openedBy("lnguyen", 2) },
  item("minimal", 12, { title: "Trim noisy log lines", station: "build", status: "running", elapsedSeconds: 0 }),
  item("minimal", 14, { title: "Retry flaky uploads", station: "triage", status: "running", elapsedSeconds: 0 }),
  smallDone("minimal", 9, "Split the largest test files, styles.css and CLAUDE.md so agents read less context per change", 10, 12, 4),
];

/** The old world's scenes that change what Go's API sends; the old page's other scenes change nothing here. */
export type OldScene = "agents" | "prs-only" | "spawns-back" | "overview" | "layout" | "layout-moved" | "held" | "empty" | "one-floor" | "linear-failed";
const OLD_SCENES: readonly OldScene[] = ["agents", "prs-only", "spawns-back", "overview", "layout", "layout-moved", "held", "empty", "one-floor", "linear-failed"];

/** The old page's `?scene=a,b` read as OldScenes; a name it does not know is dropped, as the old page drops it. */
export function oldScenes(search: string): OldScene[] {
  const asked = (new URLSearchParams(search).get("scene") ?? "").split(",");
  return OLD_SCENES.filter((scene) => asked.includes(scene));
}

const OVERVIEW_OPEN = ["C-42", "C-140", "C-39", "C-118", "C-135"];

// The old world's HELD: two work items held at core's Triage by open blockers, before any agent ran there.
const held = (issue: number, title: string, blockers: number[]): WorkItemWire => {
  const { agentNumber: _none, ...wire } = item("core", issue, { title, station: "triage", status: "running", blockers });
  return wire;
};
const HELD: WorkItemWire[] = [held(61, "Show seat usage per team", [12]), held(62, "Bill seats per team", [12, 14])];

const failedPlan = ({ elapsedSeconds: _running, ...wire }: WorkItemWire): WorkItemWire => ({
  ...wire,
  status: "failed",
  startedAt: waitedSince(3),
  failReason: "Claude stopped without finishing the plan",
});

const DESIGN_DIFFS: Record<number, readonly [number, number]> = { 141: [214, 38], 130: [214, 38], 22: [96, 0], 18: [96, 0] };
const asDesigned = (wire: WorkItemWire, startedAt: string): WorkItemWire => ({
  ...wire,
  startedAt,
  ...(wire.pullRequests === undefined
    ? {}
    : {
        pullRequests: wire.pullRequests.map((pr) => {
          const diff = DESIGN_DIFFS[pr.number];
          return diff ? { ...pr, additions: diff[0], deletions: diff[1] } : pr;
        }),
      }),
});

// `agents`: #118 at Review for the second time, after a Fix, as the old world's AGENTS_118 has it.
// `prs-only`: of core's PRs only those of #140 and #118, the design's four, with its diffs and ages (#118 now, #140 8m).
// `spawns-back`: minimal's #12 at Build waits on one Review spawn, two others back (SPAWNS_BACK_12).
// `overview`: of core's work items only the five open ones of design 04, as the old world's OVERVIEW_OPEN keeps them.
// `layout`: no work item changes; core's stored layout is SHAPED_LAYOUT (see oldFactoryAnswers).
// `layout-moved`: no work item changes; core's stored layout is MOVED_LAYOUT.
// `held`: HELD join core's work items.
// `empty`: no work item on any floor.
// `one-floor`: no work item changes; GET /api/factories lists only core (oldFactories).
// `linear-failed`: C-135, from a Linear issue, failed at Plan, so the Inbox lists it.
const withScene = (items: WorkItemWire[], scene: OldScene): WorkItemWire[] => {
  switch (scene) {
    case "agents":
      return items.map((wire) => (wire.id === "C-118" ? { ...wire, agentNumber: 2 } : wire));
    case "prs-only":
      return items.map((wire) => {
        if (wire.id === "C-140") return asDesigned(wire, waitedSince(8));
        if (wire.id === "C-118") return asDesigned(wire, waitedSince(0));
        return wire.factory === "core" ? { ...wire, pullRequests: [] } : wire;
      });
    case "spawns-back":
      return items.map((wire) => (wire.id === "M-12" ? { ...wire, spawnStations: ["review"] } : wire));
    case "overview":
      return items.filter((wire) => wire.factory !== "core" || OVERVIEW_OPEN.includes(wire.id));
    case "layout":
    case "layout-moved":
    case "one-floor":
      return items;
    case "held":
      return [...items, ...HELD];
    case "empty":
      return [];
    case "linear-failed":
      return items.map((wire) => (wire.id === "C-135" ? failedPlan(wire) : wire));
  }
};

/** GET /api/work-items of the old world on the given scenes. */
export function oldWorkItems(scenes: readonly OldScene[]): WorkItemWire[] {
  return scenes.reduce(withScene, OLD_WORK_ITEMS);
}

// The old world's runs by work item, oldest first, as its `history` lists them. A run with no length had not ended at
// the clock, 2 Nov 14:00; one with no start began with the page, which opens at that clock unless told otherwise.
type OldRun = { station: string; start?: readonly [number, number]; minutes?: number | undefined; state?: "waiting" | "failed" };
const at = ([hours, minutes]: readonly [number, number]) => new Date(Date.UTC(2026, 10, 2, hours, minutes)).toISOString();
const CLOCK = at([14, 0]);
// The prototype's seeded run lengths by station.
const LENGTH: Record<string, number> = { triage: 4, spec: 18, spec_review: 3, plan: 12, build: 41, review: 14, fix: 9, merge: 1 };
const ran = (station: string, hours: number, minutes: number, length = LENGTH[station]): OldRun => ({ station, start: [hours, minutes], minutes: length });
const underway = (station: string, hours?: number, minutes?: number): OldRun =>
  hours === undefined || minutes === undefined ? { station } : { station, start: [hours, minutes] };
const waits = (station: string, hours: number, minutes: number): OldRun => ({ station, start: [hours, minutes], state: "waiting" });
// A work item that went through every station of core and merged; `from` is its start hour, negative for the day before.
const mergedRuns = (from: number, minute: number): OldRun[] =>
  (
    [
      ["triage", 0],
      ["spec", 8],
      ["spec_review", 40],
      ["plan", 48],
      ["build", 63],
      ["review", 98],
      ["merge", 110],
    ] as const
  ).map(([station, offset]) => ran(station, from + Math.floor((minute + offset) / 60), (minute + offset) % 60));

const OLD_RUNS: Record<string, OldRun[]> = {
  "B-57": [ran("triage", 9, 40, 2), ran("build", 9, 45, 18), ran("review", 10, 5, 6), waits("merge", 10, 12)],
  "B-55": [ran("triage", 11, 2, 3), underway("build", 11, 6)],
  "B-51": [ran("triage", 7, 30, 2), ran("build", 7, 34, 15), ran("review", 7, 51, 5), ran("merge", 7, 57, 1)],
  "C-42": [ran("triage", 13, 2), waits("spec", 13, 5)],
  "C-140": [
    ran("triage", 8, 10),
    ran("spec", 8, 20),
    ran("spec_review", 9, 0),
    ran("plan", 9, 10),
    ran("build", 9, 40),
    ran("review", 10, 30),
    waits("merge", 10, 31),
  ],
  "C-39": [ran("triage", 10, 1), ran("spec", 10, 10), ran("spec_review", 11, 2), ran("plan", 11, 20), { ...ran("build", 11, 40, 26), state: "failed" }],
  "C-118": [ran("triage", 9, 12), ran("spec", 9, 20), ran("spec_review", 10, 3), ran("plan", 10, 20), ran("build", 11, 30), underway("review")],
  "C-135": [ran("triage", 12, 40), ran("spec", 12, 50), ran("spec_review", 13, 20), underway("plan")],
  "C-127": mergedRuns(7, 2),
  "C-121": mergedRuns(-17, 2),
  "M-12": [ran("triage", 10, 2, 4), underway("build", 10, 8)],
  "M-14": [underway("triage", 11, 20)],
  "M-9": [ran("triage", 8, 0, 3), ran("build", 8, 5, 22), ran("review", 8, 30, 9), ran("merge", 8, 41, 1)],
};

// `agents`: #118's runs as the old world's AGENTS_118 has them: Review, then Fix, then Review again, underway.
const AGENTS_118_RUNS: OldRun[] = [...OLD_RUNS["C-118"]!.slice(0, -1), ran("review", 12, 11), ran("fix", 12, 25, 25), underway("review", 12, 50)];

// `linear-failed`: C-135's Plan failed when its wait began, 3 minutes before the clock.
const FAILED_135_RUNS: OldRun[] = [...OLD_RUNS["C-135"]!.slice(0, -1), { ...ran("plan", 13, 45), state: "failed" }];

function runsOf(id: string, scenes: readonly OldScene[]): OldRun[] {
  if (id === "C-135" && scenes.includes("linear-failed")) return FAILED_135_RUNS;
  return id === "C-118" && scenes.includes("agents") ? AGENTS_118_RUNS : (OLD_RUNS[id] ?? []);
}

const handoff = (from: string, time: readonly [number, number], text: string, outcome?: string, earlier: string[] = []): RunEntryWire => ({
  kind: "handoff", from, at: at(time), text, ...(outcome === undefined ? {} : { outcome }), earlier,
});
const said = (text: string, time: readonly [number, number], outcome: string, next: string): RunEntryWire[] => [
  { kind: "message", text },
  { kind: "done", at: at(time), text, outcome, next },
];

// The entries of #118's agents in the `agents` scene, by `<station>/<number>`, each opening with its handoff in the words
// design 0032 draws, as the old world's AGENT_THREADS has them; any other agent's run has no entries.
const AGENT_ENTRIES_118: Record<string, RunEntryWire[]> = {
  "review/1": [
    handoff("build", [12, 11], "Built it on one branch and opened the pull request. The work item is yours now."),
    ...said("Asked for two changes: round credits in one place, and drop the unused migration.", [12, 12], "changes", "fix"),
  ],
  "fix/1": [
    handoff("review", [12, 25], "Asked for two changes: round credits in one place, and drop the unused migration.", "changes", [
      "Build (1): PR #130 opened",
      "Review (1): asked for 2 changes",
    ]),
    ...said("Made both changes and pushed them.", [12, 26], "done", "review"),
  ],
  "review/2": [handoff("fix", [12, 50], "Made both changes and pushed them. The work item is yours now.")],
};

function agentEntries(id: string, scenes: readonly OldScene[], agent: AgentWire): RunEntryWire[] {
  const own = id === "C-118" && scenes.includes("agents") ? AGENT_ENTRIES_118[`${agent.station}/${agent.number}`] : undefined;
  return own ?? [];
}

function agentRun(agent: AgentWire, entries: RunEntryWire[], pageStart: string): RunWire {
  const elapsedSeconds = Math.round((Date.parse(agent.endedAt ?? pageStart) - Date.parse(agent.startedAt)) / 1000);
  const ended = agent.endedAt === undefined ? {} : { endedAt: agent.endedAt };
  return { startedAt: agent.startedAt, elapsedSeconds, provider: agent.provider, entries, ...ended };
}

// #118's sub-issues, which Go reports as its run's sub-issue entries.
const OLD_SUB_ISSUES: Record<string, RunEntryWire[]> = {
  "C-118": [
    { kind: "subissue", action: "planned", number: 131, title: "Round credits in one place", at: CLOCK },
    { kind: "subissue", action: "planned", number: 133, title: "Backfill prorated invoices", at: CLOCK },
    { kind: "subissue", action: "planned", number: 134, title: "Show proration on the billing page", at: CLOCK },
    { kind: "subissue", action: "merged", number: 132, title: "Docs for proration", at: CLOCK },
  ],
  // Jira sub-tasks and a Linear sub-issue, with the key and URL the engine doesn't send yet.
  "C-39": [
    { kind: "subissue", action: "merged", number: 413, key: "LS-413", url: "https://example.atlassian.net/browse/LS-413", title: "Snap to frame centres", at: CLOCK },
    { kind: "subissue", action: "planned", number: 414, key: "LS-414", url: "https://example.atlassian.net/browse/LS-414", title: "Hold Alt to turn snapping off", at: CLOCK },
  ],
  "C-135": [
    { kind: "subissue", action: "planned", number: 213, key: "ENG-213", url: "https://linear.app/example/issue/ENG-213", title: "Invite link expiry", at: CLOCK },
  ],
};

function toAgentWire(run: OldRun, number: number, pageStart: string): AgentWire {
  const startedAt = run.start === undefined ? pageStart : at(run.start);
  if (run.minutes === undefined) return { station: run.station, number, status: run.state ?? "running", startedAt, provider: "claude" };
  const endedAt = new Date(Date.parse(startedAt) + run.minutes * 60_000).toISOString();
  return { station: run.station, number, status: run.state ?? "done", startedAt, endedAt, provider: "claude" };
}

// Each run a new agent, numbered from 1 at its station.
function agentsOf(runs: OldRun[], pageStart: string): AgentWire[] {
  const counts = new Map<string, number>();
  return runs.map((run) => {
    const number = (counts.get(run.station) ?? 0) + 1;
    counts.set(run.station, number);
    return toAgentWire(run, number, pageStart);
  });
}

// The agents Build of #12 spawned at Review in the `spawns-back` scene, as the old world's SPAWNING_12 has them: one
// done, one failed and one still running.
const SPAWNS_BACK_12: AgentWire[] = (() => {
  const parent = { station: "build", number: 1 };
  const spawn = (number: number, minute: number, title: string, end?: { minutes: number; status: "done" | "failed" }): AgentWire => {
    const startedAt = at([10, minute]);
    if (end === undefined) return { station: "review", number, status: "running", startedAt, parent, title, provider: "claude" };
    const endedAt = new Date(Date.parse(startedAt) + end.minutes * 60_000).toISOString();
    return { station: "review", number, status: end.status, startedAt, endedAt, parent, title, provider: "claude" };
  };
  return [
    spawn(1, 10, "Drop debug lines from the uploader", { minutes: 6, status: "done" }),
    spawn(2, 11, "Quiet the retry logger", { minutes: 9, status: "failed" }),
    spawn(3, 20, "Trim the request log"),
  ];
})();

function spawnsOf(id: string, scenes: readonly OldScene[]): AgentWire[] {
  return id === "M-12" && scenes.includes("spawns-back") ? SPAWNS_BACK_12 : [];
}

// The old world keeps no chats, so the current agent's run holds only the work item's sub-issues. Its Merge waits for
// the person to approve the PR, as its page words it; the lists keep pr_merged, which the ported list pages draw.
function oldDetail(wire: WorkItemWire, scenes: readonly OldScene[], pageStart: string): WorkItemDetailResponse {
  const own = agentsOf(runsOf(wire.id, scenes), pageStart);
  const spawns = spawnsOf(wire.id, scenes);
  const agents = [...own, ...spawns];
  const current = own.at(-1);
  const startedAt = current?.startedAt ?? wire.startedAt;
  const ended = current?.endedAt === undefined ? {} : { endedAt: current.endedAt };
  const failure = wire.failReason === undefined ? {} : { failureReason: wire.failReason };
  const elapsedSeconds = Math.round((Date.parse(current?.endedAt ?? pageStart) - Date.parse(startedAt)) / 1000);
  return {
    ...wire,
    ...(wire.waitingFor === "pr_merged" && { waitingFor: "person_approval" }),
    seq: 0,
    run: { startedAt, elapsedSeconds, provider: "claude", entries: OLD_SUB_ISSUES[wire.id] ?? [], ...ended, ...failure },
    agents,
    waitingOnSpawns: spawns.filter((agent) => agent.status === "running" || agent.status === "queued").length,
  };
}

// The old world addresses a work item by its issue number (`118`) or its floor ref (`C-118`), and Go by its id.
function oldWorkItem(id: string, scenes: readonly OldScene[]): WorkItemWire | undefined {
  return oldWorkItems(scenes).find((wire) => wire.id === id || String(wire.issue) === id);
}

/** Whether `id` is addressed the way the old world addresses its work items: an issue number or a floor ref. */
export function isOldWorkItemAddress(id: string): boolean {
  return /^(?:[A-Z]-)?\d+$/.test(id);
}

/**
 * GET /api/work-items/{id} of the old world on the given scenes for each of `ids`: the work item's agents, pull
 * requests, sub-issues and fail reason as the old world has them, and 404 for an id that names none of its work items.
 * `spawns-back` adds #12's Review spawns. A run that began with the page starts at `pageStart`, by default the old
 * world's clock. Retry answers 204. GET .../agents/{station}/{number} answers each agent's run, under the address asked
 * and under the work item's id; `agents` gives #118 its second Review after a Fix, each of the three with its thread.
 */
export function oldWorkItemAnswers(ids: Iterable<string>, scenes: readonly OldScene[] = [], pageStart = CLOCK): Record<string, Answer> {
  return Object.fromEntries(
    [...ids].flatMap((id): [string, Answer][] => {
      const path = `/api/work-items/${encodeURIComponent(id)}`;
      const wire = oldWorkItem(id, scenes);
      if (!wire) return [[`GET ${path}`, { status: 404 }], [`POST ${path}/retry`, { status: 204 }]];
      const detail = oldDetail(wire, scenes, pageStart);
      // The page asks for an agent by the work item's id, whichever address opened it.
      const agents = [path, `/api/work-items/${encodeURIComponent(wire.id)}`].flatMap((base) =>
        detail.agents.map((agent): [string, Answer] => [
          `GET ${base}/agents/${encodeURIComponent(agent.station)}/${agent.number}`,
          { status: 200, body: agentRun(agent, agentEntries(wire.id, scenes, agent), pageStart) },
        ]),
      );
      return [[`GET ${path}`, { status: 200, body: detail }], [`POST ${path}/retry`, { status: 204 }], ...agents];
    }),
  );
}

// The old world's floors as Go's map sends them: its end station is Go's "end", and its triggers Go's starts_on.
const FLOORS: Record<string, { stations: StationInfo[]; edges: StationEdge[] }> = {
  bugs: { stations: MINIMAL_STATIONS, edges: MINIMAL_EDGES },
  core: { stations: STATIONS, edges: EDGES },
  minimal: { stations: MINIMAL_STATIONS, edges: MINIMAL_EDGES },
};

const mapEdge = ({ from, to, outcome }: StationEdge): MapEdgeWire => ({ from, to: to === FINAL.name ? "end" : to, kind: "next", ...(outcome === undefined ? {} : { outcome }) });

function startsOnOf(triggers: StationTrigger[] = []): Pick<MapStationWire, "startsOn"> {
  if (triggers.length === 0) return {};
  const startsOn: StartsOnWire = {};
  for (const trigger of triggers) {
    if (trigger.kind === "issue") {
      const [label] = trigger.labels;
      if (label !== undefined) startsOn.label = label;
    } else if (trigger.kind === "schedule") startsOn.schedule = trigger.schedule;
    else startsOn.manual = true;
  }
  return { startsOn };
}

const mapStation = (station: StationInfo, spawned: number): MapStationWire => ({
  name: station.name,
  title: station.title,
  kind: station.agent ? "agent" : "wait",
  ...(station.waitsFor === undefined ? {} : { waitsFor: station.waitsFor }),
  ...startsOnOf(station.triggers),
  spawned,
});

// The old page tests for the `layout` scene before `layout-moved`, so with both core's layout is the shaped one.
function layoutOf(key: string, scenes: readonly OldScene[]): FactoryLayout {
  if (key !== "core") return { pos: {}, lines: {} };
  if (scenes.includes("layout")) return SHAPED_LAYOUT;
  return scenes.includes("layout-moved") ? MOVED_LAYOUT : { pos: {}, lines: {} };
}

// The old world's definition repo, where an edit opens its pull request.
const DEFINITIONS_REPO = "https://github.com/acmecorp/factory-definitions";

// A factory's stored layout as the layout routes answer it: a PUT of the whole, of one position or of one line's shape
// stores it for later GETs, and a DELETE of the whole or of one line forgets it.
function layoutRoutes(key: string, start: FactoryLayout): RouteTable {
  let stored = start;
  const path = `/api/factories/${key}/layout`;
  const prefix = (method: string, under: string) => `${method} ${path}/${under}/`;
  const entry = (request: { path: string }, under: string) => decodeURIComponent(request.path.slice(`${path}/${under}/`.length));
  const routes: RouteTable = {
    [`GET ${path}`]: () => ({ status: 200, body: stored }),
    [`PUT ${path}`]: (request) => {
      stored = sentBody<FactoryLayout>(request);
      return { status: 200, body: stored };
    },
    [`DELETE ${path}`]: () => {
      stored = { pos: {}, lines: {} };
      return { status: 204 };
    },
  };
  const stations = FLOORS[key]!.stations.map((s) => s.name);
  const lines = FLOORS[key]!.edges.map((e) => `${e.from}>${e.to === FINAL.name ? "end" : e.to}`);
  for (const name of stations) {
    routes[`${prefix("PUT", "pos")}${encodeURIComponent(name)}`] = (request) => {
      stored = { ...stored, pos: { ...stored.pos, [entry(request, "pos")]: sentBody<[number, number]>(request) } };
      return { status: 200, body: stored };
    };
  }
  for (const line of lines) {
    routes[`${prefix("PUT", "lines")}${encodeURIComponent(line)}`] = (request) => {
      stored = { ...stored, lines: { ...stored.lines, [entry(request, "lines")]: sentBody<LineShape>(request) } };
      return { status: 200, body: stored };
    };
    routes[`${prefix("DELETE", "lines")}${encodeURIComponent(line)}`] = (request) => {
      const rest = { ...stored.lines };
      delete rest[entry(request, "lines")];
      stored = { ...stored, lines: rest };
      return { status: 204 };
    };
  }
  return routes;
}

// The fault Go's loader finds in the changed station files that the old floors' edits can make: a missing next.
function loaderProblems({ changes }: EditRequest): EditProblemWire[] {
  return changes.flatMap(({ path, content }): EditProblemWire[] => {
    const parsed = parseStation(content);
    if ("error" in parsed || parsed.frontMatter['next'] !== undefined) return [];
    const station = path.slice(path.lastIndexOf("/") + 1).replace(/\.md$/, "");
    return [{ file: path, station, key: "next", message: "required key is missing" }];
  });
}

// A factory's station files in Go's format and its edits as Go answers them: a dry run finds the loader's problems, a
// save with problems is refused with 422, and a clean save opens a pull request, then 409 while that one is open.
function definitionRoutes(key: string): RouteTable {
  const files = stationFiles(key);
  if (files === null) return {};
  const url = `${DEFINITIONS_REPO}/pull/13`;
  let opened = false;
  return {
    [`GET /api/factories/${key}/stations`]: { status: 200, body: files },
    [`POST /api/factories/${key}/edits`]: (request) => {
      const edit = sentBody<EditRequest>(request);
      const problems = loaderProblems(edit);
      if (edit.dryRun) return { status: 200, body: { key, problems } };
      if (problems.length > 0) return { status: 422, body: { key, problems } };
      if (opened) return { status: 409, body: { error: `the factory '${key}' has an open edit pull request: #13 ${url}; merge or close it first` } };
      opened = true;
      return { status: 201, body: { key, problems: [], pullRequest: 13, url } };
    },
  };
}

/**
 * GET /api/factories/{key}/map of the old world on the given scenes for each of OLD_FACTORIES: its stations, lines and
 * open work items, so the building and each floor show the old world's work items at their stations. Each layout is
 * empty, so the maps draw their computed layout, but core's, which is SHAPED_LAYOUT in the `layout` scene and
 * MOVED_LAYOUT in `layout-moved`; the layout routes store what is saved. Core and minimal answer their station files in
 * Go's format (oldDefinitions), and their edits answer as definitionRoutes says.
 */
export function oldFactoryAnswers(scenes: readonly OldScene[]): RouteTable {
  const items = oldWorkItems(scenes);
  return Object.fromEntries(
    OLD_FACTORIES.flatMap((factory): [string, RouteTable[string]][] => {
      const open = items.filter((wire) => wire.factory === factory.key && wire.status !== "done");
      const live = open.flatMap((wire) => spawnsOf(wire.id, scenes)).filter((agent) => agent.status === "running" || agent.status === "queued");
      const body: FactoryMapResponse = {
        ...factory,
        stations: FLOORS[factory.key]!.stations.map((station) => mapStation(station, live.filter((agent) => agent.station === station.name).length)),
        edges: FLOORS[factory.key]!.edges.map(mapEdge),
        workItems: open,
      };
      return [
        [`GET /api/factories/${factory.key}/map`, { status: 200, body }],
        ...Object.entries(layoutRoutes(factory.key, layoutOf(factory.key, scenes))),
        ...Object.entries(definitionRoutes(factory.key)),
      ];
    }),
  );
}
