# Web API

What the client reads to show a work item and its agents. The wire types are in `web/src/types.ts`; every path below
needs a session, and times are UTC RFC 3339.

The factory's MCP endpoint, `POST /mcp`, and its OAuth sign-in are not for the client; see
[factory-mcp.md](factory-mcp.md).

## Statuses

- A work item's `repo`, in `GET /api/work-items`, `GET /api/work-items/{id}` and the activity entries, is its GitHub
  repository as `owner/repo`, or `""` for a work item whose repo is not set yet, until a station sets one. The client
  then shows "No repo chosen yet" and no link to GitHub.
- A work item in `GET /api/work-items` and `GET /api/work-items/{id}` is `running`, `needs-input`, `done` or `failed`.
  It needs input while its latest run waits for the person's reply, or while it is held at its station after its
  agent finished there or at a wait station, where no agent runs and `agents` has none (see
  [engine.md](engine.md)); like done and failed, it then has no `elapsedSeconds`. A held
  work item also has `waitingOn`, who it waits on (`github`), `waitingFor`, the station's `waits_for` value
  (`pr_merged`), and `waitingPr`, its PR's number; the three are left out otherwise. A work item held until a sign-in
  to an MCP server (see [engine.md](engine.md)) has `waitingOn: "sign_in"`, `waitingFor: "mcp_sign_in"` and
  `waitingServer`, the server's name in `config.yaml`, one server at a time, and no `waitingPr`; the client shows `Waiting for a sign-in to
  MCP server <server>: run schematicx mcp connect <server>` in the inbox, the issue list and the status card, and lists
  it under Blocked rather than as a question. `waitingServer` is left out otherwise. A work item held for approval
  whose reviewer the factory asked all of `review_request`'s `tries`, the last at least `every` ago, without the
  reviewer giving an approval or a request for changes on the PR's head since, waits for a person: it has
  `reviewerSilent`, the reviewer's login as `.factory/repo.yaml` names it; the key is left out otherwise. A work item whose latest run
  waits on the agents it spawned is `running`, not `needs-input`: the work goes on in its spawns. While one of its
  spawned agents waits for a reply the person has not given yet, `GET /api/work-items` names that agent's station in
  `askingStation`; the key is left out otherwise. A work item whose latest run waits with a reply the engine has not
  resumed it on yet is still `needs-input` and has `replied: true` in `GET /api/work-items`; the key is left out
  otherwise.
- An agent in `agents` is `running`, `waiting`, `done` or `failed`, and a spawned agent not started yet is `queued`.
  A waiting agent asked the person a question through `ask_person`, or waits on the agents it spawned; it has no
  `endedAt`, as its run goes on once the person replies or its spawns have ended.

## Scheduled work items

A work item a station's schedule made has no issue: in `GET /api/work-items` and `GET /api/work-items/{id}` its
`issue` is `0` and `scheduledBy` names that station. A work item made from an issue has no `scheduledBy` key. One made
from a ticket in another tracker has `issue` `0` and `ticket`, the ticket's `tracker` (`jira`), `key` and `url`.

## Pull requests

A work item in `GET /api/work-items`, `GET /api/work-items/{id}` and a factory map's `workItems` has `factory`, its
factory's key, and `pr: { number, url, merged? }` once its PR is stored; `merged` is `true` only when the PR's merge is
recorded in the PR sizes (see Usage in [engine.md](engine.md)), and `pr` is left out for a work item without one.

A work item in `GET /api/work-items` and `GET /api/work-items/{id}`, but not in a factory map's `workItems`, also has
`pullRequests: [{ number, url, title, merged, spec, additions?, deletions?, reviews? }]` once its PR is stored: `title`
and the added and deleted line counts as read from GitHub, with `additions` and `deletions` left out until GitHub gave
them. `pullRequests` is left out for a work item without a PR.

`reviews: [{ login, name, kind, state, avatar?, at? }]` holds the PR's reviewers as GitHub reports them, read on each
check of the waits for every work item that has not ended, whether or not it waits, and at `merge_pr`, never when a
page is opened. Once the PR merged, the reviewers as they stood at the merge stay: `merge_pr` reads them after its
merge, or the first read that sees the PR merged does, leaving out reviews submitted after GitHub's `merged_at`, and
later reviews change nothing. Once the work item ended, its PR is no longer read, whether it is open, closed, reopened
or gone: the last reviewers read stay. When GitHub cannot be read, the last ones read stay. It is left out until they were first read, and when the PR has none. Each reviewer is a requested reviewer
(users only, not teams) or someone who submitted a review; a reviewer that no request or review on GitHub names, such as
one a station's `requires` lists, is not in it. The PR's author and pending reviews are left out. `state` is `requested`
while a request is open, also after an earlier review; else the latest of the reviewer's `approved`, `changes_requested`
or `dismissed` reviews, which a later comment does not replace; else `commented`. `kind` is `agent` for one of the
factory's `identities` whose login is known, named by its name in `config.yaml`; `app` for a bot, named by its name in
`outside_reviewers` when it has one there, else by its login without `[bot]`; else `person`, named by its login, also
when `outside_reviewers` names it. Logins compare without case. `avatar` is GitHub's `avatar_url`; `at` is when the
deciding review was submitted, in ms since the epoch, left out for a request, as GitHub does not say when one was made.
Agents come first, then apps, then people; within each kind, the ones `config.yaml` names in the order it writes them,
then the requested reviewers, then the others in the order they first reviewed.

## Reading GitHub and Jira

`GET /api/work-items` has `github`, `jira` and `unreadableRepos` beside its items, from the polls of labelled issues and
tickets.

- `github` is `{ "ok": true }` while GitHub can be read, and `{ "ok": false, "error": { "tool", "fix" } }` when the
  last poll could not reach GitHub or GitHub refused it as a whole: no token, a token refused (401), a rate limit or
  refusal (403, 429), GitHub failing (5xx), or a lost connection. `tool` is what is not signed in or cannot be reached
  (`gh`, `GITHUB_TOKEN`, `github.com`) and `fix` says what fixes it. Such a failure ends the poll at once. `github`
  is ok again after a poll that reaches every repo without one, even when other things failed in it, such as a 404.
- `jira` has the shape of `github`, for the last poll of Jira's tickets, and is `{ "ok": true }` when no Jira is polled.
  It also names a project whose search Jira rejected, while the tickets of the other projects are still picked up.
- `unreadableRepos` is always there: the repos, as `owner/repo` in the order of the configured repos, whose listing of
  labelled issues GitHub answered 404 in the last poll that reached every repo, as for a repo the token cannot see or a
  misspelled name; `[]` when none. A labelled issue in such a repo is never started. A 404 is about one repo, so it is
  in `unreadableRepos` and never in `github`. A repo leaves it after a poll in which GitHub answers for it. A poll that
  `github`'s failure ended early leaves `unreadableRepos` as it was; the page shows only `github`'s warning then.

## The work items stream

`GET /api/work-items/stream` is server-sent events of `GET /api/work-items`'s body, so the client need not poll it. With
`?factory=<key>`, each snapshot keeps only the items whose `factory` is that key; without it, every item.

- `event: work-items` carries the snapshot as its data. One is sent on connect, and a fresh one about 150 ms after any
  change to the list: a work item's run changes (a new entry, a move to the next station, a new status), a work item is
  created from an issue, a Jira ticket or a schedule, its pull request is recorded or updated, reading GitHub or Jira
  fails or recovers, or `unreadableRepos` changes. A burst of changes gives one snapshot.
- `event: ping` with the data `{}`, after a `: keep-alive` comment line, is sent after 5 seconds without another event,
  so a quiet stream is still heard: EventSource listeners never see comment lines.

Without a valid session it answers 401, not an event stream. The stream ends when the request ends, and at shutdown.

## The overview map

`GET /api/factories` answers every factory of the definition, ordered by key:
`[{ key, name, letter, color, description?, stations, pendingEdits }]`, with `description` left out when the factory has
none. `stations` is `[{ name, kind }]`, the factory's stations in the definition's order: `name` as a work item's
`station` names it, and `kind` `agent` or `wait` as in the factory map.
`pendingEdits` is `[{ pullRequest, url }]`: the factory's open edit pull requests, those whose branch is
`factory-edit/<key>-<n>` for exactly its key (`a` does not list `a-b`'s), ordered by number. It is `[]` when there are
none, and always when `saveBy` is `folder`, which asks GitHub nothing. When GitHub cannot be read every factory's
`pendingEdits` is `[]` and the failure is logged, so the factories are still listed.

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

The demo page's states for it are `overview`, `overview-station`, `overview-zoom`, `overview-empty` and
`work-item-from-overview`.

## Definition editor

`GET /api/factories/{key}/stations` answers the factory's station files as they are on disk, which the definition
editor starts from: `{ stations, broken, saveBy }`. An unknown key answers 404 `{ "error": "no factory <key> in the definition" }`.

- `stations`: `[{ name, path, frontMatter, prompt, raw }]`, one per `factories/<key>/stations/<name>.md`, in file-name
  order. `path` is relative to the definition folder. `frontMatter` is the YAML front matter as a JSON object with the
  file's key order, lists as arrays and maps as objects. `prompt` is the text after the closing `---` line, and `raw`
  the whole file. A file whose front matter cannot be read is in `broken` instead.
- `broken`: `[{ name, path, raw, problem }]`, one per station file whose front matter has no closing `---` line or is
  not a YAML map, in file-name order, so the editor can still open the factory and show what to fix. `raw` is the whole
  file and `problem` what is wrong with it, such as `front matter has no closing --- line`. An empty array when every
  file is readable. A station file that cannot be read at all answers 500.
- `saveBy`: how a save reaches the definition. `pull_request` when the definition folder is inside a git work tree whose
  `origin` is a GitHub repository, so a save opens a pull request there; else `folder`, and a save writes the files.

`POST /api/factories/{key}/edits` checks an edit of the factory with the body
`{ changes: [{ path, content }], deletes: [path], dryRun }`. Each `path` is relative to the definition folder, such as
`factories/<key>/stations/review.md`; a change writes the whole file. The check copies the whole definition folder to a
temporary folder, applies the edit there and runs the same loader as `schematicx check` and `start`, including the
check that each `starts_on.repos` is served; the copy is removed whatever the outcome.

- `dryRun: true` answers 200 `{ key, problems }` and writes nothing. Otherwise any problem answers 422
  `{ key, problems }`, and the definition folder and the running engine's definition stay as they were.
- A clean edit when `saveBy` is `folder` is saved: each change is written to a temporary file beside its target and
  renamed into place, then each delete is removed. The engine then reloads the definition at once, so the next work
  item moves on the new route without a restart, and it answers 200 `{ key, problems: [] }`. A file that cannot be
  written or deleted answers 500 `{ "error": "cannot write <path>: <reason>" }`, and the engine keeps its definition.
  Saves run one at a time.
- When `saveBy` is `pull_request` an edit opens a pull request instead of writing the live checkout. While an open
  pull request of the repository has the head `factory-edit/<key>-<n>` for exactly this key, it answers 409
  `{ "error": "the factory '<key>' has an open edit pull request: #<n> <url>; merge or close it first" }` before any
  check, so also for an edit with problems. Otherwise it fetches `origin/<default branch>`, adds a temporary
  `git worktree` of it on a new branch `factory-edit/<key>-<n>`, `n` the first from 1 that neither the remote nor the
  clone has, and runs the refusals below and the check on the definition folder in that worktree, not the live one:
  a live checkout behind origin neither hides origin's newer files nor their problems. A refusal or a problem there
  answers as for any edit (an edit whose files already match origin answers 400 `the edit changes nothing`, and a
  factory origin lacks answers 404) and nothing is committed or pushed. After those refusals, a changed or deleted
  file that the live folder holds otherwise than origin, when the edit does not set it to origin's content, answers
  400 `the live definition folder's <path> differs from origin/<default branch>'s: pull the live checkout, then edit
  again`, since the edit was built from the live file and would undo origin's change. A clean edit's changes and
  deletes are applied under the definition's path in the repository, each path staged by name, also a new file the
  repository's `.gitignore` matches, committed as `Edit the <key> factory` by `Schematicx
  <schematicx@example.com>`, whatever git identity the host has, and the branch is pushed, never forcing.
  It then opens the pull request `Edit factory: <key>` into the default branch, with the body
  ``Edits `<path in repo>/factories/<key>/`. Merge it to change the factory.``, and answers 201
  `{ key, problems: [], pullRequest, url }`. A refused push answers 502 `{ "error": "git push was rejected: <git's
  message>" }`; a pull request GitHub does not open after the push answers 502
  `{ "error": "branch <branch> was pushed but the pull request was not opened: <why>" }`. The worktree and its local
  branch are removed whatever the outcome, and the live checkout's files, HEAD, branches and config never change. A
  dry run checks the live folder and makes no GitHub call.
- `problems`: `[{ file, station?, key?, message }]`, every fault the loader finds, in other factories' files too (a
  letter clash). `file` is relative to the definition folder; `station` is set when the file is
  `factories/<k>/stations/<name>.md`; `key` is the front-matter key at fault, such as `next.pass` or `starts_on.label`.
