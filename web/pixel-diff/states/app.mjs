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

// The ports of the sign-in screen, the Issues page, the work item page and its chat, a floor's map and the Metrics page
// replaced Go's token page, Work items, work item and chat pages, factory map and Metrics page, so these states no
// longer describe the client.
export const REPLACED = [
  "token",
  "token-card",
  "token-error",
  "token-locked",
  "token-offline",
  "token-wrong",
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
  ...LIVE[route.name],
  exempt: [...FRAME, ...(LIVE[route.name]?.exempt ?? [])],
}));
