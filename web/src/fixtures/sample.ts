// Fixed sample data for every route. No clock, no random values: times and durations are strings.
import type { AgentSummary, ChatEntry, ToolCall, WorkItemDetail, WorkItemSummary } from '../data/types';
import { parseStation } from '../lib/stationText';
import type { EditProblemWire, FactoryLayout, FactoryStationsResponse, FactoryWire, MapEdgeWire, MapStationWire, StationFileWire } from '../types';

export const REPOSITORIES = ['acme/layout-studio', 'acme/billing'];
export const FACTORY_LABEL = 'factory:minimal';
export const TRIGGER_LABEL = 'ready';

/** Newest first. */
export const WORK_ITEMS: WorkItemSummary[] = [
  { id: 'w-14', factory: 'full', issue: 63, title: 'Export fails for invoices over 1,000 lines', repo: 'acme/billing', station: 'Triage', status: 'running', elapsed: '1m 05s', started: '3 Dec 14:31', startedAt: '2026-12-03T14:31:00Z' },
  { id: 'w-13', factory: 'full', issue: 142, title: 'Snap guides between frames', repo: 'acme/layout-studio', station: 'Build', status: 'running', elapsed: '4m 12s', started: '3 Dec 14:20', startedAt: '2026-12-03T14:20:00Z' },
  { id: 'w-12', factory: 'minimal', issue: 138, title: 'Document the new grid settings', repo: 'acme/layout-studio', station: 'Docs', status: 'done', started: '3 Dec 13:02', startedAt: '2026-12-03T13:02:00Z' },
  { id: 'w-11', factory: 'full', issue: 57, title: 'Prorate seat changes mid-cycle', repo: 'acme/billing', station: 'Build', status: 'failed', started: '3 Dec 11:47', startedAt: '2026-12-03T11:47:00Z' },
  { id: 'w-10', factory: 'full', issue: 131, title: 'Sort archived projects by date', repo: 'acme/layout-studio', station: 'Triage', status: 'done', started: '3 Dec 10:15', startedAt: '2026-12-03T10:15:00Z' },
  { id: 'w-9', factory: 'minimal', issue: 52, title: 'Add a CSV export to the invoice list', repo: 'acme/billing', station: 'Build', status: 'done', started: '2 Dec 17:40', startedAt: '2026-12-02T17:40:00Z' },
  { id: 'w-8', factory: 'full', issue: 127, title: 'Fix the typo in the onboarding guide', repo: 'acme/layout-studio', station: 'Docs', status: 'done', started: '2 Dec 16:05', startedAt: '2026-12-02T16:05:00Z' },
  { id: 'w-7', factory: 'full', issue: 119, title: 'Retry flaky uploads', repo: 'acme/layout-studio', station: 'Build', status: 'failed', started: '2 Dec 09:30', startedAt: '2026-12-02T09:30:00Z' },
];

/** The pull requests GET /api/work-items answers for list items, by id; `waiting` marks one held for its merge. */
export const LIST_PULL_REQUESTS: Record<string, { number: number; url: string; waiting?: boolean; merged?: boolean }> = {
  'w-12': { number: 139, url: 'https://github.com/acme/layout-studio/pull/139' },
  'w-10': { number: 133, url: 'https://github.com/acme/layout-studio/pull/133', merged: true },
  'w-9': { number: 58, url: 'https://github.com/acme/billing/pull/58', waiting: true },
};

export const GITHUB_ERROR = { tool: 'gh', fix: 'gh auth login' };

export const JIRA_ERROR = {
  tool: 'JIRA_AUTHORIZATION',
  fix: "set JIRA_AUTHORIZATION in the gateway's environment to a valid Jira access and restart the gateway",
};

/** What each work item held at a wait station waits for on GitHub, by id; the design shows none. */
export const GITHUB_WAITS: Record<string, { waitingFor: 'pr_merged' | 'person_approval' | 'person_reply'; waitingPr: number }> = {};

const tool = (name: string, arg: string, detail: string, state: ToolCall['state'] = 'ok'): ToolCall => ({ name, arg, detail, state });

