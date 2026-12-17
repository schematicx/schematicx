# Web API

What the client reads to show a work item and its agents. The wire types are in `web/src/types.ts`; every path below
needs a session, and times are UTC RFC 3339.

## Statuses

- A work item in `GET /api/work-items` and `GET /api/work-items/{id}` is `running`, `needs-input`, `done` or `failed`.
  It needs input while its latest run waits for the person's reply, or while it is held at its station after its
  agent finished there or at a wait station, where no agent runs and `agents` has none (see
  [engine.md](engine.md)); like done and failed, it then has no `elapsedSeconds`. A held
  work item also has `waitingOn`, who it waits on (`github`), `waitingFor`, the station's `waits_for` value
  (`pr_merged`), and `waitingPr`, its PR's number; the three are left out otherwise. A work item whose latest run
  waits on the agents it spawned is `running`, not `needs-input`: the work goes on in its spawns.
- An agent in `agents` is `running`, `waiting`, `done` or `failed`, and a spawned agent not started yet is `queued`.
  A waiting agent asked the person a question through `ask_person`, or waits on the agents it spawned; it has no
  `endedAt`, as its run goes on once the person replies or its spawns have ended.

## Scheduled work items

A work item a station's schedule made has no issue: in `GET /api/work-items` and `GET /api/work-items/{id}` its
`issue` is `0` and `scheduledBy` names that station. A work item made from an issue has no `scheduledBy` key.

## The overview map

`GET /api/factories` answers every factory of the definition, ordered by key:
`[{ key, name, letter, color, description? }]`, with `description` left out when the factory has none.

`GET /api/factories/{key}/map` answers what the overview map draws for one factory:
`{ key, name, letter, color, stations, edges, workItems }`. An unknown key answers 404
`{ "error": "no such factory" }`.

- `stations`: `[{ name, title, kind, waitsFor?, startsOn?, spawned }]` in the definition's order. `title` is the name as
  people read it (`code_review` reads `Code review`). `kind` is `wait` for a wait station, where no agent runs, else
  `agent`. `waitsFor` is the station's `waits_for`, left out when it has none. `startsOn` is
  `{ label?, schedule?, repos?, manual? }`, with only the station's own `starts_on` fields, and left out when it has
  none. `spawned` counts the station's spawned agents that are `running` or
  `queued`, of the factory's work items that are not done.
- `edges`: `[{ from, to, outcome?, kind }]`. A station gives one `next` edge per target: one per outcome, in outcome
  order and with `outcome` set, even when two outcomes share a target, or one without `outcome` for a single `next`;
  `to` may be `end`. Each station in its `spawns` gives a `spawn` edge. A station only spawns reach, one without
  `starts_on` that no other station's `next` leads to, has no `next` edges: its finish never moves the work item.
- `workItems`: the factory's work items that are not `done`, newest first, each as in `GET /api/work-items`.

### The map's view

The sidebar's Overview row (`nav-overview`) opens `#overview`, the map of the first factory by key;
`#overview/factory=<key>` opens that factory's (`page-overview`), and an unknown key shows "No such factory" with a link
to the first one. The top bar names the factory; with more than one factory the name opens a menu of the others, and
picking one opens its map at 100% with no panel. The map is read again every poll interval while it is open.

- **The map.** One card per station (`station-{name}`), laid out along the longest route of `next` edges, plus an End
  card when an edge leads to `end`; a station only `spawn` edges reach sits under the station that spawns it. Lines
  join the cards, one per source, target and kind: a `next` line is solid and labelled with its outcomes joined by
  ` · ` (`edge-label-{outcomes}`), a `spawn` line is dashed. A card names the station, then `waits for <waitsFor>` and
  `<n> spawned` when there are any, and the station's open work items as chips (`chip-{id}`, each showing the work item's
  reference, such as `F-2`): two at most, then `+n` (`chip-more-{station}`). Its outline follows the most urgent of them:
  running (which breathes), failed, then waiting; a card with only spawned agents counts as running. A chip opens the
  work item at `#work-item/<id>/back=overview/factory=<key>`, whose breadcrumb starts with the factory's name
  (`crumb-factory`) leading back to its map. The `Live · n open` pill counts `workItems`.
