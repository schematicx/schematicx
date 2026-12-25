import type { AgentState, AgentView, ChatEvent, Factory, FinalStation, PullRequestLink, PullRequestReview, StationEdge, Snapshot, StationInfo, StationState, StationView, SubIssueLink, WorkItem, WorkItemLink } from "../types";

import { startsManually } from "../lib/draftProblems";

import { GO_FACTORIES, GO_FLOORS } from "./goFloors";

export { CORE_LAYOUT, stationFiles } from "./definitions";

// The design prototype's mock world (factory.html, prototype 4), as the API would send it: five work items, the same
// agents and the same words, for pixel-diffing the page against the prototype without a backend.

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
const ROUTE = STATIONS.map((s) => s.name);

const DAY = Date.UTC(2026, 10, 2);
const at = (hours: number, minutes: number) => DAY + (hours * 60 + minutes) * 60_000;
// The page clock of the pixel-diff run and the fixtures test (START there); a wait began this many minutes before it.
const CLOCK = Date.UTC(2026, 10, 2, 14, 0, 0);
const waitingFor = (minutes: number) => CLOCK - minutes * 60_000;
const session = (n: number) => `00000000-0000-0000-0000-${String(n).padStart(12, "0")}`;

/** A stored event, or a streamed draft chunk (`delta`), due `after` ms after the page started. */
export interface Scripted {
  after: number;
  type: string;
  payload: Record<string, unknown>;
  /** The timestamp the event carries; the time the page started plus `after` when absent. */
  at?: number;
}

const SPEC_QUESTIONS = "I read #42, the canvas code and how projects are stored. Before I write the spec, here is what I found:\n\n- Layouts live only in memory today. A reload loses them.\n- Projects already have a settings table in Postgres, which can hold the layout.\n- The canvas has no save errors to show yet, so the failure UI is new.\n\n---\n\n❓ **Q1 - Where is the layout saved?**: Options:\n- (a) Per user, in local storage.\n- (b) Per project, in the database.\n- (c) As a file in the repo.\n\n➡️ (b). Other people on the project need the same layout, and local storage is lost on a new browser. A wrong choice with (c) turns every layout change into a commit.\n\n---\n\n❓ **Q2 - What happens if saving fails?**: Options:\n- (a) Keep the layout on screen and show an inline error with Retry.\n- (b) Undo the change.\n- (c) Retry silently in the background.\n\n➡️ (a). The person keeps their work and knows it isn't saved. A wrong choice with (c) can lose changes without anyone noticing.\n\n---\n\n❓ **Q3 - When does it save?**: Options:\n- (a) Autosave, 2 seconds after the last change.\n- (b) Only when the person clicks Save.\n- (c) On every change.\n\n➡️ (a). Nothing to remember, and it avoids a write on every drag. (c) floods the database during a drag.\n\n---\n\n❓ **Q4 - Two people edit at once. Who wins?**: Options:\n- (a) Last write wins, and the other person sees a notice.\n- (b) Lock the layout while someone edits.\n- (c) Merge the two layouts.\n\n➡️ (a). Edits at the same moment are rare, and the notice makes the overwrite visible. A wrong choice with (c) is a lot of work for a rare case.\n\nReply \"accept all\", or override any by number.";
const REVIEW_VERDICT = "Two changes needed:\n• a missing index on the migration\n• a duplicated rounding helper\n\nNext: **Fix**. Round 1 of 3.";

interface Step {
  verb: string;
  target: string;
  failed?: boolean;
  /** What the tool returned, as lines; the page shows "ok" for none and "<n> lines" otherwise. */
  lines?: number;
}

// One finished run of an agent: its divider, one tool group that took `seconds`, and the closing message.
function finishedRun(thread: string, start: number, steps: Step[], seconds: number, markdown: string, extra: Scripted[] = []): Scripted[] {
  const at0 = start * 60_000 + DAY;
  const tools = steps.flatMap((step, i): Scripted[] => [
    { after: 0, type: "tool", payload: { id: `${thread}-${i}`, verb: step.verb, target: step.target }, at: at0 + 1000 },
    { after: 0, type: "tool_result", payload: { id: `${thread}-${i}`, failed: step.failed === true, lines: step.lines ?? 0 }, at: at0 + 1000 + (seconds * 1000 * (i + 1)) / steps.length },
  ]);
  const ending: Scripted[] = [{ after: 0, type: "text", payload: { markdown }, at: at0 + 60_000 }, { after: 0, type: "waiting", payload: {}, at: at0 + 60_000 }];
  return [{ after: 0, type: "run", payload: { number: 1, station: thread, startedAt: at0 }, at: at0 }, ...tools, ...ending, ...extra];
}
const clock = (h: number, m: number) => h * 60 + m;
const merged = (pr: number, h: number, m: number): Scripted => ({ after: 0, type: "event", payload: { kind: "merged", station: "spec", pr }, at: at(h, m) });