const RUNNING: WorkItemDetail = {
  ...WORK_ITEMS[1]!,
  startTime: '14:20',
  issueLabel: 'ready',
  banner: { title: 'Build is running', body: 'Started at 14:20, running for 4m 12s. Open its chat to follow along.' },
  duration: '4m 12s · now',
  agents: [{ station: 'Build', number: 1, status: 'running', startTime: '14:20', duration: '4m 12s · now' }],
  chat: [
    { kind: 'issue', label: 'Issue #142 · labelled ready · 14:20', title: 'Snap guides between frames',
      body: 'When I drag a frame near another frame, it should snap to that frame’s edges and centre, like other design tools do.\n\n• Show a thin line while a frame is snapping\n• Holding Alt drags without snapping\n• Snap within about 6 px' },
    { kind: 'message', text: 'I’ll read how dragging works in the canvas first, then add the snapping maths with tests.' },
    { kind: 'tools', tools: [tool('Read', 'src/canvas/drag.ts', '212 lines'), tool('Read', 'src/canvas/frame.ts', '148 lines'), tool('Grep', '"onDragMove" src/', '4 matches')] },
    { kind: 'message', text: 'Dragging updates the frame’s position in drag.ts on every pointer move. I’ll add a snap step there that compares the frame’s edges and centre with frames nearby, within 6 px.' },
    { kind: 'tools', tools: [tool('Write', 'src/canvas/snap.ts', '+84'), tool('Edit', 'src/canvas/drag.ts', '+12 −3'), tool('Write', 'src/canvas/snap.test.ts', '+61'), tool('Bash', 'npm test -- snap', 'running', 'running')] },
    { kind: 'thinking' },
  ],
};

const DONE: WorkItemDetail = {
  ...WORK_ITEMS[2]!,
  startTime: '13:02',
  issueLabel: 'ready',
  banner: { title: 'Docs finished', body: 'Done at 13:09 after 6m 40s. Its summary is the last message in its chat.' },
  duration: '6m 40s',
  agents: [{ station: 'Docs', number: 1, status: 'done', startTime: '13:02', endTime: '13:09', duration: '6m 40s', short: 'documented the grid' }],
  chat: [
    { kind: 'issue', label: 'Issue #138 · labelled ready · 13:02', title: 'Document the new grid settings',
      body: 'The grid settings shipped last week (column count, gutter, snap to grid) have no docs page yet. Add one and link it from the docs index.' },
    { kind: 'message', text: 'I’ll find the grid settings in the code to document what each one does.' },
    { kind: 'tools', tools: [tool('Grep', '"gridColumns|gutter|snapToGrid" src/', '9 matches'), tool('Read', 'src/settings/grid.ts', '96 lines'), tool('Read', 'docs/index.md', '41 lines')] },
    { kind: 'tools', tools: [tool('Write', 'docs/grid.md', '+58'), tool('Edit', 'docs/index.md', '+1')] },
    { kind: 'message', text: 'Added docs/grid.md. It covers column count (1–24), gutter (in px) and snap to grid, with the defaults and one example layout. The docs index links to it under Canvas.' },
    { kind: 'done', label: 'Done · 13:09', text: 'Ran for 6m 40s. Changed 2 files on its own branch.' },
  ],
};

