# The factory's MCP endpoint

Schematicx serves its own MCP endpoint at `/mcp`. Claude Code connects to it to look after the factory: read what is
running, retry and stop runs, answer agents, and, when the owner allows it, apply an override in the one case it names.
The tools are in `internal/oversight`; `TestFactoryMCPDoc_NamesEveryCatalogueTool` fails when one of them is missing
here.

## Connecting Claude Code

Add the endpoint to Claude Code, with any name you like for the connection:

```sh
claude mcp add --transport http <name> http://<host>:<port>/mcp
```

`<host>:<port>` is where `schematicx` serves its web client. Then sign in from Claude Code (for example with `/mcp`):

1. Claude Code opens the browser at the factory's sign-in.
2. Without a session in that browser, the token page asks for the access token first, the one `schematicx init` printed.
3. The Allow page names the connection and asks what it may do and for how long. Allow it, and the browser returns
   to Claude Code, which is now connected.

## Access levels and expiry

The Allow page offers three levels; the tools of each are listed below.

- **Read only**: the read tools. Changes nothing.
- **Read and write**: the read and the write tools.
- **Full access**: read and write, plus the overrides, each only in the case it names.

A connection lasts 30 days unless the Allow page says otherwise; it can last 1 to 365 days. Claude Code gets an access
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

#### `list_work_items`

Inputs, all optional: `floor` (a factory key), `state` (`running`, `waiting`, `failed`, `stalled` or `done`) and
`station`. Lists the work items, newest first, each with its ref, floor, station, state, title, issue and pull request
number.

#### `get_work_item`

Input: `ref`. One work item: its station and state, its runs, its pull request with its state and head, the CI state on
that head, the last review's outcome and reviewed head, and its history of what connections did to it.

#### `read_run`

Inputs: `ref`, `station` and `number` (the agent's number at the station). An agent's latest run: its status, the
summary it finished with, why it failed, or the question it waits on.

#### `activity`

Inputs, both optional: `since` (RFC 3339) and `limit` (50 when left out). What happened lately across every floor,
newest first: moves, failures, questions, waits and merges. `more` is true when older events were cut.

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