const ISSUE: Step[] = [{ verb: "Read", target: "issue" }];
const SPEC_STEPS: Step[] = [...ISSUE, { verb: "Search", target: "src/", lines: 12 }, { verb: "Read", target: "src/store/index.ts", lines: 140 }];
// The prototype draws each seeded tool group's duration at random (8 to 28 s); the harness pins its Math.random to 0.5.
const SEEDED = 18;
const TRIAGE_STEPS: Step[] = [...ISSUE, { verb: "Search", target: "similar issues", lines: 3 }];
const PLAN_STEPS: Step[] = [{ verb: "Read", target: "spec.md" }, { verb: "Search", target: "src/services/", lines: 8 }, { verb: "Read", target: "src/services/invoice.ts", lines: 212 }];

/** The stored thread of each agent that has run, by `<work item>/<station>`; a thread may carry events due later. */
export const THREADS: Record<string, Scripted[]> = {
  "118/triage": finishedRun("triage", clock(9, 12), TRIAGE_STEPS, SEEDED, "This is a **feature**, medium size. It touches invoicing and the seats API. Next: **Spec**."),
  "118/spec": finishedRun("spec", clock(9, 20), SPEC_STEPS, SEEDED, "Spec written. Opened **PR #22**. It needs your approval; the factory merges it after you approve.", [merged(22, 10, 2)]),
  "118/plan": finishedRun("plan", clock(10, 20), PLAN_STEPS, SEEDED, "3 steps touching 4 files. Next: **Build**."),
  "118/build": finishedRun("build", clock(11, 30), [{ verb: "Create", target: "src/proration.ts" }, { verb: "Edit", target: "src/invoice.ts" }, { verb: "Run", target: "npm test" }, { verb: "Run", target: "open_pr" }], SEEDED, "Opened **PR #130** using 3 subagents. All tests pass. Next: **Review**."),
  // Review starts when the page does and follows the prototype's pacing: a tool group, then the result streaming in.
  "118/review": [
    { after: 0, type: "run", payload: { number: 1, station: "review" } },
    { after: 900, type: "tool", payload: { id: "r1", verb: "Read", target: "PR diff" } },
    { after: 1900, type: "tool_result", payload: { id: "r1", lines: 6 } },
    { after: 2250, type: "tool", payload: { id: "r2", verb: "Run", target: "npm test" } },
    { after: 3250, type: "tool_result", payload: { id: "r2", lines: 0 } },
    { after: 4750, type: "delta", payload: { text: REVIEW_VERDICT } },
    { after: 4760, type: "text", payload: { markdown: REVIEW_VERDICT } },
  ],
  "42/triage": finishedRun("triage", clock(13, 2), TRIAGE_STEPS, SEEDED, "A small **feature** in the canvas store. Next: **Spec**."),
  "42/spec": finishedRun("spec", clock(13, 5), SPEC_STEPS, 24, SPEC_QUESTIONS),
  "39/build": [
    { after: 0, type: "run", payload: { number: 1, station: "build", startedAt: at(11, 40) }, at: at(11, 40) },
    { after: 0, type: "tool", payload: { id: "b0", verb: "Create", target: "src/snap.ts" }, at: at(11, 40) + 1000 },
    { after: 0, type: "tool_result", payload: { id: "b0", lines: 61 }, at: at(11, 40) + 9000 },
    { after: 0, type: "tool", payload: { id: "b1", verb: "Edit", target: "src/frames.ts" }, at: at(11, 40) + 10_000 },
    { after: 0, type: "tool_result", payload: { id: "b1", lines: 14 }, at: at(11, 40) + 18_000 },
    { after: 0, type: "tool", payload: { id: "b2", verb: "Run", target: "npm test" }, at: at(11, 40) + 19_000 },
    { after: 0, type: "tool_result", payload: { id: "b2", failed: true, lines: 0 }, at: at(11, 40) + 27_000 },
    { after: 0, type: "text", payload: { markdown: "I stopped: 2 tests fail because snapping ignores rotated frames." }, at: at(12, 6) },
    { after: 0, type: "failed", payload: { reason: "npm test exited with code 1" }, at: at(12, 6) },
  ],
  // The codex Review spawn of #150 in the `spawns` scene.
  "150/review": [
    { after: 0, type: "run", payload: { number: 1, station: "review", startedAt: at(12, 34), provider: "codex", model: "gpt-5-codex" }, at: at(12, 34) },
    { after: 0, type: "text", payload: { markdown: "The rounding helper rounds once per line. No change needed." }, at: at(12, 40) },
    { after: 0, type: "waiting", payload: {}, at: at(12, 40) },
  ],
  "140/merge": [
    { after: 0, type: "run", payload: { number: 1, station: "merge", startedAt: at(10, 31) }, at: at(10, 31) },
    { after: 0, type: "text", payload: { markdown: "**PR #141** is approved by Review. I can merge once you approve it on GitHub." }, at: at(10, 31) },
    { after: 0, type: "waiting", payload: {}, at: at(10, 31) },
  ],
};

const MINUTE = 60_000;
/** The start of a run that began with the page: the snapshot stamps it with the moment the page started. */
const PAGE_START = 0;

/** One run of a station as the backend lists it; `minutes` is its length once it ended. */
interface Run {
  station: string;
  start: number;
  state: StationState;
  minutes?: number;
}