- **The START marker.** A station with a `startsOn` carries `START` (`start-{name}`) above its card's top-left corner.
- **The station panel.** Clicking a card opens its panel (`station-panel`) and adds `station=<name>` to the hash: the
  station's title and how many open work items it has, a read-only "Starts on" list (`station-panel-starts`, one row
  per field: the label as a chip, the schedule's cron, Manual), and its open work items (`station-panel-row-{id}`),
  each opening the work item as a chip does. The close button (`station-panel-close`) or Esc closes it.
- **Zoom and Fit.** The zoom control (`zoom-minus`, `zoom-value`, `zoom-plus`, `zoom-fit`) at the bottom right scales
  the map in steps of 10% between 50% and 200%; clicking the figure goes back to 100%, and Fit scales the map to the
  canvas width, never above 100%. `zoom=<percent>` in the hash opens the map at that zoom. Dragging the background or a
  plain wheel pans the map. Zooming and opening or closing a panel replace the hash, so Back does not walk through them.

Pixel-diff compares the states `overview`, `overview-station`, `overview-zoom`, `overview-empty` and
`work-item-from-overview` with `design/refs/app.html`.

## The page

A work item's page shows one Timeline row per agent: each visit to a station is one agent, numbered 1, 2, … per station
(see [engine.md](engine.md)). Each row opens that agent's chat page, the agent thread: its run's entries, oldest first.

`GET /api/work-items/{id}` answers the work item with:

- `run`: the current agent's run, the latest run of the work item, with its entries. Its `provider` is the CLI its
  agent runs on, `claude` or `codex`, and `model` the model it was given, absent for the CLI's default. A run stored
  before runs carried a provider, or a work item without a run yet, answers `claude`.
- `agents`: `[{ station, number, status, startedAt, endedAt?, outcome?, short?, parent?, title?, provider }]`, one per
  agent, in
  the order the agents first started, spawned agents among them. Each is at the state of its latest run, so a retried
  agent appears once, with its retry's status. A queued run on the main line shows `running`; a queued spawned agent
  shows `queued`, with `startedAt` when it was spawned. `endedAt` is there once the run ended; `outcome` and `short`,
  what the agent handed in through `finish`, only on a done agent, and `outcome` only at a station with more than one
  exit. A spawned agent has `parent`, `{ station, number }` of the agent that spawned it, and `title`, the part of the
  work it was given; an agent on the main line has neither. `provider` is its latest run's, as in `run`.
- `waitingOnSpawns`: how many of its spawns the latest run has not collected the results of while it waits on them
  through `wait`, else 0.

A work item without a run yet answers one running agent at its station, number 1, started when it was admitted.

Each spawned agent has its own chat page, `#work-item/<id>/agent=<station>-<number>`, as any agent has.

## The agent thread

`GET /api/work-items/{id}/agents/{station}/{number}` answers that agent's latest run, a spawned agent's too, in the
shape of `run` above: `{ startedAt, endedAt?, elapsedSeconds, failureReason?, provider, model?, entries }`. An unknown work item, station or number, or a
number that is not a positive integer, answers 404 `{ "error": "no such agent" }`.

The current agent's thread grows live through `GET /api/work-items/{id}/events`; an earlier agent's thread has ended
and is read once.

`POST /api/work-items/{id}/agents/{station}/{number}/reply` with `{ "text": "…" }` hands the person's reply to an agent
that waits for one, and answers 202. The reply entry is stored and sent on the event stream at once; the run resumes,
and its status goes back to `running`, when a working slot is free. A text that is missing, blank or over 20,000
characters, or a malformed body, answers 400; an agent that is not waiting, or whose reply is already waiting for a
slot, answers 409 `{ "error": "not waiting for a reply" }`; an unknown work item or agent answers 404.

## Entries

Each entry of `run.entries` is a `RunEntryWire` with its `kind`. A codex agent's `report` call is `{ kind: "report", text }`: its progress sentence. A question the agent asked the person is
`{ kind: "question", text, at }`: what it asked, and when. The run waits after it until the reply, which is
`{ kind: "reply", text, at }`: what the person replied, and when. A held work item's run, done, gets one more entry when what it
waited for happens: `{ kind: "event", event: "merged" | "approved" | "replied", pr?, at }`: what happened, the PR's
number for a PR event, and when the engine saw it. A `replied` event at an agent station is instead the first entry of
the run that resumes the same agent.

## The event stream