- The body is at most 1 MB, and a malformed body or an unknown field answers 400.
- Refusals, checked in this order before any copy is made, answer `{ "error": "…" }`:
  1. 404 `unknown factory '<key>': the definition folder has no factories/<key>`, for a key that is not lower-case
     letters and digits joined by single `-`, before any file is looked up.
  2. 400 `the definition folder holds a symbolic link at '<path>': a definition with links can't be edited here, only
     in its files`, naming the first link found outside `.git`, `factories/<key>` itself included. The editor follows
     no links; for a check and a save the definition folder's own path may be one. A save by pull request checks the
     fetched branch the same way and pushes nothing; there it answers 400 `the definition folder's path in the repo
     holds a symbolic link at '<path>': a definition with links can't be edited here, only in its files` when the
     definition folder's path inside the repo is, or goes through, a link.
  3. 404 `unknown factory '<key>'`, as above, when the definition folder has no folder `factories/<key>`.
  4. 400 `the path '<path>' is outside factories/<key>/: an edit may only touch files inside that folder`, for a path
     that does not start with `factories/<key>/` (another factory, a leading `/`) or holds a `..`, `.` or empty
     segment, a backslash or a control character.
  5. 400 `the path '<path>' is not a file of the factory, so it cannot be deleted`.
  6. 400 `the path '<path>' is a folder, not a file`.
  7. 400 `the edit changes nothing: every file already matches factories/<key>/`.