// The prototype's seeded run lengths by station.
const LENGTH: Record<string, number> = { triage: 4, spec: 18, spec_review: 3, plan: 12, build: 41, review: 14, fix: 9, merge: 1 };

const ran = (station: string, h: number, m: number, minutes = LENGTH[station]): Run => ({ station, start: at(h, m), state: "done", ...(minutes !== undefined && { minutes }) });
const running = (station: string): Run => ({ station, start: PAGE_START, state: "running" });
const waiting = (station: string, h: number, m: number): Run => ({ station, start: at(h, m), state: "waiting" });

let sessions = 0;
// What the backend sends for a work item that went through `runs` in order, each run a new agent with its own session:
// the latest agent of a station is its state.
function history(runs: Run[], failed?: string): Pick<WorkItem, "stations" | "agents"> {
  const stations: Record<string, StationView> = {};
  const counts = new Map<string, number>();
  const agents = runs.map((run): AgentView => {
    const n = (counts.get(run.station) ?? 0) + 1;
    counts.set(run.station, n);
    const state = run.station === failed ? "failed" : run.state;
    const chat = session(++sessions);
    stations[run.station] = { state, session: chat, runs: n, startedAt: run.start };
    return { station: run.station, number: n, session: chat, state, startedAt: run.start, ...(run.minutes !== undefined && { finishedAt: run.start + run.minutes * MINUTE }) };
  });
  return { stations, agents };
}

export const prUrl = (repo: string, n: number) => `https://github.com/${repo}/pull/${n}`;
const issueUrl = (repo: string, n: number) => `https://github.com/${repo}/issues/${n}`;
const pull = (repo: string, number: number, title: string, merged: boolean, spec = false): PullRequestLink => ({
  number,
  title,
  url: prUrl(repo, number),
  merged,
  spec,
  additions: (number * 37) % 400 + 12,
  deletions: (number * 11) % 90 + 3,
});
// Reviewers on the mock world's pull requests: the factory's two review agents, CodeRabbit, and a person.
type ReviewState = PullRequestReview["state"];
const reviewers = (states: [ReviewState, ReviewState, ReviewState, ReviewState], times: number[]): PullRequestReview[] => [
  { login: "schematicx-amberjack[bot]", name: "amberjack", kind: "agent", state: states[0], at: times[0] },
  { login: "schematicx-whitecap[bot]", name: "whitecap", kind: "agent", state: states[1], at: times[1] },
  { login: "coderabbitai[bot]", name: "CodeRabbit", kind: "app", state: states[2], at: times[2] },
  { login: "mkarlsson", name: "mkarlsson", kind: "person", state: states[3], at: times[3] },
];
// A spec PR: the spec review agent and a person approved it before it merged.
const specReviews = (): PullRequestReview[] => [
  { login: "schematicx-amberjack[bot]", name: "amberjack", kind: "agent", state: "approved" },
  { login: "mkarlsson", name: "mkarlsson", kind: "person", state: "approved" },
];
const withReviews = (pr: PullRequestLink, reviews: PullRequestReview[]): PullRequestLink => ({ ...pr, reviews });
const sub = (repo: string, number: number, title: string, done: boolean): SubIssueLink => ({ number, title, url: issueUrl(repo, number), done });

// The mock world numbers each work item on its floor by its issue number, so `#42` on floor core is `C-42`.
const issueLinks = (repo: string, number: number | undefined): WorkItemLink[] =>
  number === undefined ? [] : [{ tracker: "github", key: `${repo}#${number}`, url: issueUrl(repo, number) }];

const workItem = (patch: Partial<WorkItem> & Pick<WorkItem, "id" | "number" | "title" | "stations" | "agents">): WorkItem => ({
  ref: `C-${patch.number}`,
  links: issueLinks(patch.repo ?? SCHEMATICX, patch.number),
  repo: SCHEMATICX,
  route: ROUTE,
  currentStation: "triage",
  currentTitle: "Triage",
  status: "idle",
  since: at(9, 0),
  pullRequests: [],
  subIssues: [],
  ...patch,
});

// Who opened the issue and on which November day, as the design's source lines read; noon UTC keeps the day in any zone.
const openedBy = (login: string, day: number): Pick<WorkItem, "openedBy" | "openedAt"> => ({ openedBy: login, openedAt: Date.UTC(2026, 10, day, 12) });

const LAYOUT = "acme/layout-studio";
const SCHEMATICX = "example-org/schematicx";
const IDS = { triage: "triage", spec: "spec", specReview: "spec_review", plan: "plan", build: "build", review: "review", fix: "fix", merge: "merge" };

const runs118 = [ran(IDS.triage, 9, 12), ran(IDS.spec, 9, 20), ran(IDS.specReview, 10, 3), ran(IDS.plan, 10, 20), ran(IDS.build, 11, 30), running(IDS.review)];
const runs140 = [ran(IDS.triage, 8, 10), ran(IDS.spec, 8, 20), ran(IDS.specReview, 9, 0), ran(IDS.plan, 9, 10), ran(IDS.build, 9, 40), ran(IDS.review, 10, 30)];

const TITLE_42 = "Save canvas layout per project";
const TITLE_140 = "Export invoices as CSV";

