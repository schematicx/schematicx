// Per building.ts the outline is 372.4 x 227 units, its left corner 71 down; the first block target starts 48.5 in.
const floorCorner = async (hit) => {
  const box = await hit.boundingBox();
  return { x: box.width * 0.04, y: box.height * (71 / 227) };
};

// A floor's hit outline that takes the pointer at its left corner, clear of every station block.
const floorHit = (hit) => ({
  count: () => hit.count(),
  click: async () => hit.click({ position: await floorCorner(hit) }),
  hover: async () => hit.hover({ position: await floorCorner(hit) }),
});

// States of design/refs/app.html, the design app. Both pages open with the state's scene and no route and reach the
// state by its steps: { click: target, arg? }, { hover: target, arg? }, { type: text, into: target },
// { wait: target, arg? } (until it shows), { gone: target, arg? } (until none is left) and { goto: hash }.
// `route` and `expect` name the state's screen; the compare does not use them.
// Both pages are fixture pages of the same shape, so every target is the live side's selector.
export const targets = {
  account: (page) => page.getByRole("button", { name: "Account menu" }),
  collapse: (page) => page.locator('button[title="Collapse sidebar"]'),
  row: (page, _side, station) => page.locator(`[title="Open ${station}"]`).first(),
  text: (page, _side, text) => page.getByText(text, { exact: true }).first(),
  section: (page, _side, title) => page.getByText(title, { exact: true }).first(),
  moreVisits: (page) => page.getByText(/^\d+ more visits$/).first(),
  overviewRow: (page) => page.getByRole("button", { name: /^Factory Overview\b/ }).first(),
  prsRow: (page) => page.getByRole("button", { name: /^Pull requests\b/ }).first(),
  // The page keys chips by the floor ref (`chip-C-118`), the design by the issue number (`chip-118`).
  ticketChip: (page, _side, number) => page.locator(`[data-testid="chip-${number}"], [data-testid^="chip-"][data-testid$="-${number}"]`).first(),
  inboxTile: (page) => page.getByTestId("inbox-tile"),
  inboxSearch: (page) => page.getByTestId("inbox-search"),
  inboxEmpty: (page) => page.getByTestId("inbox-empty"),
  inboxAskButton: (page) => page.getByTestId("inbox-ask"),
  inboxAskItem: (page, _side, key) => page.getByTestId(`inbox-ask-${key}`),
  inboxFloorButton: (page) => page.getByTestId("inbox-floor"),
  inboxFloorItem: (page, _side, key) => page.getByTestId(`inbox-floor-${key}`),
  // The page keys rows by the floor ref (`inbox-row-B-57`), the design by the issue number (`inbox-row-57`).
  inboxRow: (page, _side, number) => page.locator(`[data-testid="inbox-row-${number}"], [data-testid$="-${number}"][data-testid^="inbox-row-"]`).first(),
  prsButton: (page) => page.getByTestId("nav-prs"),
  prsPageRow: (page, _side, number) => page.getByTestId(`pr-row-${number}`),
  prsSearch: (page) => page.getByTestId("prs-search"),
  prsEmpty: (page) => page.getByTestId("prs-empty"),
  prsStatusButton: (page) => page.getByTestId("prs-status"),
  prsStatusItem: (page, _side, key) => page.getByTestId(`prs-status-${key}`),
  prsFloorButton: (page) => page.getByTestId("prs-floor"),
  prsFloorItem: (page, _side, key) => page.getByTestId(`prs-floor-${key}`),
  prsSortButton: (page) => page.getByTestId("prs-sort"),
  prsSortItem: (page, _side, key) => page.getByTestId(`prs-sort-${key}`),
  overviewButton: (page) => page.getByTestId("nav-overview"),
  // Station blocks cover the floor's centre, so the pointer goes to the resting hit outline's left corner.
  floor: (page, _side, key) => floorHit(page.getByTestId(`floor-${key}`).locator(".bld-hit")),
  floorLabel: (page, _side, key) => page.getByTestId(`floor-label-${key}`),
  floorStation: (page, _side, id) => page.getByTestId(`floor-station-${id}`),
  stationRow: (page, _side, number) => page.locator(`[data-testid="station-row-${number}"], [data-testid$="-${number}"][data-testid^="station-row-"]`).first(),
  stationCard: (page, _side, name) => page.getByTestId(`station-${name}`),
  zoomMinus: (page) => page.getByTestId("zoom-minus"),
  zoomPlus: (page) => page.getByTestId("zoom-plus"),
  edgeLabel: (page, _side, outcome) => page.getByTestId(`edge-label-${outcome}`),
  issuesButton: (page) => page.getByTestId("nav-issues"),
  // A status is chosen through the Status picker: open its menu, then click the item.
  issuesPill: (page, _side, key) => ({
    click: async () => {
      await page.getByTestId("issues-status").click();
      await page.getByTestId(`issues-status-${key}`).click();
    },
  }),
  issuesSearch: (page) => page.getByTestId("issues-search"),
  issuesEmpty: (page) => page.getByTestId("issues-empty"),
  issuesRowWithout: (page, _side, text) => page.locator('[data-testid^="issue-row-"]').filter({ hasNotText: text }),
  issuesStatusButton: (page) => page.getByTestId("issues-status"),
  issuesStatusItem: (page, _side, key) => page.getByTestId(`issues-status-${key}`),
  issuesFloorButton: (page) => page.getByTestId("issues-floor"),
  issuesFloorItem: (page, _side, key) => page.getByTestId(`issues-floor-${key}`),
  issuesStationButton: (page) => page.getByTestId("issues-station"),
  issuesStationItem: (page, _side, name) => page.getByTestId(`issues-station-${name}`),
  issuesSortButton: (page) => page.getByTestId("issues-sort"),
  issuesSortItem: (page, _side, key) => page.getByTestId(`issues-sort-${key}`),
  // The live row id carries the floor key before the number; the design's does not.
  issuesRow: (page, _side, number) => page.locator(`[data-testid^="issue-row-"][data-testid$="-${number}"]`).first(),
  editFloor: (page) => page.getByTestId("edit-floor"),
  addStation: (page) => page.getByTestId("fe-add"),
  moreTools: (page) => page.getByTestId("fe-more-tools"),
  connectButton: (page) => page.getByTestId("fe-connect"),
  promptEditButton: (page) => page.getByTestId("fe-prompt-edit"),
  rawTab: (page) => page.getByTestId("fe-tab-raw"),
  panelClose: (page) => page.getByTestId("station-panel-close"),
  problemsButton: (page) => page.getByTestId("fe-problems"),
  maxVisitsInput: (page) => page.getByTestId("fe-max_visits"),
  openPullRequestButton: (page) => page.getByTestId("fe-open-pr"),
  searchInput: (page) => page.getByTestId("search-input"),
  activityButton: (page) => page.getByTestId("nav-activity"),
  activityPeriodButton: (page) => page.getByTestId("activity-period"),
  activityPeriodItem: (page, _side, key) => page.getByTestId(`activity-period-${key}`),
  activityFloorButton: (page) => page.getByTestId("activity-floor"),
  activityFloorItem: (page, _side, key) => page.getByTestId(`activity-floor-${key}`),
  activityEventButton: (page) => page.getByTestId("activity-event"),
  activityEventItem: (page, _side, kind) => page.getByTestId(`activity-event-${kind}`),
  activitySearch: (page) => page.getByTestId("activity-search"),
  activityEmpty: (page) => page.getByTestId("activity-empty"),
  activityRowWithout: (page, _side, text) => page.getByTestId("activity-row").filter({ hasNotText: text }),
  activityRow: (page, _side, number) =>
    page.getByTestId("activity-row").filter({ has: page.locator(".ac-id", { hasText: new RegExp(`^(#|[A-Z]-)${number}$`) }) }).first(),
  metricsButton: (page) => page.getByTestId("nav-metrics"),
  metricsPeriodButton: (page) => page.getByTestId("metrics-period"),
  metricsPeriodItem: (page, _side, key) => page.getByTestId(`metrics-period-${key}`),
  metricsFloorButton: (page) => page.getByTestId("metrics-floor"),
  metricsFloorItem: (page, _side, key) => page.getByTestId(`metrics-floor-${key}`),
  metricsStationButton: (page) => page.getByTestId("metrics-station"),
  metricsStationItem: (page, _side, name) => page.getByTestId(`metrics-station-${name}`),
  metricsScale: (page, _side, key) => page.getByTestId(`metrics-scale-${key}`),
  metricsSmall: (page, _side, key) => page.getByTestId(`metrics-small-${key}`),
  metricsLineButton: (page) => page.getByTestId("metrics-line"),
  metricsLine: (page, _side, key) => page.getByTestId(`metrics-line-${key}`),
  metricsWindowButton: (page) => page.getByTestId("metrics-window"),
  metricsWindow: (page, _side, key) => page.getByTestId(`metrics-window-${key}`),
  metricsMonthPrev: (page) => page.getByTestId("metrics-month-prev"),
  metricsMonthNext: (page) => page.getByTestId("metrics-month-next"),
  metricsDay: (page, _side, day) => page.getByTestId(`metrics-day-${day}`),
  tokenCard: (page) => page.getByTestId("token-card"),
  tokenError: (page) => page.getByTestId("token-error"),
  allowCard: (page) => page.getByTestId("allow-card"),
  workItemsEmpty: (page) => page.getByTestId("work-items-empty"),
  githubError: (page) => page.getByTestId("work-items-github-error"),
  unreadableRepos: (page) => page.getByTestId("work-items-unreadable-repos"),
  workItemNotFound: (page) => page.getByTestId("work-item-not-found"),
  workItemOutput: (page) => page.getByTestId("work-item-output"),
  savedBanner: (page) => page.getByTestId("fe-saved"),
  floorCrumb: (page) => page.getByTestId("crumb-factory"),
  fullFloorCrumb: (page) => page.locator(".top-bar").getByText("Full floor", { exact: true }),
  noneOpen: (page) => page.getByText("Live · 0 open", { exact: true }),
  triageStartsOnReady: (page) => page.getByText("factory:ready", { exact: true }),
  // Exempt regions: both pages carry these classes and test ids.
  accountAvatar: (page) => page.locator(".account .avatar"),
  accountName: (page) => page.locator(".account .account-name"),
  sidebarOrg: (page) => page.getByTestId("sidebar-org"),
  // The page's area beside the sidebar and below its top bar, in the old client's main.main and the client's main.app-main.
  pageArea: Object.assign(async (page) => {
    const main = await page.locator("main").first().boundingBox({ timeout: 1000 }).catch(() => null);
    if (!main) return null;
    const bar = await page.locator("main .top-bar").first().boundingBox({ timeout: 1000 }).catch(() => null);
    const top = bar ? bar.y + bar.height : main.y;
    return { x: main.x, y: top, width: main.width, height: main.y + main.height - top };
  }, { shared: true }),
};