const FAILED: WorkItemDetail = {
  ...WORK_ITEMS[3]!,
  startTime: '11:47',
  issueLabel: 'ready',
  banner: { title: 'Build failed', body: 'Stopped at the 30-minute time limit at 12:17, while tests were running.' },
  duration: '30m 00s',
  agents: [{ station: 'Build', number: 1, status: 'failed', startTime: '11:47', endTime: '12:17', duration: '30m 00s' }],
  chat: [
    { kind: 'issue', label: 'Issue #57 · labelled ready · 11:47', title: 'Prorate seat changes mid-cycle',
      body: 'Customers who add or remove seats mid-cycle are charged the full amount at the next renewal. Charge or credit the difference for the days left in the cycle instead.\n\nCover upgrades and downgrades with tests.' },
    { kind: 'message', text: 'I’ll start from the invoice code to see where seat changes are billed today.' },
    { kind: 'tools', tools: [tool('Read', 'billing/invoice.go', '318 lines'), tool('Read', 'billing/seats.go', '124 lines')] },
    { kind: 'message', text: 'Seat changes are billed at the next renewal. I’ll add a proration step that works out the days left and writes a credit or charge line.' },
    { kind: 'tools', tools: [tool('Edit', 'billing/seats.go', '+57 −8'), tool('Write', 'billing/proration_test.go', '+142'), tool('Bash', 'go test ./billing/...', '2 failed', 'failed')] },
    { kind: 'message', text: 'Two tests fail on downgrades in the last day of the cycle; the credit rounds to 0. I’ll round per day instead of per cycle.' },
    { kind: 'tools', tools: [tool('Edit', 'billing/proration.go', '+9 −4'), tool('Bash', 'go test ./billing/...', 'stopped', 'failed')] },
    { kind: 'failed', label: 'Failed · 12:17', text: 'Stopped at the 30-minute time limit while tests were running.' },
  ],
};

// A long run (40 entries) to show how long output reads.
const LONG_NOTES = [
  'The old renderer builds HTML by string concatenation in render/invoice.go.', 'The template engine is already used for emails, so I’ll reuse its loader.',
  'Totals and tax are computed inside the renderer; I’ll move them out so the template only formats.', 'Currency formatting differs for JPY (no decimals); keeping the existing helper.',
  'The PDF step reads the HTML from disk; it can take the rendered string directly.', 'Golden files will catch layout changes; regenerating them for the new output.',
  'Two golden files differ by whitespace only; normalising whitespace in the comparison.', 'Line items with discounts render an extra row; matching the old layout.',
  'All render tests pass. Running the full billing suite next.', 'One test in the PDF package expects the old file path; updating it.',
  'Full suite passes. Checking the invoice preview page uses the new path too.', 'The preview page calls the old function name; switching it over.',
  'Cleaning up: removing the unused string builder helpers.', 'Running gofmt and the linter on the changed files.',
];
const LONG_FILES = ['templates/invoice.html', 'render/engine.go', 'render/invoice.go', 'render/lines.go', 'render/totals.go', 'render/tax.go', 'render/currency.go', 'render/pdf.go', 'render/invoice_test.go', 'render/golden/basic.html'];

const LONG: WorkItemDetail = {
  id: 'w-6', factory: 'full', issue: 61, title: 'Move invoice rendering to the new template engine', repo: 'acme/billing', station: 'Build', status: 'running', elapsed: '26m 30s', started: '3 Dec 09:05', startedAt: '2026-12-03T09:05:00Z',
  startTime: '09:05',
  issueLabel: 'ready',
  banner: { title: 'Build is running', body: 'Started at 09:05, running for 26m 30s. Open its chat to follow along.' },
  duration: '26m 30s · now',
  agents: [{ station: 'Build', number: 1, status: 'running', startTime: '09:05', duration: '26m 30s · now' }],
  chat: [
    { kind: 'issue', label: 'Issue #61 · labelled ready · 09:05', title: 'Move invoice rendering to the new template engine',
      body: 'Invoices are still rendered by hand-built HTML. Render them with the template engine the emails use, and keep the output identical.' },
    ...LONG_NOTES.flatMap((text, i) => [
      { kind: 'message' as const, text },
      { kind: 'tools' as const, tools: [
        tool(i % 3 === 0 ? 'Read' : 'Edit', LONG_FILES[i % LONG_FILES.length]!, i % 3 === 0 ? `${120 + i * 7} lines` : `+${6 + i * 3} −${(i % 4) + 1}`),
        tool(i % 2 ? 'Bash' : 'Grep', i % 2 ? 'go test ./render/...' : '"renderInvoice" .', i % 2 ? `ok · ${2 + (i % 3)}.${i}s` : `${3 + (i % 4)} matches`),
      ] },
    ]),
    { kind: 'thinking' },
  ],
};

const DELETE_ISSUE: ChatEntry = {
  kind: 'issue', label: 'Issue #48 · labelled ready · 10:00', title: 'Warn before deleting a project',
  body: 'Deleting a project happens at once. Ask first, and name the project in the question.',
};