const workItem42 = (specPr?: number): WorkItem =>
  workItem({
    id: "42", number: 42, title: TITLE_42, repo: LAYOUT, currentStation: "spec", currentTitle: "Spec", open: "spec", status: "needs-input", waitingOn: specPr === undefined ? "person" : "github", since: waitingFor(2), ...openedBy("lnguyen", 12),
    ...(specPr === undefined ? {} : { waitingPr: specPr, pullRequests: [pull(LAYOUT, specPr, `Spec: ${TITLE_42}`, false, true)] }),
    ...history([ran(IDS.triage, 13, 2), waiting(IDS.spec, 13, 5)]),
  });

// The prototype's #140 at the Merge wait, or in the shapes the scenes give it.
const workItem140 = (shape: "waiting" | "done" | "long"): WorkItem => {
  const extra = shape === "long" ? [ran(IDS.fix, 10, 45), ran(IDS.review, 10, 56)] : [];
  const merge = shape === "done" ? ran(IDS.merge, 10, 31) : waiting(IDS.merge, 10, 31);
  const finished = shape === "done";
  return workItem({
    id: "140", number: 140, title: TITLE_140, since: waitingFor(14), currentStation: "merge", currentTitle: finished ? "Done" : "Merge", open: "merge", status: finished ? "done" : "needs-input", ...openedBy("mkarlsson", 10),
    ...(finished ? { pr: 141 } : { waitingOn: "github" as const, waitingPr: 141 }),
    ...history([...runs140, ...extra, merge]),
    pullRequests: [withReviews(pull(SCHEMATICX, 141, TITLE_140, finished), reviewers(["approved", "approved", "approved", finished ? "approved" : "requested"], [at(10, 14), at(10, 18), at(10, 25), finished ? at(10, 31) : at(10, 10)])), withReviews(pull(SCHEMATICX, 18, `Spec: ${TITLE_140}`, true, true), specReviews())],
  });
};

// A work item that went through every station and merged its code PR; `from` is its start hour, negative for the day before.
const mergedWorkItem = (number: number, title: string, codePr: number, specPr: number, from: number, minute: number): WorkItem => {
  const start = (offset: number) => [from + Math.floor((minute + offset) / 60), (minute + offset) % 60] as const;
  return workItem({
    id: String(number), number, title, currentStation: "merge", currentTitle: "Done", open: "merge", status: "done", pr: codePr,
    ...history([
      ran(IDS.triage, ...start(0)), ran(IDS.spec, ...start(8)), ran(IDS.specReview, ...start(40)), ran(IDS.plan, ...start(48)),
      ran(IDS.build, ...start(63)), ran(IDS.review, ...start(98)), ran(IDS.merge, ...start(110)),
    ]),
    pullRequests: [withReviews(pull(SCHEMATICX, codePr, title, true), reviewers(["approved", "approved", "approved", "approved"], [start(100), start(101), start(104), start(109)].map(([h, m]) => at(h, m)))), withReviews(pull(SCHEMATICX, specPr, `Spec: ${title}`, true, true), specReviews())],
  });
};

export const WORK_ITEMS: WorkItem[] = [
  workItem42(),
  workItem140("waiting"),
  workItem({
    id: "39", number: 39, title: "Snap guides between frames", repo: LAYOUT, currentStation: "build", currentTitle: "Build", open: "build", status: "failed", since: waitingFor(8), failReason: "npm test exited with code 1", failedAt: at(12, 6), ...openedBy("jdoe", 13),
    ...history([ran(IDS.triage, 10, 1), ran(IDS.spec, 10, 10), ran(IDS.specReview, 11, 2), ran(IDS.plan, 11, 20), ran(IDS.build, 11, 40, 26)], IDS.build),
  }),
  workItem({
    id: "118", number: 118, title: "Prorate seat changes mid-cycle", repo: "acme/web", currentStation: "review", currentTitle: "Review", open: "review", status: "running", ...openedBy("mkarlsson", 3), ...history(runs118),
    pullRequests: [withReviews(pull(SCHEMATICX, 130, "Prorate seat changes mid-cycle", false), reviewers(["approved", "commented", "requested", "requested"], [at(11, 52), at(12, 1), at(11, 48), at(11, 48)])), withReviews(pull(SCHEMATICX, 22, "Spec: Prorate seat changes mid-cycle", true, true), specReviews())],
    subIssues: [sub(SCHEMATICX, 131, "Round credits in one place", false), sub(SCHEMATICX, 133, "Backfill prorated invoices", false), sub(SCHEMATICX, 134, "Show proration on the billing page", false), sub(SCHEMATICX, 132, "Docs for proration", true)],
  }),
  workItem({
    id: "135", number: 135, title: "Team invites by link", currentStation: "plan", currentTitle: "Plan", open: "plan", status: "running", ...openedBy("apopescu", 11),
    ...history([ran(IDS.triage, 12, 40), ran(IDS.spec, 12, 50), ran(IDS.specReview, 13, 20), running(IDS.plan)]),
    pullRequests: [withReviews(pull(SCHEMATICX, 24, "Spec: Team invites by link", true, true), specReviews())],
  }),
  { ...mergedWorkItem(127, "Webhook retries with backoff", 129, 16, 7, 2), ...openedBy("jdoe", 6) },
  { ...mergedWorkItem(121, "Dark mode for code blocks", 123, 12, -17, 2), ...openedBy("lnguyen", 2) },
];

