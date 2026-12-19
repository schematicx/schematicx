// States of design/refs/app.html: one per route in design/routes.json, the design's own list of named states.
// Both pages open at the route's hash; `expect` is the data-testid that shows the route rendered on the design,
// so a route the design no longer has fails as "not in" the file instead of comparing its fallback page.
import { readFileSync } from "node:fs";

const routes = JSON.parse(readFileSync(new URL("../../../design/routes.json", import.meta.url), "utf8")).routes;

export const EXPECT = {
  "work-items-empty": "work-items-empty",
  "work-items-github-error": "work-items-github-error",
  "work-item-running": "status-card",
  "work-item-done": "status-card",
  "work-item-failed": "work-item-retry",
  "work-item-not-found": "work-item-not-found",
  "work-item-long-output": "work-item-output",
  "offline-banner": "offline-banner",
  overview: "page-overview",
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
};

export const targets = {
  testid: (page, _side, id) => page.getByTestId(id),
  sidebar: (page) => page.locator('[data-testid="sidebar"], nav.sidebar'),
  "top-bar": (page) => page.locator('[data-testid="page-bar"], [data-testid="breadcrumb"], [data-testid="top-bar"]'),
};

// The sidebar and top bar become the old client's frame, which the design does not draw, so no state compares them.
export const FRAME = ["sidebar", "top-bar"];

// The ports of the Issues page, the work item page and its chat, a floor's map and its edit mode, and the Metrics page
// replaced Go's pages for them, so these states of the design no longer describe the client. The token page's states
// are compared against the design app, which draws Go's token page, in states/old-client.mjs.
export const REPLACED = [
  "token",
  "token-wrong",
  "token-locked",
  "token-offline",
  "overview",
  "overview-station",
  "overview-zoom",
  "work-items",
  "work-items-search",
  "work-items-search-empty",
  "work-item-running",
  "work-item-done",
  "work-item-failed",
  "work-item-running-chat",
  "work-item-done-chat",
  "work-item-failed-chat",
  "edit",
  "edit-layout-moved",
  "edit-wait",
  "edit-terminal",
  "edit-line-selected",
  "edit-line-shaped",
  "edit-station",
  "edit-triage",
  "edit-prompt",
  "edit-raw",
  "edit-all-tools",
  "edit-connect",
  "edit-added",
  "edit-problems",
  "edit-change",
  "edit-pending",
  "edit-minimal",
  "metrics",
  "metrics-7d",
  "metrics-30d",
  "metrics-period-menu",
  "metrics-range-menu",
  "metrics-calendar-month",
  "metrics-calendar-start",
  "metrics-factory-menu",
  "metrics-station-menu",
  "metrics-station",
  "metrics-log",
  "metrics-small-hidden",
  "metrics-hover",
  "metrics-hover-small",
  "metrics-line-weighted-median",
  "metrics-line-off",
  "metrics-window-7",
  "metrics-line-menu",
  "metrics-filtered",
  "metrics-empty",
];

// A route's `clock` fixes both pages' time for its state, so date-bound samples such as the Metrics page's hold still.
export default routes.filter((route) => !REPLACED.includes(route.name)).map((route) => ({
  name: route.name,
  route: route.hash,
  expect: EXPECT[route.name],
  steps: [],
  ...(route.clock === undefined ? {} : { clock: route.clock }),
  exempt: FRAME,
}));
