import type { ToolCall, WorkItemDetail } from "../goChat/types";
import type { WorkItem } from "../types";

// Go's sample work items whose agent chat Go draws itself (web/src/fixtures/sample.ts), as its fixtures page shows them.

const tool = (name: string, arg: string, detail: string, state: ToolCall['state'] = 'ok'): ToolCall => ({ name, arg, detail, state });

const RUNNING: WorkItemDetail = {
  id: 'w-13', factory: 'full', issue: 142, title: 'Snap guides between frames', repo: 'acme/layout-studio', station: 'Build', status: 'running', elapsed: '4m 12s', started: '3 Dec 14:20', startedAt: '2026-12-03T14:20:00Z',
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

/** Go's sample work items by id, each with its one Build agent. */
export const GO_WORK_ITEMS: Record<string, WorkItemDetail> = { "w-13": RUNNING, "w-6": LONG };

const BUILD_STARTED = Date.parse("2026-12-03T14:20:00Z");

// Go's running w-13 as its work item page draws it: its GET /api/work-items/w-13 answer through toPageWorkItem, with no
// floor of the old world to name its stations.
export const GO_PAGE_WORK_ITEMS: Record<string, WorkItem> = {
  "w-13": {
    id: "w-13",
    ref: "w-13",
    number: 142,
    links: [{ tracker: "github", key: "acme/layout-studio#142", url: "https://github.com/acme/layout-studio/issues/142" }],
    title: "Snap guides between frames",
    repo: "acme/layout-studio",
    route: [],
    currentStation: "Build",
    currentTitle: "Build",
    open: "Build",
    status: "running",
    since: BUILD_STARTED,
    stations: { Build: { state: "running", session: "Build/1", startedAt: BUILD_STARTED } },
    agents: [{ station: "Build", number: 1, session: "Build/1", state: "running", startedAt: BUILD_STARTED, provider: "claude" }],
    pullRequests: [],
    subIssues: [],
  },
};