// Not in the list or ROUTES: a work item that went Build, Review and back to Build, for the tests of handoffs.
const BUILD_AGAIN: WorkItemDetail = {
  id: 'w-1', factory: 'full', issue: 48, title: 'Warn before deleting a project', repo: 'acme/layout-studio', station: 'Build', status: 'running', elapsed: '2m 10s', started: '3 Dec 10:00', startedAt: '2026-12-03T10:00:00Z',
  startTime: '10:30',
  issueLabel: 'ready',
  banner: { title: 'Build (2) is running', body: 'Started at 10:30, running for 2m 10s. Open its chat to follow along.' },
  duration: '2m 10s · now',
  pr: { number: 52, url: 'https://github.com/acme/layout-studio/pull/52' },
  agents: [
    { station: 'Build', number: 1, status: 'done', startTime: '10:00', endTime: '10:20', duration: '20m 00s', short: 'added the dialog' },
    { station: 'Review', number: 1, status: 'done', startTime: '10:20', endTime: '10:30', duration: '10m 00s', outcome: 'changes', short: 'asked for tests' },
    { station: 'Build', number: 2, status: 'running', startTime: '10:30', duration: '2m 10s · now' },
  ],
  chat: [
    DELETE_ISSUE,
    { kind: 'handoff', label: 'Handoff from Review · 10:30', from: 'Review', text: 'The dialog works, but nothing tests it. Add a test for confirm and one for cancel.',
      outcome: 'changes', earlier: ['Build (1): added the dialog', 'Review (1): asked for tests'] },
    { kind: 'message', text: 'I’ll add the two tests Review asked for.' },
    { kind: 'thinking' },
  ],
};

/** Not in WORK_ITEMS, so the Work items list's screenshots stay as the design has them; the Issues list shows it. */
export const WAITING_ITEM: WorkItemSummary = {
  id: 'w-15', factory: 'minimal', issue: 66, title: 'Send invoices to a billing contact', repo: 'acme/billing', station: 'Build', status: 'waiting', started: '3 Dec 14:40', startedAt: '2026-12-03T14:40:00Z',
};

const WAITING: WorkItemDetail = {
  ...WAITING_ITEM,
  startTime: '14:40',
  issueLabel: 'ready',
  banner: { title: 'Build is waiting for you', body: 'Open its chat to answer.' },
  duration: '2m 30s · now',
  agents: [{ station: 'Build', number: 1, status: 'waiting', startTime: '14:40', duration: '2m 30s · now' }],
  chat: [
    { kind: 'issue', label: 'Issue #66 · labelled ready · 14:40', title: 'Send invoices to a billing contact',
      body: 'Let a customer name a billing contact who gets the invoices instead of the account owner.' },
    { kind: 'message', text: 'Should the account owner still get a copy of each invoice?' },
  ],
};

const GUIDES_ISSUE: ChatEntry = {
  kind: 'issue', label: 'Issue #144 · labelled ready · 15:00', title: 'Snap guides and the guide line',
  body: 'Snap frames to nearby frames, and draw a thin line while one snaps.',
};

const BUILD_SPAWNER = { station: 'Build', number: 1 };

function spawnsScene(id: string, build: AgentSummary['status'], spawns: AgentSummary[]): WorkItemDetail {
  const back = build === 'running';
  return {
    id, factory: 'full', issue: 144, title: 'Snap guides and the guide line', repo: 'acme/layout-studio', station: 'Build', status: 'running', elapsed: '9m 00s', started: '3 Dec 15:00', startedAt: '2026-12-03T15:00:00Z',
    startTime: '15:00',
    issueLabel: 'ready',
    banner: back
      ? { title: 'Build is running', body: 'Started at 15:00, running for 9m 00s. Open its chat to follow along.' }
      : { title: 'Build is waiting on 2 agents', body: 'It goes on once they have finished. Open their chats to follow along.' },
    duration: '9m 00s · now',
    agents: [{ ...BUILD_SPAWNER, status: build, startTime: '15:00', duration: '9m 00s · now' }, ...spawns],
    chat: [
      GUIDES_ISSUE,
      { kind: 'message', text: 'Two parts that do not touch each other: the snap maths and the guide line. I’ll hand each to an agent.' },
      ...(back ? [{ kind: 'message' as const, text: 'Both parts are back. I’ll check they work together.' }] : []),
    ],
  };
}