// Work items of the two statuses the prototype never shows at once, to see every dot colour, and one a station started.
const IDLE_AND_DONE: WorkItem[] = [
  workItem({ id: "7", number: 7, title: "Rename the billing tab", repo: "acme/billing-api", currentStation: "triage", currentTitle: "Triage", status: "idle", ...history([ran(IDS.triage, 9, 0)]) }),
  workItem({ id: "5", number: 5, title: "Fix the invoice footer", repo: "acme/billing-api", currentStation: "merge", currentTitle: "Done", open: "merge", status: "done", ...history([ran(IDS.triage, 9, 0), ran(IDS.merge, 9, 10)]) }),
  workItem({ id: "9", number: 9, title: "Add tests for GuardedMerge", repo: "acme/billing-api", currentStation: "triage", currentTitle: "Triage", status: "idle", startedBy: "Test gaps", ...openedBy("jdoe", 5), ...history([ran(IDS.triage, 9, 30)]) }),
];

// Two work items held at the entry station by open blockers; only the `held` scene shows them.
const HELD: WorkItem[] = [
  workItem({ id: "61", number: 61, title: "Show seat usage per team", status: "held", blockers: [12], ...history([]) }),
  workItem({ id: "62", number: 62, title: "Bill seats per team", status: "held", blockers: [12, 14], ...history([]) }),
];

// A work item whose issue was closed on GitHub as not planned while its Build run had failed; only the `closed` scene shows it.
const CLOSED: WorkItem = workItem({
  id: "64", number: 64, title: "Import seats from a spreadsheet", currentStation: "build", currentTitle: "Build", open: "build", status: "closed",
  closedReason: "not_planned", closedAt: at(13, 30), since: at(12, 50), failReason: "npm test exited with code 1", failedAt: at(12, 50),
  ...history([ran(IDS.triage, 12, 0), ran(IDS.build, 12, 10, 40)], IDS.build),
});

// A variation of the world that the prototype reaches only by simulation; each but `held-running`, `run-started` and
// `spawns` has a pixel-diff state. The three `spawns-*` scenes vary minimal's #12, `empty` empties every floor,
// `one-floor` lists only core, the others core.
export type Scene =
  | "every" | "spec-pr" | "done" | "between" | "long" | "prs-only" | "overview" | "held" | "held-running" | "closed" | "layout" | "layout-moved" | "agents" | "run-started" | "spawns"
  | "spawns-running" | "spawns-queued" | "spawns-back" | "empty" | "go-floors" | "one-floor";
export const SCENES: readonly Scene[] = [
  "every", "spec-pr", "done", "between", "long", "prs-only", "overview", "held", "held-running", "closed", "layout", "layout-moved", "agents", "run-started", "spawns",
  "spawns-running", "spawns-queued", "spawns-back", "empty", "go-floors", "one-floor",
];

// The five open work items of design 04: #42, #140, #39, #118 and #135.
const OVERVIEW_OPEN = ["42", "140", "39", "118", "135"];

const replace = (workItems: WorkItem[], next: WorkItem) => workItems.map((t) => (t.id === next.id ? next : t));

const DESIGN_DIFFS: Record<number, readonly [number, number]> = { 141: [214, 38], 130: [214, 38], 22: [96, 0], 18: [96, 0] };
const asDesigned = (t: WorkItem, since: number): WorkItem => ({
  ...t,
  since,
  pullRequests: t.pullRequests.map((pr) => {
    const diff = DESIGN_DIFFS[pr.number];
    return diff ? { ...pr, additions: diff[0], deletions: diff[1] } : pr;
  }),
});

function withScene(workItems: WorkItem[], scene: Scene): WorkItem[] {
  switch (scene) {
    case "every":
      return [...workItems, ...IDLE_AND_DONE];
    case "spec-pr":
      return replace(workItems, workItem42(150));
    case "done":
      return replace(workItems, workItem140("done"));
    case "long":
      return replace(workItems, workItem140("long"));
    // Only the PRs of #140 and #118, the four the 03 design lists, with ref-0029's diffs and ages (#118 now, #140 8m).
    case "prs-only":
      return workItems.map((t) => (t.id === "140" ? asDesigned(t, waitingFor(8)) : t.id === "118" ? asDesigned(t, CLOCK) : { ...t, pullRequests: [] }));
    case "held":
      return [...workItems, ...HELD];
    // Listed before the held two, so the floor page's first chips include the running one.
    case "held-running":
      return [...workItems, RUNNING_AT_TRIAGE, ...HELD];
    case "closed":
      return [...workItems, CLOSED];
    case "run-started":
      return [...workItems, RUN_STARTED];
    case "spawns":
      return [...workItems, SPAWNS_150];
    case "agents":
      return replace(workItems, AGENTS_118);
    case "layout":
    case "layout-moved":
    case "spawns-running":
    case "spawns-queued":
    case "spawns-back":
    case "go-floors":
    case "one-floor":
      return workItems;
    case "overview":
      return workItems.filter((t) => OVERVIEW_OPEN.includes(t.id));
    case "empty":
      return [];
    case "between":
      return replace(workItems, workItem({ ...workItems.find((t) => t.id === "135")!, status: "idle", ...history([ran(IDS.triage, 12, 40), ran(IDS.spec, 12, 50), ran(IDS.specReview, 13, 20), ran(IDS.plan, 14, 0)]) }));
  }
}

