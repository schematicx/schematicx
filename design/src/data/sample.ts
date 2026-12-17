// Fixed sample data for every route. No clock, no random values: times and durations are strings.
import type { Factory, FactoryMap, ToolCall, WorkItemDetail, WorkItemSummary } from './types';

export const REPOSITORIES = ['acme/layout-studio', 'acme/billing'];
export const TRIGGER_LABEL = 'ready';

/** Newest first. */
export const WORK_ITEMS: WorkItemSummary[] = [
  { id: 'w-14', issue: 63, title: 'Export fails for invoices over 1,000 lines', repo: 'acme/billing', station: 'Triage', status: 'running', elapsed: '1m 05s', started: '3 Dec 14:31' },
  { id: 'w-13', issue: 142, title: 'Snap guides between frames', repo: 'acme/layout-studio', station: 'Build', status: 'running', elapsed: '4m 12s', started: '3 Dec 14:20' },
  { id: 'w-12', issue: 138, title: 'Document the new grid settings', repo: 'acme/layout-studio', station: 'Docs', status: 'done', started: '3 Dec 13:02' },
  { id: 'w-11', issue: 57, title: 'Prorate seat changes mid-cycle', repo: 'acme/billing', station: 'Build', status: 'failed', started: '3 Dec 11:47' },
  { id: 'w-10', issue: 131, title: 'Sort archived projects by date', repo: 'acme/layout-studio', station: 'Triage', status: 'done', started: '3 Dec 10:15' },
  { id: 'w-9', issue: 52, title: 'Add a CSV export to the invoice list', repo: 'acme/billing', station: 'Build', status: 'done', started: '2 Dec 17:40' },
  { id: 'w-8', issue: 127, title: 'Fix the typo in the onboarding guide', repo: 'acme/layout-studio', station: 'Docs', status: 'done', started: '2 Dec 16:05' },
  { id: 'w-7', issue: 119, title: 'Retry flaky uploads', repo: 'acme/layout-studio', station: 'Build', status: 'failed', started: '2 Dec 09:30' },
];

export const GITHUB_ERROR = { tool: 'gh', fix: 'gh auth login' };

const tool = (name: string, arg: string, detail: string, state: ToolCall['state'] = 'ok'): ToolCall => ({ name, arg, detail, state });

const RUNNING: WorkItemDetail = {
  ...WORK_ITEMS[1],
  startTime: '14:20',
  banner: { title: 'Build is running', body: 'Started at 14:20, running for 4m 12s. Open its chat to follow along.' },
  duration: '4m 12s · now',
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
  ...WORK_ITEMS[2],
  startTime: '13:02',
  banner: { title: 'Docs finished', body: 'Done at 13:09 after 6m 40s. Its summary is the last message in its chat.' },
  duration: '6m 40s',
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
  ...WORK_ITEMS[3],
  startTime: '11:47',
  banner: { title: 'Build failed', body: 'Stopped at the 30-minute time limit at 12:17, while tests were running.' },
  duration: '30m 00s',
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
  id: 'w-6', issue: 61, title: 'Move invoice rendering to the new template engine', repo: 'acme/billing', station: 'Build', status: 'running', elapsed: '26m 30s', started: '3 Dec 09:05',
  startTime: '09:05',
  banner: { title: 'Build is running', body: 'Started at 09:05, running for 26m 30s. Open its chat to follow along.' },
  duration: '26m 30s · now',
  chat: [
    { kind: 'issue', label: 'Issue #61 · labelled ready · 09:05', title: 'Move invoice rendering to the new template engine',
      body: 'Invoices are still rendered by hand-built HTML. Render them with the template engine the emails use, and keep the output identical.' },
    ...LONG_NOTES.flatMap((text, i) => [
      { kind: 'message' as const, text },
      { kind: 'tools' as const, tools: [
        tool(i % 3 === 0 ? 'Read' : 'Edit', LONG_FILES[i % LONG_FILES.length], i % 3 === 0 ? `${120 + i * 7} lines` : `+${6 + i * 3} −${(i % 4) + 1}`),
        tool(i % 2 ? 'Bash' : 'Grep', i % 2 ? 'go test ./render/...' : '"renderInvoice" .', i % 2 ? `ok · ${2 + (i % 3)}.${i}s` : `${3 + (i % 4)} matches`),
      ] },
    ]),
    { kind: 'thinking' },
  ],
};

export const WORK_ITEM_DETAILS: Record<string, WorkItemDetail> = {
  'w-13': RUNNING,
  'w-12': DONE,
  'w-11': FAILED,
  'w-6': LONG,
};

/** The factories, ordered by key, shaped as examples/full and examples/minimal. */
export const FACTORIES: Factory[] = [
  { key: 'full', name: 'Full' },
  { key: 'minimal', name: 'Minimal' },
];

const openAt = (item: WorkItemSummary): WorkItemSummary => ({ ...item, station: item.station.toLowerCase() });

/** Each factory's map by key: Full holds the list's open work items, and Implement runs two agents Build spawned. */
export const FACTORY_MAPS: Record<string, FactoryMap> = {
  full: {
    ...FACTORIES[0],
    stations: [
      { name: 'build', title: 'Build', kind: 'agent', spawned: 0 },
      { name: 'implement', title: 'Implement', kind: 'agent', spawned: 2 },
      { name: 'merge', title: 'Merge', kind: 'agent', spawned: 0 },
      { name: 'review', title: 'Review', kind: 'agent', spawned: 0 },
      { name: 'triage', title: 'Triage', kind: 'agent', startsOn: { label: 'factory:ready' }, spawned: 0 },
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
    workItems: WORK_ITEMS.filter((item) => item.status !== 'done').map(openAt),
  },
  minimal: {
    ...FACTORIES[1],
    stations: [{ name: 'answer', title: 'Answer', kind: 'agent', startsOn: { label: 'ready' }, spawned: 0 }],
    edges: [{ from: 'answer', to: 'end', kind: 'next' }],
    workItems: [],
  },
};