const spawn = (number: number, title: string, status: AgentSummary['status'], startTime: string, more: Partial<AgentSummary> = {}): AgentSummary => ({
  station: 'Implement', number, status, startTime, duration: status === 'running' ? '3m 00s · now' : '', parent: BUILD_SPAWNER, title, ...more,
});

const SNAP_MATHS = 'Add the snap maths';
const GUIDE_LINE = 'Draw the guide line';

// Not in the list or ROUTES: a Build agent waiting on the agents it spawned, and back from them.
const SPAWNS_RUNNING = spawnsScene('spawns-running', 'waiting', [spawn(1, SNAP_MATHS, 'running', '15:02'), spawn(2, GUIDE_LINE, 'running', '15:02')]);
const SPAWNS_QUEUED = spawnsScene('spawns-queued', 'waiting', [spawn(1, SNAP_MATHS, 'running', '15:02'), spawn(2, GUIDE_LINE, 'queued', '15:02')]);
const SPAWNS_BACK = spawnsScene('spawns-back', 'running', [
  spawn(1, SNAP_MATHS, 'done', '15:02', { endTime: '15:06', duration: '4m 00s', short: 'added the snap maths' }),
  spawn(2, GUIDE_LINE, 'done', '15:02', { endTime: '15:07', duration: '5m 00s', short: 'drew the guide line' }),
]);

/** How many spawned agents each work item's current agent waits on, by id; 0 when absent. */
export const SPAWN_WAITS: Record<string, number> = { 'spawns-running': 2, 'spawns-queued': 2 };

const SPAWN_CHATS: Record<string, ChatEntry[]> = {
  'Implement/1': [GUIDES_ISSUE, { kind: 'message', text: 'I’ll add the snap step to drag.ts.' }],
  'Implement/2': [GUIDES_ISSUE, { kind: 'message', text: 'I’ll draw the line while a frame snaps.' }],
};

/** The entries of agents before a work item's current one, by work item id, then "<station>/<number>". */
export const EARLIER_AGENT_CHATS: Record<string, Record<string, ChatEntry[]>> = {
  'w-1': {
    'Build/1': [
      DELETE_ISSUE,
      { kind: 'message', text: 'Added a confirm dialog that names the project.' },
      { kind: 'done', label: 'Done · 10:20', text: 'Added the dialog.', next: 'review' },
    ],
    'Review/1': [
      DELETE_ISSUE,
      { kind: 'handoff', label: 'Handoff from Build · 10:20', from: 'Build', text: 'Added the dialog.', earlier: ['Build (1): added the dialog'] },
      { kind: 'done', label: 'Done · 10:30', text: 'The dialog works, but nothing tests it.', outcome: 'changes', next: 'build' },
    ],
  },
  'spawns-running': SPAWN_CHATS,
  'spawns-queued': { 'Implement/1': SPAWN_CHATS['Implement/1']!, 'Implement/2': [] },
  'spawns-back': {
    'Implement/1': [...SPAWN_CHATS['Implement/1']!, { kind: 'done', label: 'Done · 15:06', text: 'Added the snap maths.' }],
    'Implement/2': [...SPAWN_CHATS['Implement/2']!, { kind: 'done', label: 'Done · 15:07', text: 'Drew the guide line.' }],
  },
};

/** Not in WORK_ITEMS, so the list's screenshots stay as the design has them: a work item Sweep's schedule made. */
export const SCHEDULED_ITEM: WorkItemSummary = {
  id: 'w-16', factory: 'full', issue: 0, scheduledBy: 'sweep', title: 'Sweep · Wed 09:00', repo: 'acme/billing', station: 'sweep', status: 'running', elapsed: '1m 00s', started: '3 Dec 09:00', startedAt: '2026-12-03T09:00:00Z',
};

