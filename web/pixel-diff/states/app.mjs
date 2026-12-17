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
  "work-items": "work-items-list",
  "work-items-empty": "work-items-empty",
  "work-items-github-error": "work-items-github-error",
  "work-items-search": "work-items-list",
  "work-items-search-empty": "work-items-no-match",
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

// A route's `clock` fixes both pages' time for its state, so date-bound samples such as the Metrics page's hold still.
export default routes.map((route) => ({
  name: route.name,
  route: route.hash,
  expect: EXPECT[route.name],
  steps: [],
  ...(route.clock === undefined ? {} : { clock: route.clock }),
}));
