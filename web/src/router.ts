import { useEffect, useState } from 'react';

/**
 * The hash router: `#<page>[/<id>][/key=value...]`.
 * A segment without "=" after the page is the id (the first one) or a flag ("empty", "offline").
 *
 *   #token                               #token/state=wrong|locked|offline
 *   #allow/request=<id>                  #allow  #allow/state=read|read-some-write|all-write|...   (fixtures page)
 *   #work-items                          #work-items/empty  #work-items/github-error  #work-items/jira-error  #work-items/unreadable-repo  #work-items/q=csv
 *   #work-item/w-13                      #work-item/w-13/agent=build  #work-item/w-13/agent=build/offline
 *   #work-item/w-6/agent=build/scroll=mid
 *   #prs[/state=need|merged|all][/floor=<key>][/q=<text>][/sort=newest|oldest|biggest][/status-menu]...   (read in full by prsRouteFromHash)
 *   #inbox[/q=<text>][/ask=question|merge|failed|blocked][/floor=<key>][/ask-menu|/floor-menu]   (read in full by inboxRouteFromHash)
 *   #inbox/empty
 *   #overview                            #overview/factory=full  #overview/factory=full/station=triage
 *   #issues[/state=need|fail|run|done][/q=<text>][/floor=<key>][/station=<name>][/sort=waiting|recent|number]
 *     [/sort-menu][/station-menu][/status-menu][/floor-menu]                 (read in full by issuesRouteFromHash)
 *   #activity[/q=csv][/floor=full,minimal][/event=merged,fail][/period=7d][/floor-menu|/event-menu|/period-menu]   (read in full by activityRouteFromHash)
 *   #metrics[/factory=core][/station=spec][/period=30d][/factory-menu]...   (read in full by metricsRouteFromHash)
 *
 * `#allow/request=<id>` is the Allow page of a live OAuth authorization request, behind the token page. `#allow` and
 * `#allow/state=<name>` are its states of ALLOW_STATES on the fixtures page, drawn on the fixture clock.
 *
 * `#inbox` lists the work items of every factory waiting for the person: a question, a failure or a hold. Its Asks
 * picker (`ask=`) and Floor picker (`floor=`) narrow the list; an unknown value is All.
 *
 * `#overview` shows the building of every factory, one floor each, `#overview/factory=<key>` that factory's map, and an
 * unknown key "No such factory". `station=<name>` opens that station's panel. `edit` opens the factory's draft to edit, where
 * `prompt=edit` opens the station's prompt as text and `tab=raw` its file's whole text.
 *
 * `agent=` opens one agent's chat: `<station>` for the newest agent at that station, `<station>-<k>` for its agent k.
 * `#work-item/<id>/agent/<station>/<k>`, the old client's address of an agent, opens agent k of the station in its chat.
 */
export interface Route {
  page: string;
  id?: string;
  params: Record<string, string>;
  flags: Set<string>;
  /** The agent of `#work-item/<id>/agent/<station>/<k>`. */
  agent?: { station: string; number: number };
}

// A malformed escape such as `%` is kept as typed instead of failing the page.
function decodeSegment(part: string): string {
  try {
    return decodeURIComponent(part);
  } catch {
    return part;
  }
}