const openFloor = (key) => [{ click: "overviewButton" }, { click: "floor", arg: key }];
const editSteps = [...openFloor("core"), { click: "editFloor" }];
const searchState = (name, route, typed) => ({
  name,
  route,
  expect: "search-results",
  steps: [{ click: "overviewButton" }, { type: typed, into: "searchInput" }],
});

const issuesState = (name, route, steps) => ({ name, route, expect: "page-issues", steps: [{ click: "issuesButton" }, ...steps] });
const runPill = { click: "issuesPill", arg: "run" };
const spawnerState = (name, scene) => ({
  name,
  scene: [scene],
  route: "#ticket/12",
  expect: "status-card",
  steps: [{ click: "issuesButton" }, runPill, { click: "issuesRow", arg: "12" }],
});

// The prs-only scene gives core the design's four PRs with its diffs and ages; bugs and minimal match it as they are.
const prsState = (name, route, steps) => ({ name, scene: ["prs-only"], route, expect: "page-prs", steps: [{ click: "prsButton" }, ...steps] });
const prsStatus = (key) => [{ click: "prsStatusButton" }, { click: "prsStatusItem", arg: key }];

// The design's sample history ends on its fixed clock, Mon 23 Nov 2026 14:40; the fixture's ends on the page's day.
const ACTIVITY_CLOCK = "2026-11-23T14:40:00Z";
const activityState = (name, route, steps) => ({
  name,
  route,
  expect: "page-activity",
  clock: ACTIVITY_CLOCK,
  steps: [{ click: "activityButton" }, ...steps],
});
const period = (key) => [{ click: "activityPeriodButton" }, { click: "activityPeriodItem", arg: key }];
const floorItem = (key) => ({ click: "activityFloorItem", arg: key });
const eventItem = (kind) => ({ click: "activityEventItem", arg: kind });