// A run that began with the page starts when the page did.
const startedWith = (t: WorkItem, pageStart: number): WorkItem => ({
  ...t,
  stations: Object.fromEntries(Object.entries(t.stations).map(([name, s]) => [name, s.startedAt === PAGE_START ? { ...s, startedAt: pageStart } : s])),
  agents: t.agents.map((a) => (a.startedAt === PAGE_START ? { ...a, startedAt: pageStart } : a)),
});

// The factories the engine lists, ordered by key as `GET /api/factories` does; `factoriesOf` swaps in Go's for `go-floors`.
export const FACTORIES: Factory[] = [
  { key: "bugs", name: "bugs", letter: "B", color: "oklch(0.66 0.15 30)" },
  { key: "core", name: "core", letter: "C", color: "oklch(0.68 0.12 230)" },
  { key: "minimal", name: "minimal", letter: "M", color: "oklch(0.66 0.08 160)" },
];

// The minimal chain of design 05, used by `minimal` and `bugs`.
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

const MINIMAL_ROUTE = MINIMAL_STATIONS.map((s) => s.name);

const small = (number: number, title: string, station: string, patch: Partial<WorkItem> & Pick<WorkItem, "stations" | "agents">): WorkItem =>
  workItem({
    id: String(number), number, title, route: MINIMAL_ROUTE, currentStation: station, currentTitle: station === "done" ? "Done" : MINIMAL_STATIONS.find((s) => s.name === station)!.title, ...patch,
  });
const smallDone = (number: number, title: string, pr: number, additions: number, deletions: number, runs: Run[]): WorkItem =>
  small(number, title, "merge", {
    open: "merge", status: "done", pr, currentTitle: "Done", ...history(runs),
    pullRequests: [{ ...pull(SCHEMATICX, pr, title, true), additions, deletions }],
  });
const underway = (station: string, h: number, m: number): Run => ({ station, start: at(h, m), state: "running" });

const onFloor = (letter: string) => (t: WorkItem): WorkItem => ({ ...t, ref: `${letter}-${t.number}` });

const MINIMAL_WORK_ITEMS: WorkItem[] = [
  small(12, "Trim noisy log lines", "build", { open: "build", status: "running", ...history([ran("triage", 10, 2, 4), underway("build", 10, 8)]) }),
  small(14, "Retry flaky uploads", "triage", { open: "triage", status: "running", ...history([underway("triage", 11, 20)]) }),
  smallDone(9, "Split the largest test files, styles.css and CLAUDE.md so agents read less context per change", 10, 12, 4, [ran("triage", 8, 0, 3), ran("build", 8, 5, 22), ran("review", 8, 30, 9), ran("merge", 8, 41, 1)]),
].map(onFloor("M"));

const BUGS_WORK_ITEMS: WorkItem[] = [
  small(57, "Crash when a ticket title is empty", "merge", {
    open: "merge", status: "needs-input", since: waitingFor(5), waitingOn: "person", waitingPr: 58,
    ...history([ran("triage", 9, 40, 2), ran("build", 9, 45, 18), ran("review", 10, 5, 6), waiting("merge", 10, 12)]),
    pullRequests: [{ ...pull(SCHEMATICX, 58, "Crash when a ticket title is empty", false), additions: 9, deletions: 2 }],
  }),
  small(55, "Wrong count after archiving", "build", { open: "build", status: "running", ...history([ran("triage", 11, 2, 3), underway("build", 11, 6)]) }),
  smallDone(51, "Fix the sort order of done tickets on the floor page, the Work items list and search results, which put the oldest merged ticket first after a page reload", 52, 31, 12, [ran("triage", 7, 30, 2), ran("build", 7, 34, 15), ran("review", 7, 51, 5), ran("merge", 7, 57, 1)]),
].map(onFloor("B"));

// Only the `held-running` scene shows it; defined last so the session numbers of the work items above do not shift.
const RUNNING_AT_TRIAGE: WorkItem = workItem({
  id: "66", number: 66, title: "Group seats by cost centre", open: "triage", status: "running", ...history([underway(IDS.triage, 13, 40)]),
});

// A work item a person started on the page, with no issue; only the `run-started` scene shows it.
const RUN_STARTED: WorkItem = workItem({
  id: "70", ref: "C-70", title: "Tidy the billing settings copy", open: "triage", status: "running", ...openedBy("jdoe", 2), ...history([underway(IDS.triage, 13, 50)]),
});