export function parseRoute(hash: string): Route {
  const parts = hash.replace(/^#/, '').split('/').filter(Boolean).map(decodeSegment);
  const route: Route = { page: parts[0] || 'work-items', params: {}, flags: new Set() };
  const [, , word, station, number] = parts;
  const named = route.page === 'work-item' && word === 'agent' && station !== undefined && /^[1-9]\d*$/.test(number ?? '');
  if (named) route.agent = { station, number: Number(number) };
  const rest = named ? [...parts.slice(1, 2), ...parts.slice(5)] : parts.slice(1);
  for (const part of rest) {
    const eq = part.indexOf('=');
    if (eq > 0) route.params[part.slice(0, eq)] = part.slice(eq + 1);
    else if (!route.id && route.page === 'work-item') route.id = part;
    else route.flags.add(part);
  }
  return route;
}

export function useRoute(): Route {
  const [route, setRoute] = useState(() => parseRoute(window.location.hash));
  useEffect(() => {
    const onHash = () => setRoute(parseRoute(window.location.hash));
    window.addEventListener('hashchange', onHash);
    return () => window.removeEventListener('hashchange', onHash);
  }, []);
  return route;
}

/** Named routes to some of the demo page's states; `web/pixel-diff/states/app.mjs` lists them all. */
export const ROUTES: { name: string; hash: string; shows: string }[] = [
  { name: 'token', hash: '#token', shows: 'The approved token page, empty; Continue enabled.' },
  { name: 'token-wrong', hash: '#token/state=wrong', shows: 'A pasted token (dots) with a red border and “That token is not valid.”' },
  { name: 'token-locked', hash: '#token/state=locked', shows: '“Too many attempts. Try again in 12 minutes.” Continue disabled.' },
  { name: 'token-offline', hash: '#token/state=offline', shows: '“The server could not be reached. Try again.”' },
  { name: 'allow', hash: '#allow', shows: 'The Allow page with nothing picked, Advanced folded, 30 days; Allow disabled with “Pick an access level to allow.”' },
  { name: 'allow-read', hash: '#allow/state=read', shows: 'Read only picked; Allow reads “Allow read only”.' },
  { name: 'allow-read-some-write', hash: '#allow/state=read-some-write', shows: 'No level; Advanced open with the five read tools, retry and reply. “Allow 7 permissions”.' },
  { name: 'allow-all-write', hash: '#allow/state=all-write', shows: 'Read and write picked, the overrides not in. “Allow read and write”.' },
  { name: 'allow-all-write-override', hash: '#allow/state=all-write-override', shows: 'No level; Advanced open with read, write and end_work_item. “Allow 10 permissions”.' },
  { name: 'allow-adding', hash: '#allow/state=adding', shows: 'As read-some-write, with the “+ Add” list open: stop_run, refresh_issue and the three overrides.' },
  { name: 'allow-custom-expiry', hash: '#allow/state=custom-expiry', shows: 'Read only, Custom picked with 45 days, “until 17 Dec”.' },
  { name: 'allow-allowed', hash: '#allow/state=allowed', shows: '“Claude Code is connected”, the name, the count of permissions and the end date.' },
  { name: 'allow-denied', hash: '#allow/state=denied', shows: '“Claude Code was not connected”: it can’t see or change anything in this factory.' },
  { name: 'allow-invalid', hash: '#allow/state=invalid', shows: '“This request can’t be used”: start again from Claude Code.' },
  { name: 'work-items', hash: '#work-items', shows: 'Eight work items, newest first: issue number and title, repository, station, start time, status.' },
  { name: 'work-items-empty', hash: '#work-items/empty', shows: 'No work items yet, and how to start one: label an issue ready in acme/layout-studio or acme/billing.' },
  { name: 'work-items-github-error', hash: '#work-items/github-error', shows: 'A red line above the list: GitHub can’t be read, gh is not signed in, run gh auth login. The list still shows.' },
  { name: 'work-items-jira-error', hash: '#work-items/jira-error', shows: 'A red line above the list: some or all Jira projects can’t be read, set JIRA_AUTHORIZATION in the gateway’s environment. The list still shows.' },
  { name: 'work-items-unreadable-repo', hash: '#work-items/unreadable-repo', shows: 'A red line above the list: example/example can’t be read, check the name and that the GitHub key has access to it. The list still shows.' },
  { name: 'work-items-search', hash: '#work-items/q=csv', shows: 'Search by title, one match.' },
  { name: 'work-items-search-empty', hash: '#work-items/q=zzz', shows: 'Search with no match.' },
  { name: 'work-item-running', hash: '#work-item/w-13', shows: 'The work item page: title, source line, “Build is running” banner with Open Build, Timeline, Issue.' },
  { name: 'work-item-done', hash: '#work-item/w-12', shows: 'The work item page with “Docs finished” and how long it ran.' },
  { name: 'work-item-failed', hash: '#work-item/w-11', shows: 'The work item page with “Build failed”, the reason, Retry and Open Build.' },
  { name: 'work-item-not-found', hash: '#work-item/w-999', shows: 'An unknown work item address, with Back to Work items.' },
  { name: 'work-item-running-chat', hash: '#work-item/w-13/agent=build', shows: 'The Build chat: the issue, the agent’s messages and tool calls, Thinking.' },
  { name: 'work-item-done-chat', hash: '#work-item/w-12/agent=docs', shows: 'The Docs chat: the final summary and the Done outcome.' },
  { name: 'work-item-failed-chat', hash: '#work-item/w-11/agent=build', shows: 'The Build chat ending in the Failed outcome with the reason and Retry.' },
  { name: 'work-item-long-output', hash: '#work-item/w-6/agent=build/scroll=mid', shows: 'A long run (40+ entries) scrolled to the middle, with Latest ↓.' },
  { name: 'offline-banner', hash: '#work-item/w-13/agent=build/offline', shows: 'The running chat with the strip saying live updates stopped and the page is polling.' },
  { name: 'building', hash: '#overview', shows: 'The building: Full and Minimal as floors 1 and 2, each with its letter, colour and name and a block per agent station; a click opens that floor’s map.' },
  { name: 'overview', hash: '#overview/factory=full', shows: 'The Full factory’s map: START on Triage, pass/changes and merged/conflict labels, the dashed Build to Implement line, End, chips with +1 at Build, “Live · 4 open”.' },
  { name: 'overview-station', hash: '#overview/factory=full/station=triage', shows: 'The map with Triage’s panel open: Starts on label factory:ready and its one work item.' },
  { name: 'overview-zoom', hash: '#overview/factory=full/zoom=80', shows: 'The map at 80%.' },
  { name: 'overview-empty', hash: '#overview/factory=minimal', shows: 'The Minimal factory’s map with no work items: Answer and End cards, “Live · 0 open”.' },
  { name: 'work-item-from-overview', hash: '#work-item/w-13/back=overview/factory=full', shows: 'The running work item opened from a chip, with the breadcrumb Full › #142 Snap guides between frames.' },
  { name: 'edit', hash: '#overview/factory=full/edit', shows: 'Full in edit mode: + Add, Reset layout, the tip, “0 stations changed”, Discard, Save and Done editing disabled or plain.' },
  { name: 'edit-layout-moved', hash: '#overview/factory=full/edit/layout=moved/moved=review', shows: 'Full in edit mode with its stored layout: Review moved under Triage, its lines drawn to where it is.' },
  { name: 'edit-line-selected', hash: '#overview/factory=full/edit/line=merge:build', shows: 'Full in edit mode with the Merge to Build line selected: drawn in blue with its end and segment handles, Reset line disabled.' },
  { name: 'edit-line-shaped', hash: '#overview/factory=full/edit/layout=shaped/line=merge:build/shaped', shows: 'The Merge to Build line selected with its stored shape: its bottom segment moved down under the cards, Reset line enabled.' },
  { name: 'edit-prompt', hash: '#overview/factory=full/edit/station=build/prompt=edit', shows: 'Build’s prompt open as text to edit.' },
  { name: 'edit-raw', hash: '#overview/factory=full/edit/station=build/tab=raw', shows: 'Build’s Raw tab: the station file as written.' },
  { name: 'edit-problems', hash: '#overview/factory=full/edit/draft=problems/menu=problems/station=triage', shows: '“3 problems” open, badges on Triage, Review and Merge, and the label problem under Triage’s label.' },
  { name: 'edit-station', hash: '#overview/factory=full/edit/station=build', shows: 'Build’s edit panel: starts_on, six tools and “more tools”, next, waits_for, spawns, context, provider, model, time_limit, max_visits, prompt.' },
  { name: 'edit-triage', hash: '#overview/factory=full/edit/station=triage', shows: 'Triage’s edit panel: starts_on with the label factory:ready, no schedule, manual off.' },
  { name: 'edit-wait', hash: '#overview/factory=full/edit/draft=wait/station=sign-off', shows: 'A wait station Sign off between Review and Merge, its panel showing waits_for and next only.' },
  { name: 'edit-all-tools', hash: '#overview/factory=full/edit/station=build/tools=all', shows: 'Build’s panel with every tool a station may list.' },
  { name: 'edit-connect', hash: '#overview/factory=full/edit/station=review/connect', shows: 'Review’s outcomes pass and changes, and the “connect to…” menu open.' },
  { name: 'edit-change', hash: '#overview/factory=full/edit/draft=changed/refusal', shows: '“2 stations changed” and the server’s refusal of Save with its problem.' },
  { name: 'edit-pending', hash: '#overview/factory=minimal/pending', shows: 'Minimal’s map with Edit factory and “Pull request opened” with its link.' },
  { name: 'edit-minimal', hash: '#overview/factory=minimal/edit/draft-dropped', shows: 'Minimal in edit mode, saved by pull request, with the dropped-draft note.' },
  { name: 'edit-saved', hash: '#overview/factory=full/saved/station=triage', shows: 'Full after Save: “Saved” and Triage’s panel with Edit this station.' },
  { name: 'edit-added', hash: '#overview/factory=full/edit/draft=added/station=new-station/ask=discard', shows: 'A new station added, “1 station changed”, and “Discard all unsaved changes?”.' },
  { name: "issues", hash: "#issues", shows: "The Issues page: every work item with its status dot, number, title, station and reason; Status All with its count." },
  { name: "issues-need", hash: "#issues/state=need", shows: "Status Needs you: the one work item waiting for a reply." },
  { name: "issues-status-menu", hash: "#issues/status-menu", shows: "The Status menu open: All, Needs you, Failed, Running and Done, each with its dot and count." },
  { name: "issues-search", hash: "#issues/q=snap", shows: "The search “snap”: only “Snap guides between frames” is listed; the Status counts stay those of every work item." },
  { name: "issues-floor", hash: "#issues/floor=full", shows: "Floor Full: only full's work items, with the Status counts of full's alone." },
  { name: "issues-floor-menu", hash: "#issues/floor-menu", shows: "The Floor menu open: All floors, Full and Minimal, each with its colour dot and its count under All." },
  { name: "issues-station", hash: "#issues/station=Build", shows: "Station Build: only the work items at Build, of every factory, with the Status and Floor counts of Build's alone." },
  { name: "issues-station-menu", hash: "#issues/station-menu", shows: "The Station menu open: All stations, then every factory's agent stations once each, in factory then route order, each with its count under All; the wait station Approval is left out." },
  { name: "issues-sort-menu", hash: "#issues/sort-menu", shows: "The Sort menu open: Longest waiting (checked, All's own sort), Newest and Number." },
  { name: "issues-empty", hash: "#issues/empty", shows: "No work items: “No work items yet”." },
  { name: 'inbox', hash: '#inbox', shows: 'The Inbox of the old world: the work items waiting for the person, newest first, each a Work items row with its status dot, ref and title, and under them the station that asks and why: three waiting for an answer or a merge and one failed.' },
  { name: 'inbox-empty', hash: '#inbox/empty', shows: 'An empty Inbox: “Nothing waiting for you”.' },
  { name: 'inbox-search', hash: '#inbox/q=snap', shows: 'The Inbox searched by title: only the failed “Snap guides between frames”.' },
  { name: 'inbox-ask-menu', hash: '#inbox/ask-menu', shows: 'The Asks menu open: All 4, Answer 1, Merge 2 and Failed 1, All checked.' },
  { name: 'inbox-ask-merge', hash: '#inbox/ask=merge', shows: 'Asks Merge: only the two work items waiting for you to merge their pull request.' },
  { name: 'inbox-floor-menu', hash: '#inbox/floor-menu', shows: 'The Floor menu open: All, bugs and core, the floors with a waiting work item.' },
  { name: 'inbox-filtered-empty', hash: '#inbox/ask=failed/floor=bugs', shows: 'Asks Failed on Floor bugs, which hides every row: “No work items match these filters”.' },
  { name: 'prs', hash: '#prs', shows: 'The Pull requests page: the open PRs of every factory, newest first, one waiting for you to merge.' },
  { name: 'prs-all', hash: '#prs/state=all', shows: 'Every PR, the merged one too.' },
  { name: 'prs-floor', hash: '#prs/floor=minimal', shows: 'Only the Minimal floor’s open PRs, Floor Minimal.' },
  { name: 'prs-search', hash: '#prs/q=snap', shows: 'A search with no match: “No pull requests match “snap””.' },
  { name: 'prs-status-menu', hash: '#prs/status-menu', shows: 'The Status menu open: Open (checked), Needs you, Merged and All, each with its count.' },
  { name: 'activity', hash: '#activity', shows: 'The Activity page: moves and failures of both factories, newest first, grouped by day.' },
  { name: 'activity-period=7d', hash: '#activity/period=7d', shows: 'The last 7 days: seven day bars, today’s last.' },
  { name: 'activity-event', hash: '#activity/event=fail', shows: 'Only the failures, Event Failed.' },
  { name: 'activity-floor', hash: '#activity/floor=minimal', shows: 'Only the Minimal floor’s events, Floor Minimal.' },
  { name: 'activity-search', hash: '#activity/q=zzz', shows: 'A search with no match: “Nothing matches.”' },
  { name: 'activity-floor-menu', hash: '#activity/floor-menu', shows: 'The Floor menu open: Full and Minimal, each with its dot and count.' },
  { name: 'activity-event-menu', hash: '#activity/event-menu', shows: 'The Event menu open: Merged, Moved on, Needs you and Failed, each with its count.' },
  { name: 'activity-period-menu', hash: '#activity/period-menu', shows: 'The Period menu open: Last 24 hours to Everything, Last 2 weeks checked.' },
  { name: "metrics", hash: "#metrics", shows: "The Metrics page: Factory All, Station All, Last 2 weeks; median tokens per 100 changed lines, the change against the 2 weeks before, merged PRs, and the chart with the 3-day ratio line." },
  { name: "metrics-7d", hash: "#metrics/period=7d", shows: "The last 7 days: one x-axis label a day." },
  { name: "metrics-30d", hash: "#metrics/period=30d", shows: "The last 30 days: a label every fifth day." },
  { name: "metrics-period-menu", hash: "#metrics/period-menu", shows: "The period menu open: the presets with Last 2 weeks checked, and October and November with the period filled and today ringed." },
  { name: "metrics-range-menu", hash: "#metrics/period=2026-11-12..2026-11-16/period-menu", shows: "A custom period, 12–16 Nov, with Custom checked and the five days filled in the calendar." },
  { name: "metrics-calendar-month", hash: "#metrics/period-menu/month=2026-10", shows: "The calendar moved back a month: September and October." },
  { name: "metrics-calendar-start", hash: "#metrics/period-menu/start=2026-11-03", shows: "A first day clicked: 3 Nov marked, the foot reads “3 Nov – pick the last day”." },
  { name: "metrics-factory-menu", hash: "#metrics/factory=core/factory-menu", shows: "The Factory menu open on core: All factories, bugs, core (checked) and minimal, each with its dot and the period’s PR count." },
  { name: "metrics-station-menu", hash: "#metrics/station-menu", shows: "The Station menu open: All stations, then the stations that spent tokens in route order." },
  { name: "metrics-station", hash: "#metrics/station=spec", shows: "Only the Spec station’s tokens: core’s PRs, at Spec’s share." },
  { name: "metrics-log", hash: "#metrics/scale=log", shows: "The log scale, Log pressed." },
  { name: "metrics-small-hidden", hash: "#metrics/small=hide", shows: "PRs under 20 lines left off the chart and the legend, Hide pressed." },
  { name: "metrics-hover", hash: "#metrics/hover=2002", shows: "The card of C-31, a 7,000-line PR: title, tokens per 100 lines, lines and merge time." },
  { name: "metrics-hover-small", hash: "#metrics/hover=2001", shows: "The card of B-14, a 1-line PR above the scale: drawn at the top with an arrow, the note that it is not in the median." },
  { name: "metrics-line-weighted-median", hash: "#metrics/line=weighted-median", shows: "The trend line as the 3-day median weighted by lines." },
  { name: "metrics-line-off", hash: "#metrics/line=off", shows: "No trend line, and none in the legend." },
  { name: "metrics-window-7", hash: "#metrics/window=7", shows: "The ratio line over a 7-day window." },
  { name: "metrics-line-menu", hash: "#metrics/line-menu", shows: "The Line menu open: Ratio (checked), Weighted median, Median, Off." },
  { name: "metrics-filtered", hash: "#metrics/factory=bugs/station=build/period=30d", shows: "bugs, Build, last 30 days together." },
  { name: "metrics-empty", hash: "#metrics/factory=minimal/station=spec", shows: "minimal with Spec, which it has no station for: “No merged PRs in this period.”" },
];
