# Web API

What the client reads to show a work item and its agents. The wire types are in `web/src/types.ts`; every path below
needs a session, and times are UTC RFC 3339.

## Statuses

- A work item in `GET /api/work-items` and `GET /api/work-items/{id}` is `running`, `needs-input`, `done` or `failed`.
  It needs input while its latest run waits for the person's reply, or while it is held at its station after its
  agent finished there or at a wait station, where no agent runs and `agents` has none (see
  [engine.md](engine.md)); like done and failed, it then has no `elapsedSeconds`. A held
  work item also has `waitingOn`, who it waits on (`github`), `waitingFor`, the station's `waits_for` value
  (`pr_merged`), and `waitingPr`, its PR's number; the three are left out otherwise.
- An agent in `agents` is `running`, `waiting`, `done` or `failed`. A waiting agent asked the person a question
  through `ask_person`; it has no `endedAt`, as its run goes on once the person replies.

## The page

A work item's page shows one Timeline row per agent: each visit to a station is one agent, numbered 1, 2, … per station
(see [engine.md](engine.md)). Each row opens that agent's chat page, the agent thread: its run's entries, oldest first.

`GET /api/work-items/{id}` answers the work item with:

- `run`: the current agent's run, the latest run of the work item, with its entries.
- `agents`: `[{ station, number, status, startedAt, endedAt?, outcome?, short? }]`, one per agent, in the order the
  agents first started. Each is at the state of its latest run, so a retried agent appears once, with its retry's
  status. A queued run shows `running`. `endedAt` is there once the run ended; `outcome` and `short`, what the agent
  handed in through `finish`, only on a done agent, and `outcome` only at a station with more than one exit.

A work item without a run yet answers one running agent at its station, number 1, started when it was admitted.

## The agent thread

`GET /api/work-items/{id}/agents/{station}/{number}` answers that agent's latest run in the shape of `run` above:
`{ startedAt, endedAt?, elapsedSeconds, failureReason?, entries }`. An unknown work item, station or number, or a
number that is not a positive integer, answers 404 `{ "error": "no such agent" }`.

The current agent's thread grows live through `GET /api/work-items/{id}/events`; an earlier agent's thread has ended
and is read once.

`POST /api/work-items/{id}/agents/{station}/{number}/reply` with `{ "text": "…" }` hands the person's reply to an agent
that waits for one, and answers 202. The reply entry is stored and sent on the event stream at once; the run resumes,
and its status goes back to `running`, when a working slot is free. A text that is missing, blank or over 20,000
characters, or a malformed body, answers 400; an agent that is not waiting, or whose reply is already waiting for a
slot, answers 409 `{ "error": "not waiting for a reply" }`; an unknown work item or agent answers 404.

## Entries

Each entry of `run.entries` is a `RunEntryWire` with its `kind`. A question the agent asked the person is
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