### The overview-map layout

Dragged station positions and shaped lines are kept per factory, one document in the `factory_layouts` table:

```
{ "pos":   { "<station>": [x, y] },
  "lines": { "<from>><to>": { "c": [[x, y]], "a0": { "side": "r", "t": 0.5 }, "a1": { "side": "l", "t": 0.5 } } } }
```

`c` are the line's corners in order; `a0` and `a1` are where it leaves its first station and enters its last, a side
(`l`, `r`, `t` or `b`) and how far along it from 0 to 1. Entries for stations the definition lacks are kept as sent.
An unknown key answers 404 `{ "error": "no such factory" }` on each of these.

- `GET /api/factories/{key}/layout` answers the stored layout, or `{ "pos": {}, "lines": {} }` when none is stored.
- `PUT /api/factories/{key}/layout` replaces the stored layout with the body, the last write winning, and answers 200
  with what it stored. It answers 400 `{ "error": "<reason>" }` and keeps what is stored for a body over 262144 bytes,
  one that is not a single JSON object, an unknown field at any level, a line without `c`, `a0` or `a1`, a point
  without exactly 2 numbers, a null coordinate or one outside -100000..100000, a `side` other than `l`, `r`, `t` or
  `b`, or an anchor `t` outside 0..1.
- `DELETE /api/factories/{key}/layout` forgets the layout and answers 204, also when none is stored.
- `DELETE /api/factories/{key}/layout/lines/{edge}`, with `{edge}` as `from>to` sent as `from%3Eto`, removes that line,
  keeps the rest and answers 204, also when the line or the layout is not stored.