// #118 as design 0032 draws it, Review twice with a Fix between; only the `agents` scene shows it, and it is defined
// after the others so their session numbers do not shift.
const AGENTS_118: WorkItem = {
  ...WORK_ITEMS.find((t) => t.id === "118")!,
  ...history([...runs118.slice(0, -1), ran(IDS.review, 12, 11), ran(IDS.fix, 12, 25, 25), underway(IDS.review, 12, 50)]),
};

// Build with agents out, as design 0032 draws its spawns but at stations not titled Implementer: a Review spawn that
// returned, a running and a queued Fix spawn. Only the `spawns` scene shows it; defined last so sessions do not shift.
const SPAWNS_150: WorkItem = (() => {
  const own = history([ran(IDS.triage, 12, 0), ran(IDS.plan, 12, 10), underway(IDS.build, 12, 30)]);
  const parent = { station: IDS.build, number: 1 };
  const spawn = (station: string, number: number, m: number, state: AgentState, title: string, minutes?: number): AgentView => ({
    station, number, session: session(++sessions), state, startedAt: at(12, m), parent, title, ...(minutes !== undefined && { finishedAt: at(12, m) + minutes * MINUTE }),
  });
  return workItem({
    id: "150", number: 150, title: "Split the invoice service", currentStation: IDS.build, currentTitle: "Build", open: IDS.build, status: "running", ...openedBy("jdoe", 14),
    stations: own.stations,
    agents: [
      ...own.agents,
      { ...spawn(IDS.review, 1, 34, "done", "Check the rounding helper", 6), provider: "codex" },
      spawn(IDS.fix, 1, 41, "running", "Round credits in one place"),
      spawn(IDS.fix, 2, 42, "queued", "Drop debug lines from the uploader"),
    ],
    waitingOnSpawns: [IDS.fix, IDS.fix],
  });
})();

// Minimal's #12 with Build's spawns out, as design 0032 draws #12 but at Review, since minimal has no Implementer: two
// running, one queued, and one back with one running. Only the `spawns-*` scenes show them; defined last for sessions.
const SPAWNING_12: Partial<Record<Scene, WorkItem>> = (() => {
  const base = MINIMAL_WORK_ITEMS.find((t) => t.id === "12")!;
  const parent = { station: "build", number: 1 };
  const spawn = (number: number, m: number, state: AgentState, title: string, minutes?: number): AgentView => ({
    station: "review", number, session: session(++sessions), state, startedAt: at(10, m), parent, title, ...(minutes !== undefined && { finishedAt: at(10, m) + minutes * MINUTE }),
  });
  const spawning = (spawns: AgentView[]): WorkItem => ({
    ...base,
    agents: [...base.agents, ...spawns],
    waitingOnSpawns: spawns.filter((a) => a.state !== "done" && a.state !== "failed").map((a) => a.station),
  });
  return {
    "spawns-running": spawning([spawn(1, 10, "running", "Drop debug lines from the uploader"), spawn(2, 11, "running", "Quiet the retry logger")]),
    "spawns-queued": spawning([spawn(1, 20, "queued", "Trim the request log")]),
    "spawns-back": spawning([
      spawn(1, 10, "done", "Drop debug lines from the uploader", 6),
      spawn(2, 11, "failed", "Quiet the retry logger", 9),
      spawn(3, 20, "running", "Trim the request log"),
    ]),
  };
})();

const withMinimalScene = (workItems: WorkItem[], scene: Scene): WorkItem[] => {
  const next = SPAWNING_12[scene];
  return next === undefined ? workItems : replace(workItems, next);
};

const handoff = (fromStation: string, h: number, m: number, summary: string, outcome: string | null, earlier: string[]): Scripted => ({
  after: 0, type: "handoff", payload: { fromStation, at: at(h, m), summary, outcome, earlier }, at: at(h, m),
});
const said = (station: string, h: number, m: number, markdown: string): Scripted[] => [
  { after: 0, type: "run", payload: { number: 1, station, startedAt: at(h, m) }, at: at(h, m) },
  { after: 0, type: "text", payload: { markdown }, at: at(h, m) + 60_000 },
  { after: 0, type: "waiting", payload: {}, at: at(h, m) + 60_000 },
];

// The threads of #118's agents in the `agents` scene, by `<work item>/<station>/<agent>`, each opening with its handoff
// in the words design 0032 draws; the others fall back to THREADS.
const AGENT_THREADS: Record<string, Scripted[]> = {
  "118/review/1": [
    handoff(IDS.build, 12, 11, "Built it on one branch and opened the pull request. The work item is yours now.", null, []),
    ...said(IDS.review, 12, 11, "Asked for two changes: round credits in one place, and drop the unused migration."),
  ],
  "118/fix/1": [
    handoff(IDS.review, 12, 25, "Asked for two changes: round credits in one place, and drop the unused migration.", "changes", ["Build (1): PR #130 opened", "Review (1): asked for 2 changes"]),
    ...said(IDS.fix, 12, 25, "Made both changes and pushed them."),
  ],
  "118/review/2": [
    handoff(IDS.fix, 12, 50, "Made both changes and pushed them. The work item is yours now.", null, []),
    { after: 0, type: "run", payload: { number: 1, station: IDS.review, startedAt: at(12, 50) }, at: at(12, 50) },
  ],
};