// ref-0035's Metrics page (ref-0034's Usage page): the design's sample merged PRs end on Activity's clock too.
const metricsState = (name, route, steps) => ({
  name,
  route,
  expect: "page-metrics",
  clock: ACTIVITY_CLOCK,
  steps: [{ click: "metricsButton" }, ...steps],
});
const metricsPeriod = (key) => [{ click: "metricsPeriodButton" }, { click: "metricsPeriodItem", arg: key }];
const metricsFloor = (key) => [{ click: "metricsFloorButton" }, { click: "metricsFloorItem", arg: key }];
const metricsStation = (name) => [{ click: "metricsStationButton" }, { click: "metricsStationItem", arg: name }];

// The design names the person "jdoe" with initials JW and the organisation "Acathorp Technologies"; the fixture's
// account is "Account" and its organisation the GitHub owner "example-org".
const EXEMPT = ["accountAvatar", "accountName", "sidebarOrg"];

// The frame alone: the sidebar, its account row and the top bar, with the page's own area below the bar exempted.
const frameState = (name, state) => ({ ...state, name, exempt: ["pageArea"] });

// Go's token sign-in, which the old client never had; the design app draws it as Go does. The wait keeps a page that
// does not answer the hash from passing as a blank one.
const tokenState = (name, route, wait) => ({ name, route, expect: "token-card", steps: [{ goto: route }, { wait }] });