`GET /api/work-items/{id}/events` sends the stored entries of the latest run, then its status when that run has ended
or waits, then each new entry, move and status change, as `{ type: "entry" | "moved" | "status", seq, … }`. A
`status` of `waiting` follows the `question` entry and leaves the stream open, so the run's later entries arrive on the
same connection; a stream opened on a waiting run sends `status: waiting` after its entries and stays open too. A reply
sends its `reply` entry, then `status: running` once the run resumes. A work item held at its station after its
agent finished sends the `done` entry, then `status: waiting`, and stays open; a stream opened on it sends `waiting`
after its entries too. When the wait ends it sends the `event` entry, then the `moved` event, or `status: done` at
`end`. A move into a wait station, where no agent runs, sends `moved` with `number: 0`, then `status: waiting`, and
stays open. Only `done` and `failed` end the stream.

A spawned agent's entries and statuses arrive on the same stream, each with `agent: { station, number }` naming it;
events of the main line have no `agent`. A spawned agent's `done` or `failed` status ends only that agent's run, so the
stream stays open.

## Usage

`GET /api/usage` answers what the Metrics page charts:

```
{ "factories": [{ key, name, letter, stations }],
  "pullRequests": [{ repo, number, ref, title, factory, mergedAt, changedLines, tokens }] }
```

`factories` lists the definition's factories by key, each with its station names in route order: the stations with
`starts_on` by name, then breadth-first along `next` (a map's targets by outcome name) and `spawns`, and the stations
no route reaches last, by name. `pullRequests` lists one entry per measured merged PR (see Usage in
[engine.md](engine.md)) of the config's repos, matched case-insensitively, by `mergedAt`, then repo and number. `ref`
(`G-12`) and `factory` (its key) are those of the work item with that repo and PR, the newest when several have it;
both are null when none has. `title` is the PR's title, `changedLines` its measured size, and `tokens` maps each
station to the weighted tokens every run of the work item spent there, failed runs, retries and spawned agents
included; a station at 0 is left out, and a PR without a work item has `{}`.

The optional `from` and `to` are RFC 3339 times and bound `mergedAt` half-open: from `from`, included, up to `to`,
left out, so `from` equal to `to` lists none. A `from` or `to` that is not an RFC 3339 time answers 400 `from is not an
RFC 3339 time` or `to is not an RFC 3339 time`, and a `from` after `to` answers 400 `from is after to`.

## The Metrics page

The sidebar's Metrics row opens `#metrics`, the clean page: every factory, every station, the last 2 weeks, the linear
scale, small PRs shown, the 3-day ratio line. The row is `aria-current="page"` while the page is open, and clicking it
resets every filter and option. The page loads `GET /api/usage` each time it opens and shows nothing until it answers.

It reads its state from the hash, `#metrics` then `/key=value` segments, and writes it back on every click, leaving
defaults out:

- `factory=<key>` and `station=<name>`: the Factory and Station pickers. The Factory menu lists All factories, then
  each factory with a dot and the period's PR count; the Station menu lists All stations, then each station that spent
  tokens, in route order. A key or name the usage does not have reads as all.
- `period=7d|14d|30d|YYYY-MM-DD..YYYY-MM-DD`: the Period menu, three presets and a two-month calendar. A first click on
  a day sets `start=YYYY-MM-DD` and the foot asks for the last day; the second click sets the range. `month=YYYY-MM`
  is the calendar's right-hand month while it is moved with ‹ and ›.
- `scale=log`, `small=hide`, `line=weighted-median|median|off` and `window=1|7`: the Linear/Log and Small PRs
  switches, and the Line and Window menus under the headline.
- `<menu>-menu`, one of `factory`, `station`, `period`, `line`, `window`: the open menu.
- `hover=<number>`: the PR whose card is open when the page loads, until the pointer or focus moves.

The headline is the median tokens per 100 changed lines, weighted by lines, of the period's PRs of 20 lines or more,
the change against the same number of days before, and the count. The chart draws one dot per PR, a ring for a PR
under 20 lines (left out of the median, the line and the scale), a ▲ for one above the scale, and the trend line; a
dot's card names its ref, title, tokens per 100 lines, lines and merge time. `#usage` is not this page: it opens Work
items, as any unknown page does.

The 20 `metrics…` routes of `design/routes.json` are its pixel-diff states. Each has `"clock": "2026-11-23T14:40:00Z"`,
which `web/pixel-diff/states/app.mjs` passes on so both pages draw the sample PRs on the same day.