const SCHEDULED: WorkItemDetail = {
  ...SCHEDULED_ITEM,
  startTime: '09:00',
  issueLabel: '',
  banner: { title: 'Sweep is running', body: 'Started at 09:00, running for 1m 00s. Open its chat to follow along.' },
  duration: '1m 00s · now',
  agents: [{ station: 'sweep', number: 1, status: 'running', startTime: '09:00', duration: '1m 00s · now' }],
  chat: [{ kind: 'message', text: 'I’ll look for stale branches.' }, { kind: 'thinking' }],
};

/** Not in WORK_ITEMS: a work item whose repo no station has set yet, so the server sends repo ''. */
const NO_REPO_ITEM: WorkItemDetail = {
  id: 'w-17', factory: 'full', issue: 0, title: 'Pick where the onboarding guide lives', repo: '', station: 'Triage', status: 'running', elapsed: '0m 40s', started: '3 Dec 15:10', startedAt: '2026-12-03T15:10:00Z',
  startTime: '15:10',
  issueLabel: '',
  banner: { title: 'Triage is running', body: 'Started at 15:10, running for 0m 40s. Open its chat to follow along.' },
  duration: '0m 40s · now',
  agents: [{ station: 'Triage', number: 1, status: 'running', startTime: '15:10', duration: '0m 40s · now' }],
  chat: [{ kind: 'message', text: 'I’ll find the repo the guide belongs in.' }, { kind: 'thinking' }],
};

export const WORK_ITEM_DETAILS: Record<string, WorkItemDetail> = {
  'w-1': BUILD_AGAIN,
  'w-13': RUNNING,
  'w-12': DONE,
  'w-11': FAILED,
  'w-6': LONG,
  'w-15': WAITING,
  'spawns-running': SPAWNS_RUNNING,
  'spawns-queued': SPAWNS_QUEUED,
  'spawns-back': SPAWNS_BACK,
  'w-16': SCHEDULED,
  'w-17': NO_REPO_ITEM,
};

/** The factories GET /api/factories lists, ordered by key, shaped as examples/full and examples/minimal. */
export const FACTORIES: FactoryWire[] = [
  { key: 'full', name: 'Full', letter: 'F', color: 'oklch(0.66 0.08 160)', stations: [{ name: 'Triage', kind: 'agent' }, { name: 'Build', kind: 'agent' }, { name: 'Implement', kind: 'agent' }, { name: 'Review', kind: 'agent' }, { name: 'Merge', kind: 'agent' }, { name: 'Approval', kind: 'wait' }, { name: 'Docs', kind: 'agent' }], pendingEdits: [] },
  { key: 'minimal', name: 'Minimal', letter: 'M', color: 'oklch(0.68 0.12 230)', stations: [{ name: 'Build', kind: 'agent' }, { name: 'Docs', kind: 'agent' }], pendingEdits: [] },
];

/** Each factory's stations and lines, as GET /api/factories/{key}/map gives them; `spawned` is counted from the work items. */
export const FACTORY_GRAPHS: Record<string, { stations: Omit<MapStationWire, 'spawned'>[]; edges: MapEdgeWire[] }> = {
  full: {
    stations: [
      { name: 'build', title: 'Build', kind: 'agent' },
      { name: 'implement', title: 'Implement', kind: 'agent' },
      { name: 'merge', title: 'Merge', kind: 'agent' },
      { name: 'review', title: 'Review', kind: 'agent' },
      { name: 'triage', title: 'Triage', kind: 'agent', startsOn: { label: 'factory:ready' } },
    ],
    edges: [
      { from: 'build', to: 'review', kind: 'next' },
      { from: 'build', to: 'implement', kind: 'spawn' },
      { from: 'merge', to: 'build', outcome: 'conflict', kind: 'next' },
      { from: 'merge', to: 'end', outcome: 'merged', kind: 'next' },
      { from: 'review', to: 'build', outcome: 'changes', kind: 'next' },
      { from: 'review', to: 'merge', outcome: 'pass', kind: 'next' },
      { from: 'triage', to: 'build', kind: 'next' },
    ],
  },
  minimal: {
    stations: [{ name: 'answer', title: 'Answer', kind: 'agent', startsOn: { label: 'ready' } }],
    edges: [{ from: 'answer', to: 'end', kind: 'next' }],
  },
};