- `PUT /api/factories/{key}/layout/pos/{station}` with the body `[x, y]` sets that station's position, keeps the rest,
  creates the layout when none is stored, and answers 200 with the whole stored layout. It answers 400
  `{ "error": "<reason>" }` and keeps what is stored for a body over 262144 bytes, one that is not a single JSON value,
  a point without exactly 2 numbers, or a null coordinate or one outside -100000..100000.
- `PUT /api/factories/{key}/layout/lines/{edge}`, with `{edge}` as `from>to` sent as `from%3Eto` and the body
  `{ "c": [[x, y]], "a0": { "side": "r", "t": 0.5 }, "a1": { "side": "l", "t": 0.5 } }`, sets that line, keeps the
  rest, creates the layout when none is stored, and answers 200 with the whole stored layout. It answers 400
  `{ "error": "<reason>" }` and keeps what is stored for a body over 262144 bytes, one that is not a single JSON value,
  an unknown field, a line without `c`, `a0` or `a1`, a point without exactly 2 numbers, a null coordinate or one
  outside -100000..100000, a `side` other than `l`, `r`, `t` or `b`, or an anchor `t` outside 0..1.

These per-item saves change one entry at a time, so two tabs moving different stations do not overwrite each other.

## The page

A work item's page shows one Timeline row per agent: each visit to a station is one agent, numbered 1, 2, … per station
(see [engine.md](engine.md)). Each row opens that agent's chat page, the agent thread: its run's entries, oldest first.

