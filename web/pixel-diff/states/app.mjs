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
};

export default routes.map((route) => ({ name: route.name, route: route.hash, expect: EXPECT[route.name], steps: [] }));
