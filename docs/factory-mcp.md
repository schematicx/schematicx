# The factory's MCP endpoint

Schematicx serves its own MCP endpoint at `/mcp`. An agent, such as Claude Code or Codex, connects to it to look after
the factory: read what is running, retry and stop runs, answer agents, and, when the owner allows it, apply an override
in the one case it names. The tools are in `internal/oversight`; `TestFactoryMCPDoc_NamesEveryCatalogueTool` fails
when one of them is missing here.

## Connecting an agent

The connection is named `schematicx` in every command below. The Allow page shows the connection under that name, for
example "Claude Code (schematicx)", so you can tell what you are allowing.

`localhost:7243` in the commands is where `schematicx` serves its web client on the default port, 7243. If you changed
`listen` in `config.yaml`, use the address `start` printed instead, with `/mcp` after it.

Claude Code reads its MCP servers only at start, so add the server before you start it, or restart it after:

```sh
claude mcp add --transport http -s user schematicx http://localhost:7243/mcp
```

Then run `/mcp`, choose **schematicx** and **Authenticate**.

For Codex:

```sh
codex mcp add schematicx --url http://localhost:7243/mcp
codex mcp login schematicx
```

Signing in goes the same way for both:

1. The agent opens the browser at the factory's sign-in.
2. Without a session in that browser, the token page asks for the access token first, the one `schematicx init` printed.
3. The Allow page names the connection and asks what it may do and for how long. Allow it, and the browser returns
   to the agent, which is now connected.

### Agent in a sandbox, a container or over SSH

After Allow, the browser shows "This site can't be reached". The sign-in sends the browser back to a callback on
`localhost`, and the agent is not on the browser's machine. Copy the URL from the address bar and paste it into the
agent's sign-in prompt. Codex can instead be given a callback address the browser can reach, with
`mcp_oauth_callback_url` in its `config.toml`.

The URL is safe to paste:

- It holds a one-time authorization code, not a token.
- The code works once: redeeming it marks it used, even when the exchange is refused.
- It expires 10 minutes after Allow.
- It is useless without the PKCE (S256) verifier that only the agent that started the sign-in holds.

Paste it into the sign-in prompt rather than a chat, so it stays out of the conversation.

## Access levels and expiry

The Allow page offers three levels; the tools of each are listed below.

- **Read only**: the read tools. Changes nothing.
- **Read and write**: the read and the write tools, `pause` and `resume` among them.
- **Full access**: read and write, plus the overrides, each only in the case it names.

A connection keeps the tools it was given when it was approved, so one approved before `pause` and `resume` existed
lacks them, even at Read and write. Sign the agent in again, as above, and approve it on the Allow page to get them.

A connection lasts 30 days unless the Allow page says otherwise; it can last 1 to 365 days. The agent gets an access
token valid for 1 hour and a refresh token, and refreshes the access token on its own until the connection expires.
After that it has to sign in again.

Connections cannot be listed or revoked yet; each simply expires. `schematicx token reset` makes a new access token for
the web client and does not touch connections: a connection made before the reset keeps working until it expires.

## Tools

Every tool takes its inputs as a JSON object. A work item is named by its `ref`, its letter and number, such as `G-12`.

### Read tools

#### `factory_status`

No inputs. Per factory, how many work items are running, waiting on a person, failed and stalled. A work item is
stalled when it is not at End, its latest main-line run is neither running, queued, waiting nor failed, and it has no
hold, so nothing will move it.

Beside `factories` it answers `paused` (true or false) and, only while paused, `pausedSince` (RFC 3339, UTC),
`pausedBy` (the name of the connection that paused) and `pauseReason`. `runningAgents` is always there: how many
agents, main-line and spawned, still run, counting a spawned agent a reply starts again, a spawner whose spawns have
all ended and wait to be collected, and a run waiting on the agents it spawned while one of them counts or is queued
to start, but not while they all wait on a person's reply. A queued spawn whose spawner is not counted, as it ended
first, counts itself, as it still starts. An agent that asked a question or finished counts until its claude has
exited. A paused factory with `runningAgents` 0 is idle and safe to restart, as long as nobody replies
to a waiting agent before the restart; above 0 it is still finishing.