The work item's own agents sit on the Timeline's main line. A spawned agent's row follows its spawner on a branch: its
icon sits one step in per level of the spawn chain, joined by an elbow to the line it hangs from, and it reads
`<station> <task> ← <spawner>`, the task and the spawner in grey; a long task ends in an ellipsis. When the spawner
is itself spawned, its task, at most half the row's name, is cut first, so both tasks stay in view. A spawned agent whose
`parent` is not in `agents` gets a row of its own on the main line. A spawner's row says `spawned N`, counting every
agent whose `parent` it is, queued ones included. A failed spawned agent's duration reads `31m · failed`. The count
beside "Timeline" counts the work item's own agents only, not spawned ones nor the Done row. A Timeline of more than 8
rows folds its middle behind a button, but never between a spawner and the agents it spawned, so a big first group makes
the top part longer; nothing folds when nothing would be hidden. The button says what it hides, `2 more visits · 6
spawned` or `1 more visit`, counting the work item's own agents as visits and every spawned agent as spawned.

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

`POST /api/work-items/{id}/retry` queues a new run of a work item whose latest run failed, and answers 204. It first
rereads the issue's title and body from GitHub, so the new run works from the issue as it reads now; when GitHub can't
be reached the stored text is kept and the run still starts. A work item whose latest run has not failed answers 409
`{ "error": "only a failed work item can be retried" }`, without asking GitHub; an unknown work item answers 404.

## Entries

Each entry of `run.entries` is a `RunEntryWire` with its `kind`. A codex agent's `report` call is `{ kind: "report", text }`: its progress sentence. A question the agent asked the person is
`{ kind: "question", text, at }`: what it asked, and when. The run waits after it until the reply, which is
`{ kind: "reply", text, at }`: what the person replied, and when. A held work item's run, done, gets one more entry when what it
waited for happens: `{ kind: "event", event: "merged" | "approved" | "changes_requested" | "threads_open" | "conflict" | "replied" | "issue_updated" | "session_not_resumed" | "skipped" | "no_sub_tasks" | "branch_updated" | "settled" | "sign_in_needed" | "signed_in", pr?, station?, head?, server?, unreported?, at }`: what
happened, the PR's number for a PR event, and when the engine saw it. A `replied` event at an agent station is instead
the first entry of the run that resumes the same agent. A `conflict` event ends a hold of `merge_pr` for an approval
when the PR has conflicts with its base, and leads back to the merge station. An `issue_updated` event, without a PR, is the entry after
`issue` in a retried run whose issue title or body changed on GitHub since the run before; the client shows it as
"Issue text updated from GitHub". A `session_not_resumed` event, without a PR, is in a return visit's run to a
`context: resume` station whose earlier session or thread the provider could not resume, before the fresh session it then attempts;
the client shows it as "Could not resume the last session; attempting a fresh start". A `no_sub_tasks` event, without a
PR, is in a run whose tracker answered that it cannot create sub-tasks, once per run; the client shows it as "The tracker
cannot create sub-tasks". A `skipped` event, with the `station` it names, is in the run whose move passed over that
station because its skip conditions held. A `branch_updated` event is in
a run of `merge_pr` that asked GitHub to merge the base into a behind PR's branch, with `head` the head the request was pinned to;
recorded once GitHub accepted the request, before the new head is seen; the client shows it as "Requested a branch
update of PR #5 with its base". A `settled` event ends a hold for GitHub to finish with the PR's head, shown as "GitHub
finished the checks on PR #5"; `unreported: true` says the hold ran out of time before GitHub reported all it waits for (a new head, its merge state,
checks), shown as "Timed out waiting for GitHub on PR #5". A `sign_in_needed` event, with the MCP `server` it names
and without a PR, is in a run held until a sign-in to that server, before its agent started or once its access ended
mid-run; the client shows it as "Waiting for a sign-in to MCP server sentry: run schematicx mcp connect sentry". A
`signed_in` event ends that hold, shown as "Signed in to MCP server sentry"; the run is then queued to start, or to
resume its agent's session. A spawned run's events of either kind carry its `agent`.

## The event stream

