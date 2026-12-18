// States of design/refs/app.html: one per route in design/routes.json, the design's own list of named states.
// Both pages open at the route's hash; `expect` is the data-testid that shows the route rendered on the design,
// so a route the design no longer has fails as "not in" the file instead of comparing its fallback page.
import { readFileSync } from "node:fs";

const routes = JSON.parse(readFileSync(new URL("../../../design/routes.json", import.meta.url), "utf8")).routes;

export const EXPECT = {
  token: "token-card",
  "token-wrong": "token-error",
  "token-locked": "token-error",
  "token-offline": "token-error",
  "work-items-empty": "work-items-empty",
  "work-items-github-error": "work-items-github-error",
  "work-item-running": "status-card",
  "work-item-done": "status-card",
  "work-item-failed": "work-item-retry",
  "work-item-not-found": "work-item-not-found",
  "work-item-running-chat": "work-item-output",
  "work-item-done-chat": "work-item-output",
  "work-item-failed-chat": "work-item-output",
  "work-item-long-output": "work-item-output",
  "offline-banner": "offline-banner",
  overview: "page-overview",
  "overview-station": "station-panel",
  "overview-zoom": "page-overview",
  "overview-empty": "page-overview",
  "work-item-from-overview": "crumb-factory",
  edit: "fe-changes",
  "edit-layout-moved": "fe-changes",
  "edit-line-selected": "fe-line-handle-a1",
  "edit-line-shaped": "fe-line-handle-a1",
  "edit-prompt": "fe-prompt-text",
  "edit-raw": "fe-raw",
  "edit-problems": "fe-problems-menu",
  "edit-station": "fe-more-tools",
  "edit-triage": "fe-starts-label",
  "edit-wait": "fe-waits-for",
  "edit-all-tools": "fe-tool-skip_subissue",
  "edit-connect": "fe-connect-menu",
  "edit-change": "fe-refusal",
  "edit-pending": "fe-pending",
  "edit-minimal": "fe-draft-dropped",
  "edit-saved": "fe-saved",
  "edit-added": "fe-discard-ask",
  metrics: "page-metrics",
  "metrics-7d": "page-metrics",
  "metrics-30d": "page-metrics",
  "metrics-period-menu": "page-metrics",
  "metrics-range-menu": "page-metrics",
  "metrics-calendar-month": "page-metrics",
  "metrics-calendar-start": "page-metrics",
  "metrics-factory-menu": "page-metrics",
  "metrics-station-menu": "page-metrics",
  "metrics-station": "page-metrics",
  "metrics-log": "page-metrics",
  "metrics-small-hidden": "page-metrics",
  "metrics-hover": "page-metrics",
  "metrics-hover-small": "page-metrics",
  "metrics-line-weighted-median": "page-metrics",
  "metrics-line-off": "page-metrics",
  "metrics-window-7": "page-metrics",
  "metrics-line-menu": "page-metrics",
  "metrics-filtered": "page-metrics",
  "metrics-empty": "page-metrics",
};

export const targets = {
  testid: (page, _side, id) => page.getByTestId(id),
  tip: (page) => page.getByTestId("fe-tip"),
  sidebar: (page) => page.locator('[data-testid="sidebar"], nav.sidebar'),
  "top-bar": (page) => page.locator('[data-testid="page-bar"], [data-testid="breadcrumb"], [data-testid="top-bar"]'),
};

// The sidebar and top bar become the old client's frame, which the design does not draw, so no state compares them.
export const FRAME = ["sidebar", "top-bar"];

// The edit tip is the client's own wording until the map's lines and drag are built, so it is not compared.
const TIP = ["tip"];
const click = (id) => ({ click: "testid", arg: id });

// What the live page does to reach a state the design opens by its hash alone. The fixtures keep the drafts that
// `draft=<name>` and `draft-dropped` name, and the fake server answers edits as `refusal` and `pending` say.
const LIVE = {
  edit: { exempt: TIP },
  "edit-layout-moved": { exempt: TIP },
  "edit-line-selected": { exempt: TIP },
  "edit-line-shaped": { exempt: TIP },
  "edit-prompt": { exempt: TIP },
  "edit-station": { exempt: TIP },
  "edit-triage": { exempt: TIP },
  "edit-wait": { exempt: TIP },
  "edit-all-tools": { exempt: TIP },
  "edit-connect": { exempt: TIP },
  "edit-raw": { exempt: TIP },
  "edit-problems": { exempt: TIP, steps: [click("fe-problems")] },
  "edit-change": { exempt: TIP, steps: [click("fe-save")] },
  "edit-minimal": { exempt: TIP },
  "edit-added": { exempt: TIP, steps: [click("fe-discard")] },
  "edit-saved": {
    steps: [click("station-panel-edit"), click("fe-prompt-edit"), { type: "Sort the issue.", into: "testid", arg: "fe-prompt-text" }, click("fe-save")],
  },
};

// The Issues page's port replaced Go's Work items page, so these states of the design no longer describe the client.
export const REPLACED = ["work-items", "work-items-search", "work-items-search-empty"];

// Go-only states drawn on an old page, which the design cannot place until the old client becomes the design (#303's
// rule, step 9.2). The GitHub error line sits 8px lower on the old Issues page, in its fonts; App.issues.test.tsx
// checks its text and place above the list.
export const UNTIL_OLD_DESIGN = ["work-items-github-error"];

// A route's `clock` fixes both pages' time for its state, so date-bound samples such as the Metrics page's hold still.
export default routes.filter((route) => !REPLACED.includes(route.name) && !UNTIL_OLD_DESIGN.includes(route.name)).map((route) => ({
  name: route.name,
  route: route.hash,
  expect: EXPECT[route.name],
  steps: [],
  ...(route.clock === undefined ? {} : { clock: route.clock }),
  ...LIVE[route.name],
  exempt: [...FRAME, ...(LIVE[route.name]?.exempt ?? [])],
}));