/** The stored thread of agent `agent` of `station` on a work item; a scene without its own thread uses THREADS. */
export function threadScript(scenes: readonly Scene[], workItem: string, station: string, agent: number | null): Scripted[] {
  const own = scenes.includes("agents") && agent !== null ? AGENT_THREADS[`${workItem}/${station}/${agent}`] : undefined;
  return own ?? THREADS[`${workItem}/${station}`] ?? [];
}

export class UnknownFactoryError extends Error {
  constructor(key: string) {
    super(`no factory '${key}' in the definition (known: ${FACTORIES.map((f) => f.key).join(", ")})`);
  }
}

/**
 * The snapshot of one factory; `scenes` vary `core`, and the `spawns-*` ones `minimal`. An unknown key throws, as the
 * engine answers 404.
 */
export function snapshot(scenes: readonly Scene[], pageStart: number, factory = "core"): Snapshot {
  if (scenes.includes("go-floors")) {
    const floor = GO_FLOORS[factory];
    if (floor === undefined) throw new UnknownFactoryError(factory);
    return scenes.includes("empty") ? { ...floor, workItems: [] } : floor;
  }
  if (!FACTORIES.some((f) => f.key === factory)) throw new UnknownFactoryError(factory);
  if (factory === "core") {
    const workItems = scenes.reduce((acc, scene) => withScene(acc, scene), WORK_ITEMS).map((t) => startedWith(t, pageStart));
    return { stations: STATIONS, edges: EDGES, final: FINAL, workItems };
  }
  const listed = factory === "bugs" ? BUGS_WORK_ITEMS : scenes.reduce(withMinimalScene, MINIMAL_WORK_ITEMS);
  const workItems = (scenes.includes("empty") ? [] : listed).map((t) => startedWith(t, pageStart));
  return { stations: MINIMAL_STATIONS, edges: MINIMAL_EDGES, final: FINAL, workItems };
}

/** The factories `GET /api/factories` lists in a world varied by `scenes`. */
export function factoriesOf(scenes: readonly Scene[]): Factory[] {
  if (scenes.includes("go-floors")) return GO_FACTORIES;
  return scenes.includes("one-floor") ? FACTORIES.filter((f) => f.key === "core") : FACTORIES;
}

/** The fields of `POST /api/factories/{key}/work-items`. */
export interface StartRequest {
  station: string;
  title: string;
  description: string;
  repo?: string;
}

/**
 * Work items started with Run on the fixture page, by factory: the fetcher adds them and the stream sends them with the
 * factory's snapshot. Each has no issue and waits at its manual station for its first run.
 */
export class StartedWorkItems {
  private byFactory = new Map<string, WorkItem[]>();
  private listeners = new Set<(factory: string) => void>();
  private count = 0;

  /** The new work item's id, or the engine's refusal message. */
  start(factory: string, request: StartRequest, repo: string, at: number): { id: string } | { refused: string } {
    const stations = snapshot([], at, factory).stations;
    const manual = stations.filter(startsManually);
    const entry = manual.find((s) => s.name === request.station);
    if (entry === undefined) {
      const named = manual.map((s) => s.name).join(", ") || "none";
      return { refused: `'${request.station}' of '${factory}' has no manual trigger; the stations with manual are ${named}` };
    }
    if (request.title.trim() === "") return { refused: "the title is blank" };
    const floorNumber = Math.max(0, ...snapshot([], at, factory).workItems.map((t) => t.number ?? 0)) + this.of(factory).length + 1;
    const item: WorkItem = {
      id: `started-${++this.count}`, ref: `${FACTORIES.find((f) => f.key === factory)!.letter}-${floorNumber}`, links: [], title: request.title.trim(), repo: request.repo ?? repo, route: stations.map((s) => s.name),
      currentStation: entry.name, currentTitle: entry.title, status: "idle", since: at, stations: {}, agents: [], pullRequests: [], subIssues: [],
      openedBy: "example-org", openedAt: at,
    };
    this.byFactory.set(factory, [...this.of(factory), item]);
    this.listeners.forEach((listener) => listener(factory));
    return { id: item.id };
  }

  of(factory: string): WorkItem[] {
    return this.byFactory.get(factory) ?? [];
  }

  /** Calls `listener` with the factory each time a work item starts; returns the unsubscribe. */
  subscribe(listener: (factory: string) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }
}

/** Which of a thread's events are due `elapsed` ms after the page started, and which later. */
export function split(script: Scripted[], elapsed: number): { due: Scripted[]; later: Scripted[] } {
  return { due: script.filter((e) => e.after <= elapsed), later: script.filter((e) => e.after > elapsed) };
}

/** The scripted entry as the wire sends it: a stored event gets its seq, a delta has none. */
export function wire(event: Scripted, seq: number, startedAt: number): ChatEvent | { text: unknown } {
  const stamp = event.at ?? startedAt + event.after;
  if (event.type === "delta") return { text: event.payload.text };
  const payload = event.type === "run" && event.payload.startedAt === undefined ? { ...event.payload, startedAt: stamp } : event.payload;
  return { seq, type: event.type, payload, at: stamp };
}