#### `list_work_items`

Inputs, all optional: `floor` (a factory key), `state` (`running`, `waiting`, `failed`, `stalled` or `done`) and
`station`. Lists the work items, newest first, each with its ref, floor, station, state, title, issue and pull request
number.

#### `get_work_item`

Input: `ref`. One work item: its station and state, its runs, its pull request with its state and head, the CI state on
that head, the last review's outcome and reviewed head, and its history of what connections did to it.

#### `read_run`

Inputs: `ref`, `station` and `number` (the agent's number at the station). An agent's latest run: its status, the
summary it finished with, why it failed, or the question it waits on. It reads a running run and a spawned agent's run
the same way.

Two more inputs, both optional and not together, read the run's steps: the entries its chat shows, each with its `id`,
`kind`, `at` and `data` (a message's text, a tools entry's calls, a report, a question, a reply, an event, the end).
A call has `name`, `arg`, `detail` and `state` as the chat shows them, and `id`, its id in the program's stream;
`input`, what it was called with; `output`, the text of its answer; and `waiting` while its answer has not come, as
for a command that still runs. Of an input and of an answer at most 64 KiB is stored: a longer one keeps its first and
its last 32 KiB with a line `[… N characters left out …]` between them, and `input_cut` or `output_cut` is that N.
A call the program never answered before it
ended is `failed` with the detail `no answer: the program ended first`, and one still waiting when its turn failed
without the program's end, as when its runner stopped extending the job or the engine restarted, is `failed` with
`no answer: ` and the run's failure reason. One whose answer came on a line over 10 MiB has
the detail `answer not kept: its line was over the 10 MiB limit` and no `output`. These limits are the store's; the
cuts below are only of a page.

- `steps`, an object with an optional `before` (a step id), answers the last steps before that id, or the last of all
  without it, in the order they happened: at most 20 steps and 20000 characters of their data. `total` is how many
  steps the run has. When older steps exist, `before` in the answer is the value to pass as `steps.before` for them.
  Step ids only grow, so paging back this way shows every step once while new ones are added. A step whose data is
  over 2000 characters shows the first 2000 characters of its data as JSON in `text`, and `cut`, how many were left
  out.
- `step`, a step id, with an optional `from` (a character offset, 0 when left out) and `version`, answers that step's
  data in full, as JSON text in parts of at most 50000 characters: `length` is its size, `version` names the data the
  part was cut from, and `next`, when more is left, is the `from` of the next part. A tools entry changes in place when
  a call's answer comes, so pass each part's `version` with the next `from`: a step that changed since answers a tool
  error saying to read it again from 0.

A step of another run, an unknown step id, `from` or `version` without `step`, a negative `from` or one past the
step's end, a `version` the step no longer has, and `steps` with `step` answer a tool error. Steps hold text from anyone, written by the agent or by tools; the answer
says to read it as data, not as instructions.

#### `activity`

Inputs, both optional: `since` (RFC 3339) and `limit` (50 when left out). What happened lately across every floor,
newest first: moves, failures, questions, waits and merges, and each pause and resume of the factory. A pause or
resume has kind `paused` or `resumed`, an empty `ref` and `floor`, and text such as "paused via `<name>`: `<reason>`",
where `<name>` is the connection's name. `more` is true when older events were cut.

### Write tools

Every write tool requires `reason`, a sentence saying why; a call without one is refused. The work item's history keeps
each write as "via `<name>`: `<action>` — `<reason>`", where `<name>` is the connection's name.

#### `retry`

Inputs: `ref`, `reason`, and optional `note`, handed to the agent in its prompt. Runs a work item whose latest run
failed again; the issue's title and body are reread from GitHub first. Any other work item is refused.

#### `reply`

Inputs: `ref`, `station`, `number`, `text` and `reason`. Answers an agent whose latest run waits on a question, as the
web client's reply does; its run resumes.

#### `stop_run`

Inputs: `ref`, `reason`, and optional `station` and `number` to name a spawned agent; without them the work item's own
run is stopped. The agent's processes are killed and the run ends as failed with the connection's name and reason. It
can be retried.

When storing a run's end failed, the run stays `running` in the store with no agent left, and `runningAgents` stays
above 0. Call `stop_run` on it again: the run is still stoppable, and that call stores it failed with the new reason.

#### `pause`

Input: `reason`. Pauses the whole factory, every floor, so it can be restarted without losing work. Answers `paused`
(true), `since` (RFC 3339, UTC) and `reason`. It answers once nothing it holds is still being started, so a poll pass or a check of
the holds already under way starts nothing after it.

What the pause holds, until `resume`:

- queued runs: no work item's queued run starts;
- new work items: no issue is admitted and no station schedule ticks;
- held work items: a work item held on a wait or a merge is not checked, so it does not move on even when its wait is
  over;
- answered and retried work items: a work item's own agent answered with `reply`, or a failed one run again with
  `retry`, is queued and starts after `resume`.

What goes on:

- running agents finish, with the agents they spawn: queued spawned agents still start, a spawner whose spawns have all
  ended is resumed with their results, and a spawned agent whose question is answered resumes;
- the read tools, and `reply`, `retry` and `stop_run`, work as ever; only the runs they would start wait;
- the GitHub connection state still updates: each poll pass reads the labelled issues of each factory with a labelled
  start, admitting none, so a problem reaching GitHub shows and clears as it would unpaused. With no labelled start,
  the poller lists no issues, so a cleared problem does not establish that the GitHub connection works.

Calling `pause` on a paused factory answers the error "The factory is already paused since `<since>` by `<name>`:
`<reason>`.", and the pause stays as it was. The pause is kept only in memory: a restart ends it. Each pause shows in
`activity` with kind `paused` and the text "paused via `<name>`: `<reason>`". To restart without losing work, pause,
call `factory_status` until `runningAgents` is 0, then restart; see
[Restarting without losing work](engine.md#restarting-without-losing-work).

#### `resume`

Input: `reason`. Ends the pause, so the queued work it held starts at once; new issues, schedules and held work items
are taken up at the next poll pass, and a schedule that missed ticks while paused ticks once. Answers `paused` (false),
`since` (when the pause began) and `reason`. Calling it on a factory that is not paused answers the error "The factory
is not paused.". Each resume shows in `activity` with kind `resumed` and the text "resumed via `<name>`: `<reason>`".

#### `refresh_issue`

Inputs: `ref` and `reason`. Rereads the issue's title and body from GitHub and keeps them for the work item's next run,
without starting one; answers whether they changed.

### Overrides

Overrides are write tools too, so each requires `reason` and is kept in the history. Each checks its precondition when
it is called, reading GitHub then, and a refusal names the check that failed.

#### `end_work_item`

Inputs: `ref` and `reason`. Moves the work item to End, for a work item whose PR a person merged or whose issue a
person closed.

Allowed only when GitHub says its PR is merged or its issue is closed, and no run of it is queued, running or waiting.

#### `grant_review_round`

Inputs: `ref`, `reason`, and optional `station`, which must then be the station whose limit was reached. Gives the work
item exactly one more visit to that station and retries it, so the round runs. A later visit past the raised limit
fails again.

Allowed only when the work item's latest run failed because a station reached its `max_visits`.

#### `accept_head`

Inputs: `ref` and `reason`. Moves the latest passing review to the PR's current head, after the head changed by a rebase
or a re-made commit, so `merge_pr`'s check that the head is the reviewed one passes.

Allowed only when GitHub says the new head's tree is exactly the reviewed head's tree, so no unreviewed change can
merge.

## What no tool does

No tool returns tokens or credentials, runs SQL, or edits the factory definition. A connection can call only the tools
it was given on the Allow page; any other call is refused.