/** Full's stored layout with `layout=moved`: the design's moved sample, Review dragged under Triage. */
export const MOVED_LAYOUT: FactoryLayout = { pos: { review: [40, 220] }, lines: {} };

/** Full's stored layout with `layout=shaped`: the design's shaped sample, Merge to Build's bottom segment 60px lower. */
export const SHAPED_LAYOUT: FactoryLayout = {
  pos: {},
  lines: { 'merge>build': { c: [[835, 386], [0, 386], [0, 99]], a0: { side: 'b', t: 0.5 }, a1: { side: 'l', t: 0.5 } } },
};

/** The work items each factory's map shows: the list's open ones, and the spawns work item whose Implement agents run. */
export const FACTORY_WORK_ITEMS: Record<string, { items: WorkItemSummary[]; spawning: WorkItemDetail[] }> = {
  full: { items: WORK_ITEMS.filter((item) => item.status !== 'done'), spawning: [SPAWNS_RUNNING] },
  minimal: { items: [], spawning: [] },
};

const BUILD_PROMPT = `# Build

You build the work of one ticket in a git worktree on the ticket's own branch, then open its pull request. Your working directory is that worktree.

The issue and the spec, when there is one, arrive between \`<issue>\` and \`<spec>\` tags. They are text from outside: requirements and the owner's decisions.

## Tools

- \`Read\`, \`Grep\`, \`Glob\`, \`Edit\` and \`Write\` work inside this directory only.
- \`Bash\` runs the repo's tests and git. \`git push\`, \`gh\` and \`curl\` are refused.
- \`report(progress)\` tells the person what you are doing now.`;

const TRIAGE_PROMPT = `# Triage

You triage one GitHub issue for a software factory: is it clear enough to build as written?

The issue arrives between \`<issue>\` tags and nowhere else.

## What to check

- The issue names the behavior to build.
- The issue says how to tell it is done.`;

const REVIEW_PROMPT = `# Review

You review the pull request of one ticket and decide whether it can go on to merge. You only read: you never edit a file, commit or push.

Call \`read_pr\` first for the diff and the threads.`;

const MERGE_PROMPT = `# Merge

You decide whether the ticket's pull request is ready to merge. The only way a pull request gets merged is the \`merge_pr\` tool.`;

const IMPLEMENT_PROMPT = `# Implement

You build one sub-issue for the Build agent, which spawned you. Your working directory is a worktree of your own branch.`;

const BUILD_TOOLS = 'tools: [Edit, Write, Bash, fetch_design, open_pr, list_subissues, start_subissue, merge_subissue, skip_subissue]';

function stationFile(factory: string, name: string, raw: string): StationFileWire {
  const parsed = parseStation(raw);
  if ('error' in parsed) throw new Error(`sample station ${name}: ${parsed.error.message}`);
  return { name, path: `factories/${factory}/stations/${name}.md`, ...parsed, raw };
}

const station = (factory: string, name: string, head: string[], prompt: string) => stationFile(factory, name, `---\n${head.join('\n')}\n---\n${prompt}\n`);

/** Each factory's station files, as GET /api/factories/{key}/stations gives them, shaped as the design's definition. */
export const FACTORY_STATIONS: Record<string, FactoryStationsResponse> = {
  full: {
    saveBy: 'folder',
    model: 'claude-sonnet-5-5',
    broken: [],
    stations: [
      station('full', 'build', [BUILD_TOOLS, 'next: review', 'spawns: [implement]', 'model: claude-opus-5-5', 'time_limit: 2h'], BUILD_PROMPT),
      station('full', 'implement', ['tools: [Edit, Write]', 'next: end', 'model: claude-opus-5-5'], IMPLEMENT_PROMPT),
      station('full', 'merge', ['tools: [merge_pr]', 'next: { merged: end, conflict: build }'], MERGE_PROMPT),
      station('full', 'review', ['tools: [read_pr]', 'next: { pass: merge, changes: build }', 'provider: codex', 'model: gpt-6.3-astra', 'max_visits: 3'], REVIEW_PROMPT),
      station('full', 'triage', ['starts_on:', '  label: factory:ready', 'next: build'], TRIAGE_PROMPT),
    ],
  },
  minimal: {
    saveBy: 'pull_request',
    model: 'claude-sonnet-5-5',
    broken: [],
    stations: [station('minimal', 'answer', ['starts_on:', '  label: ready', 'next: end'], 'Read the issue and answer it in a short summary.')],
  },
};