// The Allow page an OAuth authorization request opens, one state of the design's brief each, on the fixture clock.
const allowState = (state) => {
  const route = state === "none" ? "#allow" : `#allow/state=${state}`;
  return { name: state === "none" ? "allow" : `allow-${state}`, route, expect: "allow-card", steps: [{ goto: route }, { wait: "allowCard" }] };
};
const ALLOW_STATES = ["none", "read", "read-some-write", "all-write", "all-write-override", "adding", "custom-expiry", "allowed", "denied", "invalid"];

// Go's other screens the old client never had, which the design app draws as Go does.
const goScreen = (name, route, expect, steps, more = {}) => ({ name, route, expect, steps, ...more });

const states = [
  goScreen("work-items-empty", "#work-items/empty", "work-items-empty", [{ click: "issuesButton" }, { wait: "workItemsEmpty" }], { scene: ["empty"] }),
  goScreen("work-items-github-error", "#work-items/github-error", "work-items-github-error", [{ goto: "#issues/github-error" }, { wait: "githubError" }]),
  goScreen("work-items-unreadable-repo", "#work-items/unreadable-repo", "work-items-unreadable-repo", [
    { goto: "#issues/unreadable-repo" },
    { wait: "unreadableRepos" },
  ]),
  goScreen("work-item-not-found", "#work-item/w-999", "work-item-not-found", [{ goto: "#work-item/999" }, { wait: "workItemNotFound" }]),
  // One of Go's sample work items, whose agent chat Go draws itself, in the old world's frame.
  goScreen("work-item-long-output", "#work-item/w-6/agent=build/scroll=mid", "work-item-output", [
    { goto: "#work-item/w-6/agent=build/scroll=mid" },
    { wait: "workItemOutput" },
  ]),
  // Go's stream fails on a timer, which the paused clock runs only as the state settles, so the banner has no wait.
  goScreen("offline-banner", "#work-item/w-13/agent=build/offline", "offline-banner", [
    { goto: "#work-item/w-13/agent=build/offline" },
    { wait: "workItemOutput" },
  ]),
  // Go's own Minimal floor, Answer to End, with no work items; the old world's Minimal is a different chain.
  goScreen("overview-empty", "#overview/factory=minimal", "page-overview", [
    ...openFloor("minimal"),
    { wait: "stationCard", arg: "answer" },
    { wait: "noneOpen" },
  ], { scene: ["go-floors", "empty"] }),
  // The old world's floors have no w-13, so the page is reached by its address rather than a floor chip.
  goScreen("work-item-from-overview", "#work-item/w-13/back=overview/factory=full", "crumb-factory", [
    { goto: "#work-item/w-13/back=overview/factory=full" },
    { wait: "floorCrumb" },
  ]),
  // Go's own Full floor, which the old world lacks.
  goScreen("edit-saved", "#overview/factory=full/saved/station=triage", "fe-saved", [
    { goto: "#overview/factory=full/saved" },
    { wait: "fullFloorCrumb" },
    { click: "stationCard", arg: "triage" },
    { wait: "triageStartsOnReady" },
    { wait: "savedBanner" },
  ], { scene: ["go-floors"] }),
  tokenState("token", "#token", "tokenCard"),
  tokenState("token-wrong", "#token/state=wrong", "tokenError"),
  tokenState("token-locked", "#token/state=locked", "tokenError"),
  tokenState("token-offline", "#token/state=offline", "tokenError"),
  ...ALLOW_STATES.map(allowState),
  { name: "overview-default", route: "#overview", expect: "building", steps: [{ click: "overviewButton" }] },
  { name: "building-one-floor", scene: ["one-floor"], route: "#overview", expect: "building", steps: [{ click: "overviewButton" }] },
  {
    name: "overview-lift",
    route: "#overview/lift=core",
    expect: "building",
    steps: [{ click: "overviewButton" }, { hover: "floor", arg: "core" }],
  },
  {
    name: "overview-station",
    route: "#overview/at=core.review",
    expect: "building",
    steps: [{ click: "overviewButton" }, { hover: "floorStation", arg: "core-review" }],
  },
  {
    name: "overview-station-bottom",
    route: "#overview/at=bugs.merge",
    expect: "building",
    steps: [{ click: "overviewButton" }, { hover: "floorStation", arg: "bugs-merge" }],
  },
  {
    name: "overview-zoom",
    route: "#overview/zoom=150",
    expect: "building",
    steps: [{ click: "overviewButton" }, ...Array.from({ length: 5 }, () => ({ click: "zoomPlus" }))],
  },
  searchState("search", "#overview/find=co", "co"),
  searchState("search-number", "#overview/find=%2314", "#14"),
  searchState("search-empty", "#overview/find=zzz", "zzz"),
  { name: "floor-bugs", route: "#overview/factory=bugs", expect: "page-overview", steps: openFloor("bugs") },
  { name: "overview-core", scene: ["overview"], route: "#overview/factory=core", expect: "page-overview", steps: openFloor("core") },
  {
    name: "overview-core-station",
    scene: ["overview"],
    route: "#overview/factory=core/station=review",
    expect: "page-overview",
    steps: [...openFloor("core"), { click: "stationCard", arg: "review" }],
  },
  {
    name: "overview-core-zoom",
    scene: ["overview"],
    route: "#overview/factory=core/zoom=80",
    expect: "page-overview",
    steps: [...openFloor("core"), { click: "zoomMinus" }, { click: "zoomMinus" }],
  },
  {
    name: "overview-layout",
    scene: ["overview", "layout"],
    route: "#overview/factory=core/layout=shaped",
    expect: "page-overview",
    steps: openFloor("core"),
  },
  { name: "held-overview", scene: ["held"], route: "#overview/factory=core", expect: "page-overview", steps: openFloor("core") },
  prsState("prs", "#prs", []),
  prsState("prs-merged", "#prs/state=merged", prsStatus("merged")),
  prsState("prs-status-menu", "#prs/state=all/status-menu", [...prsStatus("all"), { click: "prsStatusButton" }]),
  prsState("prs-floor-menu", "#prs/floor=bugs/floor-menu", [{ click: "prsFloorButton" }, { click: "prsFloorItem", arg: "bugs" }, { click: "prsFloorButton" }]),
  prsState("prs-sort-biggest", "#prs/state=all/sort=biggest/sort-menu", [
    ...prsStatus("all"),
    { click: "prsSortButton" },
    { click: "prsSortItem", arg: "biggest" },
    { click: "prsSortButton" },
  ]),
  prsState("prs-search-empty", "#prs/q=zzz", [{ type: "zzz", into: "prsSearch" }, { wait: "prsEmpty" }]),
  { name: "ticket-118", route: "#ticket/118", expect: "page-ticket", steps: [{ goto: "#work-item/118" }] },
  { name: "ticket-140", route: "#work-item/C-19", expect: "page-ticket", steps: [{ goto: "#work-item/140" }] },
  { name: "ticket-42", route: "#work-item/C-5", expect: "page-ticket", steps: [{ goto: "#work-item/42" }] },
  { name: "ticket-39", route: "#work-item/C-4", expect: "page-ticket", steps: [{ goto: "#work-item/39" }] },
  // ref-0038: a title too long for one line wraps to a second; the floor button stays beside the first.
  { name: "ticket-9-long-title", route: "#work-item/M-1", expect: "page-ticket", steps: [{ goto: "#work-item/M-9" }] },
  // ref-0039: a title too long for two lines is cut at the second with …; the full title is its tooltip.
  { name: "ticket-51-long-title-cut", route: "#work-item/B-4", expect: "page-ticket", steps: [{ goto: "#work-item/B-51" }] },
  // ref-0032: one Timeline row per agent, Review (1) and Review (2) around a Fix.
  { name: "ticket-118-agents", scene: ["agents"], route: "#ticket/118", expect: "ticket-timeline", steps: [{ goto: "#work-item/118" }] },
  // ref-0032: the banner names the running agent, Review (2), not the station alone.
  { name: "ticket-118-agents-banner", scene: ["agents"], route: "#ticket/118", expect: "status-card", steps: [{ goto: "#work-item/118" }] },
  // ref-0032: an agent's own page, opening with the handoff from the agent before; Review twice, so each links the other.
  {
    name: "ticket-118-agent-review-2",
    scene: ["agents"],
    route: "#ticket/118/agent=review-2",
    expect: "page-agent",
    steps: [{ goto: "#work-item/118/agent/review/2" }],
  },
  {
    name: "ticket-118-agent-review-1",
    scene: ["agents"],
    route: "#ticket/118/agent=review-1",
    expect: "page-agent",
    steps: [{ goto: "#work-item/118/agent/review/1" }],
  },
  // ref-0032: Build waiting on one spawn with two back. Reached through Work items (Running), so the breadcrumb starts at
  // Work items as the design's route without back= does.
  spawnerState("ticket-12-spawns-back", "spawns-back"),
  {
    name: "ticket-118-back-building",
    route: "#work-item/118/back=building",
    expect: "page-ticket",
    steps: [{ click: "overviewButton" }, { hover: "floorStation", arg: "core-review" }, { click: "stationRow", arg: "118" }],
  },
  {
    name: "ticket-118-back-floor",
    route: "#work-item/118/back=floor",
    expect: "page-ticket",
    steps: [...openFloor("core"), { click: "ticketChip", arg: "118" }],
  },
  {
    name: "ticket-118-back-activity",
    route: "#work-item/118/back=activity",
    expect: "page-ticket",
    clock: ACTIVITY_CLOCK,
    steps: [{ click: "activityButton" }, { click: "activityRow", arg: "118" }],
  },
  {
    name: "ticket-140-back-issues",
    route: "#work-item/140/back=issues",
    expect: "page-ticket",
    steps: [{ click: "issuesButton" }, { click: "issuesRow", arg: "140" }],
  },
  {
    name: "ticket-127-done",
    route: "#work-item/127/done-open",
    expect: "page-ticket",
    steps: [{ goto: "#work-item/127" }],
  },
  { name: "inbox", route: "#inbox", expect: "page-inbox", steps: [{ click: "inboxTile" }] },
  { name: "inbox-ask-menu", route: "#inbox/ask-menu", expect: "page-inbox", steps: [{ click: "inboxTile" }, { click: "inboxAskButton" }] },
  {
    name: "inbox-ask-merge",
    route: "#inbox/ask=merge",
    expect: "page-inbox",
    steps: [{ click: "inboxTile" }, { click: "inboxAskButton" }, { click: "inboxAskItem", arg: "merge" }],
  },
  { name: "inbox-floor-menu", route: "#inbox/floor-menu", expect: "page-inbox", steps: [{ click: "inboxTile" }, { click: "inboxFloorButton" }] },
  {
    name: "inbox-filtered-empty",
    route: "#inbox/ask=failed/floor=bugs",
    expect: "page-inbox",
    steps: [
      { click: "inboxTile" },
      { click: "inboxAskButton" },
      { click: "inboxAskItem", arg: "failed" },
      { click: "inboxFloorButton" },
      { click: "inboxFloorItem", arg: "bugs" },
      { wait: "inboxEmpty" },
    ],
  },
  { name: "inbox-empty", route: "#inbox/q=zzz", expect: "page-inbox", steps: [{ click: "inboxTile" }, { type: "zzz", into: "inboxSearch" }, { wait: "inboxEmpty" }] },
  // A jump: the design opens it with no back=, and both pages start its path at Work items.
  { name: "ticket-57-from-inbox", route: "#work-item/57", expect: "page-ticket", steps: [{ click: "inboxTile" }, { click: "inboxRow", arg: "57" }] },
  issuesState("issues", "#issues", []),
  issuesState("issues-need", "#issues/state=need", [{ click: "issuesPill", arg: "need" }]),
  issuesState("issues-failed", "#issues/state=fail", [{ click: "issuesPill", arg: "fail" }]),
  issuesState("issues-running", "#issues/state=run", [runPill]),
  // ref-0032: a row's second line names its agent, Review (2) · Working.
  { ...issuesState("issues-running-agents", "#issues/state=run", [runPill]), scene: ["agents"] },
  issuesState("issues-done", "#issues/state=done", [{ click: "issuesPill", arg: "done" }]),
  issuesState("issues-search", "#issues/state=run/q=seat", [runPill, { type: "seat", into: "issuesSearch" }, { gone: "issuesRowWithout", arg: "seat" }]),
  issuesState("issues-search-empty", "#issues/q=zzz", [{ type: "zzz", into: "issuesSearch" }, { wait: "issuesEmpty" }]),
  issuesState("issues-station", "#issues/state=run/station=review", [
    runPill,
    { click: "issuesStationButton" },
    { click: "issuesStationItem", arg: "review" },
  ]),
  issuesState("issues-station-menu", "#issues/state=run/station-menu", [runPill, { click: "issuesStationButton" }]),
  issuesState("issues-status-menu", "#issues/status-menu", [{ click: "issuesStatusButton" }]),
  issuesState("issues-floor-menu", "#issues/state=run/floor-menu", [runPill, { click: "issuesFloorButton" }]),
  issuesState("issues-floor", "#issues/state=run/floor=minimal", [runPill, { click: "issuesFloorButton" }, { click: "issuesFloorItem", arg: "minimal" }]),
  issuesState("issues-sort-menu", "#issues/sort-menu", [{ click: "issuesSortButton" }]),
  issuesState("issues-sort-number", "#issues/state=run/sort=number", [runPill, { click: "issuesSortButton" }, { click: "issuesSortItem", arg: "number" }]),
  activityState("activity", "#activity", []),
  activityState("activity-24h", "#activity/period=24h", period("24h")),
  activityState("activity-30d", "#activity/period=30d", period("30d")),
  activityState("activity-90d", "#activity/period=90d", period("90d")),
  activityState("activity-max", "#activity/period=max", period("max")),
  activityState("activity-floor-menu", "#activity/floor=core/floor-menu", [{ click: "activityFloorButton" }, floorItem("core")]),
  activityState("activity-event-menu", "#activity/event=fail,need/event-menu", [{ click: "activityEventButton" }, eventItem("fail"), eventItem("need")]),
  activityState("activity-period-menu", "#activity/period-menu", [{ click: "activityPeriodButton" }]),
  activityState("activity-filtered", "#activity/floor=bugs/event=fail,need/period=30d", [
    { click: "activityFloorButton" },
    floorItem("bugs"),
    { click: "activityEventButton" },
    eventItem("fail"),
    eventItem("need"),
    ...period("30d"),
  ]),
  activityState("activity-search", "#activity/q=invoices", [{ type: "invoices", into: "activitySearch" }, { gone: "activityRowWithout", arg: "invoices" }]),
  activityState("activity-empty", "#activity/q=zzz", [{ type: "zzz", into: "activitySearch" }, { wait: "activityEmpty" }]),
  metricsState("metrics", "#metrics", []),
  frameState("frame-issues", issuesState("issues", "#issues", [])),
  frameState("frame-overview", { route: "#overview", expect: "building", steps: [{ click: "overviewButton" }] }),
  frameState("frame-metrics", metricsState("metrics", "#metrics", [])),
  metricsState("metrics-7d", "#metrics/period=7d", metricsPeriod("7d")),
  metricsState("metrics-30d", "#metrics/period=30d", metricsPeriod("30d")),
  metricsState("metrics-period-menu", "#metrics/period-menu", [{ click: "metricsPeriodButton" }]),
  metricsState("metrics-range-menu", "#metrics/period=2026-11-12..2026-11-16/period-menu", [{ goto: "#metrics/period=2026-11-12..2026-11-16/period-menu" }]),
  metricsState("metrics-calendar-month", "#metrics/period-menu/month=2026-10", [{ click: "metricsPeriodButton" }, { click: "metricsMonthPrev" }]),
  metricsState("metrics-calendar-start", "#metrics/period-menu/start=2026-11-03", [{ click: "metricsPeriodButton" }, { click: "metricsDay", arg: "2026-11-03" }]),
  metricsState("metrics-floor-menu", "#metrics/floor=core/floor-menu", [...metricsFloor("core"), { click: "metricsFloorButton" }]),
  metricsState("metrics-station-menu", "#metrics/station-menu", [{ click: "metricsStationButton" }]),
  metricsState("metrics-station", "#metrics/station=spec", metricsStation("spec")),
  metricsState("metrics-log", "#metrics/scale=log", [{ click: "metricsScale", arg: "log" }]),
  metricsState("metrics-small-hidden", "#metrics/small=hide", [{ click: "metricsSmall", arg: "hide" }]),
  metricsState("metrics-hover", "#metrics/hover=2002", [{ goto: "#metrics/hover=2002" }]),
  metricsState("metrics-hover-small", "#metrics/hover=2001", [{ goto: "#metrics/hover=2001" }]),
  metricsState("metrics-line-weighted-median", "#metrics/line=weighted-median", [{ click: "metricsLineButton" }, { click: "metricsLine", arg: "weighted-median" }]),
  metricsState("metrics-line-off", "#metrics/line=off", [{ click: "metricsLineButton" }, { click: "metricsLine", arg: "off" }]),
  metricsState("metrics-window-7", "#metrics/window=7", [{ click: "metricsWindowButton" }, { click: "metricsWindow", arg: 7 }]),
  metricsState("metrics-line-menu", "#metrics/line-menu", [{ click: "metricsLineButton" }]),
  metricsState("metrics-filtered", "#metrics/floor=bugs/station=build/period=30d", [...metricsFloor("bugs"), ...metricsStation("build"), ...metricsPeriod("30d")]),
  metricsState("metrics-empty", "#metrics/floor=minimal/station=spec", [...metricsFloor("minimal"), ...metricsStation("spec")]),
  { name: "edit", scene: ["overview"], route: "#overview/factory=core/edit", expect: "page-overview", steps: editSteps },
  {
    name: "edit-layout-moved",
    scene: ["overview", "layout-moved"],
    route: "#overview/factory=core/edit/layout=moved",
    expect: "page-overview",
    steps: editSteps,
  },
  {
    name: "edit-wait",
    scene: ["overview"],
    route: "#overview/factory=core/edit/station=spec_review",
    expect: "page-overview",
    steps: [...editSteps, { click: "stationCard", arg: "spec_review" }],
  },
  {
    name: "edit-terminal",
    scene: ["overview"],
    route: "#overview/factory=core/edit/station=done",
    expect: "page-overview",
    steps: [...editSteps, { click: "stationCard", arg: "done" }],
  },
  {
    name: "edit-line-selected",
    scene: ["overview"],
    route: "#overview/factory=core/edit/line=merge,build",
    expect: "fe-line-handle-a1",
    steps: [...editSteps, { click: "edgeLabel", arg: "conflict" }],
  },
  {
    name: "edit-line-shaped",
    scene: ["overview", "layout"],
    route: "#overview/factory=core/edit/layout=shaped/line=merge,build",
    expect: "fe-line-handle-a1",
    steps: [...editSteps, { click: "edgeLabel", arg: "conflict" }],
  },
  {
    name: "edit-station",
    scene: ["overview"],
    route: "#overview/factory=core/edit/station=review",
    expect: "fe-properties",
    steps: [...editSteps, { click: "stationCard", arg: "review" }],
  },
  // ref-0033's STARTS ON panel; the design's triage starts on label feature, the fixture's on factory:triage.
  {
    name: "edit-triage",
    scene: ["overview"],
    route: "#overview/factory=core/edit/station=triage",
    expect: "fe-starts-on",
    steps: [...editSteps, { click: "stationCard", arg: "triage" }],
  },
  {
    name: "edit-prompt",
    scene: ["overview"],
    route: "#overview/factory=core/edit/station=review/prompt-edit",
    expect: "fe-properties",
    steps: [...editSteps, { click: "stationCard", arg: "review" }, { click: "promptEditButton" }],
  },
  {
    name: "edit-raw",
    scene: ["overview"],
    route: "#overview/factory=core/edit/station=review/raw",
    expect: "fe-raw",
    steps: [...editSteps, { click: "stationCard", arg: "review" }, { click: "rawTab" }],
  },
  {
    name: "edit-all-tools",
    scene: ["overview"],
    route: "#overview/factory=core/edit/station=build/all-tools",
    expect: "fe-properties",
    steps: [...editSteps, { click: "stationCard", arg: "build" }, { click: "moreTools" }],
  },
  {
    name: "edit-connect",
    scene: ["overview"],
    route: "#overview/factory=core/edit/station=review/connect",
    expect: "fe-connect-menu",
    steps: [...editSteps, { click: "stationCard", arg: "review" }, { click: "connectButton" }],
  },
  // The design names its added station station_1 and ours is station-1; the card ids differ only in the selected route.
  {
    name: "edit-added",
    scene: ["overview"],
    route: "#overview/factory=core/edit/station=station_1/draft=add",
    expect: "fe-properties",
    steps: [...editSteps, { click: "addStation" }],
  },
  {
    name: "edit-problems",
    scene: ["overview"],
    route: "#overview/factory=core/edit/draft=add/problems",
    expect: "fe-problems-menu",
    steps: [...editSteps, { click: "addStation" }, { click: "panelClose" }, { click: "problemsButton" }],
  },
  {
    name: "edit-change",
    scene: ["overview"],
    route: "#overview/factory=core/edit/station=review/draft=change",
    expect: "fe-properties",
    steps: [...editSteps, { click: "stationCard", arg: "review" }, { type: "4", into: "maxVisitsInput" }],
  },
  {
    name: "edit-pending",
    scene: ["overview"],
    route: "#overview/factory=core/pending-edit=core",
    expect: "fe-pending",
    steps: [...editSteps, { click: "stationCard", arg: "review" }, { type: "4", into: "maxVisitsInput" }, { click: "openPullRequestButton" }],
  },
  // The design shows a minimal-template floor as bugs; the fixture serves station files for minimal only.
  {
    name: "edit-minimal",
    route: "#overview/factory=bugs/edit/station=review",
    expect: "fe-properties",
    steps: [...openFloor("minimal"), { click: "editFloor" }, { click: "stationCard", arg: "review" }],
  },
];

export default states.map((state) => ({ ...state, exempt: [...EXEMPT, ...(state.exempt ?? [])] }));
