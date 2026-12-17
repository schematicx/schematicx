# Metrics design

Adds the Metrics page and its sidebar row. The page shows, for the merged PRs of a period, the median tokens per 100 changed lines, the change against the same number of days before, the count, and a chart of every PR with a trend line.

**Source:** the old client at `723c29a5`: `web/src/components/MetricsPage.tsx`, `components/FilterRow.tsx`, `lib/usage.ts`, `lib/text.ts`, the `.us-*` rules of `styles/links-activity.css` and the `.filter-row`/`.fr-*` rules of `styles/pages.css`, and the sample PRs of `web/src/fixtures/usage.ts`. They are here as `src/components/MetricsPage.tsx`, `src/components/FilterRow.tsx`, `src/lib/usage.ts`, `src/lib/text.ts`, `src/styles/metrics.css` and `src/data/usage.ts`, with the changes listed under "Changed from the old client".

**Build and check:**

```
npm ci
npx playwright install chromium     # once per machine: npm ci doesn't fetch the browser
npm run check                            # vite build into refs/app.html, then a screenshot per route
node tools/compare.mjs main changes/metrics
```

## Routes

The 20 Metrics states are in `ROUTES` in `src/router.ts`. They render on a fixed today, `2026-11-23T14:40:00Z` (Monday 23 Nov), so the sample PRs and the chart don't move with the clock. They are in `routes.json` with that `clock`, so `web/pixel-diff/check-design.mjs` compares each against the client's Metrics page (`web/src/components/MetricsPage.tsx`, documented in `docs/web-api.md`).

| Name | Hash | Shows |
| --- | --- | --- |
| `metrics` | `#metrics` | Factory All, Station All, Last 2 weeks (10–23 Nov): 81k tokens per 100 changed lines, ↓ 4% against the 14 days before, 154 merged PRs, and the chart with the 3-day ratio line. |
| `metrics-7d` | `#metrics/period=7d` | The last 7 days: one x-axis label a day. |
| `metrics-30d` | `#metrics/period=30d` | The last 30 days: a label every fifth day. |
| `metrics-period-menu` | `#metrics/period-menu` | The period menu: the presets with Last 2 weeks checked, Custom, and October and November with the period filled and today ringed. |
| `metrics-range-menu` | `#metrics/period=2026-11-12..2026-11-16/period-menu` | A custom period, 12–16 Nov: Custom checked, the five days filled. |
| `metrics-calendar-month` | `#metrics/period-menu/month=2026-10` | The calendar moved back a month: September and October. |
| `metrics-calendar-start` | `#metrics/period-menu/start=2026-11-03` | A first day clicked: 3 Nov marked, the foot reads "3 Nov – pick the last day". |
| `metrics-factory-menu` | `#metrics/factory=core/factory-menu` | The Factory menu on core: All factories, bugs, core (checked) and minimal, each with its dot and the period's PR count. |
| `metrics-station-menu` | `#metrics/station-menu` | The Station menu: All stations, then every station that spent tokens, in route order. |
| `metrics-station` | `#metrics/station=spec` | Only the Spec station's tokens, so only core's PRs. |
| `metrics-log` | `#metrics/scale=log` | The log scale, Log pressed. |
| `metrics-small-hidden` | `#metrics/small=hide` | PRs under 20 lines left off the chart and the legend, Hide pressed. |
| `metrics-hover` | `#metrics/hover=2002` | The card of C-31, a 7,000-line PR: title, tokens per 100 lines, lines and merge time. |
| `metrics-hover-small` | `#metrics/hover=2001` | The card of B-14, a 1-line PR above the scale, drawn at the top with an arrow and the note that it is not in the median. |
| `metrics-line-weighted-median` | `#metrics/line=weighted-median` | The trend line as the 3-day median weighted by lines. |
| `metrics-line-off` | `#metrics/line=off` | No trend line, and none in the legend. |
| `metrics-window-7` | `#metrics/window=7` | The ratio line over a 7-day window. |
| `metrics-line-menu` | `#metrics/line-menu` | The Line menu: Ratio (checked), Weighted median, Median, Off. |
| `metrics-filtered` | `#metrics/factory=bugs/station=build/period=30d` | bugs, Build and the last 30 days together. |
| `metrics-empty` | `#metrics/factory=minimal/station=spec` | minimal with Spec, a station it doesn't have: "No merged PRs in this period." |

The page reads its hash with `metricsRouteFromHash` in `src/lib/usage.ts`: `#metrics` then `/key=value` segments (`factory`, `station`, `period`, `scale`, `small`, `line`, `window`, `month`, `start`, `hover`) and one `<menu>-menu` flag (`factory`, `station`, `period`, `line`, `window`). Clicks write the hash back with `metricsHash`, leaving defaults out. `#usage` is not the Metrics page: it opens Work items, like any unknown page.

## Changed from the old client

- **Floor is factory.** The picker is `metrics-factory` labelled "Factory", its items `metrics-factory-<key>` with "All factories" first; the hash segments are `factory=` and `factory-menu`. `floor=` and `floor-menu` are not read, so `#metrics/floor=core` shows all factories. `MergedPullRequest.floor` is `factory`.
- **Three factories:** bugs (B), core (C, the eight stations triage to merge) and minimal (M, triage, build, review, merge), ordered by key as the old client's server listed them, with its colours. bugs runs the minimal chain.
- **The page bar is the design's:** `.bar` with `bar-title` "Metrics", over a scrolling column of `--col-list` (700px), as on Work items. The old `TopBar` and `.page`/`.list-page` boxes are gone.
- **The sample PRs are the same draws.** `src/data/usage.ts` is the old generator draw for draw (seed 11, B-14, C-31 and the nine cheaper core PRs), on the fixed today instead of the page's clock.
- **FilterRow has no search field.** Metrics doesn't use one; the pickers, the ⇅ or value menu and the side panel are unchanged.
- **Only what the page needs from `lib/text.ts`:** `cleanText` and `clockTime`. `lib/usage.ts` drops `useUsage` (the fetch) and `METRICS_START`.
- **Sidebar:** a second row, `nav-metrics` "Metrics" with the old bar-chart icon, under Work items. `aria-current="page"` is on the row of the open page. The row moves nothing above it, so the 18 existing states change only by the new row, which the client's sidebar has too.

The `--usage-*`, `--filter-*` and `--card-pop*` tokens the page uses are already in `src/styles/theme.css`, so `mvp-tokens.css` is unchanged.

## For the client issue

Copy `src/components/MetricsPage.tsx`, `FilterRow.tsx`, `src/lib/usage.ts`, `src/lib/text.ts` (merging with the client's own), `src/styles/metrics.css` and the new types of `src/data/types.ts` into `web/src/` at the same paths; seed the fixtures from `src/data/usage.ts` with the fixed today. Route `#metrics…` to the page with `<Shell page="metrics">`, and add the 20 routes above to `routes.json` and `web/pixel-diff/states/app.mjs`.