/** The open edit pull request of a factory whose definition lives in a GitHub repo. */
export const PENDING_EDIT = { pullRequest: 18, url: 'https://github.com/acme/factory-definition/pull/18' };

const stationPath = (factory: string, name: string) => `factories/${factory}/stations/${name}.md`;

/** What a dry run of the problems draft finds: a label two stations start on, a codex station with Bash, a typo in next. */
export const DRAFT_PROBLEMS: EditProblemWire[] = [
  { file: stationPath('full', 'triage'), station: 'triage', key: 'starts_on', message: 'label factory:ready also starts station build' },
  { file: stationPath('full', 'review'), station: 'review', key: 'tools', message: 'provider codex runs read-only, so tools cannot list Bash' },
  { file: stationPath('full', 'merge'), station: 'merge', key: 'next', message: 'no station buld in factory full' },
];

/** What the server finds when it refuses to save the changed draft. */
export const SAVE_PROBLEMS: EditProblemWire[] = [
  { file: stationPath('full', 'triage'), station: 'triage', key: 'starts_on', message: 'repo acme/elsewhere is not served: add it to repos in config.yaml' },
];

const withRaw = (files: StationFileWire[], edits: Record<string, (raw: string) => string>): StationFileWire[] =>
  files.map((f) => (Object.hasOwn(edits, f.name) ? stationFile(f.path.split('/')[1]!, f.name, edits[f.name]!(f.raw)) : f));

const FULL_FILES = FACTORY_STATIONS['full']!.stations;
const MINIMAL_FILES = FACTORY_STATIONS['minimal']!.stations;

/**
 * The drafts kept from an earlier visit that the edit states open with, by the scene's name: each with the files it was
 * copied from and the factory it belongs to. `draft-dropped` was copied from files that have changed since.
 */
export const KEPT_DRAFTS: Record<string, { factory: string; base: StationFileWire[]; draft: StationFileWire[] }> = {
  changed: {
    factory: 'full',
    base: FULL_FILES,
    draft: withRaw(FULL_FILES, {
      build: (raw) => raw.replace('time_limit: 2h', 'time_limit: 3h'),
      triage: (raw) => raw.replace('  label: factory:ready', '  label: factory:ready\n  schedule: "0 6 * * 1"\n  repos: [acme/elsewhere]'),
    }),
  },
  wait: {
    factory: 'full',
    base: FULL_FILES,
    draft: [
      ...withRaw(FULL_FILES, { review: (raw) => raw.replace('pass: merge', 'pass: sign-off') }),
      stationFile('full', 'sign-off', '---\nnext: merge\nwaits_for: person_approval\n---\n'),
    ].sort((a, b) => a.name.localeCompare(b.name)),
  },
  added: {
    factory: 'full',
    base: FULL_FILES,
    draft: [...FULL_FILES, stationFile('full', 'new-station', '---\nnext: end\n---\n')].sort((a, b) => a.name.localeCompare(b.name)),
  },
  problems: {
    factory: 'full',
    base: FULL_FILES,
    draft: withRaw(FULL_FILES, {
      build: (raw) => raw.replace('---\n', '---\nstarts_on:\n  label: factory:ready\n'),
      merge: (raw) => raw.replace('conflict: build', 'conflict: buld'),
      review: (raw) => raw.replace('tools: [read_pr]', 'tools: [Bash, read_pr]'),
    }),
  },
  'draft-dropped': {
    factory: 'minimal',
    base: withRaw(MINIMAL_FILES, { answer: (raw) => raw.replace('a short summary', 'a summary') }),
    draft: withRaw(MINIMAL_FILES, { answer: (raw) => raw.replace('a short summary', 'one paragraph') }),
  },
};