`GET /api/work-items/{id}/events` sends the stored entries of the latest run, then its status when that run has ended
or waits, then each new entry, move and status change, as `{ type: "entry" | "moved" | "status", seq, … }`. A
`status` of `waiting` follows the `question` entry and leaves the stream open, so the run's later entries arrive on the
same connection; a stream opened on a waiting run sends `status: waiting` after its entries and stays open too. A reply
sends its `reply` entry, then `status: running` once the run resumes. A work item held at its station after its
agent finished sends the `done` entry, then `status: waiting`, and stays open; a stream opened on it sends `waiting`
after its entries too. When the wait ends it sends the `event` entry, then the `moved` event, or `status: done` at
`end`. A move into a wait station, where no agent runs, sends `moved` with `number: 0`, then `status: waiting`, and
stays open. A hold until a sign-in sends the `sign_in_needed` entry, then `status: queued`, the run's stored status;
its end sends the `signed_in` entry, then `status: queued` again. Once the run starts, a spawned one sends its
`running`, and one on the main line its `issue` entry, with no status. Only `done` and `failed` end the stream.

A main-line `issue` entry opens a run each time it starts, and a `running` after `done`, `failed` or a hold on GitHub
is a new run's. The page asks for the work item again at both, as only the answer says which run's entries to show. At
a `running` on the main line, a `done` entry in the chat it shows tells it that the event is a new run's. A run that
waited for a reply or its spawned agents has no such entry, and goes on in place. The `done` entry says only this, not
what a waiting run waits for.

A `tools` entry carries its own `seq`. A call without an answer is sent `running` while its run is running, and else
`unanswered` with the detail `no answer recorded`; a `status` event sends no such entry again, so the page changes the
state of the calls it shows, also at a `moved` event, which ends their run. Once the answer comes, the stream sends the
entry again, its calls' states updated, under a new event `seq` but with the entry's own `seq` kept, and the page puts
it in the place of the entry of that `seq`.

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

## Activity

`GET /api/activity` answers what happened to work items across factories, newest first:

```
{ "events": [{ at, kind, workItem, factory, repo, issueNumber?, ticket?, title, text }], "more": bool }
```

Events are derived from what Go stores, so no separate record can drift from it. A spawned agent's run gives only its
questions: its moves and failures go back to its spawner.
`kind` is one of:

- `fail`: a failed run, at its end, with `text` like `failed at build: claude exited 1` (the station and the failure
  reason on one line, left out when empty).
- `moved`: a done run whose `next` names another station, at its end, `moved from build to review`.
- `merged`: a pull request whose merge was measured, at its merge, `merged PR #42`. Each PR is told once, on the first
  work item that has it.
- `need`: an agent's question, a spawned agent's too, at its asking, with the question's first line as `text`; or a
  work item held at a wait station, at the end of the run that finished there, with `text` like `waits at merge for its PR to be merged` (or
  `for your approval of its PR`, `for your reply on its PR`). Only a current hold is told: Go keeps no record of a hold
  once it has cleared.

All are in UTC. `workItem` is the work item's reference (`G-12`), as `#work-item/<ref>` opens it, `factory` its
factory's key and `issueNumber` its GitHub issue, left out for a scheduled work item or one from another tracker.
`ticket` is the work item's ticket in a tracker other than GitHub, in the shape of a work item's `ticket` (`tracker`,
`key`, `url`), and left out otherwise.

The answer holds at most the 500 newest events, ordered by `at`, newest first, across kinds; `more` is `true` when
older ones were cut. The optional `since` is an RFC 3339 time and keeps only events at or after it; one that is not an
RFC 3339 time answers 400 `since is not an RFC 3339 time`.

## The Metrics page

The sidebar's Metrics row opens `#metrics`, the clean page: every factory, every station, the last 2 weeks, the linear
scale, small PRs shown, the 3-day ratio line. The row is `aria-current="page"` while the page is open, and clicking it
resets every filter and option. The page loads `GET /api/usage` each time it opens. Until the first answer comes it
shows "Loading…" under its title, after 1 s so a quick answer shows no message. A refused, unreadable or unreachable
first answer shows "Can't load this page." at once, and the page asks again every 5 s while it is open, until an
answer loads. Once the usage has loaded, a refused reload keeps the usage shown.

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

Its demo page states are the `metrics…` states of `web/pixel-diff/states/app.mjs`. Each has
`clock: "2026-11-23T14:40:00Z"`, so every state draws the sample PRs on the same day.
